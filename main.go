// Command slowwhen は、PostgreSQLのSELECT文を値ごとに実行し、比較元と比較先の時間を並べる。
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

	"github.com/peta-skr/slowwhen/internal/pg"
	"github.com/peta-skr/slowwhen/internal/sqlcheck"
)

// 終了コード
const (
	exitOK    = 0
	exitError = 2 // 使い方の誤り、実行できない値がある
)

const usage = `PostgreSQLのSELECT文を値ごとに実行し、比較元と比較先の時間を並べる。

2つのDBを比べる:
  slowwhen --db 比較元 --target-db 比較先 --sql query.sql --param 区分=1,2,3,4

変更前後のSQLを比べる:
  slowwhen --db 接続先 --sql before.sql --target-sql after.sql --param 区分=1,2,3,4

SQLの中では、値の入る場所を $1 と書く。
終了コード: 0=すべての値を試した(打ち切りを含む) 2=エラー、または実行できない値がある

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
	cases          []testCase
	timeout        time.Duration
}

// testCase は、パラメータに入れる値の1組。
type testCase struct {
	label string // 例: 区分=4
	args  [][]byte
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	cfg, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK, nil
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

	code := exitOK
	for _, c := range cfg.cases {
		times, err := measure(ctx, base, target, c.args)
		var fatal *pg.FatalError
		if errors.As(err, &fatal) {
			return exitError, fmt.Errorf("%s: %w", c.label, err)
		}
		if err != nil { // この値だけのエラー。残りの値は続ける
			times = "実行エラー: " + err.Error()
			code = exitError
		}
		fmt.Fprintf(stdout, "%s  %s\n", c.label, times)
	}
	return code, nil
}

// measure は両側で1回ずつ実行し、「0.123秒 → 0.456秒」の形で返す。
func measure(ctx context.Context, base, target *pg.Query, args [][]byte) (string, error) {
	var times []string
	for _, side := range []struct {
		name string
		q    *pg.Query
	}{{"比較元", base}, {"比較先", target}} {
		elapsed, err := side.q.Run(ctx, args)
		switch {
		case errors.Is(err, pg.ErrTimeout):
			times = append(times, "打ち切り")
		case err != nil:
			return "", fmt.Errorf("%s: %w", side.name, err)
		default:
			times = append(times, fmt.Sprintf("%.3f秒", elapsed.Seconds()))
		}
	}
	return strings.Join(times, " → "), nil
}

// open は接続し、SQLを実行せずに確かめる。
func open(ctx context.Context, db, sql string, cfg *config) (*pg.Query, error) {
	client, err := pg.Connect(ctx, db, cfg.timeout)
	if err != nil {
		return nil, err
	}
	q := &pg.Query{Client: client, SQL: sql}
	if err := q.Check(ctx, cfg.cases[0].args); err != nil {
		client.Close()
		return nil, err
	}
	return q, nil
}

func parseArgs(args []string, stderr io.Writer) (*config, error) {
	cfg := &config{}
	var sqlPath, targetPath, param string
	fs := flag.NewFlagSet("slowwhen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	fs.StringVar(&cfg.db, "db", "", "接続先。URLか key=value 形式。DBを比べるときは比較元")
	fs.StringVar(&cfg.targetDB, "target-db", "", "比較先の接続先")
	fs.StringVar(&sqlPath, "sql", "", "SQLファイル。SQLを比べるときは変更前")
	fs.StringVar(&targetPath, "target-sql", "", "変更後のSQLファイル")
	fs.StringVar(&param, "param", "", "$1 に入れる値の一覧。`名前=値,値,...`")
	fs.DurationVar(&cfg.timeout, "timeout", 30*time.Second, "SQLを1回の実行ごとに打ち切る時間")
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
	case param == "":
		return nil, errors.New("値の一覧として --param を指定してください")
	case cfg.timeout < time.Millisecond:
		return nil, errors.New("--timeout は1ms以上で指定してください")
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
	cfg.cases, err = casesFromFlag(param)
	return cfg, err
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

// casesFromFlag は「区分=1,2,3」を読む。値の区切りはCSVと同じで、カンマを含む値は "..." で囲む。
func casesFromFlag(s string) ([]testCase, error) {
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
	var cases []testCase
	for _, v := range records[0] {
		cases = append(cases, newCase(name, v))
	}
	return cases, nil
}

// newCase は値を文字列のまま渡す。型はPostgreSQLがSQLから決める。\N はNULLを表す。
func newCase(name, value string) testCase {
	c := testCase{label: name + "=" + value, args: [][]byte{[]byte(value)}}
	if value == `\N` {
		c.args[0] = nil
	}
	return c
}
