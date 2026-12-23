// lambda は、AWS Lambdaで動く本体です。1日1回呼び出され、レポートをDiscordに送ります。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"github.com/peta-skr/slowwhen/internal/app"
	"github.com/peta-skr/slowwhen/internal/discord"
	"github.com/peta-skr/slowwhen/internal/report"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	lambda.Start(handle)
}

// handle は、呼び出されるたびに実行されます。
//
// 一部の取得に失敗しただけなら、通知はできているので成功として終わります。
// エラーを返すのは、通知そのものができなかったときだけです。
func handle(ctx context.Context) error {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return fmt.Errorf("AWSの設定を読めません: %w", err)
	}

	// 通知先は最初に読む。読めないなら、有料のAPIを呼んでも結果を届けられない。
	hook, err := loadWebhook(ctx, ssm.NewFromConfig(cfg), os.Getenv("WEBHOOK_PARAMETER"))
	if err != nil {
		return err
	}

	collector := app.NewCollector(cfg, app.ParseRegions(os.Getenv("REGIONS")))
	return collector.Run(ctx, time.Now(), func(ctx context.Context, r report.Report) error {
		return hook.Send(ctx, r.Text(discord.Limit))
	})
}

// parameterReader は、*ssm.Client のうち、ここで使う部分だけを表します。
type parameterReader interface {
	GetParameter(context.Context, *ssm.GetParameterInput, ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
}

// loadWebhook は、通知先のURLをParameter Storeから読みます。
//
// Lambdaの環境変数に入れるのはパラメーターの「名前」だけです。
// URLそのものを入れると、コンソールで関数の設定を見た人に見えてしまいます。
func loadWebhook(ctx context.Context, client parameterReader, name string) (discord.Webhook, error) {
	out, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(name),
		WithDecryption: aws.Bool(true),
	})
	if err != nil {
		return discord.Webhook{}, fmt.Errorf("通知先をParameter Storeから読めません: %w", err)
	}
	hook, err := discord.ParseWebhook(aws.ToString(out.Parameter.Value))
	if err != nil {
		return discord.Webhook{}, fmt.Errorf("パラメーター %s: %w", name, err)
	}
	return hook, nil
}
