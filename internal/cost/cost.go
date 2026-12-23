// Package cost は、前日の費用をCost Explorerから取得します。
package cost

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
)

// Daily は、前日と前々日の費用(USD)です。
//
// AWSの請求データは遅れて届くため、前日の値はあとから増えることがあります。
// ほぼ確定した前々日の値を並べて、見比べられるようにしています。
type Daily struct {
	Date      time.Time // 前日の日付(UTC)
	Yesterday float64
	DayBefore float64
}

// API は、*costexplorer.Client のうち、ここで使う部分だけを表します。
type API interface {
	GetCostAndUsage(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error)
}

// ErrNoData は、対象の日の費用がまだAWS側に無いことを表します。
var ErrNoData = errors.New("費用のデータがまだありません")

const (
	metric     = "UnblendedCost"
	dateLayout = "2006-01-02"
)

// Fetch は、now から見た前日と前々日の費用を取得します。
//
// このAPIは1回の呼び出しごとに0.01ドルかかります。
// 2日分を1回で取り、内訳も求めないことで、1ページ(=1回)に収めています。
// 一時的なエラーのときだけはSDKが送り直すので、最大で3回になります。
func Fetch(ctx context.Context, client API, now time.Time) (*Daily, error) {
	today := now.UTC().Truncate(24 * time.Hour) // AWSの請求は、UTCの0時で日付が変わる
	yesterday := today.AddDate(0, 0, -1)
	dayBefore := today.AddDate(0, 0, -2)

	out, err := client.GetCostAndUsage(ctx, &costexplorer.GetCostAndUsageInput{
		TimePeriod: &types.DateInterval{
			Start: aws.String(dayBefore.Format(dateLayout)),
			End:   aws.String(today.Format(dateLayout)), // Endの日は含まれない
		},
		Granularity: types.GranularityDaily,
		Metrics:     []string{metric},
		// クレジット、返金、税を除き、使った分だけの金額にする。
		// クレジットを含めると、ある間は費用がほぼ0に見えて、無駄に気づけない。
		// 税は月の初めにまとめて付くことがあり、1日分の増減が分からなくなる。
		Filter: &types.Expression{Not: &types.Expression{
			Dimensions: &types.DimensionValues{
				Key:    types.DimensionRecordType,
				Values: []string{"Credit", "Refund", "Tax"},
			},
		}},
	})
	if err != nil {
		return nil, fmt.Errorf("費用を取得できません: %w", err)
	}

	amounts := map[string]float64{}
	for _, day := range out.ResultsByTime {
		if day.TimePeriod == nil {
			continue
		}
		value, ok := day.Total[metric]
		if !ok {
			continue
		}
		usd, err := strconv.ParseFloat(aws.ToString(value.Amount), 64)
		if err != nil {
			return nil, fmt.Errorf("費用の値を読めません: %w", err)
		}
		amounts[aws.ToString(day.TimePeriod.Start)] = usd
	}

	d := &Daily{Date: yesterday}
	for date, dst := range map[time.Time]*float64{yesterday: &d.Yesterday, dayBefore: &d.DayBefore} {
		usd, ok := amounts[date.Format(dateLayout)]
		if !ok {
			// 「データが無い」を0ドルと表示すると誤解を招くので、失敗として扱う。
			return nil, fmt.Errorf("%s: %w", date.Format(dateLayout), ErrNoData)
		}
		*dst = usd
	}
	return d, nil
}
