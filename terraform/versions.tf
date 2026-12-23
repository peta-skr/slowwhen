terraform {
  # 秘密情報をstateに残さない「書き込み専用」の引数(value_wo)に 1.11 以上が必要
  required_version = ">= 1.11"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    archive = {
      source  = "hashicorp/archive"
      version = "~> 2.0"
    }
  }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = { Project = "slowwhen" }
  }
}
