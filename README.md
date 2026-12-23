# slowwhen part4: 原因の候補を示す

遅くなった値だけ実行計画を取り、行数の見積りが外れ始めた箇所を示します。

## 試す

```sh
docker compose run --rm test go run . \
  --db postgres://postgres:demo@db-base/demo \
  --sql demo/queries/before.sql --target-sql demo/queries/after.sql \
  --param 区分=1,2,3,4,5
```

```
区分=1  0.27秒 → 0.22秒
区分=2  0.10秒 → 0.10秒
区分=3  0.08秒 → 0.07秒
区分=4  0.08秒 → 0.56秒  ← 遅化 (6.8倍)
  原因候補: 顧客と注文の結合
    見積り 20行 / 実際 48,000行
区分=5  0.08秒 → 0.07秒

5件中1件が遅化: 区分=4
```

part1で目で見比べた「見積りと実際の差」を、CLIが見つけるようになりました。

## この段階で足したこと

- **計画の読み取り**(`internal/plan/plan.go`)。EXPLAINのJSONを木の形で読みます。
- **起点を探す処理**(`internal/plan/cause.go`)。ずれは計画の上のほうへ伝わるので、下からたどり、すでに挙げた分を差し引きます。残りが10倍以上ある箇所だけを候補にします。
- **計画での書き込みの検出**(`internal/pg`)。WITH句の中のDELETEなどを、実行する前に断ります。

テストは `docker compose run --rm test` です。合格条件の3が加わりました。

## まだできないこと

- 並列実行、パーティション、WITH句などを含む計画では、候補や行数を間違えることがあります。
- 時間切れになった値は、実際の行数が分からないので候補を示せません。
- 見積りが外れていないときの手がかりがありません。

どれもpart5で扱います。

自分のDBで試すときは、権限の小さいユーザーで接続してください。読み取り専用でも、ほかの接続を切る関数などは防げません。

段階ごとの全体像は [docs/parts.md](docs/parts.md)、決めた理由は [docs/decisions.md](docs/decisions.md) にあります。
片付けは `docker compose --profile '*' down -v` です。
