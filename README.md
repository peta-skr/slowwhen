# slowwhen part5: 候補の精度を上げる

計画の形が複雑でも見積りが外れ始めた箇所を示し、時間切れになっても候補を出します。

## 試す

```sh
docker compose run --rm test go run . \
  --db postgres://postgres:demo@db-base/demo \
  --sql demo/queries/before.sql --target-sql demo/queries/after.sql \
  --param 区分=1,2,3,4,5
```

```
区分=1  0.23秒 → 0.27秒
区分=2  0.09秒 → 0.09秒
区分=3  0.07秒 → 0.09秒
区分=4  0.08秒 → 0.52秒  ← 遅化 (6.1倍)
  原因候補: 顧客と注文の結合
    見積り 20行 / 実際 48,000行
  計画の変化: 結合方法 Hash Join×2 → Nested Loop×2
  計画の変化: 読み取り方法 注文 索引注文_区分_idx → 索引注文_顧客番号_idx、日別価格 Seq Scan → Index Scan
区分=5  0.07秒 → 0.07秒

5件中1件が遅化: 区分=4
```

最後の行を `--param 区分=4 --timeout 200ms` に変えると、区分=4が時間切れになります。`200ms` には、上の表示の区分=4の「比較元の時間」と「比較先の時間」の間の値を使ってください。時間切れでも候補が出ます。part4と比べてみてください。SQLが違う比較では途中の箇所を照合できないので、このときの候補は、全部の表を結合した結果(顧客・注文と日別価格の結合)になります。

## この段階で足したこと

- **数え方の違いの吸収**(`internal/plan/cause.go`)。並列実行、マージ結合、パーティション、WITH句、NOT EXISTSなどを正しく数えます。part4が間違える計画の例を `live_test.go` に足しました。
- **比較元の実測での補完**。時間切れで実際の行数が分からないとき、比較元の計画の同じ箇所から補います。
- **計画の変化**(`internal/plan/change.go`)。結合の方法、読み取り方、索引の違いを添えます。

テストは `docker compose run --rm test` です。

## まだできないこと

- デモを試すのに長いコマンドが要ります。
- パラメータが2つ以上あるSQLには使えません。

part6で仕上げます。

自分のDBで試すときは、権限の小さいユーザーで接続してください。読み取り専用でも、ほかの接続を切る関数などは防げません。

段階ごとの全体像は [docs/parts.md](docs/parts.md)、決めた理由は [docs/decisions.md](docs/decisions.md) にあります。
片付けは `docker compose --profile '*' down -v` です。
