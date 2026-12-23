package scan

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// fakeVolumes は、AWSの代わりに決めておいたページを順に返します。
type fakeVolumes struct {
	pages []*ec2.DescribeVolumesOutput
	err   error
	calls []*ec2.DescribeVolumesInput
}

func (f *fakeVolumes) DescribeVolumes(_ context.Context, in *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return f.pages[len(f.calls)-1], nil
}

func TestUnattachedVolumes(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fake := &fakeVolumes{pages: []*ec2.DescribeVolumesOutput{
		{
			Volumes: []types.Volume{{
				VolumeId:   aws.String("vol-1"),
				VolumeType: types.VolumeTypeGp3,
				Size:       aws.Int32(100),
				CreateTime: &created,
				Iops:       aws.Int32(4000),
				Throughput: aws.Int32(250),

				AvailabilityZone: aws.String("ap-northeast-1a"),
				Tags: []types.Tag{
					{Key: aws.String("env"), Value: aws.String("dev")},
					{Key: aws.String("Name"), Value: aws.String("old-db")},
				},
			}},
			NextToken: aws.String("next"),
		},
		{Volumes: []types.Volume{{
			VolumeId: aws.String("vol-2"), VolumeType: types.VolumeTypeGp2, Size: aws.Int32(8),
			OutpostArn:                         aws.String("arn:aws:outposts:..."),
			MultiAvailabilityZoneConfiguration: &types.MultiAvailabilityZoneVolumeConfiguration{},
		}}},
	}}

	got, err := UnattachedVolumes(t.Context(), fake, "ap-northeast-1")
	if err != nil {
		t.Fatal(err)
	}

	want := []Volume{
		{ID: "vol-1", Name: "old-db", Region: "ap-northeast-1", Type: "gp3", SizeGiB: 100, CreatedAt: created,
			IOPS: 4000, ThroughputMiBps: 250, Zone: "ap-northeast-1a"},
		{ID: "vol-2", Region: "ap-northeast-1", Type: "gp2", SizeGiB: 8, MultiAZ: true, OnOutpost: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	if len(fake.calls) != 2 {
		t.Fatalf("2ページ目まで読むはずが、呼び出しは%d回", len(fake.calls))
	}
	filter := fake.calls[0].Filters
	if len(filter) != 1 || aws.ToString(filter[0].Name) != "status" || !reflect.DeepEqual(filter[0].Values, []string{"available"}) {
		t.Errorf("未接続だけに絞り込んでいない: %+v", filter)
	}
}

func TestUnattachedVolumesError(t *testing.T) {
	want := errors.New("権限がありません")
	_, err := UnattachedVolumes(t.Context(), &fakeVolumes{err: want}, "ap-northeast-1")
	if !errors.Is(err, want) {
		t.Errorf("元のエラーが失われている: %v", err)
	}
}
