package plan

import (
	"fmt"
	"slices"
	"strings"
)

// Changes は、結合の方法と表の読み取り方の違いを文にして返す。違いがなければ空。
func Changes(base, target *Node) []string {
	var changes []string
	bj, tj := base.methods(join), target.methods(join)
	if b, t := tally(bj[""]), tally(tj[""]); b != t {
		changes = append(changes, fmt.Sprintf("結合方法 %s → %s", b, t))
	}
	bs, ts := base.methods(scan), target.methods(scan)
	var scans []string
	for _, l := range target.allLeaves() { // 計画に出る順で並べる
		name := l.source()
		b, t := tally(bs[name]), tally(ts[name])
		if len(bs[name]) == 0 || b == t {
			continue
		}
		s := fmt.Sprintf("%s %s → %s", name, b, t)
		if !slices.Contains(scans, s) {
			scans = append(scans, s)
		}
	}
	if len(scans) > 3 {
		scans = append(scans[:3], fmt.Sprintf("ほか%d表", len(scans)-3))
	}
	if len(scans) > 0 {
		changes = append(changes, "読み取り方法 "+strings.Join(scans, "、"))
	}
	return changes
}

// methods は、指定した種類のノードの方法を表の名前ごとに集める。結合は "" にまとめる。
func (n *Node) methods(k kind) map[string][]string {
	m := map[string][]string{}
	var walk func(*Node)
	walk = func(n *Node) {
		if n.kind() == k {
			name := ""
			if k == scan {
				name = n.source()
			}
			m[name] = append(m[name], n.Type)
		}
		for _, c := range n.Plans {
			walk(c)
		}
	}
	walk(n)
	return m
}

func (n *Node) allLeaves() []*Node {
	var ls []*Node
	eachRoot(n, func(root *Node) { ls = append(ls, root.leaves()...) })
	return ls
}

// tally は、同じ方法を「Hash Join×2」のようにまとめる。
func tally(types []string) string {
	if len(types) == 0 {
		return "なし"
	}
	count := map[string]int{}
	for _, t := range types {
		count[t]++
	}
	uniq := slices.Compact(slices.Sorted(slices.Values(types)))
	for i, t := range uniq {
		if count[t] > 1 {
			uniq[i] = fmt.Sprintf("%s×%d", t, count[t])
		}
	}
	return strings.Join(uniq, "・")
}
