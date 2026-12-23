// Package plan は、EXPLAINの出力を読み、行数の見積りが外れ始めた箇所を探す。
package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Node は実行計画の1つのノード。EXPLAIN (VERBOSE, FORMAT JSON) の項目を写す。
type Node struct {
	Type           string   `json:"Node Type"`
	Relationship   string   `json:"Parent Relationship"`
	SubplanName    string   `json:"Subplan Name"`
	JoinType       string   `json:"Join Type"`
	Strategy       string   `json:"Strategy"`
	PartialMode    string   `json:"Partial Mode"`
	ParallelAware  bool     `json:"Parallel Aware"`
	WorkersPlanned int      `json:"Workers Planned"`
	InnerUnique    bool     `json:"Inner Unique"`
	Relation       string   `json:"Relation Name"`
	Alias          string   `json:"Alias"`
	CTE            string   `json:"CTE Name"`
	Function       string   `json:"Function Name"`
	Index          string   `json:"Index Name"`
	PlanRows       float64  `json:"Plan Rows"`
	ActualRows     *float64 `json:"Actual Rows"` // 1回あたりの平均。PostgreSQL 18からは小数
	ActualLoops    float64  `json:"Actual Loops"`

	IndexCond    string `json:"Index Cond"`
	RecheckCond  string `json:"Recheck Cond"`
	TIDCond      string `json:"TID Cond"`
	Filter       string `json:"Filter"`
	HashCond     string `json:"Hash Cond"`
	MergeCond    string `json:"Merge Cond"`
	JoinFilter   string `json:"Join Filter"`
	CacheKey     string `json:"Cache Key"`
	FunctionCall string `json:"Function Call"`
	RunCondition string `json:"Run Condition"` // 満たさなくなったら読むのをやめる

	Plans []*Node `json:"Plans"`

	rows rows // annotateが埋める
}

// Parse は EXPLAIN (FORMAT JSON) の出力を読む。
func Parse(explainJSON []byte) (*Node, error) {
	var out []struct{ Plan *Node }
	if err := json.Unmarshal(explainJSON, &out); err != nil {
		return nil, fmt.Errorf("実行計画を読めません: %w", err)
	}
	if len(out) != 1 || out[0].Plan == nil {
		return nil, errors.New("実行計画が空です")
	}
	return out[0].Plan, nil
}

// Measured は、実行して行数を測った計画かどうかを返す。
func (n *Node) Measured() bool { return n.ActualRows != nil }

// Writes は、計画に書き込みか行ロックが含まれるかを返す。
func (n *Node) Writes() bool {
	return n.Type == "ModifyTable" || n.Type == "LockRows" || slices.ContainsFunc(n.Plans, (*Node).Writes)
}

// inputs は、サブクエリ(SubPlan, InitPlan)を除いた子ノードを返す。
func (n *Node) inputs() []*Node {
	var in []*Node
	for _, c := range n.Plans {
		if !c.isSubplan() {
			in = append(in, c)
		}
	}
	return in
}

func (n *Node) isSubplan() bool {
	return n.Relationship == "InitPlan" || n.Relationship == "SubPlan"
}

type kind int

const (
	other     kind = iota // 行数の見積りを自分では行わないノード
	scan                  // 表などの読み取り
	join                  // 結合
	aggregate             // グループ化や重複除去
	expand                // unnestなど、SELECT句で行を増やす関数
	appended              // パーティションやUNION ALLの連結
)

func (n *Node) kind() kind {
	switch n.Type {
	case "Nested Loop", "Hash Join", "Merge Join":
		return join
	case "Aggregate", "Group", "Unique", "SetOp":
		if n.PartialMode == "Partial" || n.rows.perProcess {
			return other // 途中の集計。グループ数はプロセスやパーティションごとに重複する
		}
		return aggregate
	case "Append", "Merge Append":
		if slices.ContainsFunc(n.inputs(), (*Node).partialAggregate) {
			return other // 途中の集計を連結しただけで、表の読み取りではない
		}
		return appended
	case "ProjectSet":
		return expand
	case "Bitmap Index Scan": // 親の Bitmap Heap Scan と合わせて1つの読み取り
		return other
	}
	if strings.HasSuffix(n.Type, " Scan") {
		return scan
	}
	return other
}

// partialAggregate は、途中の集計か、それを並べ替えただけのノードかを返す。
func (n *Node) partialAggregate() bool {
	if n.Type == "Sort" && len(n.Plans) == 1 {
		return n.Plans[0].partialAggregate()
	}
	return n.PartialMode == "Partial"
}

// source は、このノードが直接読む表などの名前を返す。
func (n *Node) source() string {
	switch {
	case n.Relation != "":
		return n.Relation
	case n.CTE != "":
		return n.CTE
	case n.Function != "":
		return n.Function
	}
	return n.Alias
}

// leaves は、このノードの下で読んでいる表などのノードを、計画に出る順で返す。
func (n *Node) leaves() []*Node {
	in := n.inputs()
	if n.kind() == scan && (n.Type != "Subquery Scan" || len(in) == 0) {
		return []*Node{n}
	}
	var ls []*Node
	for _, c := range in {
		ls = append(ls, c.leaves()...)
	}
	return ls
}

// key は、読んでいる表の組み合わせ。結合の順番や方法が違う計画どうしの照合に使う。
// withAlias なら別名も含め、同じ表を複数回読むときに区別する。別名が同じと言えるのは、同じSQLのときだけ。
func (n *Node) key(withAlias bool) string {
	var names []string
	for _, l := range n.leaves() {
		name := l.source()
		if withAlias {
			name += "\x01" + l.Alias
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, "\x00")
}

// aliases は、このノードの下で定義される別名を返す。別名は1つの計画の中で重ならない。
func (n *Node) aliases() []string {
	var as []string
	if n.Alias != "" {
		as = append(as, n.Alias)
	}
	for _, c := range n.inputs() {
		as = append(as, c.aliases()...)
	}
	return as
}

// refersTo は、このノードか下のノードの条件が、いずれかの別名の列を参照しているかを返す。
func (n *Node) refersTo(aliases []string) bool {
	for _, cond := range []string{n.IndexCond, n.RecheckCond, n.TIDCond, n.Filter, n.HashCond, n.MergeCond, n.JoinFilter, n.CacheKey, n.FunctionCall} {
		cond = dropStringLiterals(cond)
		for _, a := range aliases {
			if refersToAlias(cond, a) {
				return true
			}
		}
	}
	return slices.ContainsFunc(n.inputs(), func(c *Node) bool { return c.refersTo(aliases) })
}

// refersToAlias は、cond に「別名.列」が現れるかを返す。
// EXPLAINは、英小文字以外を含む別名を引用符で囲んで出力する。
func refersToAlias(cond, alias string) bool {
	if strings.Contains(cond, `"`+strings.ReplaceAll(alias, `"`, `""`)+`".`) {
		return true
	}
	for from := 0; ; {
		i := strings.Index(cond[from:], alias+".")
		if i < 0 {
			return false
		}
		i += from
		if i == 0 || !isNameByte(cond[i-1]) {
			return true
		}
		from = i + 1
	}
}

func isNameByte(c byte) bool {
	return c == '_' || c == '$' || c == '"' || c == '.' || c >= '0' && c <= '9' ||
		c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func dropStringLiterals(s string) string {
	parts := strings.Split(s, "'") // 奇数番目が文字列の中身
	var b strings.Builder
	for i := 0; i < len(parts); i += 2 {
		b.WriteString(parts[i])
	}
	return b.String()
}
