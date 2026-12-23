// Package compare は、値ごとに比較元と比較先を交互に測り、遅くなった値と原因の候補を求める。
package compare

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/peta-skr/slowwhen/internal/judge"
	"github.com/peta-skr/slowwhen/internal/pg"
	"github.com/peta-skr/slowwhen/internal/plan"
)

// Query は、値を渡して実行できるSELECT文。*pg.Query が満たす。
type Query interface {
	// Run は実行時間と行数を返す。時間切れなら pg.ErrTimeout を返す。
	Run(ctx context.Context, args [][]byte) (time.Duration, int64, error)
	Explain(ctx context.Context, args [][]byte, analyze bool) (*plan.Node, error)
}

// Case は、パラメータに入れる値の1組。
type Case struct {
	Label string // 例: 区分=4
	Args  [][]byte
}

// Options は計測のしかた。
type Options struct {
	Rule     judge.Rule
	Runs     int  // 1ラウンドで片側を測る回数
	SameSQL  bool // 両者が同じSQL(2つのDBの比較)
	Progress func(string)
}

// Outcome は、値1組の結果。
type Outcome struct {
	Label   string
	Verdict judge.Verdict
	Err     error // この値では実行できなかった

	Base, Target       time.Duration // 代表的な実行時間。Cutなら上限の時間で、実際はそれ以上かかる
	BaseCut, TargetCut bool
	BaseRows           int64
	TargetRows         int64
	Vanished           bool // 1回目は遅かったが、測り直すと再現しなかった
	Unconfirmed        bool // 2回とも遅かったが、ばらつきが大きく確定できない
	RetestCut          bool // 測り直しで比較元が打ち切りになり、比べられなかった

	// 以下は Verdict が Slow のときだけ入る
	Causes    []plan.Cause
	Changes   []string
	NoActuals bool  // 比較先を最後まで実行できず、行数の実測がない
	PlanErr   error // 実行計画を取れなかった
}

// Run は全部の値を測って判定する。
// エラーを返すのは、続けられないとき(接続断や書き込みの検出など)だけ。
func Run(ctx context.Context, base, target Query, cases []Case, opt Options) ([]Outcome, error) {
	ms := make([]*measurement, len(cases))
	for i, c := range cases {
		ms[i] = &measurement{Case: c}
	}
	m := measurer{base: base, target: target, opt: opt}

	if err := m.round(ctx, ms, "計測"); err != nil {
		return nil, err
	}
	var suspects []*measurement
	for _, c := range ms {
		if c.err == nil {
			c.verdict = opt.Rule.Suspect(c.rounds[0])
			if c.verdict == judge.Slow {
				suspects = append(suspects, c)
			}
		}
	}
	if len(suspects) > 0 {
		if err := m.round(ctx, suspects, fmt.Sprintf("遅化の疑い%d件を再計測", len(suspects))); err != nil {
			return nil, err
		}
	}
	for _, c := range suspects {
		if c.err == nil {
			c.verdict = opt.Rule.Confirm(c.rounds[0], c.rounds[1])
		}
	}

	outs := make([]Outcome, len(ms))
	for i, c := range ms {
		outs[i] = c.outcome(opt.Rule)
		if c.err != nil || c.verdict != judge.Slow {
			continue
		}
		opt.Progress(c.Label + " の実行計画を取得")
		if err := m.explain(ctx, c, &outs[i]); err != nil {
			return nil, err
		}
	}
	return outs, nil
}

type measurement struct {
	Case
	rounds       []judge.Round
	base, target track
	verdict      judge.Verdict
	err          error
}

// track は、測りながら片側について覚えておくこと。
type track struct {
	rows     int64
	finished bool // いまのラウンドで、準備も含めて一度でも時間内に終わった
}

func (c *measurement) outcome(rule judge.Rule) Outcome {
	o := Outcome{Label: c.Label, Err: c.err, Verdict: c.verdict, BaseRows: c.base.rows, TargetRows: c.target.rows}
	if c.err != nil {
		return o
	}
	var base, target []time.Duration
	for _, r := range c.rounds {
		base, target = append(base, r.Base...), append(target, r.Target...)
	}
	o.Base, o.BaseCut = rule.Typical(base)
	o.Target, o.TargetCut = rule.Typical(target)
	if len(c.rounds) == 2 {
		switch again := c.rounds[1]; c.verdict {
		case judge.NotSlow:
			o.Unconfirmed = rule.Suspect(again) == judge.Slow
			o.Vanished = !o.Unconfirmed
		case judge.Unknown:
			_, o.RetestCut = rule.Typical(again.Base)
		}
	}
	return o
}

type measurer struct {
	base, target Query
	opt          Options
}

// round は、全部の値を1周するのを Runs 回くり返す。
// 値ごとに続けて測らないのは、一時的な負荷が特定の値だけに重なるのを避けるため。
func (m *measurer) round(ctx context.Context, cs []*measurement, title string) error {
	for _, c := range cs {
		c.rounds = append(c.rounds, judge.Round{})
		c.base.finished, c.target.finished = false, false
	}
	for i := range m.opt.Runs + 1 { // 最初の1周はキャッシュを温めるためで、結果は使わない
		if i == 0 {
			m.opt.Progress(title + ": 準備")
		} else {
			m.opt.Progress(fmt.Sprintf("%s: %d/%d回目", title, i, m.opt.Runs))
		}
		for _, c := range cs {
			if err := m.pair(ctx, c, i); err != nil {
				return err
			}
		}
	}
	return nil
}

// pair は、1つの値で両側を1回ずつ測る。先に測る側は毎回入れ替える。
func (m *measurer) pair(ctx context.Context, c *measurement, i int) error {
	if c.err != nil {
		return nil
	}
	r := &c.rounds[len(c.rounds)-1]
	sides := []struct {
		name  string
		q     Query
		times *[]time.Duration
		track *track
	}{
		{"比較元", m.base, &r.Base, &c.base},
		{"比較先", m.target, &r.Target, &c.target},
	}
	if i%2 == 1 {
		slices.Reverse(sides)
	}
	for _, s := range sides {
		switch {
		case i >= 2 && !s.track.finished:
			// 準備と1回目が続けて時間切れになった。残りも終わらないものとして数え、待たない。
			// 1度だけなら、ロックなどでたまたま待たされたのかもしれないので測り続ける。
			*s.times = append(*s.times, m.opt.Rule.Timeout)
			continue
		case i >= 2 && !c.base.finished:
			continue // 比較元が終わらないなら遅化とは言えないので、比較先はもう測らない
		}
		elapsed, rows, err := s.q.Run(ctx, c.Args)
		var fatal *pg.FatalError
		switch {
		case errors.As(err, &fatal):
			return fmt.Errorf("%s: %s: %w", s.name, c.Label, err)
		case errors.Is(err, pg.ErrTimeout):
			elapsed = m.opt.Rule.Timeout
		case err != nil:
			c.err = fmt.Errorf("%s: %w", s.name, err)
			return nil
		default:
			s.track.finished = true
			s.track.rows = rows
		}
		if i > 0 {
			*s.times = append(*s.times, elapsed)
		}
	}
	return nil
}

// explain は、遅化した値の実行計画を両側で取り、原因の候補を求める。
func (m *measurer) explain(ctx context.Context, c *measurement, o *Outcome) error {
	get := func(q Query, t track) (*plan.Node, error) {
		if t.finished {
			p, err := q.Explain(ctx, c.Args, true)
			if !errors.Is(err, pg.ErrTimeout) {
				return p, err
			}
		}
		return q.Explain(ctx, c.Args, false) // 実行しきれないので、見積りだけを取る
	}
	base, err := get(m.base, c.base)
	var target *plan.Node
	if err == nil {
		target, err = get(m.target, c.target)
	}
	var fatal *pg.FatalError
	if errors.As(err, &fatal) {
		return fmt.Errorf("%s: %w", c.Label, err)
	}
	if err != nil {
		o.PlanErr = err
		return nil
	}
	o.NoActuals = !target.Measured()
	o.Causes = plan.Causes(base, target, m.opt.SameSQL)
	o.Changes = plan.Changes(base, target)
	return nil
}
