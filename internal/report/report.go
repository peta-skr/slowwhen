// Package report は、集めた結果を人が読む文章にします。
package report

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/aws/smithy-go"

	"github.com/peta-skr/slowwhen/internal/cost"
)

// Report は、1日分の結果です。取得できなかったものは Failures に入ります。
type Report struct {
	Cost     *cost.Daily // 取得できなかったときは nil
	Items    []Item
	Failures []Failure
}

// Kind は、無駄の種類です。
type Kind string

const (
	EBS       Kind = "未接続のEBS"
	ElasticIP Kind = "未使用のElastic IP"

	// ここから下は Failure でだけ使う。
	Cost    Kind = "前日の費用"
	Regions Kind = "リージョンの一覧"
)

// Item は、見つかった無駄1件です。
type Item struct {
	Kind       Kind
	ID         string
	Name       string
	Detail     string
	MonthlyUSD float64
	PriceKnown bool // false なら金額は不明(0円ではない)
}

// Failure は、取得に失敗したもの1件です。
type Failure struct {
	Kind   Kind
	Region string // リージョンに関係ない失敗なら空文字
	Err    error
}

// 種類ごとに一覧へ載せる件数の上限です。
const maxShown = 10

// Text は、レポートを文章にします。
//
// 通知先には文字数の上限があるので、limit に収まるまで一覧を短くします。
// 費用、合計、失敗は、一覧が短くなっても必ず残します。
func (r Report) Text(limit int) string {
	for shown := maxShown; ; shown-- {
		text := r.text(shown)
		if shown == 0 || length(text) <= limit {
			return text
		}
	}
}

func (r Report) text(shown int) string {
	var b strings.Builder
	b.WriteString("**AWS日次レポート**\n")
	b.WriteString(r.costLine())
	b.WriteString(r.wasteLine())

	for _, kind := range []Kind{EBS, ElasticIP} {
		items := r.itemsOf(kind)
		if len(items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s: %d件\n", kind, len(items))
		for i, it := range items {
			if i == shown {
				fmt.Fprintf(&b, "- ほか%d件\n", len(items)-shown)
				break
			}
			b.WriteString(it.line())
		}
	}

	if len(r.Failures) > 0 {
		b.WriteString("\n⚠️ 取得できなかったもの\n")
		b.WriteString(r.failureLines())
	}
	return b.String()
}

// failureLines は、種類と理由が同じ失敗を1行にまとめます。
// 権限が足りないと全リージョンで同じ失敗になり、そのまま並べると通知が埋まるためです。
func (r Report) failureLines() string {
	type group struct {
		kind   Kind
		reason string
	}
	var order []group
	regions := map[group][]string{}
	for _, f := range r.Failures {
		g := group{f.Kind, reason(f.Err)}
		if !slices.Contains(order, g) {
			order = append(order, g)
		}
		if f.Region != "" {
			regions[g] = append(regions[g], f.Region)
		}
	}

	var b strings.Builder
	for _, g := range order {
		where := ""
		if names := regions[g]; len(names) > 3 {
			where = fmt.Sprintf("(%s ほか%dリージョン)", strings.Join(names[:3], "、"), len(names)-3)
		} else if len(names) > 0 {
			where = "(" + strings.Join(names, "、") + ")"
		}
		fmt.Fprintf(&b, "- %s%s: %s\n", g.kind, where, g.reason)
	}
	return b.String()
}

// length は、文字数を多めに数えます。
// 絵文字などを2文字と数えるので、Discordの数え方がどちらでも上限を超えません。
func length(s string) int {
	return len(utf16.Encode([]rune(s)))
}

func (r Report) costLine() string {
	if r.Cost == nil {
		return "前日の費用: 取得できませんでした\n"
	}
	return fmt.Sprintf("前日の費用: $%.2f(%s UTC、税抜の速報値) / 前々日: $%.2f\n",
		r.Cost.Yesterday, r.Cost.Date.Format("1/2"), r.Cost.DayBefore)
}

func (r Report) wasteLine() string {
	total, unknown := 0.0, 0
	for _, it := range r.Items {
		if it.PriceKnown {
			total += it.MonthlyUSD
		} else {
			unknown++
		}
	}
	// 調べられなかったものがあるときに「無駄なし」と言い切らない。
	incomplete := slices.ContainsFunc(r.Failures, func(f Failure) bool { return f.Kind != Cost })

	if len(r.Items) == 0 {
		if incomplete {
			return "無駄の目安: 確認できなかったものがあります(下記)\n"
		}
		return "無駄の目安: 見つかりませんでした\n"
	}
	line := fmt.Sprintf("無駄の目安: 月 $%.2f(%d件", total, len(r.Items))
	if unknown > 0 {
		line += fmt.Sprintf("、うち金額不明 %d件", unknown)
	}
	line += ")"
	if incomplete {
		line += " ※一部は未確認"
	}
	return line + "\n"
}

// itemsOf は、指定した種類の無駄を、金額の大きい順に返します。金額不明は最後です。
func (r Report) itemsOf(kind Kind) []Item {
	var items []Item
	for _, it := range r.Items {
		if it.Kind == kind {
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b Item) int {
		return cmp.Compare(b.MonthlyUSD, a.MonthlyUSD)
	})
	return items
}

func (it Item) line() string {
	name := ""
	if it.Name != "" {
		name = " " + quote(it.Name)
	}
	price := "月額不明"
	if it.PriceKnown {
		price = fmt.Sprintf("月 $%.2f", it.MonthlyUSD)
	}
	return fmt.Sprintf("- %s%s %s: %s\n", it.ID, name, it.Detail, price)
}

// quote は、Nameタグを ` で囲みます。
// 名前は自由に付けられる文字列なので、改行や装飾で表示が崩れないようにします。
func quote(name string) string {
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, "`", "'")), " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40]) + "…"
	}
	return "`" + name + "`"
}

// reason は、失敗の理由を短くします。
// AWSのエラー全文にはアカウントIDなどが含まれるので、通知には種類だけを載せます。
func reason(err error) string {
	var apiErr smithy.APIError
	switch {
	case errors.As(err, &apiErr):
		return apiErr.ErrorCode()
	case errors.Is(err, context.DeadlineExceeded):
		return "時間切れ"
	case errors.Is(err, cost.ErrNoData):
		return cost.ErrNoData.Error()
	default:
		return "通信エラーなど"
	}
}
