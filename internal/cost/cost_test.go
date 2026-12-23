package cost

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
)

type fakeAPI struct {
	days  map[string]string // 日付 → 金額
	err   error
	calls []*costexplorer.GetCostAndUsageInput
}

func (f *fakeAPI) GetCostAndUsage(_ context.Context, in *costexplorer.GetCostAndUsageInput, _ ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	out := &costexplorer.GetCostAndUsageOutput{}
	for date, amount := range f.days {
		out.ResultsByTime = append(out.ResultsByTime, types.ResultByTime{
			TimePeriod: &types.DateInterval{Start: aws.String(date)},
			Total:      map[string]types.MetricValue{"UnblendedCost": {Amount: aws.String(amount), Unit: aws.String("USD")}},
		})
	}
	return out, nil
}

func TestFetch(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	tests := map[string]struct {
		now        time.Time
		start, end string // AWSに渡す期間。endの日は含まれない
	}{
		"日本の夜": {time.Date(2026, 12, 23, 21, 0, 0, 0, jst), "2026-12-21", "2026-12-23"},
		"日本の朝9時前はUTCではまだ前の日": {time.Date(2026, 12, 23, 8, 0, 0, 0, jst), "2026-12-20", "2026-12-22"},
		"月と年をまたぐ":            {time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), "2026-12-30", "2027-01-01"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			yesterday, _ := time.Parse(dateLayout, tt.end)
			yesterday = yesterday.AddDate(0, 0, -1)
			fake := &fakeAPI{days: map[string]string{tt.start: "1.5", yesterday.Format(dateLayout): "2.25"}}

			got, err := Fetch(t.Context(), fake, tt.now)
			if err != nil {
				t.Fatal(err)
			}
			if *got != (Daily{Date: yesterday, Yesterday: 2.25, DayBefore: 1.5}) {
				t.Errorf("got %+v", *got)
			}
			if len(fake.calls) != 1 {
				t.Fatalf("有料のAPIを%d回呼んだ", len(fake.calls))
			}
			period := fake.calls[0].TimePeriod
			if *period.Start != tt.start || *period.End != tt.end {
				t.Errorf("期間が %s〜%s になっている", *period.Start, *period.End)
			}
		})
	}
}

// クレジット、返金、税を除いて問い合わせていること。
func TestFetchFilter(t *testing.T) {
	fake := &fakeAPI{days: map[string]string{"2026-12-21": "1", "2026-12-22": "1"}}
	if _, err := Fetch(t.Context(), fake, time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	want := &types.Expression{Not: &types.Expression{Dimensions: &types.DimensionValues{
		Key: "RECORD_TYPE", Values: []string{"Credit", "Refund", "Tax"},
	}}}
	if !reflect.DeepEqual(fake.calls[0].Filter, want) {
		t.Errorf("絞り込みが違う: %+v", fake.calls[0].Filter)
	}
}

func TestFetchErrors(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	denied := errors.New("権限がありません")
	if _, err := Fetch(t.Context(), &fakeAPI{err: denied}, now); !errors.Is(err, denied) {
		t.Errorf("元のエラーが失われている: %v", err)
	}
	// 前日分だけ欠けているとき、0ドルとして扱わないこと。
	if _, err := Fetch(t.Context(), &fakeAPI{days: map[string]string{"2026-12-21": "1"}}, now); !errors.Is(err, ErrNoData) {
		t.Errorf("データなしを失敗にしていない: %v", err)
	}
}
