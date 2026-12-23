package report

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aws/smithy-go"

	"github.com/peta-skr/slowwhen/internal/cost"
)

var daily = &cost.Daily{Date: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), Yesterday: 1.234, DayBefore: 1.1}

func TestText(t *testing.T) {
	r := Report{
		Cost: daily,
		Items: []Item{
			{Kind: ElasticIP, ID: "203.0.113.2", Detail: "ap-northeast-1", MonthlyUSD: 3.65, PriceKnown: true},
			{Kind: EBS, ID: "vol-new", Detail: "ap-northeast-1 gp3a 10GiB 作成から1日"},
			{Kind: EBS, ID: "vol-small", Detail: "ap-northeast-1 gp2 8GiB 作成から3日", MonthlyUSD: 0.96, PriceKnown: true},
			{Kind: EBS, ID: "vol-big", Name: "old-db", Detail: "ap-northeast-1 gp3 100GiB 作成から120日", MonthlyUSD: 9.6, PriceKnown: true},
		},
	}
	want := `**AWS日次レポート**
前日の費用: $1.23(12/22 UTC、税抜の速報値) / 前々日: $1.10
無駄の目安: 月 $14.21(4件、うち金額不明 1件)

未接続のEBS: 3件
- vol-big ` + "`old-db`" + ` ap-northeast-1 gp3 100GiB 作成から120日: 月 $9.60
- vol-small ap-northeast-1 gp2 8GiB 作成から3日: 月 $0.96
- vol-new ap-northeast-1 gp3a 10GiB 作成から1日: 月額不明

未使用のElastic IP: 1件
- 203.0.113.2 ap-northeast-1: 月 $3.65
`
	if got := r.Text(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTextNothingFound(t *testing.T) {
	got := Report{Cost: daily}.Text()
	if !strings.Contains(got, "無駄の目安: 見つかりませんでした\n") || strings.Contains(got, "⚠️") {
		t.Errorf("got:\n%s", got)
	}
}

// 失敗があるときは、必ずそれと分かること。「無駄なし」と誤解させないこと。
func TestTextFailures(t *testing.T) {
	denied := fmt.Errorf("EBSの一覧を取得できません: %w",
		&smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "User: arn:aws:sts::123456789012:assumed-role/x is not authorized"})
	got := Report{Failures: []Failure{
		{Cost, context.DeadlineExceeded},
		{EBS, denied},
		{ElasticIP, errors.New("dial tcp: connection refused")},
	}}.Text()

	for _, want := range []string{
		"前日の費用: 取得できませんでした\n",
		"無駄の目安: 確認できなかったものがあります(下記)\n",
		"- 前日の費用: 時間切れ\n",
		"- 未接続のEBS: UnauthorizedOperation\n",
		"- 未使用のElastic IP: 通信エラーなど\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q が無い:\n%s", want, got)
		}
	}
	if strings.Contains(got, "123456789012") {
		t.Errorf("アカウントIDが通知に載っている:\n%s", got)
	}
}

// 費用だけの失敗なら、無駄の集計は完全なので「一部は未確認」と書かない。
func TestTextIncompleteMark(t *testing.T) {
	items := []Item{{Kind: EBS, ID: "vol-1", MonthlyUSD: 1, PriceKnown: true}}
	const mark = "※一部は未確認"
	if got := (Report{Items: items, Failures: []Failure{{Cost, cost.ErrNoData}}}).Text(); strings.Contains(got, mark) {
		t.Errorf("got:\n%s", got)
	}
	if got := (Report{Items: items, Failures: []Failure{{ElasticIP, cost.ErrNoData}}}).Text(); !strings.Contains(got, mark) {
		t.Errorf("got:\n%s", got)
	}
}

func TestQuote(t *testing.T) {
	tests := map[string]string{
		"old-db":                "`old-db`",
		"a `b`\n@everyone":      "`a 'b' @everyone`",
		strings.Repeat("あ", 41): "`" + strings.Repeat("あ", 40) + "…`",
	}
	for in, want := range tests {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %q, want %q", in, got, want)
		}
	}
}
