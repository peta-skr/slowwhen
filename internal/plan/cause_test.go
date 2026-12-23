package plan

import (
	"fmt"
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

// check は、挙げた場所と実際の行数を「aの読み取り 5000」の形で比べる。
func check(t *testing.T, name string, target *Node, want ...string) {
	t.Helper()
	var got []string
	for _, c := range Causes(table("別", 1, 1), target, true) {
		got = append(got, fmt.Sprintf("%s %.0f", c.Where, c.Actual))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: Causes = %q\n期待 = %q", name, got, want)
	}
}

func TestCauses_NOT_EXISTS(t *testing.T) {
	anti := func(joinType string, est, actual float64, outer, inner *Node) *Node {
		n := joined("Hash Join", est, actual, outer, inner)
		n.JoinType = joinType
		return n
	}
	check(t, "相手が多いので結果が減った", anti("Anti", 4990, 0, table("a", 5000, 5000), table("b", 10, 100000)), "bの読み取り 100000")
	check(t, "相手が外側のとき", anti("Right Anti", 4990, 0, table("b", 10, 100000), table("a", 5000, 5000)), "bの読み取り 100000")
	check(t, "残す側のずれでは、結合のずれを説明しきれない",
		anti("Anti", 1, 90000, table("a", 10000, 100000), table("b", 10000, 10000)), "aとbの結合 90000", "aの読み取り 100000")
	check(t, "相手が多いのに結果も多い", anti("Anti", 1, 90000, table("a", 100000, 100000), table("b", 500, 10000)), "aとbの結合 90000", "bの読み取り 10000")
}

func TestCauses_連結では行数を足して比べる(t *testing.T) {
	over := func(est, actual float64, parts ...*Node) *Node {
		return measured(&Node{Type: "Append", PlanRows: est, Plans: parts}, actual)
	}
	check(t, "多すぎと少なすぎが混ざる", over(1000, 50005, table("p_1", 500, 5), table("p_2", 500, 50000)), "p_1の読み取り 5", "p_2の読み取り 50000")
	parts := []*Node{table("p_1", 1, 100)}
	for range 59 {
		parts = append(parts, table("p_n", 2, 50))
	}
	check(t, "1つだけ大きくずれた区画がある", over(119, 3050, parts...), "p_1の読み取り 100", "p_1・p_n・p_nほか57表の読み取り 3050")

	partial := func(name string) *Node {
		return measured(&Node{Type: "Aggregate", PartialMode: "Partial", PlanRows: 200, Plans: []*Node{table(name, 50000, 50000)}}, 40000)
	}
	check(t, "パーティションごとの途中の集計", measured(&Node{Type: "Aggregate", PartialMode: "Finalize", PlanRows: 200,
		Plans: []*Node{over(400, 80000, partial("p_1"), partial("p_2"))}}, 40000), "p_1・p_2のグループ化 40000")
}

func TestCauses_見積りの誤りと言えないノードをはさんでも_同じずれを2度挙げない(t *testing.T) {
	sorted := measured(&Node{Type: "Sort", PlanRows: 10000, Plans: []*Node{table("a", 10000, 10)}}, 10)
	below := joined("Merge Join", 10000, 10, sorted, table("b", 10000, 10000))
	check(t, "3つの表のマージ結合", joined("Merge Join", 10000, 10, below, table("c", 10000, 10000)), "aの読み取り 10")
}

func TestCauses_条件つきのウィンドウ関数(t *testing.T) {
	window := func(read float64) *Node {
		scan := table("a", 50000, read)
		n := measured(&Node{Type: "WindowAgg", RunCondition: "(row_number() OVER (?) <= 5)", PlanRows: 50000, Plans: []*Node{scan}}, 5)
		return n
	}
	check(t, "5行を出して6行目で止まった", window(6))
	check(t, "合計も出すので、少し先まで読んだ", window(8))
	check(t, "PARTITION BYがあり、最後まで読んだ", window(2000), "aの読み取り 2000")
}

func TestCauses_同じ表を2回読むときの別名をパーティションと間違えない(t *testing.T) {
	orders := func(alias string, est, actual float64) *Node {
		n := table("orders", est, actual)
		n.Alias = alias
		return n
	}
	base := joined("Hash Join", 1000, 1000, orders("orders_1", 100000, 100000), orders("orders", 1000, 1000))
	inner := orders("orders_1", 1, -1)
	inner.IndexCond = "(orders_1.parent_id = orders.id)"
	target := joined("Nested Loop", 1000, -1, orders("orders", 1000, -1), inner)
	if got := Causes(base, target, true); len(got) != 0 {
		t.Errorf("見積りはどれも正しいのに Causes = %+v", got)
	}
}

func TestCauses_順番が入れ替わった結合を取り違えない(t *testing.T) {
	list := func() *Node { return measured(&Node{Type: "ProjectSet", PlanRows: 2}, 2) } // IN (SELECT unnest($1))
	base := joined("Hash Join", 100, 100, joined("Hash Join", 48000, 48000, table("a", 50000, 50000), list()), list())
	target := joined("Hash Join", 100, -1, joined("Hash Join", 400, -1, table("a", 50000, -1), list()), list())
	if got := Causes(base, target, true); len(got) != 0 {
		t.Errorf("見積りはどれも正しいのに Causes = %+v", got)
	}
}

func TestCauses_同じ表の集約が重なっても比較元と照合する(t *testing.T) {
	plan := func() *Node {
		groups := measured(&Node{Type: "Aggregate", Strategy: "Hashed", PlanRows: 200, Plans: []*Node{table("a", 50000, 50000)}}, 50000)
		return measured(&Node{Type: "Aggregate", Strategy: "Plain", PlanRows: 1, Plans: []*Node{groups}}, 1)
	}
	if got := Causes(plan(), plan(), true); len(got) != 1 || !got[0].AlsoBase {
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
	withSubplan := func(index string) *Node {
		sub := table("b", 1, 1)
		sub.Type, sub.Index, sub.Relationship = "Index Scan", index, "SubPlan"
		n := table("a", 1, 1)
		n.Plans = []*Node{sub}
		return n
	}
	want = []string{"読み取り方法 b 索引b_x → 索引b_y"}
	if got := Changes(withSubplan("b_x"), withSubplan("b_y")); !reflect.DeepEqual(got, want) {
		t.Errorf("サブクエリの索引: Changes = %q", got)
	}
	if got := Changes(base, base); got != nil {
		t.Errorf("同じ計画なのに Changes = %q", got)
	}
}
