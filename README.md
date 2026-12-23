# slowwhen part2: SQLを安全に実行して、時間を並べる

SELECT文を値ごとに1回ずつ実行し、比較元と比較先の時間を並べるCLIです。遅いかどうかの判定は、まだしません。

## 試す

```sh
docker compose run --rm test go run . \
  --db postgres://postgres:demo@db-base/demo \
  --sql demo/queries/before.sql --target-sql demo/queries/after.sql \
  --param 区分=1,2,3,4,5
```

```
区分=1  0.332秒 → 0.293秒
区分=2  0.093秒 → 0.102秒
区分=3  0.105秒 → 0.082秒
区分=4  0.080秒 → 0.672秒
区分=5  0.088秒 → 0.097秒
```

2つのDBを比べるときは、`--target-sql` の代わりに `--target-db postgres://postgres:demo@db-target/demo` を渡します。

## この段階で足したこと

- **SELECT文だけを受け付けます。** `internal/sqlcheck` が接続前に調べ、`internal/pg` が読み取り専用トランザクションで実行します。
- **長いSQLを打ち切ります。** `--timeout`(既定30秒)でサーバー側が止めます。Ctrl-Cでも、サーバーのSQLが止まります。
- **値は `$1` に入ります。** SQLの文字列には埋め込みません。

テストは `docker compose run --rm test` です。合格条件の4と5を確かめます。

## まだできないこと

同じコマンドをもう一度実行すると、数字が変わります。1回測っただけでは、遅くなったのか、たまたまなのかを区別できません。part3で扱います。

自分のDBで試すときは、権限の小さいユーザーで接続してください。読み取り専用でも、ほかの接続を切る関数などは防げません。

段階ごとの全体像は [docs/parts.md](docs/parts.md)、決めた理由は [docs/decisions.md](docs/decisions.md) にあります。
片付けは `docker compose --profile '*' down -v` です。
