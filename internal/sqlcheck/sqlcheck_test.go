package sqlcheck

import "testing"

func TestSelect_受け付ける(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT 1":            "SELECT 1",
		"select 1 ; \n-- 終わり": "select 1 ",
		"\ufeffSELECT 1":      "SELECT 1",
		"-- 注釈\n/* 外 /* 内 */ */ SELECT 1":     "-- 注釈\n/* 外 /* 内 */ */ SELECT 1",
		"WITH a AS (SELECT 1) SELECT *FROM a": "WITH a AS (SELECT 1) SELECT *FROM a",
		"((SELECT 1) UNION (SELECT 2))":       "((SELECT 1) UNION (SELECT 2))",
		"SELECT '; DELETE FROM t', 'it''s;'":  "SELECT '; DELETE FROM t', 'it''s;'",
		`SELECT E'\'; x' , "a;""b"`:           `SELECT E'\'; x' , "a;""b"`,
		"SELECT E'a'\n  'b\\'c;'":             "SELECT E'a'\n  'b\\'c;'",
		"SELECT $$ a; b $$, $t$ ; $$ $t$":     "SELECT $$ a; b $$, $t$ ; $$ $t$",
		"SELECT $1::int, a$b FROM t":          "SELECT $1::int, a$b FROM t",
		`SELECT "into", 'into' FROM t`:        `SELECT "into", 'into' FROM t`,
		"SELECT 区分 FROM 注文 WHERE 区分 = $1;":    "SELECT 区分 FROM 注文 WHERE 区分 = $1",
	} {
		got, err := Select(in)
		if err != nil || got != want {
			t.Errorf("Select(%q) = %q, %v; 期待は %q", in, got, err, want)
		}
	}
}

func TestSelect_断る(t *testing.T) {
	for _, in := range []string{
		"", "  -- 注釈だけ", ";", "()",
		"INSERT INTO t VALUES (1)", "UPDATE t SET a = 1", "DELETE FROM t", "TRUNCATE t",
		"EXPLAIN ANALYZE DELETE FROM t", "VALUES (1)", "TABLE t", "DO $$ BEGIN END $$", "CALL p()",
		"SELECT 1; SELECT 2", "SELECT 1; COMMIT", "SELECT 1;;",
		`SELECT '\'; DELETE FROM t; --'`, // 通常の文字列では \ は特別でない
		"SELECT 'abc", `SELECT "abc`, "SELECT /* abc", "SELECT $$ abc",
	} {
		if got, err := Select(in); err == nil {
			t.Errorf("Select(%q) = %q を受け付けた", in, got)
		}
	}
}
