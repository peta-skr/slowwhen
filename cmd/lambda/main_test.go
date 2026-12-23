package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type fakeParameters struct {
	value string
	err   error
	in    *ssm.GetParameterInput
}

func (f *fakeParameters) GetParameter(_ context.Context, in *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	f.in = in
	if f.err != nil {
		return nil, f.err
	}
	return &ssm.GetParameterOutput{Parameter: &types.Parameter{Value: aws.String(f.value)}}, nil
}

func TestLoadWebhook(t *testing.T) {
	fake := &fakeParameters{value: "https://discord.com/api/webhooks/1/token"}
	if _, err := loadWebhook(t.Context(), fake, "/slowwhen/webhook"); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.Name) != "/slowwhen/webhook" || !aws.ToBool(fake.in.WithDecryption) {
		t.Errorf("読み方が違う: %+v", fake.in)
	}
}

func TestLoadWebhookErrors(t *testing.T) {
	denied := errors.New("権限がありません")
	if _, err := loadWebhook(t.Context(), &fakeParameters{err: denied}, "x"); !errors.Is(err, denied) {
		t.Errorf("元のエラーが失われている: %v", err)
	}
	// 間違った値が入っていても、その中身をエラーに出さないこと。
	_, err := loadWebhook(t.Context(), &fakeParameters{value: "https://example.com/SECRET"}, "x")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
}
