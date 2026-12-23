# slowwhen

AWSの消し忘れと前日の費用を、1日1回Discordに知らせるツールです。
Goで作り、AWS Lambdaで動かします。個人が自分のアカウントで使う想定です。

- 見つけるもの: 未接続のEBS、使われていないElastic IP
- AWSには読み取りしかしません。自動で削除することはありません
- ツール自体の費用は、月に約0.30ドルの見込みです

構成、権限、費用の見積り、Finalaとの違いは [docs/design.md](docs/design.md) にまとめています。

## 少しずつ作っています

機能ごとにブランチを分けています。上から順に読むと、1つ前との差分だけで理解できます。
説明の文書は、それぞれのブランチに入っています。

| ブランチ | できるようになること | 説明 |
|---|---|---|
| `part1-ebs` | 1つのリージョンの未接続EBSを表示する | docs/part1.md |
| `part2-eip-price` | 未使用のElastic IPも探し、月額の目安を出す | docs/part2.md |
| `part3-cost` | 前日の費用を出す。一部が失敗しても続ける | docs/part3.md |
| `part4-discord` | Discordに送る | docs/part4.md |
| `part5-regions` | 全リージョンを同時に調べる | docs/part5.md |
| `part6-lambda` | Lambdaで動く形にする | docs/part6.md |
| `part7-terraform` | Terraformで作成・削除する(完成版) | docs/part7.md |

## 使い方

| やりたいこと | コマンド |
|---|---|
| Lambda用の実行ファイルを作る | `make build` |
| テストする(AWSには接続しない) | `go test ./...` |
| 有効な全リージョンを調べる | `go run ./cmd/slowwhen` |
| リージョンを指定して調べる(カンマ区切りで複数可) | `go run ./cmd/slowwhen -regions us-east-1` |

実行には、AWSの認証情報(`aws configure` や `aws sso login` で設定したもの)が必要です。

**1回実行するごとに0.01ドルかかります。** 費用を取得するAPI(Cost Explorer)が有料のためです。
初めて使うときは、AWSのコンソールでCost Explorerを一度開いて有効にしてください。使えるまで約1日かかります。
IAMユーザーで開けないときは、ルートユーザーでサインインして開きます。

### Discordにも送る

まず、URLを入力する準備をします。コマンドに直接書かないのは、シェルの履歴に残さないためです。

```sh
read -rs DISCORD_WEBHOOK_URL && export DISCORD_WEBHOOK_URL
```

URLを貼り付けてEnterを押します(画面には何も出ません)。そのあと、送ります。

```sh
go run ./cmd/slowwhen -notify
```
