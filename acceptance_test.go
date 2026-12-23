package main

// 依頼の合格条件を、そのままテストにしたもの。
// CLIの引数と出力だけを見て、内部の作りには依存しない。
//
//	docker compose run --rm test
//
// 合格条件6(コマンド1つでデモ)は demo/check.sh で確かめる。

import (
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	beforeSQL = "demo/queries/before.sql"
	afterSQL  = "demo/queries/after.sql"
)

// testDBs はデモと同じデータを持つ2つのDBを返す。targetは統計が古い。
func testDBs(t *testing.T) (base, target string) {
	t.Helper()
	base, target = os.Getenv("SLOWWHEN_TEST_BASE_DB"), os.Getenv("SLOWWHEN_TEST_TARGET_DB")
	if base == "" || target == "" {
		t.Skip("DBがないので省略。docker compose run --rm test で実行できる")
	}
	return base, target
}

type result struct {
	code           int
	stdout, stderr string
}

func slowwhen(t *testing.T, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out, errOut bytes.Buffer
	code := run(ctx, args, &out, &errOut)
	t.Logf("slowwhen %s\n終了コード %d\n%s%s", strings.Join(args, " "), code, out.String(), errOut.String())
	return result{code, out.String(), errOut.String()}
}

func sqlFile(t *testing.T, sql string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "query.sql")
	if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// queryDB はテストの準備と確認のために、CLIを通さずDBへ直接つなぐ。
func queryDB(t *testing.T, db, sql string) string {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var v *string
	if err := conn.QueryRow(context.Background(), sql).Scan(&v); err != nil && err != pgx.ErrNoRows {
		t.Fatalf("%s: %v", sql, err)
	}
	if v == nil {
		return ""
	}
	return *v
}

var slowLine = regexp.MustCompile(`(?m)^(\S+).*← 遅化`)

// slowLabels は「← 遅化」と報告された値を返す。
func slowLabels(out string) []string {
	var labels []string
	for _, m := range slowLine.FindAllStringSubmatch(out, -1) {
		labels = append(labels, m[1])
	}
	return labels
}

func wantOnlySlow(t *testing.T, r result, want string) {
	t.Helper()
	if got := slowLabels(r.stdout); len(got) != 1 || got[0] != want {
		t.Errorf("遅化と報告された値 = %v, 期待は %s だけ", got, want)
	}
	if r.code != 1 {
		t.Errorf("終了コード = %d, 期待は 1(遅化あり)", r.code)
	}
}

func wantContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("出力に %q がない", w)
		}
	}
}

// 合格条件1: 特定の値だけ遅くなる例で、その値だけを報告する
// 合格条件3: 見積りが大きく外れた箇所を示す
func Test_特定の値だけ遅い_変更前後のSQL(t *testing.T) {
	base, _ := testDBs(t)
	r := slowwhen(t, "--db", base, "--sql", beforeSQL, "--target-sql", afterSQL, "--param", "区分=1,2,3,4,5")
	wantOnlySlow(t, r, "区分=4")
	wantContains(t, r.stdout, "原因候補: 顧客と注文の結合", "実際 48,000行")
}

func Test_特定の値だけ遅い_2つのDB(t *testing.T) {
	base, target := testDBs(t)
	r := slowwhen(t, "--db", base, "--target-db", target, "--sql", beforeSQL, "--param", "区分=1,2,3,4,5")
	wantOnlySlow(t, r, "区分=4")
	wantContains(t, r.stdout, "原因候補: 注文の読み取り", "見積り 1行 / 実際 48,000行")
}

// 合格条件2: 変化がないSQLを、実行時間のばらつきだけで遅化と判定しない
func Test_変化がなければ遅化と判定しない(t *testing.T) {
	base, _ := testDBs(t)
	same := sqlFile(t, "-- 注釈だけの変更\n"+readFile(t, beforeSQL))
	// 実行時間が 0〜40ミリ秒 の間でランダムに揺れるSQL。中央値だけなら簡単に1.5倍を超える。
	noisy := sqlFile(t, "SELECT pg_sleep(random() * 0.04), $1::int")
	noisy2 := sqlFile(t, "SELECT pg_sleep(random() * 0.04), $1::int -- 注釈だけの変更")
	for name, args := range map[string][]string{
		"同じ内容のSQL":    {"--db", base, "--sql", beforeSQL, "--target-sql", same, "--param", "区分=1,2,3,4,5"},
		"ばらつきの大きいSQL": {"--db", base, "--sql", noisy, "--target-sql", noisy2, "--param", "値=1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20"},
	} {
		t.Run(name, func(t *testing.T) {
			r := slowwhen(t, args...)
			if got := slowLabels(r.stdout); len(got) != 0 {
				t.Errorf("変化がないのに遅化と報告した: %v", got)
			}
			if r.code != 0 {
				t.Errorf("終了コード = %d, 期待は 0(遅化なし)", r.code)
			}
		})
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 合格条件4: SELECTだけを受け付け、読み取り専用で実行する
func Test_SELECT以外は受け付けない(t *testing.T) {
	base, _ := testDBs(t)
	queryDB(t, base, `CREATE TABLE IF NOT EXISTS 書き込み検知 (n int)`)
	queryDB(t, base, `CREATE OR REPLACE FUNCTION 書き込む() RETURNS int LANGUAGE sql VOLATILE
		AS 'INSERT INTO 書き込み検知 VALUES (1) RETURNING n'`)
	t.Cleanup(func() {
		queryDB(t, base, `DROP FUNCTION 書き込む()`)
		queryDB(t, base, `DROP TABLE 書き込み検知`)
	})

	for name, sql := range map[string]string{
		"INSERT":          `INSERT INTO 書き込み検知 VALUES ($1::int)`,
		"UPDATE":          `UPDATE 書き込み検知 SET n = $1::int`,
		"DELETE":          `DELETE FROM 書き込み検知 WHERE n = $1::int`,
		"TRUNCATE":        `TRUNCATE 書き込み検知`,
		"EXPLAIN ANALYZE": `EXPLAIN ANALYZE INSERT INTO 書き込み検知 VALUES ($1::int)`,
		"複文":              `SELECT $1::int; INSERT INTO 書き込み検知 VALUES (1)`,
		"COMMITで抜ける":      `SELECT $1::int; COMMIT; INSERT INTO 書き込み検知 VALUES (1)`,
		"WITHの中のINSERT":   `WITH x AS (INSERT INTO 書き込み検知 VALUES ($1::int) RETURNING n) SELECT * FROM x`,
		"SELECT INTO":     `SELECT $1::int AS n INTO 新しい表`,
		"FOR UPDATE":      `SELECT * FROM 書き込み検知 WHERE n = $1::int FOR UPDATE`,
		"書き込む関数":          `SELECT 書き込む() + $1::int`,
	} {
		t.Run(name, func(t *testing.T) {
			ok := sqlFile(t, "SELECT $1::int")
			bad := sqlFile(t, sql)
			// 比較元と比較先のどちらに置いても拒否する
			for _, args := range [][]string{
				{"--db", base, "--sql", bad, "--target-sql", ok, "--param", "n=1"},
				{"--db", base, "--sql", ok, "--target-sql", bad, "--param", "n=1"},
			} {
				r := slowwhen(t, args...)
				if r.code != 2 {
					t.Errorf("終了コード = %d, 期待は 2(エラー)", r.code)
				}
				if !strings.Contains(r.stderr, "SELECT") && !strings.Contains(r.stderr, "読み取り専用") {
					t.Error("拒否した理由が標準エラーに出ていない")
				}
			}
		})
	}
	if n := queryDB(t, base, `SELECT count(*)::text FROM 書き込み検知`); n != "0" {
		t.Errorf("DBに %s 行書き込まれた", n)
	}
	if n := queryDB(t, base, `SELECT count(*)::text FROM pg_class WHERE relname = '新しい表'`); n != "0" {
		t.Error("SELECT INTO で表が作られた")
	}
}

// 合格条件5: 時間がかかりすぎるSQLは途中で打ち切る
func Test_時間がかかりすぎるSQLは打ち切る(t *testing.T) {
	base, _ := testDBs(t)
	fast := sqlFile(t, "SELECT pg_sleep(0), $1::int")
	stuck := sqlFile(t, "SELECT pg_sleep(CASE WHEN $1::int = 4 THEN 600 ELSE 0 END) /* 打ち切りテスト */")
	start := time.Now()
	r := slowwhen(t, "--db", base, "--sql", fast, "--target-sql", stuck, "--param", "区分=3,4", "--timeout", "1s")
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("全体で %s かかった", d)
	}
	wantOnlySlow(t, r, "区分=4")
	wantContains(t, r.stdout, "打ち切り")
	wantNotRunning(t, base, "打ち切りテスト")
}

func wantNotRunning(t *testing.T, db, comment string) {
	t.Helper()
	if n := running(t, db, comment); n != "0" {
		t.Errorf("止めたはずのSQLが %s 件サーバーに残っている", n)
	}
}

// running は、この注釈を含むSQLがサーバーでいくつ動いているかを返す。
func running(t *testing.T, db, comment string) string {
	t.Helper()
	return queryDB(t, db, `SELECT count(*)::text FROM pg_stat_activity
		WHERE state = 'active' AND query LIKE '%`+comment+`%' AND pid <> pg_backend_pid()`)
}

// Ctrl-Cで中断したとき、接続が切れるだけでSQLがサーバーに残ると、負荷をかけ続けてしまう。
// 本物のシグナルで確かめるため、ビルドしたコマンドを動かす。
func Test_中断するとサーバーのSQLも止まる(t *testing.T) {
	base, _ := testDBs(t)
	bin := filepath.Join(t.TempDir(), "slowwhen")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	stuck := sqlFile(t, "SELECT pg_sleep(600), $1::int /* 中断テスト */")
	cmd := exec.Command(bin, "--db", base, "--sql", stuck, "--target-sql", stuck, "--param", "n=1", "--timeout", "5m")
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	for i := 0; running(t, base, "中断テスト") == "0"; i++ {
		if i == 100 {
			t.Fatal("SQLが始まらない")
		}
		time.Sleep(100 * time.Millisecond)
	}

	start := time.Now()
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("中断してから終わるまでに時間がかかりすぎる: %s", d)
	}
	if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(errOut.String(), "中断しました") {
		t.Errorf("終了コード %d, %s", code, errOut.String())
	}
	wantNotRunning(t, base, "中断テスト")
}

// between は、区分=4が比較元では終わり、比較先では終わらない時間を、動かす機械の速さに合わせて決める。
func between(t *testing.T, base, target string) time.Duration {
	t.Helper()
	sql := "SELECT count(*)::text FROM (" + strings.ReplaceAll(readFile(t, beforeSQL), "$1", "4") + ") x"
	typical := func(db string) float64 {
		var ts []float64
		for i := range 4 {
			start := time.Now()
			queryDB(t, db, sql)
			if i > 0 { // 1回目はキャッシュを温めるため
				ts = append(ts, float64(time.Since(start)))
			}
		}
		slices.Sort(ts)
		return ts[1]
	}
	return time.Duration(math.Sqrt(typical(base) * typical(target))).Round(time.Millisecond)
}

// 打ち切ると実際の行数が取れない。それでも原因の候補は示す。
func Test_打ち切った値でも原因候補を示す(t *testing.T) {
	base, target := testDBs(t)
	r := slowwhen(t, "--db", base, "--target-db", target, "--sql", beforeSQL, "--param", "区分=4", "--timeout", between(t, base, target).String())
	wantOnlySlow(t, r, "区分=4")
	wantContains(t, r.stdout, "打ち切り", "原因候補: ", "見積り 1行 / 比較元での実際 48,000行")
}

// 値によってはエラーになるSQLでも、ほかの値は調べ終える。
func Test_最初の値がエラーでも残りの値を調べる(t *testing.T) {
	base, _ := testDBs(t)
	sql := sqlFile(t, "SELECT count(*) FROM pg_class WHERE oid = $1::regclass")
	r := slowwhen(t, "--db", base, "--target-db", base, "--sql", sql, "--param", "表=存在しない表,顧客,注文")
	if r.code != 2 {
		t.Errorf("終了コード = %d, 期待は 2(判定できない値がある)", r.code)
	}
	wantContains(t, r.stdout, "3件中0件が遅化", "判定できなかった値が1件: 表=存在しない表")
}

// アドバイザリロックはロールバックしても残る。放さないと、もう一方の接続が待たされて打ち切られる。
func Test_アドバイザリロックを残さない(t *testing.T) {
	base, _ := testDBs(t)
	sql := sqlFile(t, "SELECT pg_advisory_lock(20240601), $1::int")
	r := slowwhen(t, "--db", base, "--target-db", base, "--sql", sql, "--param", "n=1", "--timeout", "2s")
	if r.code != 0 || strings.Contains(r.stdout, "打ち切り") {
		t.Errorf("終了コード = %d, 期待は 0(遅化なし)", r.code)
	}
}
