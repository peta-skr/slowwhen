# part2: Elastic IPと、月額の目安

## できること

使われていないElastic IPも探し、見つけた無駄がそれぞれ月にいくらかを表示します。

```
未接続のEBS(ap-northeast-1): 1件
- vol-0123456789abcdef0 "old-db" gp3 100GiB 作成から120日: 月 $9.60
未使用のElastic IP(ap-northeast-1): 1件
- 203.0.113.10 "old-nat": 月 $3.65
合計の目安(月額不明は除く): 月 $13.25
```

## 増えたもの

| ファイル | 役割 |
|---|---|
| `internal/scan/eip.go` | 未使用のElastic IPを探す |
| `internal/price/price.go` | 月額を計算する |
| `internal/price/prices.csv` | リージョンごとの単価表 |
| `tools/genprices/main.go` | 単価表を作り直す道具。普段は使わないので、読み飛ばしてよい |

## 読む順番

1. `internal/scan/eip.go`: part1のEBSとほぼ同じ形
2. `internal/price/price.go` の `Volume` と `Address`
3. `internal/price/price_test.go`: 手計算した金額と比べている

## 押さえておきたいこと

**EBSの料金は、容量だけでは決まらない。**
`gp3` は、IOPSが3000、スループットが125MiB/sを超えた分に追加料金がかかります。
`io1` と `io2` は、IOPSの料金のほうが容量より高くなることがよくあります。

**「分からない」を0ドルにしない。**
`Volume` は金額と一緒に `ok` を返します。新しい種類のEBSのように計算できないものは `ok` が `false` になり、
画面には「月額不明」と出ます。0ドルと出すと、無駄がないように見えてしまうためです。

**単価はプログラムに埋め込んでいる。**
`//go:embed` で、CSVが実行ファイルの中に入ります。AWSの料金が変わったら、次のコマンドで作り直します。

```sh
go run ./tools/genprices > /tmp/prices.csv && mv /tmp/prices.csv internal/price/prices.csv
```

AWSが公開しているファイルを合計10GBほど読むため、数分かかります。認証情報は要りません。

## 試してみる

- `prices.csv` の東京の `gp3_gb` を書き換えると、どのテストが落ちるか
- `Volume` の最後の `return 0, false` を `return 0, true` にすると、どのテストが落ちるか。このとき、計算できないEBSは画面にどう出るか
