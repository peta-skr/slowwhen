# part6: Lambdaで動く形にする

## できること

同じ処理をAWS Lambdaで動かせるようになります。このpartで作るのは、Lambdaに置く実行ファイルまでです。
実際に置くのは次のpartです。

```sh
make build
```

`dist/bootstrap` ができます。

## 増えたもの

| ファイル | 役割 |
|---|---|
| `cmd/lambda/main.go` | Lambdaの入口 |
| `Makefile` | Lambda用のビルド |

`internal/app/app.go` に `Run` を加えました。手元のコマンドとLambdaの両方が、これを使います。

## 読む順番

1. `cmd/lambda/main.go` の `handle`
2. `internal/app/app.go` の `Run`
3. `internal/app/app_test.go` の `TestRunSendsEvenIfRegionHangs`

## 押さえておきたいこと

**入口を2つに分け、中身は共通にする。**
`cmd/slowwhen` は手元用、`cmd/lambda` は本番用です。
違うのは、設定(通知先と調べるリージョン)の受け取り方、画面に出すか、通知を省けるか、ログの形式です。

**URLは、環境変数ではなくParameter Storeから読む。**
Lambdaの環境変数は、コンソールで関数の設定を見た人に見えてしまいます。
通知先について環境変数に入れるのは、保存場所の名前だけにしています。

**制限時間を、取得と通知で分ける。**
Lambdaには制限時間があり、過ぎると強制的に止まります。このツールでは60秒にします(設定は次のpartの `terraform/main.tf`)。
取得だけで使い切ると、通知できずに終わります。そこで制限時間の20秒前に取得を打ち切り、残りを通知のために空けています。

**エラーを返すのは、通知できなかったときだけ。**
一部の取得に失敗しただけなら、そのことも通知できているので、Lambdaとしては成功です。

## 試してみる

- `internal/app/app.go` の `sendReserve` を `0` に変えると、どのテストが落ちるか
- `scanRegion` で、2つの `wg.Go(...)` の間に `wg.Wait()` を入れると、どのテストが落ちるか
