package plan

import (
	"cmp"
	"fmt"
	"math"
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
}

// rows は、ノードごとの行数を比べられる形にそろえたもの。
type rows struct {
	est, act float64
	loops    float64
	known    bool // actが分かっている

	early    bool // 途中で読むのをやめることがあり、actが少なくても見積りの誤りと言えない
	deferred bool // 外側の表の列で絞っている。ずれは、その表との結合のものとして扱う
}

// Causes は、計画の中で見積りが外れ始めた箇所を、ずれの大きい順に返す。
//
// 見積りのずれは上のノードへ伝わるので、ずれたノードを全部並べても原因は分からない。
// 下のノードですでに挙げた分を差し引き、残りが大きいノードだけを挙げる。
func Causes(top *Node) []Cause {
	annotate(top)
	names := displayNames(top)
	type found struct {
		Cause
		size float64
	}
	var fs []found
	f := finder{report: func(n *Node, own float64) {
		r := n.rows
		fs = append(fs, found{Cause{
			Where:     describe(n, names),
			Estimated: r.est, Actual: r.act, Loops: r.loops,
		}, math.Abs(own)})
	}}
	eachRoot(top, func(root *Node) { f.find(root) })
	slices.SortStableFunc(fs, func(a, b found) int { return cmp.Compare(b.size, a.size) })
	causes := make([]Cause, len(fs))
	for i, f := range fs {
		causes[i] = f.Cause
	}
	return causes
}

// eachRoot は、計画の中のサブクエリのそれぞれと、最後に計画本体を f に渡す。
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
		annotateNode(root, root.aliases(), early)
	})
}

func annotateNode(n *Node, all []string, early bool) {
	r := rows{est: n.PlanRows, early: early, loops: n.ActualLoops}
	if n.ActualRows != nil && n.ActualLoops > 0 {
		r.known, r.act = true, *n.ActualRows
	}
	r.deferred = n.refersTo(outside(all, n.aliases()))
	n.rows = r

	for i, c := range n.inputs() {
		e := early
		switch n.Type {
		case "Limit", "Merge Join": // マージ結合は、片側を読み終えたら止まる
			e = true
		case "Sort", "Hash": // 入力を最後まで読む
			e = false
		case "Aggregate":
			e = early && n.Strategy == "Sorted"
		case "Nested Loop":
			e = early || i == 1 && (n.InnerUnique || n.JoinType == "Semi" || n.JoinType == "Anti")
		}
		annotateNode(c, all, e)
	}
}

// outside は、all のうち own にない別名を返す。
func outside(all, own []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(a string) bool { return slices.Contains(own, a) })
}

// errorOf は、見積りに対する実際の比の常用対数。正なら実際のほうが多い。
func (r rows) errorOf() float64 {
	e := math.Log10(max(r.act, 1) / max(r.est, 1))
	if !r.known || e < 0 && r.early {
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
}

// find は、ずれが生じたノードごとに report を呼び、すでに挙げたずれのうち、
// このノードの行数に響いている分を返す。
func (f *finder) find(n *Node) float64 {
	explained := 0.0
	if n.Type != "Bitmap Heap Scan" {
		for _, c := range n.inputs() {
			explained += f.find(c) // 結合の見積りは入力の行数の積に比例するので、対数なら足し算になる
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
	if n.kind() != other && n.rows.large(e) && n.rows.large(own) && (e > 0) == (own > 0) {
		f.report(n, own)
		return e
	}
	return max(min(e, 0), min(explained, max(e, 0))) // 実際に響いた分なので、0からeの間に収める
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
	case scan:
		if n.Type == "Subquery Scan" {
			return "サブクエリ " + n.Alias + " の絞り込み"
		}
		return list(n) + "の読み取り"
	}
	return n.Type
}
