# The Guild cloud's AWS infrastructure and the custom domain's records in Cloudflare, run with
# OpenTofu by deploy.sh (see .github/workflows/cloud-deploy.yml). The state bucket is passed with
# -backend-config.
terraform {
  required_version = ">= 1.10"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.0"
    }
  }

  backend "s3" {
    key          = "guild-cloud/terraform.tfstate"
    encrypt      = true
    use_lockfile = true
  }
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      app = "guild-cloud"
    }
  }
}

# CloudFront takes certificates only from us-east-1.
provider "aws" {
  alias  = "us_east_1"
  region = "us-east-1"

  default_tags {
    tags = {
      app = "guild-cloud"
    }
  }
}

# The token comes from CLOUDFLARE_API_TOKEN in the environment, so it is never in the configuration.
provider "cloudflare" {}
