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
-- 種類1の客は3人だけだが、注文が集中している。
CREATE TABLE cust AS SELECT n AS id, CASE WHEN n <= 3 THEN 1 ELSE 2 END AS kind FROM generate_series(1, 5000) n;
CREATE TABLE ord AS SELECT n AS id, CASE WHEN n <= 30000 THEN n % 3 + 1 ELSE n % 4997 + 4 END AS cust_id FROM generate_series(1, 60000) n;
CREATE TABLE pcust (id int, kind int) PARTITION BY RANGE (id);
CREATE TABLE pcust_1 PARTITION OF pcust FOR VALUES FROM (0) TO (2500);
CREATE TABLE pcust_2 PARTITION OF pcust FOR VALUES FROM (2500) TO (10000);
INSERT INTO pcust SELECT * FROM cust;
-- 5倍ずつ外れる列。1つなら小さいが、重なると大きくなる。
CREATE TABLE five AS SELECT n AS id, n % 5 AS a, n % 5 AS b FROM generate_series(1, 10000) n;
-- 1つの区画は小さいが、60個を合わせると大きく外れる。
CREATE TABLE many (day int, a int, b int) PARTITION BY LIST (day);
DO $$ BEGIN FOR d IN 1..60 LOOP
	EXECUTE format('CREATE TABLE many_%s PARTITION OF many FOR VALUES IN (%s)', d, d);
END LOOP; END $$;
INSERT INTO many SELECT d, n % 20, n % 20 FROM generate_series(1, 60) d, generate_series(1, 1000) n;
-- 種類1の親は3件だけだが、子が集中している。
CREATE TABLE tree AS SELECT n AS id, CASE WHEN n <= 3 THEN 1 ELSE 2 END AS kind, CASE WHEN n <= 30000 THEN n % 3 + 1 ELSE n END AS parent FROM generate_series(1, 60000) n;
CREATE INDEX ON tree (parent);
CREATE INDEX ON ord (cust_id);
CREATE INDEX ON five (id);
CREATE INDEX ON pair (id);
CREATE INDEX ON item (id);
CREATE INDEX ON item (a);
ANALYZE pair, item, dup, "Mixed", part, cust, ord, pcust, five, many, tree;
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
		{"客と注文の結合", serial + nested, `SELECT count(*) FROM cust c JOIN ord o ON o.cust_id = c.id WHERE c.kind = 1`, []string{"custとordの結合 30000"}},
		{"パーティションに分かれた客と注文の結合", serial + nested,
			`SELECT count(*) FROM pcust c JOIN ord o ON o.cust_id = c.id WHERE c.kind = 1`, []string{"pcust_1・pcust_2とordの結合 30000"}},
		{"LATERALの中の集約は、結合の行数に表れない", serial + nested,
			`SELECT * FROM cust c CROSS JOIN LATERAL (SELECT max(o.id) FROM ord o WHERE o.cust_id = c.id AND o.id > 0) x WHERE c.kind = 1`,
			[]string{"ordの読み取り 10000"}},
		{"同じ表を別名なしで2回読む", serial + nested,
			`WITH a AS (SELECT * FROM tree WHERE kind = 1), b AS (SELECT * FROM tree) SELECT count(*) FROM a JOIN b ON b.parent = a.id`,
			[]string{"treeとtree(tree_1)の結合 30000"}},
		{"LATERALの中のウィンドウ関数は、行数を変えない", serial + nested,
			`SELECT * FROM cust c CROSS JOIN LATERAL (SELECT o.id, row_number() OVER (ORDER BY o.id) FROM ord o WHERE o.cust_id = c.id) x WHERE c.kind = 1`,
			[]string{"custとordの結合 30000"}},
		{"小さいずれが積み重なる", serial + hash,
			`SELECT count(*) FROM five x JOIN five y ON y.id = x.id WHERE x.a = 1 AND x.b = 1 AND y.a = 1 AND y.b = 1`,
			[]string{"five(x)とfive(y)の結合 2000"}},
		{"小さい区画のずれが積み重なる", serial, `SELECT count(*) FROM many WHERE a = 1 AND b = 1`, []string{"many_1・many_2・many_3ほか57表の読み取り 3000"}},
		{"並列実行で、小さい表を1つのプロセスだけが読む", parallel + hash, `SELECT count(*) FROM part WHERE a = 1 AND b = 1`,
			[]string{"part_1の読み取り 500", "part_2の読み取り 500"}},
		{"並列実行のグループ数は、プロセスごとに数えない", parallel, `SELECT id % 7, count(*) FROM pair GROUP BY id % 7`, []string{"pairのグループ化 7"}},
		{"並列実行のDISTINCTも、プロセスごとに数えない", parallel, `SELECT DISTINCT id % 7 FROM pair`, []string{"pairのグループ化 7"}},
		{"NOT EXISTSは、相手のずれを挙げる", serial + hash,
			`SELECT count(*) FROM item i WHERE NOT EXISTS (SELECT 1 FROM pair p WHERE p.id % 5000 + 1 = i.id AND p.a + 0 >= 0 AND p.b + 0 >= 0 AND p.a = p.b)`,
			[]string{"pairの読み取り 100000"}},
		{"row_numberでの上位の絞り込み", serial, `SELECT * FROM (SELECT id, row_number() OVER (ORDER BY id) AS rn FROM pair) s WHERE rn <= 20`, nil},
		{"row_numberでの上位の絞り込みと合計", serial,
			`SELECT * FROM (SELECT id, row_number() OVER (ORDER BY id) AS rn, sum(a) OVER (ORDER BY id) AS s FROM pair) s WHERE rn <= 20`, nil},
		{"客ごとに、上位以外を後から絞り込む", serial + nested,
			`SELECT * FROM cust c CROSS JOIN LATERAL (SELECT * FROM (SELECT o.id, row_number() OVER (ORDER BY o.id) AS rn FROM ord o WHERE o.cust_id = c.id) s WHERE rn % 5000 = 1) x WHERE c.kind = 1`,
			[]string{"ordの読み取り 10000"}},
		{"外側が0行なら、内側は読まれない", serial + hash,
			`SELECT count(*) FROM pair p JOIN item i ON i.id = p.id WHERE p.a <> p.b`, []string{"pairの読み取り 0"}},
		{"表を読まない値の一覧との結合", serial + nested,
			`SELECT count(*) FROM (SELECT unnest('{1,2,3}'::int[]) AS id) k JOIN ord o ON o.cust_id = k.id`, []string{"ordの読み取り 10000"}},
		{"大きく外れた再帰", serial, `WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 5000) SELECT count(*) FROM r`,
			[]string{"rの読み取り 5000"}},
		{"再帰", serial, `WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 50) SELECT count(*) FROM r`, nil},
		{"UNION ALL", serial, `SELECT id FROM item UNION ALL SELECT id FROM pair`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.HasPrefix(c.name, "row_number") && strings.HasPrefix(conn.PgConn().ParameterStatus("server_version"), "14") {
				t.Skip("上位だけを読んで止まるのはPostgreSQL 15から。14では最後まで読むので、本当に見積りが外れる")
			}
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
