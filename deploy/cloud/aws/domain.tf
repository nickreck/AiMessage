# The certificate for var.domain. Nothing here waits for it: the first apply leaves it pending
# validation, the owner adds the DNS records the deploy's job summary lists, and the first apply
# after ACM has issued it puts the domain on the distribution.
resource "aws_acm_certificate" "domain" {
  count    = var.domain == "" ? 0 : 1
  provider = aws.us_east_1

  domain_name       = var.domain
  validation_method = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

locals {
  domain_certificate_status = try(aws_acm_certificate.domain[0].status, "")
  domain_certificate_issued = var.domain != "" && local.domain_certificate_status == "ISSUED"
}
