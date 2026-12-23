// slowwhen は、AWSの前日の費用と消し忘れを表示し、必要ならDiscordに通知するコマンドです。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/peta-skr/slowwhen/internal/app"
	"github.com/peta-skr/slowwhen/internal/discord"
)

// 通知先を入れる環境変数の名前。
// コマンドの引数にすると、シェルの履歴やプロセス一覧に残るので避ける。
const webhookEnv = "DISCORD_WEBHOOK_URL"

func main() {
	region := flag.String("region", "ap-northeast-1", "調べるリージョン")
	notify := flag.Bool("notify", false, "Discordにも送る(環境変数 "+webhookEnv+" が必要)")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := run(ctx, *region, *notify); err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, region string, notify bool) error {
	// 通知先の誤りは先に見つける。有料のAPIを呼んでから気づくのはもったいない。
	var hook discord.Webhook
	if notify {
		var err error
		if hook, err = discord.ParseWebhook(os.Getenv(webhookEnv)); err != nil {
			return fmt.Errorf("環境変数 %s: %w", webhookEnv, err)
		}
	}

	// 認証情報はSDKが探す(環境変数、~/.aws、SSOなど)。コードには書かない。
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
	if err != nil {
		return fmt.Errorf("AWSの設定を読めません: %w", err)
	}

	r := app.Collect(ctx, ec2.NewFromConfig(cfg), costexplorer.NewFromConfig(cfg), region, time.Now())
	text := r.Text(discord.Limit)
	fmt.Print(text)

	// レポートには理由の種類だけが載る。原因を調べられるよう、詳しい内容は別に出す。
	for _, f := range r.Failures {
		fmt.Fprintf(os.Stderr, "詳細: %s: %v\n", f.Kind, f.Err)
	}

	if notify {
		return hook.Send(ctx, text)
	}
	return nil
}
