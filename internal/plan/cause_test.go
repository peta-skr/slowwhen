package plan

import (
	"reflect"
	"testing"
)

func f(x float64) *float64 { return &x }

// table は、表を読むノードを作る。actualが負なら実測なし。
func table(name string, est, actual float64) *Node {
	n := &Node{Type: "Seq Scan", Relation: name, Alias: name, PlanRows: est}
	return measured(n, actual)
}

func joined(method string, est, actual float64, outer, inner *Node) *Node {
	outer.Relationship, inner.Relationship = "Outer", "Inner"
	return measured(&Node{Type: method, PlanRows: est, Plans: []*Node{outer, inner}}, actual)
}

func measured(n *Node, actual float64) *Node {
	if actual >= 0 {
		n.ActualRows, n.ActualLoops = f(actual), 1
	}
	return n
}

func TestCauses_結合条件つきの索引検索のずれは結合のものとして示す(t *testing.T) {
	inner := table("注文", 11, 16000)
	inner.ActualLoops = 3
	inner.IndexCond = `(o."顧客番号" = "顧客"."顧客番号")`
	target := joined("Nested Loop", 20, 48000, table("顧客", 2, 3), inner)
	got := Causes(table("別", 1, 1), target, true)
	want := []Cause{{Where: "顧客と注文の結合", Estimated: 20, Actual: 48000, Loops: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Causes = %+v\n期待 = %+v", got, want)
	}
}

func TestCauses_比較元にも同じずれがあれば後ろに回す(t *testing.T) {
	base := joined("Hash Join", 1000, 1000, table("a", 1, 5000), table("b", 1000, 1000))
	target := joined("Nested Loop", 1000, 1000, table("a", 1, 5000), table("b", 1, 1000))
	got := Causes(base, target, true)
	if len(got) != 2 || got[0].Where != "bの読み取り" || got[0].AlsoBase || got[1].Where != "aの読み取り" || !got[1].AlsoBase {
		t.Errorf("Causes = %+v", got)
	}
}

func TestCauses_打ち切ったら比較元の実測で補う(t *testing.T) {
	base := func() *Node {
		return joined("Hash Join", 48000, 48000, table("注文", 48000, 48000), table("顧客", 50000, 50000))
	}
	target := func() *Node { return joined("Nested Loop", 1, -1, table("顧客", 50000, -1), table("注文", 1, -1)) }

	got := Causes(base(), target(), true)
	want := []Cause{{Where: "注文の読み取り", Estimated: 1, Actual: 48000, Loops: 1, FromBase: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("同じSQL: Causes = %+v\n期待 = %+v", got, want)
	}

	// SQLが違えば表ごとの絞り込みも違うので、全部を結合した結果だけを比べる
	got = Causes(base(), target(), false)
	want = []Cause{{Where: "顧客と注文の結合", Estimated: 1, Actual: 48000, Loops: 1, FromBase: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("違うSQL: Causes = %+v\n期待 = %+v", got, want)
	}
}

func TestCauses_比較元のずれがずっと小さければ同じとは言わない(t *testing.T) {
	got := Causes(table("a", 250, 5000), table("a", 1, 5000), true)
	if len(got) != 1 || got[0].AlsoBase {
		t.Errorf("Causes = %+v", got)
	}
}

func TestCauses_自己結合では別名で区別して補う(t *testing.T) {
	emp := func(alias string, est, actual float64) *Node {
		n := table("emp", est, actual)
		n.Alias = alias
		return n
	}
	base := joined("Hash Join", 500, 500, emp("e", 50000, 50000), emp("m", 500, 500))
	target := joined("Nested Loop", 1, -1, emp("m", 1, -1), emp("e", 50000, -1))
	got := Causes(base, target, true)
	if len(got) != 1 || got[0].Where != "emp(m)の読み取り" || got[0].Actual != 500 {
		t.Errorf("Causes = %+v", got)
	}
}

func TestCauses_比較先が後から絞り込むSQLなら補わない(t *testing.T) {
	base := joined("Hash Join", 120, 120, table("a", 120, 120), table("b", 10, 10))
	target := joined("Hash Join", 120000, -1, table("a", 120000, -1), table("b", 10, -1))
	if got := Causes(base, target, false); len(got) != 0 {
		t.Errorf("Causes = %+v", got)
	}
}

func TestCauses_小さいずれや実行されなかったノードは挙げない(t *testing.T) {
	never := table("b", 100000, 0)
	never.ActualLoops = 0
	for name, target := range map[string]*Node{
		"9倍":       table("a", 1000, 9000),
		"99行":      table("a", 1, 99),
		"実行されなかった": joined("Nested Loop", 1, 0, table("a", 1, 0), never),
	} {
		if got := Causes(table("a", 1, 1), target, true); len(got) != 0 {
			t.Errorf("%s: Causes = %+v", name, got)
		}
	}
}

func TestRefersToAlias(t *testing.T) {
	for _, c := range []struct {
		cond, alias string
		want        bool
	}{
		{`(customer_id = c.id)`, "c", true},
		{`(c.id = 1)`, "c", true},
		{`(abc.id = 1)`, "c", false},
		{`("注文番号" = "明細"."注文番号")`, "明細", true},
		{`("顧客明細"."番号" = 1)`, "明細", false},
		{`("a""b".id = 1)`, `a"b`, true},
		{`(name = 'c.id'::text)`, "c", false},
	} {
		if got := refersToAlias(dropStringLiterals(c.cond), c.alias); got != c.want {
			t.Errorf("refersToAlias(%s, %s) = %v", c.cond, c.alias, got)
		}
	}
}

func TestChanges(t *testing.T) {
	base := joined("Hash Join", 1, 1, table("a", 1, 1), table("b", 1, 1))
	index := table("b", 1, 1)
	index.Type = "Index Scan"
	target := joined("Nested Loop", 1, 1, table("a", 1, 1), index)
	want := []string{"結合方法 Hash Join → Nested Loop", "読み取り方法 b Seq Scan → Index Scan"}
	if got := Changes(base, target); !reflect.DeepEqual(got, want) {
		t.Errorf("Changes = %q", got)
	}
	other := table("a", 1, 1)
	other.Type, other.Index = "Index Scan", "a_x"
	composite := table("a", 1, 1)
	composite.Type, composite.Index = "Index Scan", "a_x_y"
	want = []string{"読み取り方法 a 索引a_x_y → 索引a_x"}
	if got := Changes(composite, other); !reflect.DeepEqual(got, want) {
		t.Errorf("索引の違い: Changes = %q", got)
	}
	if got := Changes(base, base); got != nil {
		t.Errorf("同じ計画なのに Changes = %q", got)
	}
}
