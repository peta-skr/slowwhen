package scan

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// RegionLister は、*ec2.Client のうち、ここで使う部分だけを表します。
type RegionLister interface {
	DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error)
}

// EnabledRegions は、このアカウントで有効になっている全リージョンを返します。
func EnabledRegions(ctx context.Context, client RegionLister) ([]string, error) {
	// AllRegions を指定しなければ、有効なリージョンだけが返る。
	out, err := client.DescribeRegions(ctx, &ec2.DescribeRegionsInput{})
	if err != nil {
		return nil, fmt.Errorf("リージョンの一覧を取得できません: %w", err)
	}
	var names []string
	for _, r := range out.Regions {
		names = append(names, aws.ToString(r.RegionName))
	}
	slices.Sort(names)
	return names, nil
}
