// genprices は、AWSが公開している料金ファイルから internal/price/prices.csv を作ります。
//
//	go run ./tools/genprices > /tmp/prices.csv && mv /tmp/prices.csv internal/price/prices.csv
//
// 料金ファイルは誰でも読める静的ファイルで、AWSの認証情報は使いません。
// 全リージョンで合計10GBほど読むため数分かかります。単価を更新するときだけ動かします。
package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const host = "https://pricing.us-east-1.amazonaws.com"

// columns は、出力する列と、料金ファイルの usageType の対応です。
// usageType は "APN1-EBS:VolumeUsage.gp3" のように、先頭にリージョンの略号が付きます。
var columns = []struct{ name, usage string }{
	{"standard_gb", "EBS:VolumeUsage"},
	{"gp2_gb", "EBS:VolumeUsage.gp2"},
	{"gp3_gb", "EBS:VolumeUsage.gp3"},
	{"io1_gb", "EBS:VolumeUsage.piops"},
	{"io2_gb", "EBS:VolumeUsage.io2"},
	{"st1_gb", "EBS:VolumeUsage.st1"},
	{"sc1_gb", "EBS:VolumeUsage.sc1"},
	{"gp3_iops", "EBS:VolumeP-IOPS.gp3"},
	{"gp3_gibps", "EBS:VolumeP-Throughput.gp3"},
	{"io1_iops", "EBS:VolumeP-IOPS.piops"},
	{"io2_iops_tier1", "EBS:VolumeP-IOPS.io2"},
	{"io2_iops_tier2", "EBS:VolumeP-IOPS.io2.tier2"},
	{"io2_iops_tier3", "EBS:VolumeP-IOPS.io2.tier3"},
	{"eip_hour", "PublicIPv4:IdleAddress"},
}

// 通常のリージョンだけを対象にする(ローカルゾーンなどは us-west-2-lax-1 のような名前)。
var regionName = regexp.MustCompile(`^[a-z]{2}-[a-z]+-\d$`)

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(out io.Writer) error {
	ec2Files, err := priceFiles("AmazonEC2") // EBSの単価が入っている
	if err != nil {
		return err
	}
	vpcFiles, err := priceFiles("AmazonVPC") // パブリックIPv4の単価が入っている
	if err != nil {
		return err
	}

	regions := make([]string, 0, len(ec2Files))
	for r := range ec2Files {
		if regionName.MatchString(r) {
			regions = append(regions, r)
		}
	}
	slices.Sort(regions)

	rows := make([][]string, len(regions))
	errs := make([]error, len(regions))
	limit := make(chan struct{}, 6) // 同時に読むのは6リージョンまで
	var wg sync.WaitGroup
	for i, r := range regions {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			prices := map[string]string{}
			if errs[i] = errors.Join(collect(ec2Files[r], prices), collect(vpcFiles[r], prices)); errs[i] != nil {
				return
			}
			rows[i] = []string{r}
			for _, c := range columns {
				if prices[c.usage] == "" {
					errs[i] = fmt.Errorf("%s: %s の単価がありません", r, c.usage)
					return
				}
				rows[i] = append(rows[i], prices[c.usage])
			}
			fmt.Fprintln(os.Stderr, "完了:", r)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}

	w := csv.NewWriter(out)
	header := []string{"region"}
	for _, c := range columns {
		header = append(header, c.name)
	}
	if err := w.Write(header); err != nil {
		return err
	}
	return w.WriteAll(rows)
}

// priceFiles は、リージョンごとの料金ファイル(CSV)の場所を返します。
func priceFiles(service string) (map[string]string, error) {
	res, err := get("/offers/v1.0/aws/" + service + "/current/region_index.json")
	if err != nil {
		return nil, err
	}
	defer res.Close()
	var index struct {
		Regions map[string]struct{ CurrentVersionURL string }
	}
	if err := json.NewDecoder(res).Decode(&index); err != nil {
		return nil, err
	}
	files := map[string]string{}
	for r, v := range index.Regions {
		files[r] = strings.TrimSuffix(v.CurrentVersionURL, ".json") + ".csv"
	}
	return files, nil
}

// collect は、料金ファイルを1行ずつ読み、必要な usageType の単価を prices に入れます。
func collect(path string, prices map[string]string) error {
	body, err := get(path)
	if err != nil {
		return err
	}
	defer body.Close()

	r := csv.NewReader(body)
	r.FieldsPerRecord = -1 // 先頭の説明行だけ列数が違う
	r.ReuseRecord = true
	var col map[string]int
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if col == nil {
			if rec[0] == "SKU" {
				col = map[string]int{}
				for i, name := range rec {
					col[name] = i
				}
			}
			continue
		}
		if rec[col["TermType"]] != "OnDemand" || rec[col["Location Type"]] != "AWS Region" || rec[col["Currency"]] != "USD" {
			continue
		}
		usage := rec[col["usageType"]]
		for _, c := range columns {
			// us-east-1 だけは、略号が付かないことがある。
			if usage != c.usage && !strings.HasSuffix(usage, "-"+c.usage) {
				continue
			}
			price, err := strconv.ParseFloat(rec[col["PricePerUnit"]], 64)
			if err != nil {
				return fmt.Errorf("%s: %s: %w", path, usage, err)
			}
			value := strconv.FormatFloat(price, 'f', -1, 64)
			if old := prices[c.usage]; old != "" && old != value {
				return fmt.Errorf("%s: %s の単価が2つあります(%s と %s)", path, usage, old, value)
			}
			prices[c.usage] = value
		}
	}
	if col == nil {
		return fmt.Errorf("%s: 見出し行がありません", path)
	}
	return nil
}

func get(path string) (io.ReadCloser, error) {
	res, err := http.Get(host + path)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("%s: %s", path, res.Status)
	}
	return res.Body, nil
}
