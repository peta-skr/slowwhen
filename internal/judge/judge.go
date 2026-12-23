// Package judge は、実行時間の並びから遅化かどうかを判定する。
//
// 1回目の計測で中央値が大きく増えた値だけを「疑い」とし、時間を置いて測り直す。
// 測り直しでも同じだけ増え、両回を合わせた順位検定でも偶然と言えないときに確定する。
package judge

import (
	"slices"
	"time"
)

// Verdict は判定の結果。
type Verdict int

const (
	NotSlow Verdict = iota // 遅くなったとは言えない
	Slow                   // 遅くなった
	Unknown                // 打ち切りのため比べられない
)

// MaxP は、変化がなくてもこれだけの差が偶然出る確率の上限。
// 根拠は docs/decisions.md の「緩く疑ってから、測り直して確定する」にある。
const MaxP = 0.001

// 1回あたりの計測回数の範囲。MinRunsより少ないと順位検定がMaxPを下回れない。
const (
	MinRuns = 4
	MaxRuns = 50
)

// Side は、片側を1ラウンド測った結果。
// 時間切れで打ち切った回は、上限の時間がかかったものとしてTimesに入れ、Cutsにも数える。
type Side struct {
	Times []time.Duration
	Cuts  int
}

// NeverFinished は、測ったどの回も時間内に終わらなかったかを返す。
func (s Side) NeverFinished() bool { return s.Cuts > 0 && s.Cuts == len(s.Times) }

// Round は、比較元と比較先を交互に測った1ラウンド分。
type Round struct{ Base, Target Side }

// Rule は遅化とみなす差の大きさ。
type Rule struct {
	MinRatio float64
	MinDiff  time.Duration
	Timeout  time.Duration
}

// Typical は代表的な実行時間を返す。cut なら上限の時間で、実際はそれ以上かかる。
func (r Rule) Typical(s Side) (d time.Duration, cut bool) {
	m := Median(s.Times)
	if m >= r.Timeout {
		return r.Timeout, true
	}
	return m, false
}

// Suspect は1ラウンドだけを見て、測り直す必要があるかを返す。
func (r Rule) Suspect(m Round) Verdict {
	base, baseCut := r.Typical(m.Base)
	target, targetCut := r.Typical(m.Target)
	exceeds := float64(target) >= r.MinRatio*float64(base) && target-base >= r.MinDiff
	switch {
	case baseCut && targetCut:
		return Unknown
	case baseCut:
		return NotSlow
	case exceeds:
		return Slow
	case targetCut: // Timeoutが短く、増えたかどうかを確かめられない
		return Unknown
	}
	return NotSlow
}

// Confirm は、Suspectが遅化とした値を測り直した結果と合わせて確定する。
func (r Rule) Confirm(first, second Round) Verdict {
	if v := r.Suspect(second); v != Slow {
		return v
	}
	if first.Target.NeverFinished() && second.Target.NeverFinished() {
		return Slow // 比較元は終わるのに、比較先は時間を置いても一度も終わらない
	}
	base := slices.Concat(first.Base.Times, second.Base.Times)
	target := slices.Concat(first.Target.Times, second.Target.Times)
	if PValue(base, target) > MaxP {
		return NotSlow
	}
	return Slow
}

// Median は中央値を返す。空なら0。
func Median(ts []time.Duration) time.Duration {
	if len(ts) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(ts))
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

// PValue は片側のマン・ホイットニー検定の正確なp値を返す。
// 両者に差がないとき、targetがこれ以上そろって大きくなる確率を表す。
// 正規分布を仮定しないので、外れ値や山が2つある分布でも使える。
func PValue(base, target []time.Duration) float64 {
	u := 0 // 比較元のほうが遅い(または同じ)組の数。0なら完全に分かれている
	for _, b := range base {
		for _, t := range target {
			if b >= t {
				u++
			}
		}
	}
	m, n := len(base), len(target)
	// count[j][k] は、base i個とtarget j個の並べ方のうち、組の数がkになるものの数。
	count := make([][]float64, n+1)
	for j := range count {
		count[j] = make([]float64, u+1)
		count[j][0] = 1
	}
	for range m {
		for j := 1; j <= n; j++ {
			for k := u; k >= 0; k-- {
				c := count[j-1][k]
				if k >= j {
					c += count[j][k-j]
				}
				count[j][k] = c
			}
		}
	}
	p := 0.0
	for _, c := range count[n] {
		p += c
	}
	for i := 1; i <= m; i++ { // 全体の並べ方 C(m+n, m) で割る
		p *= float64(i) / float64(n+i)
	}
	return p
}
