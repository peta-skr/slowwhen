// slowwhen は、AWSの前日の費用と消し忘れを表示するコマンドです。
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
)

func main() {
	region := flag.String("region", "ap-northeast-1", "調べるリージョン")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := run(ctx, *region); err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, region string) error {
	// 認証情報はSDKが探す(環境変数、~/.aws、SSOなど)。コードには書かない。
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
	if err != nil {
		return fmt.Errorf("AWSの設定を読めません: %w", err)
	}

	r := app.Collect(ctx, ec2.NewFromConfig(cfg), costexplorer.NewFromConfig(cfg), region, time.Now())
	fmt.Print(r.Text())

	// レポートには理由の種類だけが載る。原因を調べられるよう、詳しい内容は別に出す。
	for _, f := range r.Failures {
		fmt.Fprintf(os.Stderr, "詳細: %s: %v\n", f.Kind, f.Err)
	}
	return nil
}
