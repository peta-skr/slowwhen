package app

import (
	"context"
	"errors"
	"slices"
	"testing"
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
type fakeEC2 struct{ volumesErr, addressesErr error }

func (f fakeEC2) DescribeVolumes(context.Context, *ec2.DescribeVolumesInput, ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	return &ec2.DescribeVolumesOutput{Volumes: []types.Volume{{
		VolumeId: aws.String("vol-1"), VolumeType: types.VolumeTypeGp3, Size: aws.Int32(100),
		AvailabilityZone: aws.String("ap-northeast-1a"), CreateTime: aws.Time(now.AddDate(0, 0, -10)),
	}}}, f.volumesErr
}

func (f fakeEC2) DescribeAddresses(context.Context, *ec2.DescribeAddressesInput, ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	return &ec2.DescribeAddressesOutput{Addresses: []types.Address{{PublicIp: aws.String("203.0.113.2")}}}, f.addressesErr
}

type fakeCost struct{ err error }

func (f fakeCost) GetCostAndUsage(_ context.Context, in *costexplorer.GetCostAndUsageInput, _ ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
	day := func(date string) costtypes.ResultByTime {
		return costtypes.ResultByTime{
			TimePeriod: &costtypes.DateInterval{Start: aws.String(date)},
			Total:      map[string]costtypes.MetricValue{"UnblendedCost": {Amount: aws.String("1")}},
		}
	}
	return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []costtypes.ResultByTime{day("2026-12-21"), day("2026-12-22")}}, f.err
}

// どれか1つ、または全部が失敗しても、残りの結果と失敗の両方が揃うこと。
func TestCollect(t *testing.T) {
	tests := map[string]struct {
		ec2   fakeEC2
		cost  fakeCost
		items []report.Kind
		fails []report.Kind
	}{
		"全部成功":          {items: []report.Kind{report.EBS, report.ElasticIP}},
		"費用だけ失敗":        {cost: fakeCost{errFake}, items: []report.Kind{report.EBS, report.ElasticIP}, fails: []report.Kind{report.Cost}},
		"EBSだけ失敗":       {ec2: fakeEC2{volumesErr: errFake}, items: []report.Kind{report.ElasticIP}, fails: []report.Kind{report.EBS}},
		"ElasticIPだけ失敗": {ec2: fakeEC2{addressesErr: errFake}, items: []report.Kind{report.EBS}, fails: []report.Kind{report.ElasticIP}},
		"全部失敗": {ec2: fakeEC2{errFake, errFake}, cost: fakeCost{errFake},
			fails: []report.Kind{report.Cost, report.EBS, report.ElasticIP}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := Collect(t.Context(), tt.ec2, tt.cost, "ap-northeast-1", now)

			var items, fails []report.Kind
			for _, it := range r.Items {
				items = append(items, it.Kind)
			}
			for _, f := range r.Failures {
				fails = append(fails, f.Kind)
			}
			if !slices.Equal(items, tt.items) || !slices.Equal(fails, tt.fails) {
				t.Errorf("items=%v fails=%v", items, fails)
			}
			if (r.Cost == nil) != (tt.cost.err != nil) {
				t.Errorf("費用が %v", r.Cost)
			}
		})
	}
}
