package plan

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
)

// 原因の候補とみなす条件。根拠は docs/decisions.md の「候補は、見積りのずれが始まった箇所だけにする」にある。
const (
	minError = 10  // 見積りと実際がこの倍数以上ずれている
	minRows  = 100 // 見積りか実際のどちらかが、のべでこの行数以上ある
)

// Cause は、行数の見積りが大きく外れ始めた箇所。
type Cause struct {
	Where     string  // 例: 顧客と注文の結合
	Estimated float64 // 1回あたりの見積り行数
	Actual    float64 // 1回あたりの実際の行数
	Loops     float64 // 実行された回数
	FromBase  bool    // 比較先を打ち切ったため、Actualは比較元の実測
	AlsoBase  bool    // 比較元の計画にも同じずれがあり、差の説明になりにくい
}

// rows は、ノードごとの行数を比べられる形にそろえたもの。
type rows struct {
	est, act float64
	loops    float64
	known    bool // actが分かっている
	fromBase bool

	early    bool // 途中で読むのをやめることがあり、actが少なくても見積りの誤りと言えない
	rescan   bool // 同じ行を読み直すことがあり、actが多くても見積りの誤りと言えない
	deferred bool // 外側の表の列で絞っている。ずれは、その表との結合のものとして扱う
}

// Causes は、比較先の計画で見積りが外れ始めた箇所を、怪しい順に返す。
//
// 見積りのずれは上のノードへ伝わるので、ずれたノードを全部並べても原因は分からない。
// 下のノードですでに挙げた分を差し引き、残りが大きいノードだけを挙げる。
//
// targetに実測がないときは、同じ表の組み合わせを読む比較元のノードの実測で補う。
// sameSQL は、両者が同じSQLの計画であることを表す。
func Causes(base, target *Node, sameSQL bool) []Cause {
	annotate(base)
	annotate(target)
	if !target.Measured() {
		borrowActuals(base, target, sameSQL)
	}
	names := displayNames(target)
	baseNodes := comparable(base, sameSQL)
	type found struct {
		Cause
		size float64
	}
	var fs []found
	f := finder{ctes: map[string]float64{}, report: func(n *Node, own float64) {
		r := n.rows
		fs = append(fs, found{Cause{
			Where:     describe(n, names),
			Estimated: r.est, Actual: r.act, Loops: r.loops,
			FromBase: r.fromBase,
			AlsoBase: hasSameError(baseNodes[n.id(sameSQL)], n),
		}, math.Abs(own)})
	}}
	eachRoot(target, func(root *Node) {
		e := f.find(root)
		if name, ok := strings.CutPrefix(root.SubplanName, "CTE "); ok {
			f.ctes[name] = e
		}
	})
	slices.SortStableFunc(fs, func(a, b found) int {
		if a.AlsoBase != b.AlsoBase {
			if a.AlsoBase {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.size, a.size)
	})
	causes := make([]Cause, len(fs))
	for i, f := range fs {
		causes[i] = f.Cause
	}
	return causes
}

// eachRoot は、計画の中のサブクエリのそれぞれと、最後に計画本体を f に渡す。
// WITH句は使う側より先に渡る。
func eachRoot(n *Node, f func(*Node)) {
	var walk func(*Node)
	walk = func(n *Node) {
		for _, c := range n.Plans {
			walk(c)
			if c.isSubplan() {
				f(c)
			}
		}
	}
	walk(n)
	f(n)
}

// annotate は、計画の全ノードの rows を埋める。
func annotate(top *Node) {
	eachRoot(top, func(root *Node) {
		early := root.isSubplan() // EXISTSなどは、最初の1行で読むのをやめる
		annotateNode(root, root.aliases(), parallel{}, early, false)
	})
}

// parallel は、並列実行の中での行数の直し方。ゼロ値は並列実行の外を表す。
// 分担して読むノードの行数は1プロセスあたりで出るので、全体の行数に戻す。
type parallel struct {
	divisor float64 // 見積りに掛ける数
	execs   float64 // Gatherが実行された回数
}

func annotateNode(n *Node, all []string, p parallel, early, rescan bool) {
	r := rows{est: n.PlanRows, early: early, rescan: rescan, loops: n.ActualLoops}
	if n.ActualRows != nil && n.ActualLoops > 0 {
		r.known, r.act = true, *n.ActualRows
	}
	if p.divisor > 0 && n.partial() {
		// 小さい表は1つのプロセスだけが読むことがある。掛けるのは、実際に加わったプロセスの数
		r.est *= p.divisor
		if p.execs > 0 {
			r.act *= n.ActualLoops / p.execs
			r.loops = p.execs
		}
	}
	own := n.aliases()
	switch n.Type {
	case "Aggregate", "Group", "Unique", "Limit", "WindowAgg":
		all = own // 行数がここで変わるので、下のずれは外側の結合まで伝わらない
	}
	r.deferred = n.refersTo(outside(all, own))
	n.rows = r

	in := n.inputs()
	if n.Type == "Gather" || n.Type == "Gather Merge" {
		p = parallel{divisor: parallelDivisor(n.WorkersPlanned), execs: n.ActualLoops}
	}
	for i, c := range in {
		e, re := early, false
		switch n.Type {
		case "Limit":
			e = true
		case "WindowAgg": // row_number() <= 10 のような条件は、LIMITと同じように働く
			e = early || n.RunCondition != ""
		case "Sort", "Hash": // 入力を最後まで読む
			e = false
		case "Aggregate":
			e = early && n.Strategy == "Sorted"
		case "Nested Loop":
			e = early || i == 1 && (n.InnerUnique || n.JoinType == "Semi" || n.JoinType == "Anti")
		case "Hash Join": // 内側を読んで空だったら、外側は読まれない
			e = early || i == 0 && len(in) == 2 && in[1].ActualLoops > 0 && *in[1].ActualRows == 0
		case "Merge Join":
			e, re = true, i == 1
		}
		annotateNode(c, all, p, e, re)
	}
}

// outside は、all のうち own にない別名を返す。
// パーティションに分かれた表は c_1, c_2 という別名で読まれるが、条件には元の c が出るので、それも加える。
func outside(all, own []string) []string {
	var out []string
	for _, a := range all {
		for _, name := range []string{a, partitionSuffix.ReplaceAllString(a, "")} {
			if !slices.Contains(own, name) && !slices.ContainsFunc(own, func(o string) bool {
				return partitionSuffix.ReplaceAllString(o, "") == name
			}) {
				out = append(out, name)
			}
		}
	}
	return out
}

var partitionSuffix = regexp.MustCompile(`_\d+$`)

// parallelDivisor は、PostgreSQLが並列時の見積り行数を割る数。
// 元のプロセスも、ワーカーの世話の合間に読み取りに加わる(costsize.c の get_parallel_divisor)。
func parallelDivisor(workers int) float64 {
	return float64(workers) + max(0, 1-0.3*float64(workers))
}

// partial は、複数のプロセスで分担して読むノードかどうかを返す。
func (n *Node) partial() bool {
	if n.ParallelAware {
		return true
	}
	in := n.inputs()
	return len(in) > 0 && in[0].partial()
}

// errorOf は、見積りに対する実際の比の常用対数。正なら実際のほうが多い。
func (r rows) errorOf() float64 {
	if !r.known {
		return 0
	}
	e := math.Log10(max(r.act, 1) / max(r.est, 1))
	if e < 0 && r.early || e > 0 && r.rescan {
		return 0
	}
	return e
}

func (r rows) large(e float64) bool {
	return math.Abs(e) >= math.Log10(minError) && max(r.est, r.act)*max(r.loops, 1) >= minRows
}

// finder は、見積りのずれが生じたノードを探す。
type finder struct {
	report func(n *Node, own float64)
	ctes   map[string]float64 // WITH句の名前ごとの、中で挙げたずれ
}

// find は、ずれが生じたノードごとに report を呼び、すでに挙げたずれのうち、
// このノードの行数に響いている分を返す。
// 結合の見積りは入力の行数の積に比例するので、対数で足せば響いた分が分かる。
func (f *finder) find(n *Node) float64 {
	explained := f.ctes[n.CTE]
	if n.Type != "Bitmap Heap Scan" {
		for _, c := range n.inputs() {
			explained += f.find(c)
		}
	}
	if !n.rows.known || n.rows.deferred {
		return explained
	}
	switch n.Type {
	case "Sort", "Incremental Sort", "Materialize", "Memoize", "Hash":
		return explained // 行数を変えない。読み直しの分が数に入ることがある
	}
	e := n.rows.errorOf()
	own := e - explained
	// NOT EXISTS は、相手が見積りより多いほど結果が減る。相手のずれを挙げてあれば、それが原因
	antiExplained := strings.Contains(n.JoinType, "Anti") && explained != 0
	if n.kind() != other && !antiExplained && n.rows.large(e) && n.rows.large(own) && (e > 0) == (own > 0) {
		f.report(n, own)
		return e
	}
	return max(min(e, 0), min(explained, max(e, 0))) // 0からeの間に収める
}

// comparable は、別の計画のノードと行数を比べてよいノードを、種類と表の組み合わせで引けるようにする。
// どれと比べるか決められない組み合わせは除く。
func comparable(top *Node, sameSQL bool) map[string]*Node {
	m := map[string]*Node{}
	count := map[string]int{}
	var walk func(*Node)
	walk = func(n *Node) {
		if n.kind() != other && !n.rows.deferred {
			m[n.id(sameSQL)] = n
			count[n.id(sameSQL)]++
		}
		for _, c := range n.Plans {
			walk(c)
		}
	}
	walk(top)
	maps.DeleteFunc(m, func(id string, _ *Node) bool { return count[id] > 1 })
	return m
}

func (n *Node) id(sameSQL bool) string {
	id := fmt.Sprint(n.kind(), "\x00", n.key(sameSQL))
	if n.Type == "Subquery Scan" {
		id += "\x02" + n.Alias // 中の表の読み取りと区別する
	}
	return id
}

// hasSameError は、比較元のノード b にも、n と同じ程度のずれがあるかを返す。
func hasSameError(b, n *Node) bool {
	if b == nil {
		return false
	}
	be, ne := b.rows.errorOf(), n.rows.errorOf()
	return b.rows.large(be) && math.Abs(be-ne) < math.Log10(minError)
}

// borrowActuals は、打ち切った計画の実測を、比較元の実測で補う。
func borrowActuals(base, target *Node, sameSQL bool) {
	actuals := comparable(base, sameSQL)
	whole := target.key(sameSQL)
	for id, t := range comparable(target, sameSQL) {
		b := actuals[id]
		if b == nil || !b.rows.known || b.rows.early || b.rows.rescan {
			continue
		}
		// SQLが違うと、途中の絞り込みも違う。比べられるのは、全部の表を読み終えた結果だけ。
		// それでも比較先が後から絞り込むSQLなら、見積りのほうが多くて正しいので、比べない。
		if !sameSQL && (t.key(false) != whole || b.rows.act < t.rows.est) {
			continue
		}
		t.rows.act, t.rows.loops, t.rows.known, t.rows.fromBase = b.rows.act, b.rows.loops, true, true
	}
}

// displayNames は、表示に使う名前を決める。同じ表を複数回読むときだけ別名を添える。
func displayNames(top *Node) map[*Node]string {
	var leaves []*Node
	eachRoot(top, func(root *Node) { leaves = append(leaves, root.leaves()...) })
	count := map[string]int{}
	for _, l := range leaves {
		count[l.source()]++
	}
	names := map[*Node]string{}
	for _, l := range leaves {
		names[l] = l.source()
		if count[l.source()] > 1 && l.Alias != "" && l.Alias != l.source() {
			names[l] += "(" + l.Alias + ")"
		}
	}
	return names
}

func describe(n *Node, names map[*Node]string) string {
	list := func(n *Node) string {
		var ns []string
		for _, l := range n.leaves() {
			ns = append(ns, names[l])
		}
		if len(ns) == 0 {
			return "値の一覧" // unnestや定数など、表を読まないもの
		}
		if len(ns) > 3 {
			return fmt.Sprintf("%sほか%d表", strings.Join(ns[:3], "・"), len(ns)-3)
		}
		return strings.Join(ns, "・")
	}
	switch in := n.inputs(); n.kind() {
	case join:
		if len(in) == 2 {
			return list(in[0]) + "と" + list(in[1]) + "の結合"
		}
	case aggregate:
		return list(n) + "のグループ化"
	case expand:
		return "行を増やす関数の展開"
	case scan, appended:
		if n.Type == "Subquery Scan" {
			return "サブクエリ " + n.Alias + " の絞り込み"
		}
		return list(n) + "の読み取り"
	}
	return n.Type
}
