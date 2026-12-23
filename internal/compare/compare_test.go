package compare

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peta-skr/slowwhen/internal/judge"
	"github.com/peta-skr/slowwhen/internal/pg"
	"github.com/peta-skr/slowwhen/internal/plan"
)

const ms = time.Millisecond

// fake は、値と何回目かで決まる時間を返す。負の時間は時間切れを表す。
type fake struct {
	name  string
	log   *[]string
	calls map[string]int
	time  func(value string, call int) (time.Duration, error)
}

func (q *fake) Run(_ context.Context, args [][]byte) (time.Duration, int64, error) {
	v := string(args[0])
	*q.log = append(*q.log, q.name+v)
	q.calls[v]++
	d, err := q.time(v, q.calls[v])
	if d < 0 {
		return 0, 0, pg.ErrTimeout
	}
	return d, 1, err
}

func (q *fake) Explain(_ context.Context, args [][]byte, analyze bool) (*plan.Node, error) {
	s := q.name + string(args[0]) + "の計画"
	if analyze {
		s += "(実測)"
	}
	*q.log = append(*q.log, s)
	return &plan.Node{Type: "Result"}, nil
}

func runFake(t *testing.T, values string, base, target func(string, int) (time.Duration, error)) ([]Outcome, []string, error) {
	t.Helper()
	var log []string
	var cases []Case
	for _, v := range strings.Split(values, "") {
		cases = append(cases, Case{Label: v, Args: [][]byte{[]byte(v)}})
	}
	outs, err := Run(t.Context(),
		&fake{"元", &log, map[string]int{}, base}, &fake{"先", &log, map[string]int{}, target}, cases,
		Options{Rule: judge.Rule{MinRatio: 1.5, MinDiff: 10 * ms, Timeout: time.Second}, Runs: 5, Progress: func(string) {}})
	return outs, log, err
}

func steady(d time.Duration) func(string, int) (time.Duration, error) {
	return func(string, int) (time.Duration, error) { return d, nil }
}

func TestRun_値を順に回り_測る順番を入れ替え_疑わしい値だけ測り直す(t *testing.T) {
	outs, log, err := runFake(t, "12", steady(100*ms), func(v string, _ int) (time.Duration, error) {
		if v == "2" {
			return 600 * ms, nil
		}
		return 100 * ms, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if outs[0].Verdict != judge.NotSlow || outs[1].Verdict != judge.Slow || outs[1].Target != 600*ms {
		t.Errorf("結果 = %+v", outs)
	}
	want := "元1 先1 元2 先2 " + // 準備
		"先1 元1 先2 元2 元1 先1 元2 先2 先1 元1 先2 元2 元1 先1 元2 先2 先1 元1 先2 元2 " +
		"元2 先2 先2 元2 元2 先2 先2 元2 元2 先2 先2 元2 " + // 2だけ測り直す
		"元2の計画(実測) 先2の計画(実測)"
	if got := strings.Join(log, " "); got != want {
		t.Errorf("実行順 = %s\n期待   = %s", got, want)
	}
}

func TestRun_準備の1回は結果に入れない(t *testing.T) {
	outs, _, err := runFake(t, "1", steady(100*ms), func(_ string, call int) (time.Duration, error) {
		if call == 1 {
			return -1, nil // キャッシュが冷えていて時間切れ
		}
		return 100 * ms, nil
	})
	if err != nil || outs[0].Verdict != judge.NotSlow || outs[0].TargetCut {
		t.Errorf("結果 = %+v, %v", outs, err)
	}
}

func TestRun_打ち切った側はくり返さない(t *testing.T) {
	outs, log, err := runFake(t, "1", steady(100*ms), steady(-1))
	if err != nil || outs[0].Verdict != judge.Slow || !outs[0].TargetCut || outs[0].Base != 100*ms {
		t.Fatalf("結果 = %+v, %v", outs, err)
	}
	n := 0
	for _, l := range log {
		if l == "先1" {
			n++
		}
	}
	if n != 3 { // 準備、1回目の計測、測り直し
		t.Errorf("時間切れを%d回待った。期待は3回", n)
	}
	if last := log[len(log)-1]; last != "先1の計画" {
		t.Errorf("打ち切った側の計画を実行して取ろうとした: %s", last)
	}
}

func TestRun_再現しなければ遅化としない(t *testing.T) {
	outs, _, err := runFake(t, "1", steady(100*ms), func(_ string, call int) (time.Duration, error) {
		if call <= 6 { // 準備と1ラウンド目
			return 600 * ms, nil
		}
		return 100 * ms, nil
	})
	if err != nil || outs[0].Verdict != judge.NotSlow || !outs[0].Vanished {
		t.Errorf("結果 = %+v, %v", outs, err)
	}
}

func TestRun_値ごとのエラーは続け_致命的なエラーは止める(t *testing.T) {
	bad := errors.New("ゼロ除算")
	target := func(err error) func(string, int) (time.Duration, error) {
		return func(v string, _ int) (time.Duration, error) {
			if v == "1" {
				return 0, err
			}
			return 100 * ms, nil
		}
	}
	outs, _, err := runFake(t, "12", steady(100*ms), target(bad))
	if err != nil || !errors.Is(outs[0].Err, bad) || outs[1].Err != nil {
		t.Errorf("結果 = %+v, %v", outs, err)
	}
	if _, log, err := runFake(t, "12", steady(100*ms), target(&pg.FatalError{Err: bad})); !errors.Is(err, bad) || !reflect.DeepEqual(log, []string{"元1", "先1"}) {
		t.Errorf("止まらなかった: %v %v", log, err)
	}
}

// 1度の時間切れだけで測るのをやめると、変化のないSQLを遅化と間違えたり、本当の遅化を見逃したりする。
func TestRun_たまたまの時間切れでは測るのをやめない(t *testing.T) {
	stall := func(d time.Duration, at ...int) func(string, int) (time.Duration, error) {
		return func(_ string, call int) (time.Duration, error) {
			if slices.Contains(at, call) {
				return -1, nil
			}
			return d, nil
		}
	}
	outs, _, err := runFake(t, "1", steady(100*ms), stall(100*ms, 2, 8))
	if err != nil || outs[0].Verdict != judge.NotSlow || outs[0].TargetCut || outs[0].Target != 100*ms {
		t.Errorf("比較先がたまに止まる: %+v, %v", outs, err)
	}
	outs, log, err := runFake(t, "1", stall(100*ms, 3), stall(600*ms, 4))
	if err != nil || outs[0].Verdict != judge.Slow || outs[0].BaseCut || outs[0].Target != 600*ms {
		t.Errorf("両側がたまに止まる: %+v, %v", outs, err)
	}
	if last := log[len(log)-1]; last != "先1の計画(実測)" {
		t.Errorf("終わるSQLなのに、計画の実測を取らなかった: %s", last)
	}
}

func TestRun_両側とも終わらなければ判定できないとする(t *testing.T) {
	outs, log, err := runFake(t, "1", steady(-1), steady(-1))
	if err != nil || outs[0].Verdict != judge.Unknown || len(log) != 4 {
		t.Errorf("結果 = %+v, %v, %v", outs, log, err)
	}
}

func TestRun_2回とも遅いのに確定できなければ_消えたとは言わない(t *testing.T) {
	seq := func(ds ...time.Duration) func(string, int) (time.Duration, error) {
		return func(_ string, call int) (time.Duration, error) { return ds[(call-1)%6] * ms, nil }
	}
	outs, _, err := runFake(t, "1", seq(0, 300, 400, 500, 900, 950), seq(0, 350, 600, 800, 920, 960))
	if err != nil || outs[0].Verdict != judge.NotSlow || !outs[0].Unconfirmed || outs[0].Vanished {
		t.Errorf("結果 = %+v, %v", outs, err)
	}
}
