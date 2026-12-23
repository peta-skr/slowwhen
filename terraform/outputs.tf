output "function_name" {
  description = "手動で1回動かすときに使う関数名"
  value       = aws_lambda_function.this.function_name
}

output "log_group" {
  description = "失敗の詳しい理由が残る場所"
  value       = aws_cloudwatch_log_group.lambda.name
}
