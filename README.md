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

### 用意するもの

- Go 1.27以上、Terraform 1.11以上、`make`
- AWSの認証情報(`aws configure` や `aws sso login` で設定したもの)
- DiscordのWebhook URL(チャンネルの編集 → 連携サービス → ウェブフック)
- **Cost Explorerの有効化。** AWSのコンソールで一度開くだけです。使えるまで約1日かかります。
  IAMユーザーで開けないときは、ルートユーザーでサインインして開きます

### 作成

```sh
make build
cd terraform
terraform init
read -rs TF_VAR_discord_webhook_url && export TF_VAR_discord_webhook_url
```

最後の行で入力待ちになるので、Webhook URLを貼り付けてEnterを押します。画面には何も出ず、履歴にも残りません。そのあと、作成します。

```sh
terraform apply
```

毎日21時(日本時間)に通知が届きます。すぐに試すときは、次のコマンドで1回動かせます(0.01ドルかかります)。

```sh
aws lambda invoke --region ap-northeast-1 --function-name slowwhen /dev/stdout
```

### 設定の変更

`terraform/terraform.tfvars` に書いて、もう一度 `terraform apply` します。
URLはどこにも保存していないので、新しいターミナルでは、上の `read` の入力もやり直してください。

```hcl
schedule     = "cron(30 20 * * ? *)"             # 20時30分。朝9時から15時ごろは避ける
scan_regions = ["ap-northeast-1", "us-east-1"]   # 省略すると、有効な全リージョン
```

Webhook URLを変えるときは、新しいURLを上の `read` で入力し、`discord_webhook_url_version` を1つ増やします。
`terraform.tfvars` には、URLを書かないでください。

### 削除

```sh
cd terraform
terraform destroy
```

作ったものは、ログも含めてすべて消えます。`terraform.tfstate` は、削除が終わるまで残しておいてください。

### うまくいかないとき

詳しい理由は、CloudWatch Logsの `/aws/lambda/slowwhen` に残ります。

| 症状 | 考えられる原因 |
|---|---|
| 前日の費用: `AccessDeniedException` | Cost Explorerを有効にしていない。IAMユーザーで開けないときは、ルートユーザーで開く |
| 前日の費用: `DataUnavailableException` | Cost Explorerを有効にした直後。1日ほど待つ |
| 前日の費用が、前々日よりかなり少ない | まだ集計の途中。翌日の通知の「前々日」で確かめる |
| 通知が来ない | Webhookを削除したか、URLが間違っている。ログで確認する |

## 手元で動かす

| やりたいこと | コマンド |
|---|---|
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

### Terraformのテスト

設定が「読み取り専用」などの約束を守っているかを、AWSに何も作らずに確かめられます。

```sh
make build && cd terraform && terraform init && terraform test
```
