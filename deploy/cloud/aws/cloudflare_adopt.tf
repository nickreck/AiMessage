# One-time: adopts whichever of the domain's two records the owner added by hand in Cloudflare
# before OpenTofu managed them, so the first apply takes it over instead of failing on a duplicate,
# and creates the other. Each import is guarded by its own lookup. Delete this file once that apply
# has run. Every filter is known at plan time, so it also plans on a new setup, where it finds
# nothing and imports nothing. A record already in state at the same id is a no-op.
# If the plan fails because two records import to cloudflare_dns_record.domain_validation (a stale
# validation CNAME left from an earlier certificate), delete the stale CNAME in Cloudflare and re-run.
data "cloudflare_dns_records" "domain" {
  count = var.domain == "" ? 0 : 1

  zone_id = var.cloudflare_zone_id
  type    = "CNAME"
  name    = { exact = var.domain }
}

# The validation record's name holds a token from ACM; its target is always under acm-validations.aws.
data "cloudflare_dns_records" "domain_validation" {
  count = var.domain == "" ? 0 : 1

  zone_id = var.cloudflare_zone_id
  type    = "CNAME"
  match   = "all"
  name    = { endswith = ".${var.domain}" }
  content = { endswith = ".acm-validations.aws" }
}

import {
  for_each = toset(var.domain == "" ? [] : data.cloudflare_dns_records.domain[0].result[*].id)
  to       = cloudflare_dns_record.domain[0]
  id       = "${var.cloudflare_zone_id}/${each.value}"
}

import {
  for_each = toset(var.domain == "" ? [] : data.cloudflare_dns_records.domain_validation[0].result[*].id)
  to       = cloudflare_dns_record.domain_validation[var.domain]
  id       = "${var.cloudflare_zone_id}/${each.value}"
}
