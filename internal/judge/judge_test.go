package judge

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

const ms = time.Millisecond

var rule = Rule{MinRatio: 1.5, MinDiff: 10 * ms, Timeout: 30 * time.Second}

func times(base time.Duration, factors ...float64) []time.Duration {
	ts := make([]time.Duration, len(factors))
	for i, f := range factors {
		ts[i] = time.Duration(float64(base) * f)
	}
	return ts
}

func TestPValue_既知の値(t *testing.T) {
	sec := func(xs ...int) []time.Duration {
		ts := make([]time.Duration, len(xs))
		for i, x := range xs {
			ts[i] = time.Duration(x)
		}
		return ts
	}
	for _, c := range []struct {
		base, target []time.Duration
		want         float64
	}{
		{sec(1, 2, 3, 4, 5), sec(6, 7, 8, 9, 10), 1.0 / 252},
		{sec(1, 2, 3, 4, 6), sec(5, 7, 8, 9, 10), 2.0 / 252},
		{sec(1, 2, 3, 4, 7), sec(5, 6, 8, 9, 10), 4.0 / 252},
		{sec(6, 7, 8), sec(1, 2, 3), 1},
		{sec(1, 2), sec(3), 1.0 / 3},
		{sec(1, 1, 1, 1), sec(1, 1, 1, 1), 1}, // 同じ値は、差がない側に数える
	} {
		if got := PValue(c.base, c.target); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("PValue(%v, %v) = %v, 期待は %v", c.base, c.target, got, c.want)
		}
	}
}

func TestMinRuns_最小の回数でも確定できる(t *testing.T) {
	round := Round{Base: Side{Times: times(ms*100, 1, 1.01, 1.02, 1.03)}, Target: Side{Times: times(ms*600, 1, 1.01, 1.02, 1.03)}}
	if len(round.Base.Times) != MinRuns {
		t.Fatal("MinRuns が変わった")
	}
	if v := rule.Confirm(round, round); v != Slow {
		t.Errorf("Confirm = %v, 期待は Slow", v)
	}
}

func TestSuspect(t *testing.T) {
	s := func(ts ...time.Duration) Side { return Side{Times: ts} }
	cut := Side{Times: times(rule.Timeout, 1), Cuts: 1}
	for name, c := range map[string]struct {
		round Round
		want  Verdict
	}{
		"6倍":           {Round{s(900 * ms), s(5600 * ms)}, Slow},
		"変化なし":         {Round{s(800 * ms), s(800 * ms)}, NotSlow},
		"速くなった":        {Round{s(800 * ms), s(100 * ms)}, NotSlow},
		"3倍だが差が2ミリ秒":   {Round{s(1 * ms), s(3 * ms)}, NotSlow},
		"外れ値1つでは疑わない":  {Round{s(100*ms, 101*ms, 102*ms), s(100*ms, 101*ms, 900*ms)}, NotSlow},
		"比較先だけ打ち切り":    {Round{s(900 * ms), cut}, Slow},
		"比較元だけ打ち切り":    {Round{cut, s(900 * ms)}, NotSlow},
		"両方打ち切り":       {Round{cut, cut}, Unknown},
		"比較元も打ち切りの寸前":  {Round{s(29 * time.Second), cut}, Unknown},
		"たまたま1回だけ打ち切り": {Round{s(100*ms, 101*ms, 102*ms), Side{Times: []time.Duration{100 * ms, 101 * ms, rule.Timeout}, Cuts: 1}}, NotSlow},
		"比較元が1回だけ打ち切り": {Round{Side{Times: []time.Duration{100 * ms, 101 * ms, rule.Timeout}, Cuts: 1}, s(600*ms, 601*ms, 602*ms)}, Slow},
	} {
		if got := rule.Suspect(c.round); got != c.want {
			t.Errorf("%s: Suspect = %v, 期待は %v", name, got, c.want)
		}
	}
}

func TestConfirm(t *testing.T) {
	same := Side{Times: times(100*ms, 1, 1.1, .9, 1.05, .95)}
	slow := Side{Times: times(600*ms, 1, 1.1, .9, 1.05, .95)}
	cut := Side{Times: times(rule.Timeout, 1), Cuts: 1}
	for name, c := range map[string]struct {
		first, second Round
		want          Verdict
	}{
		"2回とも遅い":       {Round{same, slow}, Round{same, slow}, Slow},
		"1回目だけ遅い":      {Round{same, slow}, Round{same, same}, NotSlow},
		"2回とも打ち切り":     {Round{same, cut}, Round{same, cut}, Slow},
		"1回目だけ打ち切り":    {Round{same, cut}, Round{same, same}, NotSlow},
		"打ち切り寸前で揺れている": {Round{same, cut}, Round{same, slow}, Slow},
		"2回目は両方打ち切り":   {Round{same, slow}, Round{cut, cut}, Unknown},
	} {
		if got := rule.Confirm(c.first, c.second); got != c.want {
			t.Errorf("%s: Confirm = %v, 期待は %v", name, got, c.want)
		}
	}
}

// 合格条件2を、さまざまな形のばらつきで確かめる。乱数の種は固定している。
func Test_ばらつきだけでは遅化と判定しない(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	logNormal := func(sigma float64) func() float64 {
		return func() float64 { return math.Exp(sigma * r.NormFloat64()) }
	}
	spike := func(p, factor float64) func() float64 {
		return func() float64 {
			f := 1 + .05*r.NormFloat64()
			if r.Float64() < p {
				f *= factor
			}
			return f
		}
	}
	const trials = 4000
	detect := func(noise func() float64, slowdown float64) float64 {
		side := func(k float64) Side {
			s := Side{}
			for range 5 {
				d := time.Duration(max(.05, noise()) * k * float64(500*ms))
				if d >= rule.Timeout {
					d = rule.Timeout
					s.Cuts++
				}
				s.Times = append(s.Times, d)
			}
			return s
		}
		n := 0
		for range trials {
			first := Round{side(1), side(slowdown)}
			if rule.Suspect(first) == Slow && rule.Confirm(first, Round{side(1), side(slowdown)}) == Slow {
				n++
			}
		}
		return float64(n) / trials
	}
	for name, c := range map[string]struct {
		noise     func() float64
		minDetect float64 // 6倍の遅化を見つけられる割合の下限
	}{
		"±5%":           {spike(0, 1), 1},
		"大きく揺れる":        {logNormal(.6), .9},
		"2割が5倍に跳ねる":     {spike(.2, 5), .85},
		"半分が3倍に跳ねる":     {spike(.5, 3), .95},
		"0.1〜1倍で一様に揺れる": {func() float64 { return .1 + .9*r.Float64() }, .9},
		"20回に1回は時間切れ":   {spike(.05, 1000), .85},
		"8回に1回は時間切れ":    {spike(.125, 1000), .6},
	} {
		if p := detect(c.noise, 1); p > .003 {
			t.Errorf("%s: 変化がないのに %.2f%% を遅化と判定した", name, p*100)
		}
		if p := detect(c.noise, 6); p < c.minDetect {
			t.Errorf("%s: 6倍の遅化を %.1f%% しか見つけられない", name, p*100)
		}
	}
}
