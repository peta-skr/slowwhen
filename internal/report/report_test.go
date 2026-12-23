package report

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peta-skr/slowwhen/internal/compare"
	"github.com/peta-skr/slowwhen/internal/judge"
)

const ms = time.Millisecond

func TestWrite(t *testing.T) {
	outs := []compare.Outcome{
		{Label: "区分=1", Base: 800 * ms, Target: 810 * ms},
		{Label: "区分=4", Base: 900 * ms, Target: 5600 * ms, Verdict: judge.Slow, BaseRows: 48000, TargetRows: 47999},
		{Label: "区分=10", Base: 78 * ms, Target: 30 * time.Second, TargetCut: true, Verdict: judge.Slow},
		{Label: "区分=11", Base: 30 * time.Second, BaseCut: true, Target: 30 * time.Second, TargetCut: true, Verdict: judge.Unknown},
		{Label: "区分=x", Err: errors.New("型が違う")},
		{Label: "区分=12", Base: 100 * ms, Target: 110 * ms, Vanished: true},
		{Label: "区分=13", Base: 500 * ms, Target: 1500 * ms, Unconfirmed: true},
		{Label: "区分=14", Base: 500 * ms, Target: 1500 * ms, Verdict: judge.Unknown, RetestCut: true},
	}
	want := `
区分=1   0.8秒 → 0.8秒
区分=4   0.9秒 → 5.6秒  ← 遅化 (6.2倍)
  注意: 結果の行数が違う (48,000行 → 47,999行)
区分=10  0.08秒 → 30秒以上(打ち切り)  ← 遅化
区分=11  30秒以上(打ち切り) → 30秒以上(打ち切り)  判定できない(両方とも打ち切り)
区分=x   実行エラー: 型が違う
区分=12  0.10秒 → 0.11秒  (一度遅くなったが、再計測では再現せず)
区分=13  0.5秒 → 1.5秒  (2回とも遅いが、ばらつきが大きく確定できない。--runs を増やすと分かることがある)
区分=14  0.5秒 → 1.5秒  判定できない(測り直しでは、比較元も打ち切りになった)

8件中2件が遅化: 区分=4 / 区分=10
判定できなかった値が3件: 区分=11 / 区分=x / 区分=14
遅化と確定できなかった値が1件: 区分=13
`
	var b strings.Builder
	if err := Write(&b, outs); err != nil {
		t.Fatal(err)
	}
	if got := "\n" + b.String(); got != want {
		t.Errorf("出力:%s\n期待:%s", got, want)
	}
}
