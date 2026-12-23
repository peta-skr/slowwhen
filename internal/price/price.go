// Package price は、見つけた無駄の月額の目安を計算します。
//
// 単価は prices.csv に持っています。実行時に料金APIを呼ばないので、
// 権限も、失敗する箇所も増えません。単価が変わったら tools/genprices で作り直します。
package price

import (
	_ "embed"
	"encoding/csv"
	"strconv"
	"strings"

	"github.com/peta-skr/slowwhen/internal/scan"
)

// 1か月を730時間とみなす(365日×24時間÷12か月)。
const hoursPerMonth = 730

// gp3の料金に最初から含まれている性能。超えた分だけ追加料金がかかる。
const (
	gp3FreeIOPS  = 3000
	gp3FreeMiBps = 125
)

//go:embed prices.csv
var pricesCSV string

// table は、リージョン → 列名 → 単価(USD)の表です。
var table = parse(pricesCSV)

// Volume は、EBSの月額の目安(USD)を返します。
// 計算できないときは ok が false になります。0円とは区別して扱ってください。
func Volume(v scan.Volume) (usd float64, ok bool) {
	p, found := table[v.Region]
	if !found || !regionalPrice(v) {
		return 0, false
	}
	size, iops := float64(v.SizeGiB), float64(v.IOPS)

	switch v.Type {
	case "gp3":
		extraIOPS := max(iops-gp3FreeIOPS, 0)
		extraMiBps := max(float64(v.ThroughputMiBps)-gp3FreeMiBps, 0)
		return size*p["gp3_gb"] + extraIOPS*p["gp3_iops"] + extraMiBps*p["gp3_gibps"]/1024, true
	case "io1":
		return size*p["io1_gb"] + iops*p["io1_iops"], true
	case "io2":
		// IOPSが多いほど、超えた部分の単価が下がる。
		tier1 := min(iops, 32000)
		tier2 := min(max(iops-32000, 0), 32000)
		tier3 := max(iops-64000, 0)
		return size*p["io2_gb"] + tier1*p["io2_iops_tier1"] + tier2*p["io2_iops_tier2"] + tier3*p["io2_iops_tier3"], true
	case "gp2", "st1", "sc1", "standard":
		return size * p[v.Type+"_gb"], true
	}
	// gp3aとio2aは、確保した容量ではなく実際に使った容量で課金される。
	// DescribeVolumesでは使用量が分からないため、金額を出さない。
	return 0, false
}

// regionalPrice は、リージョンの標準単価を使えるボリュームかどうかを返します。
// マルチAZ、Outposts、ローカルゾーン(us-west-2-lax-1a など)は単価が違います。
func regionalPrice(v scan.Volume) bool {
	return !v.MultiAZ && !v.OnOutpost && len(v.Zone) == len(v.Region)+1
}

// Address は、未使用のElastic IPの月額の目安(USD)を返します。
func Address(a scan.Address) (usd float64, ok bool) {
	p, found := table[a.Region]
	// 自分で持ち込んだアドレスなどは、課金のされ方が違う。
	if !found || (a.Pool != "" && a.Pool != "amazon") {
		return 0, false
	}
	return p["eip_hour"] * hoursPerMonth, true
}

// parse は、埋め込んだCSVを読みます。
// 壊れていたらプログラムの誤りなので、起動時にpanicして気づけるようにします。
func parse(text string) map[string]map[string]float64 {
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		panic("prices.csv: " + err.Error())
	}
	header, t := rows[0], map[string]map[string]float64{}
	for _, row := range rows[1:] {
		prices := map[string]float64{}
		for i, cell := range row[1:] {
			usd, err := strconv.ParseFloat(cell, 64)
			if err != nil {
				panic("prices.csv: " + err.Error())
			}
			prices[header[i+1]] = usd
		}
		t[row[0]] = prices
	}
	return t
}
