package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peta-skr/slowwhen/internal/compare"
	"github.com/peta-skr/slowwhen/internal/judge"
)

func Test_値の一覧を読む(t *testing.T) {
	format := func(cs []compare.Case) string {
		var ss []string
		for _, c := range cs {
			s := c.Label + ":"
			for _, a := range c.Args {
				if a == nil {
					s += "[NULL]"
				} else {
					s += "[" + string(a) + "]"
				}
			}
			ss = append(ss, s)
		}
		return strings.Join(ss, " ")
	}
	for in, want := range map[string]string{
		"区分=1,2":             "区分=1:[1] 区分=2:[2]",
		`区分="{1,4}",{2}`:     "区分={1,4}:[{1,4}] 区分={2}:[{2}]",
		"式=a=b":              "式=a=b:[a=b]",
		`区分=\N,`:             `区分=\N:[NULL] 区分=:[]`,
		"日付=2024-01-01 0:00": "日付=2024-01-01 0:00:[2024-01-01 0:00]",
	} {
		if got, err := casesFromFlag(in); err != nil || format(got) != want {
			t.Errorf("--param %s = %s, %v; 期待は %s", in, format(got), err, want)
		}
	}
	got, err := casesFromCSV(strings.NewReader("\ufeff区分,月\r\n4,12\r\n\"{1,4}\",\\N\r\n"))
	if want := `区分=4,月=12:[4][12] 区分={1,4},月=\N:[{1,4}][NULL]`; err != nil || format(got) != want {
		t.Errorf("CSV = %s, %v; 期待は %s", format(got), err, want)
	}
	for _, in := range []string{"", "区分\n", "区分,月\n1\n"} {
		if _, err := casesFromCSV(strings.NewReader(in)); err == nil {
			t.Errorf("CSV %q を受け付けた", in)
		}
	}
}

func Test_引数の誤りは接続する前に断る(t *testing.T) {
	sql := filepath.Join(t.TempDir(), "q.sql")
	if err := os.WriteFile(sql, []byte("SELECT $1::int"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok := []string{"--db", "host=/nonexistent", "--sql", sql, "--target-sql", sql, "--param", "n=1"}
	for want, args := range map[string][]string{
		"--db と --sql":      {"--sql", sql},
		"どちらか一方":            append([]string{"--target-db", "x"}, ok...),
		"--param か":         ok[:6],
		"余分な引数":             append(ok[:8:8], "余り"),
		"--runs は":          append([]string{"--runs", "3"}, ok...),
		"--timeout は":       append([]string{"--timeout", "0s"}, ok...),
		"--min-ratio は":     append([]string{"--min-ratio", "NaN"}, ok...),
		"名前=値":              append(ok[:6:6], "--param", "1,2"),
		"改行ではなく":            append(ok[:6:6], "--param", "n=1\n2"),
		"使い方は slowwhen -h":  {"--unknown"},
		"no such file":      append([]string{"--db", "x", "--sql", "ない.sql"}, ok[4:]...),
		"failed to connect": ok,
	} {
		var out, errOut bytes.Buffer
		if code := run(t.Context(), args, &out, &errOut); code != exitError || !strings.Contains(errOut.String(), want) {
			t.Errorf("%v\n終了コード %d, %s\n期待は %q", args, code, errOut.String(), want)
		}
	}
}

func Test_エラーにパスワードを出さない(t *testing.T) {
	sql := filepath.Join(t.TempDir(), "q.sql")
	if err := os.WriteFile(sql, []byte("SELECT $1::int"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, db := range [][]string{
		{"postgres://app:s3cret/x@db.invalid/demo"},
		{"postgres://app:pa@s3cret@db.invalid/demo"},
		{"postgres://app:s3cret%zz@db.invalid/demo"},
		{"postgres://app:s3cret@db.invalid:port/demo"},
		{"postgres://app:s3cret@db.invalid/demo?sslmode=bad"},
		{"postgresql+psycopg://app:s3cret@db.invalid/demo?sslmode=require"},
		{"host=db.invalid port=x password=s3cret"},
		{"host=db.invalid", "password=s3cret"}, // 引用符で囲み忘れた
	} {
		args := append([]string{"--sql", sql, "--target-sql", sql, "--param", "n=1", "--db"}, db...)
		var out, errOut bytes.Buffer
		if code := run(t.Context(), args, &out, &errOut); code != exitError || strings.Contains(errOut.String(), "s3cret") {
			t.Errorf("%s: 終了コード %d, %s", db, code, errOut.String())
		}
	}
}

func Test_接続先の前後の空白は無視する(t *testing.T) {
	sql := filepath.Join(t.TempDir(), "q.sql")
	if err := os.WriteFile(sql, []byte("SELECT $1::int"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	run(t.Context(), []string{"--db", "\n postgres://app@db.invalid/demo?sslmode=require\n", "--sql", sql, "--target-sql", sql, "--param", "n=1"}, &out, &errOut)
	if !strings.Contains(errOut.String(), "db.invalid") {
		t.Errorf("指定したホストにつなごうとしていない: %s", errOut.String())
	}
}

func Test_終了コード(t *testing.T) {
	slow := compare.Outcome{Verdict: judge.Slow}
	unknown := compare.Outcome{Verdict: judge.Unknown}
	for _, c := range []struct {
		outs []compare.Outcome
		want int
	}{
		{[]compare.Outcome{{}, {}}, exitNotSlow},
		{[]compare.Outcome{{}, slow, unknown}, exitSlow},
		{[]compare.Outcome{unknown, slow}, exitSlow},
		{[]compare.Outcome{unknown, {}}, exitError},
		{[]compare.Outcome{{Err: os.ErrInvalid}}, exitError},
	} {
		if got := exitCode(c.outs); got != c.want {
			t.Errorf("exitCode(%+v) = %d, 期待は %d", c.outs, got, c.want)
		}
	}
}
