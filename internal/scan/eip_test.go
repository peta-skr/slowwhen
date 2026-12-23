package scan

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type fakeAddresses struct {
	out *ec2.DescribeAddressesOutput
	err error
}

func (f fakeAddresses) DescribeAddresses(context.Context, *ec2.DescribeAddressesInput, ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	return f.out, f.err
}

func TestUnusedAddresses(t *testing.T) {
	fake := fakeAddresses{out: &ec2.DescribeAddressesOutput{Addresses: []types.Address{
		{AllocationId: aws.String("eipalloc-used"), PublicIp: aws.String("203.0.113.1"), AssociationId: aws.String("eipassoc-1")},
		{
			AllocationId: aws.String("eipalloc-free"), PublicIp: aws.String("203.0.113.2"), PublicIpv4Pool: aws.String("amazon"),
			Tags: []types.Tag{{Key: aws.String("Name"), Value: aws.String("old-nat")}},
		},
	}}}

	got, err := UnusedAddresses(t.Context(), fake, "ap-northeast-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []Address{{AllocationID: "eipalloc-free", PublicIP: "203.0.113.2", Name: "old-nat", Region: "ap-northeast-1", Pool: "amazon"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestUnusedAddressesError(t *testing.T) {
	want := errors.New("権限がありません")
	_, err := UnusedAddresses(t.Context(), fakeAddresses{err: want}, "ap-northeast-1")
	if !errors.Is(err, want) {
		t.Errorf("元のエラーが失われている: %v", err)
	}
}
