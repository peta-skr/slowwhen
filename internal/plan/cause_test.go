package plan

import (
	"reflect"
	"testing"
)

func f(x float64) *float64 { return &x }

// table は、表を読むノードを作る。
func table(name string, est, actual float64) *Node {
	n := &Node{Type: "Seq Scan", Relation: name, Alias: name, PlanRows: est}
	return measured(n, actual)
}

func joined(method string, est, actual float64, outer, inner *Node) *Node {
	outer.Relationship, inner.Relationship = "Outer", "Inner"
	return measured(&Node{Type: method, PlanRows: est, Plans: []*Node{outer, inner}}, actual)
}

func measured(n *Node, actual float64) *Node {
	n.ActualRows, n.ActualLoops = f(actual), 1
	return n
}

func TestCauses_結合条件つきの索引検索のずれは結合のものとして示す(t *testing.T) {
	inner := table("注文", 11, 16000)
	inner.ActualLoops = 3
	inner.IndexCond = `(o."顧客番号" = "顧客"."顧客番号")`
	target := joined("Nested Loop", 20, 48000, table("顧客", 2, 3), inner)
	got := Causes(target)
	want := []Cause{{Where: "顧客と注文の結合", Estimated: 20, Actual: 48000, Loops: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Causes = %+v\n期待 = %+v", got, want)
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
		if got := Causes(target); len(got) != 0 {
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
