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
  description = "The host name the service answers at besides CloudFront's, such as api.example.com, with its DNS kept outside AWS. Empty for none. The deploy workflow fills it from the GUILD_CLOUD_DOMAIN repository variable."

  validation {
    condition     = can(regex("^$|^([a-z0-9]([a-z0-9-]*[a-z0-9])?\\.)+[a-z]{2,}$", var.domain))
    error_message = "domain must be empty or a lower-case host name such as api.example.com, with no scheme, path or trailing dot."
  }
}
