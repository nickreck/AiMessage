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
