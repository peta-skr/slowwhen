// Package app は、各パッケージをつないで1日分のレポートを作ります。
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/peta-skr/slowwhen/internal/cost"
	"github.com/peta-skr/slowwhen/internal/price"
	"github.com/peta-skr/slowwhen/internal/report"
	"github.com/peta-skr/slowwhen/internal/scan"
)

// EC2API は、無駄を探すのに使うEC2の操作です。読み取りしかできません。
type EC2API interface {
	ec2.DescribeVolumesAPIClient
	scan.AddressLister
}

// Collect は、費用と無駄を集めます。
//
// エラーを返さないのがポイントです。1つ失敗しても残りを続け、
// 失敗したことも Report に入れて知らせます。
func Collect(ctx context.Context, ec2Client EC2API, costClient cost.API, region string, now time.Time) report.Report {
	var r report.Report
	fail := func(kind report.Kind, err error) {
		r.Failures = append(r.Failures, report.Failure{Kind: kind, Err: err})
	}

	daily, err := cost.Fetch(ctx, costClient, now)
	if err != nil {
		fail(report.Cost, err)
	}
	r.Cost = daily

	volumes, err := scan.UnattachedVolumes(ctx, ec2Client, region)
	if err != nil {
		fail(report.EBS, err)
	}
	for _, v := range volumes {
		r.Items = append(r.Items, volumeItem(v, now))
	}

	addresses, err := scan.UnusedAddresses(ctx, ec2Client, region)
	if err != nil {
		fail(report.ElasticIP, err)
	}
	for _, a := range addresses {
		r.Items = append(r.Items, addressItem(a))
	}
	return r
}

func volumeItem(v scan.Volume, now time.Time) report.Item {
	usd, ok := price.Volume(v)
	days := int(now.Sub(v.CreatedAt).Hours() / 24)
	return report.Item{
		Kind:       report.EBS,
		ID:         v.ID,
		Name:       v.Name,
		Detail:     fmt.Sprintf("%s %s %dGiB 作成から%d日", v.Region, v.Type, v.SizeGiB, days),
		MonthlyUSD: usd,
		PriceKnown: ok,
	}
}

func addressItem(a scan.Address) report.Item {
	usd, ok := price.Address(a)
	return report.Item{
		Kind:       report.ElasticIP,
		ID:         a.PublicIP,
		Name:       a.Name,
		Detail:     a.Region,
		MonthlyUSD: usd,
		PriceKnown: ok,
	}
}
