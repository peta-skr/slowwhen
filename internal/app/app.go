// Package app は、各パッケージをつないで1日分のレポートを作ります。
package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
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
	scan.RegionLister
}

// Collector は、費用と無駄を集めます。
type Collector struct {
	Cost cost.API
	// EC2 は、リージョンを指定してクライアントを作ります。
	// EC2のAPIはリージョンごとに分かれているため、1つのクライアントでは全部を調べられません。
	EC2 func(region string) EC2API
	// Regions は、調べるリージョンです。空なら、有効な全リージョンを調べます。
	Regions []string
	// HomeRegion は、リージョンの一覧を問い合わせる先です。
	HomeRegion string
}

// NewCollector は、本物のAWSにつながるCollectorを作ります。
func NewCollector(cfg aws.Config, regions []string) Collector {
	return Collector{
		Cost: costexplorer.NewFromConfig(cfg),
		EC2: func(region string) EC2API {
			return ec2.NewFromConfig(cfg, func(o *ec2.Options) { o.Region = region })
		},
		Regions:    regions,
		HomeRegion: cfg.Region,
	}
}

// ParseRegions は、"ap-northeast-1,us-east-1" のような指定を分解します。
func ParseRegions(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

// 通知のために残しておく時間です。
// どこかのリージョンの応答が遅くても、制限時間のこれだけ前に取得を打ち切り、
// 取得できた分を通知します。
const sendReserve = 20 * time.Second

// Run は、レポートを作って send に渡します。手元のコマンドとLambdaの共通部分です。
func (c Collector) Run(ctx context.Context, now time.Time, send func(context.Context, report.Report) error) error {
	collectCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		collectCtx, cancel = context.WithDeadline(ctx, deadline.Add(-sendReserve))
		defer cancel()
	}
	r := c.Collect(collectCtx, now)

	// 通知には理由の種類だけが載る。原因を調べられるよう、詳しい内容はログに残す。
	for _, f := range r.Failures {
		slog.Warn("取得に失敗しました", "target", f.Kind, "region", f.Region, "error", f.Err)
	}
	slog.Info("取得が終わりました", "items", len(r.Items), "failures", len(r.Failures))

	return send(ctx, r)
}

// Collect は、費用と、各リージョンの無駄を同時に集めます。
//
// エラーを返さないのがポイントです。1つ失敗しても残りを続け、
// 失敗したことも Report に入れて知らせます。
func (c Collector) Collect(ctx context.Context, now time.Time) report.Report {
	var r report.Report
	var wg sync.WaitGroup

	// 費用の結果は r.Cost と costErr にだけ書く。
	var costErr error
	wg.Go(func() { r.Cost, costErr = cost.Fetch(ctx, c.Cost, now) })

	regions, regionsErr := c.Regions, error(nil)
	if len(regions) == 0 {
		regions, regionsErr = scan.EnabledRegions(ctx, c.EC2(c.HomeRegion))
	}

	// リージョンごとに結果の置き場所を分けておくと、同時に書いてもぶつからない。
	found := make([]report.Report, len(regions))
	for i, region := range regions {
		wg.Go(func() { found[i] = c.scanRegion(ctx, region, now) })
	}
	wg.Wait()

	if costErr != nil {
		r.Failures = append(r.Failures, report.Failure{Kind: report.Cost, Err: costErr})
	}
	if regionsErr != nil {
		r.Failures = append(r.Failures, report.Failure{Kind: report.Regions, Err: regionsErr})
	}
	for _, f := range found {
		r.Items = append(r.Items, f.Items...)
		r.Failures = append(r.Failures, f.Failures...)
	}
	return r
}

// scanRegion は、1つのリージョンの無駄を探します。
func (c Collector) scanRegion(ctx context.Context, region string, now time.Time) report.Report {
	var r report.Report
	client := c.EC2(region)

	// ここも同時に調べる。順番に調べると、EBSの応答が無いだけで、
	// Elastic IPを調べる時間まで使い切ってしまう。
	var (
		wg           sync.WaitGroup
		volumes      []scan.Volume
		addresses    []scan.Address
		volumesErr   error
		addressesErr error
	)
	wg.Go(func() { volumes, volumesErr = scan.UnattachedVolumes(ctx, client, region) })
	wg.Go(func() { addresses, addressesErr = scan.UnusedAddresses(ctx, client, region) })
	wg.Wait()

	if volumesErr != nil {
		r.Failures = append(r.Failures, report.Failure{Kind: report.EBS, Region: region, Err: volumesErr})
	}
	for _, v := range volumes {
		r.Items = append(r.Items, volumeItem(v, now))
	}

	if addressesErr != nil {
		r.Failures = append(r.Failures, report.Failure{Kind: report.ElasticIP, Region: region, Err: addressesErr})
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
