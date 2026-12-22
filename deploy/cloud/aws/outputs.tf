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
