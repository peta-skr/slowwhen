# ロググループを先に作っておく。Lambdaに任せると、保存期間が無期限になり、
# terraform destroy のあとにも残ってしまう。
resource "aws_cloudwatch_log_group" "lambda" {
  name              = "/aws/lambda/slowwhen"
  retention_in_days = 14
}

locals {
  bootstrap  = "${path.module}/../dist/bootstrap" # make build で作る
  lambda_zip = "${path.module}/../dist/lambda.zip"
}

data "archive_file" "lambda" {
  # ファイルが無いときは読み飛ばす。こうしないと、distを消したあとに terraform destroy が失敗する
  count = fileexists(local.bootstrap) ? 1 : 0

  type             = "zip"
  source_file      = local.bootstrap
  output_path      = local.lambda_zip
  output_file_mode = "0755" # Windowsで作っても実行できるようにする
}

resource "aws_lambda_function" "this" {
  function_name = "slowwhen"
  role          = aws_iam_role.lambda.arn

  filename         = local.lambda_zip
  source_code_hash = one(data.archive_file.lambda[*].output_base64sha256)

  runtime       = "provided.al2023" # Goは、OSだけのランタイムで動かす
  handler       = "bootstrap"
  architectures = ["arm64"] # x86より2割安い
  memory_size   = 128
  timeout       = 60

  environment {
    variables = {
      # URLそのものではなく、保存場所の名前だけを渡す
      WEBHOOK_PARAMETER = aws_ssm_parameter.webhook.name
      REGIONS           = join(",", var.scan_regions)
    }
  }

  logging_config {
    log_format = "Text" # プログラムがJSONで出力するので、二重に包まない
    log_group  = aws_cloudwatch_log_group.lambda.name
  }

  lifecycle {
    precondition {
      condition     = fileexists(local.bootstrap)
      error_message = "dist/bootstrap がありません。先に make build を実行してください。"
    }
  }
}

# 失敗してもLambdaに再実行させない(初期値は2回)。
# 再実行のたびに有料の費用APIを呼び直すことになるため、送り直しはプログラムの中で行う。
resource "aws_lambda_function_event_invoke_config" "this" {
  function_name                = aws_lambda_function.this.function_name
  maximum_retry_attempts       = 0
  maximum_event_age_in_seconds = 3600
}

resource "aws_scheduler_schedule" "daily" {
  name                         = "slowwhen-daily"
  schedule_expression          = var.schedule
  schedule_expression_timezone = "Asia/Tokyo"

  flexible_time_window {
    mode = "OFF"
  }

  target {
    arn      = aws_lambda_function.this.arn
    role_arn = aws_iam_role.scheduler.arn

    # Lambdaを呼び出せなかったときの再試行。この時点では費用APIをまだ呼んでいない
    retry_policy {
      maximum_retry_attempts       = 3
      maximum_event_age_in_seconds = 3600
    }
  }
}
