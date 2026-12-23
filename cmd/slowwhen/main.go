// slowwhen は、AWSの前日の費用と消し忘れを表示し、必要ならDiscordに通知するコマンドです。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"

	"github.com/peta-skr/slowwhen/internal/app"
	"github.com/peta-skr/slowwhen/internal/discord"
	"github.com/peta-skr/slowwhen/internal/report"
)

// 通知先を入れる環境変数の名前。
// コマンドの引数にすると、シェルの履歴やプロセス一覧に残るので避ける。
const webhookEnv = "DISCORD_WEBHOOK_URL"

func main() {
	regions := flag.String("regions", "", "調べるリージョン(カンマ区切り)。省略すると、有効な全リージョン")
	notify := flag.Bool("notify", false, "Discordにも送る(環境変数 "+webhookEnv+" が必要)")
	flag.Parse()
	if flag.NArg() > 0 {
		// 「-regions a, b」のように空白が入ると、b から後ろは黙って無視される。
		// 調べていないリージョンを「無駄なし」と誤解しないよう、止める。
		fmt.Fprintf(os.Stderr, "エラー: 余分な引数があります: %q(リージョンは空白を入れず、カンマで区切ります)\n", flag.Args())
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := run(ctx, *regions, *notify); err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, regions string, notify bool) error {
	// 通知先の誤りは先に見つける。有料のAPIを呼んでから気づくのはもったいない。
	var hook discord.Webhook
	if notify {
		var err error
		if hook, err = discord.ParseWebhook(os.Getenv(webhookEnv)); err != nil {
			return fmt.Errorf("環境変数 %s: %w", webhookEnv, err)
		}
	}

	// 認証情報はSDKが探す(環境変数、~/.aws、SSOなど)。コードには書かない。
	cfg, err := config.LoadDefaultConfig(ctx, config.WithDefaultRegion("ap-northeast-1"))
	if err != nil {
		return fmt.Errorf("AWSの設定を読めません: %w", err)
	}

	collector := app.NewCollector(cfg, app.ParseRegions(regions))
	return collector.Run(ctx, time.Now(), func(ctx context.Context, r report.Report) error {
		text := r.Text(discord.Limit)
		fmt.Print(text)
		if !notify {
			return nil
		}
		return hook.Send(ctx, text)
	})
}
