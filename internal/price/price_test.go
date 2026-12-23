package price

import (
	"math"
	"testing"

	"github.com/peta-skr/slowwhen/internal/scan"
)

// 東京リージョンの単価(2026-12時点)で手計算した値と比べます。
func TestVolume(t *testing.T) {
	tests := map[string]struct {
		vol  scan.Volume
		want float64
	}{
		"gp2":               {scan.Volume{Type: "gp2", SizeGiB: 100, IOPS: 300}, 12.0},                            // 100×0.12
		"gp3 無料枠内":          {scan.Volume{Type: "gp3", SizeGiB: 100, IOPS: 3000, ThroughputMiBps: 125}, 9.6},      // 100×0.096
		"gp3 性能の値が無い":       {scan.Volume{Type: "gp3", SizeGiB: 100}, 9.6},                                        // 追加料金なしとみなす
		"gp3 性能を追加":         {scan.Volume{Type: "gp3", SizeGiB: 50, IOPS: 6000, ThroughputMiBps: 250}, 28.8},      // 4.8 + 3000×0.006 + 125×0.048
		"io1":               {scan.Volume{Type: "io1", SizeGiB: 100, IOPS: 1000}, 88.2},                           // 14.2 + 1000×0.074
		"io2 1段目まで":         {scan.Volume{Type: "io2", SizeGiB: 100, IOPS: 32000}, 2382.2},                        // 14.2 + 32000×0.074
		"io2 3段目まで":         {scan.Volume{Type: "io2", SizeGiB: 100, IOPS: 70000}, 14.2 + 2368 + 1657.6 + 217.56}, // 32000ずつ0.074, 0.0518, 残り6000が0.03626
		"st1":               {scan.Volume{Type: "st1", SizeGiB: 500}, 27.0},
		"sc1":               {scan.Volume{Type: "sc1", SizeGiB: 500}, 9.0},
		"standard(マグネティック)": {scan.Volume{Type: "standard", SizeGiB: 10}, 0.8},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tt.vol.Region, tt.vol.Zone = "ap-northeast-1", "ap-northeast-1a"
			got, ok := Volume(tt.vol)
			if !ok || math.Abs(got-tt.want) > 1e-6 {
				t.Errorf("got %v (ok=%v), want %v", got, ok, tt.want)
			}
		})
	}
}

// 計算できないものを、黙って0円や誤った金額にしないこと。
func TestVolumeUnknown(t *testing.T) {
	tests := map[string]scan.Volume{
		"使用量で課金されるgp3a": {Type: "gp3a", Region: "us-east-1", Zone: "us-east-1a"},
		"知らない種類":        {Type: "gp9", Region: "us-east-1", Zone: "us-east-1a"},
		"表に無いリージョン":     {Type: "gp3", Region: "xx-new-1", Zone: "xx-new-1a"},
		"マルチAZ":         {Type: "gp3", Region: "us-east-1", Zone: "us-east-1a", MultiAZ: true},
		"Outposts":      {Type: "gp3", Region: "us-east-1", Zone: "us-east-1a", OnOutpost: true},
		"ローカルゾーン":       {Type: "gp3", Region: "us-west-2", Zone: "us-west-2-lax-1a"},
	}
	for name, v := range tests {
		t.Run(name, func(t *testing.T) {
			v.SizeGiB = 100
			if usd, ok := Volume(v); ok {
				t.Errorf("金額 %v を返してしまった", usd)
			}
		})
	}
}

func TestAddress(t *testing.T) {
	got, ok := Address(scan.Address{Region: "ap-northeast-1", Pool: "amazon"})
	if !ok || math.Abs(got-3.65) > 1e-9 { // 0.005×730
		t.Errorf("got %v (ok=%v), want 3.65", got, ok)
	}
	if _, ok := Address(scan.Address{Region: "ap-northeast-1", Pool: "ipv4pool-ec2-012"}); ok {
		t.Error("持ち込みのアドレスに金額を付けてしまった")
	}
}

// 作り直した表に、抜けや明らかな桁違いがないこと。
func TestTable(t *testing.T) {
	if len(table) < 30 {
		t.Fatalf("リージョンが%d個しかない", len(table))
	}
	for region, prices := range table {
		if len(prices) != 14 {
			t.Errorf("%s: 列が%d個", region, len(prices))
		}
		for name, usd := range prices {
			if usd <= 0 || (name != "gp3_gibps" && usd > 1) {
				t.Errorf("%s %s: 単価 %v がおかしい", region, name, usd)
			}
		}
	}
}
