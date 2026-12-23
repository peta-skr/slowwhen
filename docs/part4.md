# part4: Discordに送る

## できること

`-notify` を付けると、画面に出したのと同じレポートをDiscordに送ります。

Discordでは、通知したいチャンネルの「チャンネルの編集 → 連携サービス → ウェブフック」でURLを作ります。

まず、URLを入力する準備をします。

```sh
read -rs DISCORD_WEBHOOK_URL && export DISCORD_WEBHOOK_URL
```

URLを貼り付けてEnterを押します(画面には何も出ません)。そのあと、送ります。

```sh
go run ./cmd/slowwhen -notify
```

## 増えたもの

| ファイル | 役割 |
|---|---|
| `internal/discord/discord.go` | Webhookに送る |

`internal/report/report.go` の `Text` は、文字数の上限を受け取るようになりました。

## 読む順番

1. `internal/discord/discord.go` の `Webhook` と `ParseWebhook`: URLの守り方
2. 同じファイルの `Send` と `post`: 送信と送り直し
3. `internal/report/report.go` の `Text`: 2000文字に収める方法

## 押さえておきたいこと

**Webhook URLはパスワードと同じ。**
知っている人は誰でも投稿できます。いちばん漏れやすいのは、ログに出るエラーです。
Goの通信エラーは `Post "https://discord.com/api/webhooks/...": 原因` という形で、URLを丸ごと含みます。
`withoutURL` でそれを取り除き、テストでも、エラーやログに出ないことを確かめています。

**送り直すのは、意味があるときだけ。**

| 応答 | 対応 |
|---|---|
| 429(送りすぎ) | Discordが指定した秒数だけ待って送り直す |
| 5xx、通信エラー | 2秒待って送り直す |
| 401、404(URLが無効) | 何度送っても同じなので、すぐ諦める |

**長すぎると、短くするのではなく丸ごと拒否される。**
Discordの上限は2000文字です。一覧に載せるのは、種類ごとに金額の大きい順で10件までにしました(画面の表示も同じです)。
それでも超えるときは、さらに件数を減らします。残りは「ほか○件」と書き、費用、合計、失敗の知らせは必ず残します。

## 試してみる

- `withoutURL(err)` を `err` に変えると、どのテストが落ちるか
- `TestSendRetry` は何秒も待つはずなのに、一瞬で終わる。`synctest` が何をしているか調べてみる
