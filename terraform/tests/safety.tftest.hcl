# 「守ること」が崩れていないかを確かめるテスト。
# mock_provider は偽のAWSなので、認証情報は要らず、何も作られない。
#
#   make build && cd terraform && terraform init && terraform test

mock_provider "aws" {
  override_during = plan

  mock_resource "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/mock" }
  }
  mock_resource "aws_lambda_function" {
    defaults = { arn = "arn:aws:lambda:ap-northeast-1:123456789012:function:mock" }
  }
  mock_resource "aws_ssm_parameter" {
    defaults = { arn = "arn:aws:ssm:ap-northeast-1:123456789012:parameter/mock" }
  }
  mock_resource "aws_cloudwatch_log_group" {
    defaults = { arn = "arn:aws:logs:ap-northeast-1:123456789012:log-group:mock" }
  }
}

variables {
  discord_webhook_url = "https://discord.com/api/webhooks/1/dummy"
}

run "lambda_is_read_only" {
  command = plan

  # iam.tf のポリシーに権限を足すときは、この一覧も書き換える。
  # ロールに別のポリシーを付けた場合は、このテストでは気づけない。
  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.lambda.policy).Statement : s.Action
      ])) == toset([
      "ec2:DescribeVolumes",
      "ec2:DescribeAddresses",
      "ec2:DescribeRegions",
      "ce:GetCostAndUsage",
      "ssm:GetParameter",
      "logs:CreateLogStream",
      "logs:PutLogEvents",
    ])
    error_message = "Lambdaの権限が、決めた一覧と違います。"
  }

  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.lambda.policy).Statement :
      s.Resource != "*" || contains(["FindWaste", "ReadCost"], s.Sid)
    ])
    error_message = "対象を絞り込むべき権限が、すべてのリソースに向いています。"
  }
}

run "no_paid_retries" {
  command = plan

  assert {
    condition     = aws_lambda_function_event_invoke_config.this.maximum_retry_attempts == 0
    error_message = "Lambdaが再実行されると、有料の費用APIを何度も呼びます。"
  }
}

run "webhook_url_is_not_in_lambda_settings" {
  command = plan

  assert {
    condition     = aws_lambda_function.this.environment[0].variables["WEBHOOK_PARAMETER"] == "/slowwhen/discord-webhook-url"
    error_message = "Lambdaの環境変数には、保存場所の名前だけを入れます。"
  }
  assert {
    condition     = length(aws_lambda_function.this.environment[0].variables) == 2
    error_message = "Lambdaの環境変数が増えています。秘密情報でないか確認してください。"
  }
}

run "missing_webhook_url_is_rejected" {
  command = plan
  variables {
    discord_webhook_url = "UNSET"
  }
  expect_failures = [aws_ssm_parameter.webhook]
}

run "other_sites_are_rejected" {
  command = plan
  variables {
    discord_webhook_url = "https://example.com/api/webhooks/1/dummy"
  }
  expect_failures = [aws_ssm_parameter.webhook]
}
