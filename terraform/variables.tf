variable "aws_region" {
  description = "このツール自体を置くリージョン。作成したあとに変えるときは、terraform destroy してから apply し直す"
  type        = string
  default     = "ap-northeast-1"
}

variable "scan_regions" {
  description = "無駄を探すリージョン。空なら、有効な全リージョンを調べる"
  type        = list(string)
  default     = []
}

variable "schedule" {
  description = "通知する時刻(日本時間)。朝9時から15時ごろは、前日の費用がまだ一部しか届いていないので避ける"
  type        = string
  default     = "cron(0 21 * * ? *)"
}

# 通知先のURL。環境変数 TF_VAR_discord_webhook_url で渡す。
#
# ephemeral = true を付けると、stateにもplanファイルにも保存されない。
# sensitive だけでは画面に出なくなるだけで、planファイルには残ってしまう。
#
# 初期値 "UNSET" は、terraform destroy のときにURLを聞かれないようにするためのもの。
# applyのときに渡し忘れると、secret.tf の確認で止まる。
variable "discord_webhook_url" {
  description = "DiscordのWebhook URL"
  type        = string
  default     = "UNSET"
  sensitive   = true
  ephemeral   = true
}

variable "discord_webhook_url_version" {
  description = "Webhook URLを変えたら、この数字を1つ増やす(値を保存しないので、変わったことをTerraformが検知できない)"
  type        = number
  default     = 1
}
