# The custom domain: its certificate, the two records in Cloudflare that validate it and point it at
# CloudFront, and the wait for ACM to issue it. Nothing else in the zone is managed here.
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
  domain_validation_options = flatten([for cert in aws_acm_certificate.domain : cert.domain_validation_options])
}

# Cloudflare stores names and targets without the trailing dot ACM gives them; keeping it would
# show a change on every plan. Proxied, the records would break ACM's check and CloudFront's TLS.
resource "cloudflare_dns_record" "domain_validation" {
  for_each = { for o in local.domain_validation_options : o.domain_name => o }

  zone_id = var.cloudflare_zone_id
  name    = trimsuffix(each.value.resource_record_name, ".")
  type    = each.value.resource_record_type
  content = trimsuffix(each.value.resource_record_value, ".")
  ttl     = 1
  proxied = false
  comment = "guild-cloud: ACM validation, managed by OpenTofu"
}

resource "cloudflare_dns_record" "domain" {
  count = var.domain == "" ? 0 : 1

  zone_id = var.cloudflare_zone_id
  name    = var.domain
  type    = "CNAME"
  content = aws_cloudfront_distribution.main.domain_name
  ttl     = 1
  proxied = false
  comment = "guild-cloud: the service on CloudFront, managed by OpenTofu"
}

resource "aws_acm_certificate_validation" "domain" {
  count    = var.domain == "" ? 0 : 1
  provider = aws.us_east_1

  certificate_arn         = aws_acm_certificate.domain[0].arn
  validation_record_fqdns = [for r in cloudflare_dns_record.domain_validation : r.name]

  timeouts {
    create = "30m"
  }
}
