package scan

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type fakeRegions struct {
	out *ec2.DescribeRegionsOutput
	err error
	in  *ec2.DescribeRegionsInput
}

func (f *fakeRegions) DescribeRegions(_ context.Context, in *ec2.DescribeRegionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	f.in = in
	return f.out, f.err
}

func TestEnabledRegions(t *testing.T) {
	fake := &fakeRegions{out: &ec2.DescribeRegionsOutput{Regions: []types.Region{
		{RegionName: aws.String("us-east-1")}, {RegionName: aws.String("ap-northeast-1")},
	}}}
	got, err := EnabledRegions(t.Context(), fake)
	if err != nil || !slices.Equal(got, []string{"ap-northeast-1", "us-east-1"}) {
		t.Errorf("got %v, %v", got, err)
	}
	if aws.ToBool(fake.in.AllRegions) {
		t.Error("無効なリージョンまで調べようとしている")
	}

	want := errors.New("権限がありません")
	if _, err := EnabledRegions(t.Context(), &fakeRegions{err: want}); !errors.Is(err, want) {
		t.Errorf("元のエラーが失われている: %v", err)
	}
}
