# slowwhen part3: 遅くなった値を見分ける

値ごとに何度も測り、ばらつきでは説明できないほど遅くなった値だけに「← 遅化」を付けます。

## 試す

```sh
docker compose run --rm test go run . \
  --db postgres://postgres:demo@db-base/demo \
  --sql demo/queries/before.sql --target-sql demo/queries/after.sql \
  --param 区分=1,2,3,4,5
```

```
区分=1  0.31秒 → 0.28秒
区分=2  0.08秒 → 0.10秒
区分=3  0.08秒 → 0.09秒
区分=4  0.09秒 → 0.51秒  ← 遅化 (5.8倍)
区分=5  0.08秒 → 0.09秒

5件中1件が遅化: 区分=4
```

遅化を見つけると終了コードが1になるので、`go run` は最後に `exit status 1` と表示します。

## この段階で足したこと

- **測り方**(`internal/compare`)。最初の1周を捨て、全部の値を1周するのを5回繰り返します。比較元と比較先は交互に測ります。
- **判定**(`internal/judge`)。中央値が1.5倍以上かつ10ミリ秒以上増えた値を疑い、もう5回測り直します。両方を合わせた順位の検定でも偶然と言えないときに確定します。
- **表示**(`internal/report`)。打ち切った値も遅化として示し、判定できない値は別に数えます。

テストは `docker compose run --rm test` です。合格条件の1と2が加わりました。

## まだできないこと

どの値が遅いかは分かりますが、なぜ遅いかは分かりません。part4で実行計画を調べます。

自分のDBで試すときは、権限の小さいユーザーで接続してください。読み取り専用でも、ほかの接続を切る関数などは防げません。

段階ごとの全体像は [docs/parts.md](docs/parts.md)、決めた理由は [docs/decisions.md](docs/decisions.md) にあります。
片付けは `docker compose --profile '*' down -v` です。
