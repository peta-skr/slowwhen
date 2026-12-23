# part5: 全リージョンを調べる

## できること

有効なすべてのリージョンを同時に調べます。普段使わないリージョンの消し忘れに気づけます。

| コマンド | 調べる範囲 |
|---|---|
| `go run ./cmd/slowwhen` | 有効な全リージョン |
| `go run ./cmd/slowwhen -regions ap-northeast-1,us-east-1` | 指定したリージョンだけ |

前のpartまでの `-region` は、`-regions` に変わりました。

## 増えたもの

| ファイル | 役割 |
|---|---|
| `internal/scan/regions.go` | 有効なリージョンの一覧を得る |

`internal/app/app.go` の `Collect` は、`Collector` という型のメソッドになりました。
設定(調べるリージョンなど)が増え、引数で渡し続けるのが大変になったためです。

## 読む順番

1. `internal/app/app.go` の `Collect` と `scanRegion`
2. `internal/report/report.go` の `failureLines`

## 押さえておきたいこと

**1つずつ調べると遅いので、同時に調べる。**
`wg.Go(...)` は、中の処理を裏で始めて、すぐ次に進みます。`wg.Wait()` で全部が終わるのを待ちます。

**同時に動かすときは、書き込む場所を分ける。**
複数の処理が同じスライスに `append` すると、結果が消えることがあります。
ここでは `found[i]` のように、リージョンごとに専用の置き場所を用意して避けています。
`go test -race ./...` は、この種の間違いを見つけてくれます。

**1つのリージョンの中でも、同時に調べる。**
EBSとElastic IPを順番に調べると、EBSの応答が無いだけで時間を使い切り、Elastic IPを調べられません。
`scanRegion` でも `wg.Go` を使い、片方が止まっても、もう片方の結果は残るようにしています。

**同じ失敗はまとめる。**
権限が足りないと、全リージョンで同じ失敗が起きます。
そのまま並べると数十行になるので、種類と理由が同じものは1行にします。

## 試してみる

- `found[i]` を使うのをやめると、どうなるか。次のように書き換えて、`go test -race ./...` を実行する
  - `for i, region := range regions` を `for _, region := range regions` にする
  - `found[i] = ...` の部分を `r.Items = append(r.Items, c.scanRegion(ctx, region, now).Items...)` にする
