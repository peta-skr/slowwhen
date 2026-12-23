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

	"github.com/peta-skr/slowwhen/internal/price"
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
	client := ec2.NewFromConfig(cfg)

	volumes, err := scan.UnattachedVolumes(ctx, client, region)
	if err != nil {
		return err
	}
	addresses, err := scan.UnusedAddresses(ctx, client, region)
	if err != nil {
		return err
	}

	total := 0.0
	fmt.Printf("未接続のEBS(%s): %d件\n", region, len(volumes))
	for _, v := range volumes {
		usd, ok := price.Volume(v)
		total += usd
		days := int(time.Since(v.CreatedAt).Hours() / 24)
		fmt.Printf("- %s %q %s %dGiB 作成から%d日: %s\n", v.ID, v.Name, v.Type, v.SizeGiB, days, monthly(usd, ok))
	}
	fmt.Printf("未使用のElastic IP(%s): %d件\n", region, len(addresses))
	for _, a := range addresses {
		usd, ok := price.Address(a)
		total += usd
		fmt.Printf("- %s %q: %s\n", a.PublicIP, a.Name, monthly(usd, ok))
	}
	fmt.Printf("合計の目安(月額不明は除く): 月 $%.2f\n", total)
	return nil
}

func monthly(usd float64, ok bool) string {
	if !ok {
		return "月額不明"
	}
	return fmt.Sprintf("月 $%.2f", usd)
}
