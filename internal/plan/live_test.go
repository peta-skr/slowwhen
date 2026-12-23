package plan_test

// 本物の実行計画で、見積りが外れ始めた箇所だけを挙げることを確かめる。
// 結合方法などは接続時の設定で固定し、PostgreSQLの版による違いを減らしている。

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peta-skr/slowwhen/internal/pg"
	"github.com/peta-skr/slowwhen/internal/plan"
)

const setup = `
DROP SCHEMA IF EXISTS plan_test CASCADE;
CREATE SCHEMA plan_test;
SET search_path = plan_test;
-- a と b は必ず同じ値。独立とみなす見積りは100倍少なく外れる。
CREATE TABLE pair AS SELECT n AS id, n % 100 AS a, n % 100 AS b FROM generate_series(1, 100000) n;
CREATE TABLE item AS SELECT n AS id, n % 100 AS a FROM generate_series(1, 5000) n;
CREATE TABLE dup AS SELECT n % 50 AS k FROM generate_series(1, 5000) n;
CREATE TABLE "Mixed" AS SELECT n AS id, n % 100 AS a, n % 100 AS b FROM generate_series(1, 100000) n;
CREATE TABLE part (id int, a int, b int) PARTITION BY RANGE (id);
CREATE TABLE part_1 PARTITION OF part FOR VALUES FROM (0) TO (50000);
CREATE TABLE part_2 PARTITION OF part FOR VALUES FROM (50000) TO (200000);
INSERT INTO part SELECT id, a, b FROM pair;
CREATE INDEX ON pair (id);
CREATE INDEX ON item (id);
CREATE INDEX ON item (a);
ANALYZE pair, item, dup, "Mixed", part;
`

func Test_本物の計画で原因の候補を挙げる(t *testing.T) {
	db := os.Getenv("SLOWWHEN_TEST_BASE_DB")
	if db == "" {
		t.Skip("DBがないので省略。docker compose run --rm test で実行できる")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.PgConn().Exec(ctx, setup).ReadAll(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Exec(ctx, "DROP SCHEMA plan_test CASCADE") })

	const (
		serial   = "-c max_parallel_workers_per_gather=0 "
		parallel = "-c max_parallel_workers_per_gather=2 -c parallel_setup_cost=0 -c parallel_tuple_cost=0 -c min_parallel_table_scan_size=0 "
		hash     = "-c enable_mergejoin=off -c enable_nestloop=off "
		merge    = "-c enable_hashjoin=off -c enable_nestloop=off "
		nested   = "-c enable_hashjoin=off -c enable_mergejoin=off "
	)
	for _, c := range []struct {
		name, options, sql string
		want               []string // 場所 実際の行数
	}{
		{"見積りどおりの読み取り", serial, `SELECT * FROM pair WHERE a = 1`, nil},
		{"相関する列での絞り込み", serial, `SELECT * FROM pair WHERE a = 1 AND b = 1`, []string{"pairの読み取り 1000"}},
		{"ずれは上の結合や集約へ伝わるが、挙げるのは起点だけ", serial + hash,
			`SELECT i.a, count(*) FROM pair p JOIN item i ON i.id = p.id % 5000 + 1 WHERE p.a = 1 AND p.b = 1 GROUP BY i.a`,
			[]string{"pairの読み取り 1000"}},
		{"並列実行では、全プロセスの合計で比べる", parallel, `SELECT count(*) FROM pair WHERE a = 1 AND b = 1`, []string{"pairの読み取り 1000"}},
		{"並列実行で見積りどおり", parallel + hash, `SELECT count(*) FROM pair p JOIN item i ON i.id = p.id`, nil},
		{"LIMITで途中までしか読まない", serial, `SELECT * FROM pair WHERE a = 1 LIMIT 1`, nil},
		{"LIMITの下の結合", serial + nested, `SELECT * FROM pair p JOIN item i ON i.id = p.id LIMIT 5`, nil},
		{"EXISTSは1行目で読むのをやめる", serial + nested, `SELECT * FROM item i WHERE EXISTS (SELECT 1 FROM dup d WHERE d.k = i.a)`, nil},
		{"相関サブクエリ", serial, `SELECT i.id, (SELECT count(*) FROM item x WHERE x.a = i.a) FROM item i WHERE i.id <= 300`, nil},
		{"マージ結合は同じ行を読み直す", serial + merge, `SELECT count(*) FROM dup x JOIN dup y ON x.k = y.k`, nil},
		{"ハッシュ結合で同じ表を2回読む", serial + hash,
			`SELECT count(*) FROM pair x JOIN pair y ON x.id = y.id WHERE x.a = 1 AND x.b = 1`, []string{"pair(x)の読み取り 1000"}},
		{"内側が空のハッシュ結合", serial + hash, `SELECT * FROM pair p JOIN item i ON i.id = p.id WHERE i.a = -1`, nil},
		{"WITH句の中のずれは、使う側では挙げない", serial + hash,
			`WITH x AS MATERIALIZED (SELECT * FROM pair WHERE a = 1 AND b = 1) SELECT count(*) FROM x JOIN item i ON i.id = x.id % 5000 + 1`,
			[]string{"pairの読み取り 1000"}},
		{"大文字を含む表の名前", serial + nested,
			`SELECT count(*) FROM "Mixed" "M" JOIN item i ON i.id = "M".id WHERE "M".a = 1 AND "M".b = 1`, []string{"Mixedの読み取り 1000"}},
		{"パーティションごとのずれ", serial, `SELECT * FROM part WHERE a = 1 AND b = 1`,
			[]string{"part_1の読み取り 500", "part_2の読み取り 500"}},
		{"多く見積もりすぎた読み取り", serial, `SELECT * FROM pair WHERE a = 1 AND b + 0 = 2`, nil}, // 見積り5行なので小さすぎて挙げない
		{"多く見積もりすぎた結合", serial + hash, `SELECT count(*) FROM pair p JOIN item i ON i.a = p.a WHERE p.a + 0 >= 0 AND i.a + 1 = p.b - 50`, []string{"pairとitemの結合 0"}},
		{"多く見積もりすぎたグループ化", serial, `SELECT id % 7, count(*) FROM pair GROUP BY id % 7`, []string{"pairのグループ化 7"}},
		{"SELECT句で行を増やす", serial, `SELECT jsonb_array_elements(jsonb_agg(id)) FROM pair`, []string{"行を増やす関数の展開 100000"}},
		{"再帰", serial, `WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 50) SELECT count(*) FROM r`, nil},
		{"UNION ALL", serial, `SELECT id FROM item UNION ALL SELECT id FROM pair`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			options := strings.ReplaceAll(url.PathEscape(c.options+"-c search_path=plan_test -c jit=off"), "=", "%3D")
			client, err := pg.Connect(ctx, db+"?options="+options, 20*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			q := &pg.Query{Client: client, SQL: c.sql}
			p, err := q.Explain(ctx, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			empty, _ := plan.Parse([]byte(`[{"Plan": {"Node Type": "Result"}}]`))
			var got []string
			for _, cause := range plan.Causes(empty, p, true) {
				// PostgreSQL 17までは1プロセスあたりの行数が整数に丸められ、合計が数行ずれる
				actual := cause.Actual
				if actual >= 100 {
					actual = math.Round(actual/10) * 10
				}
				got = append(got, fmt.Sprintf("%s %.0f", cause.Where, actual))
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("候補 = %v\n期待 = %v", got, c.want)
				logPlan(t, p, "")
			}
		})
	}
}

func logPlan(t *testing.T, n *plan.Node, indent string) {
	actual := -1.0 // 実行されなかった
	if n.ActualRows != nil {
		actual = *n.ActualRows
	}
	t.Logf("%s%s %s 見積り%.0f 実際%.0f x%.0f", indent, n.Type, n.Alias, n.PlanRows, actual, n.ActualLoops)
	for _, c := range n.Plans {
		logPlan(t, c, indent+"  ")
	}
}
