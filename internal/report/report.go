// Package report は、結果を人が読む文章にする。
package report

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/peta-skr/slowwhen/internal/compare"
	"github.com/peta-skr/slowwhen/internal/judge"
)

// Write は結果を書き出す。
func Write(w io.Writer, outs []compare.Outcome) error {
	width := 0
	for _, o := range outs {
		width = max(width, displayWidth(o.Label))
	}
	var b strings.Builder
	var slow, unknown, unconfirmed []string
	for _, o := range outs {
		isSlow := o.Err == nil && o.Verdict == judge.Slow
		isUnknown := o.Err != nil || o.Verdict == judge.Unknown
		switch {
		case isSlow:
			slow = append(slow, o.Label)
		case isUnknown:
			unknown = append(unknown, o.Label)
		case o.Unconfirmed:
			unconfirmed = append(unconfirmed, o.Label)
		}
		b.WriteString(o.Label + strings.Repeat(" ", width-displayWidth(o.Label)+2))
		b.WriteString(line(o) + "\n")
		if isSlow {
			writeDetail(&b, o)
		}
	}

	fmt.Fprintf(&b, "\n%d件中%d件が遅化", len(outs), len(slow))
	if len(slow) > 0 {
		b.WriteString(": " + strings.Join(slow, " / "))
	}
	b.WriteString("\n")
	if len(unknown) > 0 {
		fmt.Fprintf(&b, "判定できなかった値が%d件: %s\n", len(unknown), strings.Join(unknown, " / "))
	}
	if len(unconfirmed) > 0 {
		fmt.Fprintf(&b, "遅化と確定できなかった値が%d件: %s\n", len(unconfirmed), strings.Join(unconfirmed, " / "))
	}
	if len(outs) > 1 && len(slow) == len(outs) {
		b.WriteString("全部の値が遅化しています。値による差ではなく、サーバーの性能や負荷の差かもしれません\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func line(o compare.Outcome) string {
	if o.Err != nil {
		return "実行エラー: " + o.Err.Error()
	}
	digits := 1 // 短い時間も読めるように、小さいほうに合わせて桁を増やす
	for limit := 0.5; digits < 3 && min(o.Base, o.Target).Seconds() < limit; limit /= 10 {
		digits++
	}
	s := duration(o.Base, o.BaseCut, digits) + " → " + duration(o.Target, o.TargetCut, digits)
	switch {
	case o.Verdict == judge.Slow:
		s += "  ← 遅化"
		if !o.TargetCut {
			s += fmt.Sprintf(" (%.1f倍)", float64(o.Target)/float64(o.Base))
		}
	case o.RetestCut:
		s += "  判定できない(測り直しでは、比較元も打ち切りになった)"
	case o.Verdict == judge.Unknown && o.BaseCut:
		s += "  判定できない(両方とも打ち切り)"
	case o.Verdict == judge.Unknown:
		s += "  判定できない(比較元の時間に対して --timeout が短い)"
	case o.Unconfirmed:
		s += "  (2回とも遅いが、ばらつきが大きく確定できない。--runs を増やすと分かることがある)"
	case o.Vanished:
		s += "  (一度遅くなったが、再計測では再現せず)"
	}
	return s
}

func writeDetail(b *strings.Builder, o compare.Outcome) {
	if o.BaseRows != o.TargetRows && !o.TargetCut {
		fmt.Fprintf(b, "  注意: 結果の行数が違う (%s行 → %s行)\n", count(o.BaseRows), count(o.TargetRows))
	}
}

func duration(d time.Duration, cut bool, digits int) string {
	if cut { // 上限として指定された時間なので、丸めずに書く
		return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "秒以上(打ち切り)"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', digits, 64) + "秒"
}

// count は 48000 を 48,000 と書く。
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// displayWidth は、日本語などを2桁と数えた幅を返す。
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x1100 {
			n++
		}
	}
	return n
}
