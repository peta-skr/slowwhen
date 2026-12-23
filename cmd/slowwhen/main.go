// slowwhen は、AWSの消し忘れを探して表示するコマンドです。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/peta-skr/slowwhen/internal/scan"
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

	volumes, err := scan.UnattachedVolumes(ctx, ec2.NewFromConfig(cfg), region)
	if err != nil {
		return err
	}

	fmt.Printf("未接続のEBS(%s): %d件\n", region, len(volumes))
	for _, v := range volumes {
		days := int(time.Since(v.CreatedAt).Hours() / 24)
		fmt.Printf("- %s %q %s %dGiB 作成から%d日\n", v.ID, v.Name, v.Type, v.SizeGiB, days)
	}
	return nil
}
