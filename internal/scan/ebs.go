// Package scan は、使われていないAWSリソースを探します。
// 呼び出すのは読み取り用のAPI(Describe〜)だけです。
package scan

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// Volume は、どのEC2にも接続されていないEBSボリュームです。
type Volume struct {
	ID        string
	Name      string // Nameタグ。無ければ空文字
	Region    string
	Type      string // gp3 など
	SizeGiB   int
	CreatedAt time.Time

	// ここから下は、料金の計算に使う。
	IOPS            int
	ThroughputMiBps int
	Zone            string // アベイラビリティゾーン
	MultiAZ         bool
	OnOutpost       bool
}

// UnattachedVolumes は、region にある未接続のEBSを返します。
//
// 引数が *ec2.Client ではなくインターフェースなのは、テストで偽物に差し替えるためです。
func UnattachedVolumes(ctx context.Context, client ec2.DescribeVolumesAPIClient, region string) ([]Volume, error) {
	pages := ec2.NewDescribeVolumesPaginator(client, &ec2.DescribeVolumesInput{
		// available = 作成済みで、どこにも接続されていない状態。
		// 絞り込みはAWS側に任せ、使用中のボリュームは受け取らない。
		Filters: []types.Filter{{
			Name:   aws.String("status"),
			Values: []string{string(types.VolumeStateAvailable)},
		}},
		MaxResults: aws.Int32(500),
	})

	var found []Volume
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("EBSの一覧を取得できません: %w", err)
		}
		for _, v := range page.Volumes {
			found = append(found, Volume{
				ID:        aws.ToString(v.VolumeId),
				Name:      nameTag(v.Tags),
				Region:    region,
				Type:      string(v.VolumeType),
				SizeGiB:   int(aws.ToInt32(v.Size)),
				CreatedAt: aws.ToTime(v.CreateTime),

				IOPS:            int(aws.ToInt32(v.Iops)),
				ThroughputMiBps: int(aws.ToInt32(v.Throughput)),
				Zone:            aws.ToString(v.AvailabilityZone),
				MultiAZ:         v.MultiAvailabilityZoneConfiguration != nil,
				OnOutpost:       v.OutpostArn != nil,
			})
		}
	}
	return found, nil
}

func nameTag(tags []types.Tag) string {
	for _, t := range tags {
		if aws.ToString(t.Key) == "Name" {
			return aws.ToString(t.Value)
		}
	}
	return ""
}
