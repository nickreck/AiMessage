output "cloudfront_url" {
  description = "The address Macs and phones use as the cloud URL"
  value       = "https://${aws_cloudfront_distribution.main.domain_name}"
}

output "vpc_id" {
  description = "The VPC the service runs in"
  value       = aws_vpc.main.id
}

output "instance_id" {
  description = "The service host"
  value       = aws_instance.service.id
}

output "data_volume_id" {
  description = "The EBS volume holding the database"
  value       = aws_ebs_volume.data.id
}

output "deploy_bucket" {
  description = "Where the deploy workflow stages releases"
  value       = aws_s3_bucket.deploy.bucket
}

output "public_url" {
  description = "The address Guild should ship: the custom domain once it is on the distribution, else CloudFront's"
  value       = local.domain_certificate_issued ? "https://${var.domain}" : "https://${aws_cloudfront_distribution.main.domain_name}"
}

output "domain" {
  description = "The custom domain, or empty for none"
  value       = var.domain
}

output "domain_certificate_status" {
  description = "The ACM status of the custom domain's certificate (PENDING_VALIDATION, ISSUED, ...), or empty for no domain"
  value       = local.domain_certificate_status
}

output "domain_validation_records" {
  description = "The DNS records that prove the custom domain to ACM, to add at its DNS provider"
  value = flatten([for cert in aws_acm_certificate.domain : [for o in cert.domain_validation_options : {
    name  = o.resource_record_name
    type  = o.resource_record_type
    value = o.resource_record_value
  }]])
}

output "domain_cname_target" {
  description = "Where the custom domain's CNAME points"
  value       = aws_cloudfront_distribution.main.domain_name
}
