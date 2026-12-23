package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	costtypes "github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/peta-skr/slowwhen/internal/report"
)

var (
	now     = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	errFake = errors.New("わざと起こした失敗")
)

// fakeEC2 は、EBSとElastic IPを1件ずつ返します。エラーを入れると、その操作だけ失敗します。
type fakeEC2 struct {
	region                               string
	volumesErr, addressesErr, regionsErr error
}

func (f fakeEC2) DescribeVolumes(context.Context, *ec2.DescribeVolumesInput, ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	return &ec2.DescribeVolumesOutput{Volumes: []types.Volume{{
		VolumeId: aws.String("vol-" + f.region), VolumeType: types.VolumeTypeGp3, Size: aws.Int32(100),
		AvailabilityZone: aws.String(f.region + "a"), CreateTime: aws.Time(now.AddDate(0, 0, -10)),
	}}}, f.volumesErr
}

func (f fakeEC2) DescribeAddresses(context.Context, *ec2.DescribeAddressesInput, ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	return &ec2.DescribeAddressesOutput{Addresses: []types.Address{{PublicIp: aws.String("ip-" + f.region)}}}, f.addressesErr
}

func (f fakeEC2) DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	return &ec2.DescribeRegionsOutput{Regions: []types.Region{
		{RegionName: aws.String("ap-northeast-1")}, {RegionName: aws.String("us-east-1")},
	}}, f.regionsErr
}

type fakeCost struct{ err error }

func (f fakeCost) GetCostAndUsage(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
	day := func(date string) costtypes.ResultByTime {
		return costtypes.ResultByTime{
			TimePeriod: &costtypes.DateInterval{Start: aws.String(date)},
			Total:      map[string]costtypes.MetricValue{"UnblendedCost": {Amount: aws.String("1")}},
		}
	}
	return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []costtypes.ResultByTime{day("2026-12-21"), day("2026-12-22")}}, f.err
}

// どこが失敗しても、残りの結果と失敗の両方が揃うこと。
func TestCollect(t *testing.T) {
	const tokyo, virginia = "ap-northeast-1", "us-east-1"
	all := []string{"vol-" + tokyo, "ip-" + tokyo, "vol-" + virginia, "ip-" + virginia}

	tests := map[string]struct {
		regions []string
		ec2     map[string]fakeEC2 // 失敗させたいリージョンだけ書く
		cost    fakeCost
		items   []string
		fails   []report.Failure
	}{
		"全リージョンを調べる":  {items: all},
		"指定したリージョンだけ": {regions: []string{virginia}, items: all[2:]},
		"費用だけ失敗": {cost: fakeCost{errFake}, items: all,
			fails: []report.Failure{{Kind: report.Cost, Err: errFake}}},
		"1リージョンのEBSだけ失敗": {ec2: map[string]fakeEC2{tokyo: {volumesErr: errFake}}, items: all[1:],
			fails: []report.Failure{{Kind: report.EBS, Region: tokyo, Err: errFake}}},
		"1リージョンのElastic IPだけ失敗": {ec2: map[string]fakeEC2{virginia: {addressesErr: errFake}}, items: all[:3],
			fails: []report.Failure{{Kind: report.ElasticIP, Region: virginia, Err: errFake}}},
		"リージョンの一覧に失敗しても費用は残る": {ec2: map[string]fakeEC2{tokyo: {regionsErr: errFake}},
			fails: []report.Failure{{Kind: report.Regions, Err: errFake}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := Collector{
				Cost: tt.cost,
				EC2: func(region string) EC2API {
					f := tt.ec2[region]
					f.region = region
					return f
				},
				Regions:    tt.regions,
				HomeRegion: tokyo,
			}
			r := c.Collect(t.Context(), now)

			var items []string
			for _, it := range r.Items {
				items = append(items, it.ID)
			}
			if !slices.Equal(items, tt.items) {
				t.Errorf("items = %v, want %v", items, tt.items)
			}
			same := func(a, b report.Failure) bool {
				return a.Kind == b.Kind && a.Region == b.Region && errors.Is(a.Err, b.Err)
			}
			if !slices.EqualFunc(r.Failures, tt.fails, same) {
				t.Errorf("failures = %v, want %v", r.Failures, tt.fails)
			}
			if (r.Cost == nil) != (tt.cost.err != nil) {
				t.Errorf("費用が %v", r.Cost)
			}
		})
	}
}

func TestParseRegions(t *testing.T) {
	for in, want := range map[string][]string{
		"":                           nil,
		"us-east-1":                  {"us-east-1"},
		"ap-northeast-1, us-east-1,": {"ap-northeast-1", "us-east-1"},
	} {
		if got := ParseRegions(in); !slices.Equal(got, want) {
			t.Errorf("ParseRegions(%q) = %q, want %q", in, got, want)
		}
	}
}

// 応答しないリージョンがあっても、打ち切って通知まで進むこと。
func TestRunSendsEvenIfRegionHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Lambdaの制限時間と同じ60秒を与える。
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		time.Sleep(20 * time.Second) // 通知先を読むのに、時間がかかったことにする

		c := Collector{
			Cost:    fakeCost{},
			EC2:     func(region string) EC2API { return hangingEC2{fakeEC2{region: region}} },
			Regions: []string{"us-east-1"},
		}
		sent := false
		err := c.Run(ctx, now, func(ctx context.Context, r report.Report) error {
			sent = true
			if ctx.Err() != nil {
				t.Error("通知に使う時間が残っていない")
			}
			if r.Cost == nil || len(r.Failures) != 1 || r.Failures[0].Kind != report.EBS {
				t.Errorf("レポートの内容: %+v", r)
			}
			return errFake
		})
		if !sent || !errors.Is(err, errFake) {
			t.Errorf("sent=%v err=%v", sent, err)
		}
	})
}

// hangingEC2 は、EBSの一覧だけ、打ち切られるまで応答しません。
// Elastic IPはすぐに返しますが、時間切れになってから呼ばれると失敗します。
type hangingEC2 struct{ fakeEC2 }

func (hangingEC2) DescribeVolumes(ctx context.Context, _ *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f hangingEC2) DescribeAddresses(ctx context.Context, in *ec2.DescribeAddressesInput, opts ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return f.fakeEC2.DescribeAddresses(ctx, in, opts...)
}
