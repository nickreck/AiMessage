variable "region" {
  type        = string
  default     = "us-east-2"
  description = "The AWS region everything runs in."
}

variable "alert_email" {
  type        = string
  sensitive   = true
  description = "Where the budget alarm writes. The deploy workflow fills it from the GUILD_CLOUD_ALERT_EMAIL repository variable."

  validation {
    condition     = can(regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$", var.alert_email))
    error_message = "alert_email must be an email address."
  }
}

variable "domain" {
  type        = string
  default     = ""
  description = "The host name the service answers at besides CloudFront's, such as api.example.com, whose DNS records OpenTofu manages in Cloudflare. Empty for none. The deploy workflow fills it from the GUILD_CLOUD_DOMAIN repository variable."

  validation {
    condition     = can(regex("^$|^([a-z0-9]([a-z0-9-]*[a-z0-9])?\\.)+[a-z]{2,}$", var.domain))
    error_message = "domain must be empty or a lower-case host name such as api.example.com, with no scheme, path or trailing dot."
  }
}

variable "cloudflare_zone_id" {
  type        = string
  default     = ""
  description = "The Cloudflare zone that holds var.domain, where OpenTofu keeps its records. Not secret. The deploy workflow fills it from the GUILD_CLOUD_CLOUDFLARE_ZONE_ID repository variable, or looks it up from var.domain with the Cloudflare token when that variable is empty."

  validation {
    condition     = can(regex("^([0-9a-f]{32})?$", var.cloudflare_zone_id))
    error_message = "cloudflare_zone_id must be empty or a Cloudflare zone id: 32 lower-case hex characters."
  }

  validation {
    condition     = var.domain == "" || var.cloudflare_zone_id != ""
    error_message = "Set GUILD_CLOUD_CLOUDFLARE_ZONE_ID (the Cloudflare zone of the domain) whenever GUILD_CLOUD_DOMAIN is set."
  }
}
