// Command slowwhen は、PostgreSQLのSELECT文が、どの値のときだけ遅くなるかを調べる。
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/peta-skr/slowwhen/internal/compare"
	"github.com/peta-skr/slowwhen/internal/judge"
	"github.com/peta-skr/slowwhen/internal/pg"
	"github.com/peta-skr/slowwhen/internal/report"
	"github.com/peta-skr/slowwhen/internal/sqlcheck"
)

// 終了コード
const (
	exitNotSlow = 0
	exitSlow    = 1
	exitError   = 2 // 使い方の誤り、実行できない、判定できない値がある
)

const usage = `PostgreSQLのSELECT文が、どの値のときだけ遅くなるかを調べる。

2つのDBを比べる:
  slowwhen --db 比較元 --target-db 比較先 --sql query.sql --param 区分=1,2,3,4

変更前後のSQLを比べる:
  slowwhen --db 接続先 --sql before.sql --target-sql after.sql --param 区分=1,2,3,4

SQLの中では、値の入る場所を $1, $2, ... と書く。
終了コード: 0=遅化なし 1=遅化あり 2=エラー、または判定できない値がある

`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // 2度目のCtrl-Cでは、後始末を待たずに終わる
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	code, err := execute(ctx, args, stdout, stderr)
	switch {
	case ctx.Err() != nil:
		fmt.Fprintln(stderr, "中断しました")
	case err != nil:
		fmt.Fprintln(stderr, "エラー:", err)
	}
	return code
}

type config struct {
	db, targetDB   string
	sql, targetSQL string
	cases          []compare.Case
	runs           int
	rule           judge.Rule
	slowOnly       bool
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	cfg, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitNotSlow, nil
	}
	if err != nil {
		return exitError, err
	}

	base, err := open(ctx, cfg.db, cfg.sql, cfg)
	if err != nil {
		return exitError, fmt.Errorf("比較元: %w", err)
	}
	defer base.Client.Close()
	target, err := open(ctx, cfg.targetDB, cfg.targetSQL, cfg)
	if err != nil {
		return exitError, fmt.Errorf("比較先: %w", err)
	}
	defer target.Client.Close()

	outs, err := compare.Run(ctx, base, target, cfg.cases, compare.Options{
		Rule:     cfg.rule,
		Runs:     cfg.runs,
		SameSQL:  cfg.sql == cfg.targetSQL,
		Progress: func(s string) { fmt.Fprintln(stderr, s) },
	})
	if err != nil {
		return exitError, err
	}
	if err := report.Write(stdout, outs, cfg.slowOnly); err != nil {
		return exitError, err
	}
	return exitCode(outs), nil
}

func exitCode(outs []compare.Outcome) int {
	code := exitNotSlow
	for _, o := range outs {
		switch {
		case o.Err != nil || o.Verdict == judge.Unknown:
			code = exitError
		case o.Verdict == judge.Slow:
			return exitSlow
		}
	}
	return code
}

// open は接続し、SQLを実行せずに確かめる。
func open(ctx context.Context, db, sql string, cfg *config) (*pg.Query, error) {
	client, err := pg.Connect(ctx, db, cfg.rule.Timeout)
	if err != nil {
		return nil, err
	}
	q := &pg.Query{Client: client, SQL: sql}
	if err := q.Check(ctx, cfg.cases[0].Args); err != nil {
		client.Close()
		return nil, err
	}
	return q, nil
}

func parseArgs(args []string, stderr io.Writer) (*config, error) {
	cfg := &config{}
	var sqlPath, targetPath, param, paramsFile string
	fs := flag.NewFlagSet("slowwhen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	fs.StringVar(&cfg.db, "db", "", "接続先。URLか key=value 形式。DBを比べるときは比較元")
	fs.StringVar(&cfg.targetDB, "target-db", "", "比較先の接続先")
	fs.StringVar(&sqlPath, "sql", "", "SQLファイル。SQLを比べるときは変更前")
	fs.StringVar(&targetPath, "target-sql", "", "変更後のSQLファイル")
	fs.StringVar(&param, "param", "", "$1 に入れる値の一覧。`名前=値,値,...`")
	fs.StringVar(&paramsFile, "params-file", "", "値の一覧のCSV。1行目が名前で、列の順に $1, $2, ... へ入れる")
	fs.IntVar(&cfg.runs, "runs", 5, fmt.Sprintf("値ごとに片側を測る回数(%d〜%d)。遅化の疑いがあれば、さらに同じ回数を測る", judge.MinRuns, judge.MaxRuns))
	fs.DurationVar(&cfg.rule.Timeout, "timeout", 30*time.Second, "SQLを1回の実行ごとに打ち切る時間")
	fs.Float64Var(&cfg.rule.MinRatio, "min-ratio", 1.5, "遅化とみなす最小の倍率")
	fs.DurationVar(&cfg.rule.MinDiff, "min-diff", 10*time.Millisecond, "遅化とみなす最小の差")
	fs.BoolVar(&cfg.slowOnly, "slow-only", false, "遅化しなかった値の行を省く")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, errors.New("引数を読めません。使い方は slowwhen -h")
	}

	switch {
	case fs.NArg() > 0:
		// 引数はパスワードかもしれないので表示しない
		return nil, fmt.Errorf("余分な引数が%d個あります。空白を含む値は引用符で囲んでください", fs.NArg())
	case cfg.db == "" || sqlPath == "":
		return nil, errors.New("--db と --sql を指定してください。使い方は slowwhen -h")
	case (cfg.targetDB == "") == (targetPath == ""):
		return nil, errors.New("比較先として --target-db か --target-sql のどちらか一方を指定してください")
	case (param == "") == (paramsFile == ""):
		return nil, errors.New("値の一覧として --param か --params-file のどちらか一方を指定してください")
	case cfg.runs < judge.MinRuns || cfg.runs > judge.MaxRuns:
		return nil, fmt.Errorf("--runs は%d〜%dで指定してください", judge.MinRuns, judge.MaxRuns)
	case cfg.rule.Timeout < time.Millisecond:
		return nil, errors.New("--timeout は1ms以上で指定してください")
	case !(cfg.rule.MinRatio >= 1): // NaNも断る
		return nil, errors.New("--min-ratio は1以上で指定してください")
	case cfg.rule.MinDiff < 0:
		return nil, errors.New("--min-diff は0以上で指定してください")
	}

	var err error
	if cfg.sql, err = readSQL(sqlPath); err != nil {
		return nil, err
	}
	if targetPath == "" { // 2つのDBで同じSQLを比べる
		cfg.targetSQL = cfg.sql
	} else { // 1つのDBで2つのSQLを比べる
		cfg.targetDB = cfg.db
		if cfg.targetSQL, err = readSQL(targetPath); err != nil {
			return nil, err
		}
	}
	return cfg, cfg.setCases(param, paramsFile)
}

func readSQL(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sql, err := sqlcheck.Select(string(b))
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return sql, nil
}

func (cfg *config) setCases(param, paramsFile string) (err error) {
	if param != "" {
		cfg.cases, err = casesFromFlag(param)
		return err
	}
	f, err := os.Open(paramsFile)
	if err != nil {
		return err
	}
	defer f.Close()
	if cfg.cases, err = casesFromCSV(f); err != nil {
		return fmt.Errorf("%s: %w", paramsFile, err)
	}
	return nil
}

// casesFromFlag は「区分=1,2,3」を読む。値の区切りはCSVと同じで、カンマを含む値は "..." で囲む。
func casesFromFlag(s string) ([]compare.Case, error) {
	name, list, ok := strings.Cut(s, "=")
	if !ok || name == "" || list == "" {
		return nil, errors.New("--param は 名前=値,値,... の形で指定してください")
	}
	records, err := csv.NewReader(strings.NewReader(list)).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("--param の値を読めません: %w", err)
	}
	if len(records) != 1 {
		return nil, errors.New("--param の値は改行ではなくカンマで区切ってください")
	}
	var cases []compare.Case
	for _, v := range records[0] {
		cases = append(cases, newCase([]string{name}, []string{v}))
	}
	return cases, nil
}

func casesFromCSV(r io.Reader) ([]compare.Case, error) {
	records, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSVを読めません: %w", err)
	}
	if len(records) < 2 {
		return nil, errors.New("CSVには、1行目に名前、2行目以降に値が必要です")
	}
	names := records[0]
	names[0] = strings.TrimPrefix(names[0], "\ufeff") // Excelが付ける印
	var cases []compare.Case
	for _, rec := range records[1:] {
		cases = append(cases, newCase(names, rec))
	}
	return cases, nil
}

// newCase は値を文字列のまま渡す。型はPostgreSQLがSQLから決める。\N はNULLを表す。
func newCase(names, values []string) compare.Case {
	var c compare.Case
	var labels []string
	for i, v := range values {
		labels = append(labels, names[i]+"="+v)
		if v == `\N` {
			c.Args = append(c.Args, nil)
		} else {
			c.Args = append(c.Args, []byte(v))
		}
	}
	c.Label = strings.Join(labels, ",")
	return c
}
