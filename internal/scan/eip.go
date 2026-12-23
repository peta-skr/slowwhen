package scan

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// Address は、何にも関連付けられていないElastic IPです。
type Address struct {
	AllocationID string
	PublicIP     string
	Name         string
	Region       string
	Pool         string // "amazon" = AWSのアドレス。それ以外は自分で持ち込んだアドレスなど
}

// AddressLister は、*ec2.Client のうち、ここで使う部分だけを表します。
type AddressLister interface {
	DescribeAddresses(context.Context, *ec2.DescribeAddressesInput, ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error)
}

// UnusedAddresses は、region にある、どこにも関連付けられていないElastic IPを返します。
func UnusedAddresses(ctx context.Context, client AddressLister, region string) ([]Address, error) {
	// このAPIには「未使用だけ」の絞り込みも、ページ分割もない。全件受け取って選ぶ。
	out, err := client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{})
	if err != nil {
		return nil, fmt.Errorf("Elastic IPの一覧を取得できません: %w", err)
	}

	var found []Address
	for _, a := range out.Addresses {
		if aws.ToString(a.AssociationId) != "" {
			continue // 使用中
		}
		found = append(found, Address{
			AllocationID: aws.ToString(a.AllocationId),
			PublicIP:     aws.ToString(a.PublicIp),
			Name:         nameTag(a.Tags),
			Region:       region,
			Pool:         aws.ToString(a.PublicIpv4Pool),
		})
	}
	return found, nil
}
