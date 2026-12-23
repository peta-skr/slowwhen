# part7: Terraformで作成・削除する

## できること

AWSに必要なものをすべて作り、毎日21時に通知が届くようにします。要らなくなったら、全部まとめて消せます。
手順は [README](../README.md) にあります。

## 増えたもの

| ファイル | 作るもの |
|---|---|
| `terraform/main.tf` | Lambda、ロググループ、毎日のスケジュール |
| `terraform/iam.tf` | Lambdaとスケジューラーの権限 |
| `terraform/secret.tf` | 通知先のURLの保存場所 |
| `terraform/variables.tf` | 変えられる設定 |
| `terraform/tests/safety.tftest.hcl` | 「守ること」が崩れていないかのテスト |

## 読む順番

1. `terraform/iam.tf`: このツールに何ができて、何ができないか
2. `terraform/main.tf`
3. `terraform/secret.tf` と、`terraform/variables.tf` の `discord_webhook_url`
4. `terraform/tests/safety.tftest.hcl`

## 押さえておきたいこと

**Terraformのstateには、秘密がそのまま残りやすい。**
Terraformは、作ったものの設定を `terraform.tfstate` に平文で保存します。
普通に `value` でURLを渡すと、そこに書かれてしまいます。これを2つの仕組みで防いでいます。

- `value_wo`: AWSに書き込むだけで、stateに残さない引数
- `ephemeral = true`: stateにもplanファイルにも残さない変数

ただし、`TF_LOG=debug` を付けて出したログには、URLが平文で残ります。人に見せないでください。

その代わり、URLが変わってもTerraformは気づけません。変えたときは `discord_webhook_url_version` も増やします。

**`plan` と `apply` のたびにURLを渡す必要がある。**
手元のどこにも保存していないためです。`destroy` のときは要りません。渡し忘れると、`secret.tf` の `precondition` で止まります。

**ログもTerraformで作る。**
Lambdaに任せると、保存期間が無期限のロググループが勝手に作られ、`terraform destroy` のあとにも残ります。

**再実行の設定は2か所にある。**

| 場所 | いつ再実行するか | 設定 |
|---|---|---|
| スケジューラー | Lambdaを呼び出せなかったとき | 3回まで。まだ料金はかかっていない |
| Lambda | 動いた結果がエラーだったとき | しない。費用APIの料金がまたかかるため |

## 試してみる

AWSに何も作らずに試せます。

- `iam.tf` に `"ec2:DeleteVolume"` を足して `terraform test` を実行すると、どうなるか
