# 通知先のURLを、暗号化して保存する。標準のパラメーターとAWS管理の鍵なので無料。
resource "aws_ssm_parameter" "webhook" {
  name = "/slowwhen/discord-webhook-url"
  type = "SecureString"
  tier = "Standard"

  # value ではなく value_wo を使う。value だと、URLがそのままstateに書かれる。
  value_wo         = var.discord_webhook_url
  value_wo_version = var.discord_webhook_url_version

  lifecycle {
    precondition {
      condition     = can(regex("^https://((canary|ptb)\\.)?(discord|discordapp)\\.com/api/(v[0-9]+/)?webhooks/[0-9]+/[^/?#]+$", var.discord_webhook_url))
      error_message = "環境変数 TF_VAR_discord_webhook_url に、DiscordのWebhook URLを入れてください。"
    }
  }
}
