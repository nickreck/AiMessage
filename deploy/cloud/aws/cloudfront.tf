resource "aws_cloudfront_vpc_origin" "service" {
  vpc_origin_endpoint_config {
    name                   = "guild-cloud"
    arn                    = aws_instance.service.arn
    http_port              = 8080
    https_port             = 443
    origin_protocol_policy = "http-only"

    origin_ssl_protocols {
      items    = ["TLSv1.2"]
      quantity = 1
    }
  }
}

# CloudFront creates this security group when it creates the VPC origin. The service accepts
# traffic only from it.
data "aws_security_group" "cloudfront_origin" {
  vpc_id = aws_vpc.main.id

  filter {
    name   = "group-name"
    values = ["CloudFront-VPCOrigins-Service-SG*"]
  }

  depends_on = [aws_cloudfront_vpc_origin.service]
}

resource "aws_vpc_security_group_ingress_rule" "service_from_cloudfront" {
  security_group_id            = aws_security_group.service.id
  description                  = "The service, from the CloudFront VPC origin"
  ip_protocol                  = "tcp"
  from_port                    = 8080
  to_port                      = 8080
  referenced_security_group_id = data.aws_security_group.cloudfront_origin.id
}

resource "aws_cloudfront_distribution" "main" {
  comment         = "Guild cloud"
  enabled         = true
  http_version    = "http2and3"
  is_ipv6_enabled = true
  price_class     = "PriceClass_100"
  aliases         = var.domain == "" ? [] : [var.domain]

  origin {
    origin_id   = "guild-cloud"
    domain_name = aws_instance.service.private_dns

    vpc_origin_config {
      vpc_origin_id            = aws_cloudfront_vpc_origin.service.id
      origin_read_timeout      = 30
      origin_keepalive_timeout = 5
    }
  }

  default_cache_behavior {
    target_origin_id         = "guild-cloud"
    viewer_protocol_policy   = "https-only"
    allowed_methods          = ["GET", "HEAD", "OPTIONS", "PUT", "PATCH", "POST", "DELETE"]
    cached_methods           = ["GET", "HEAD"]
    compress                 = false
    cache_policy_id          = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad" # CachingDisabled
    origin_request_policy_id = "b689b0a8-53d0-40ab-baf2-68738e2966ac" # AllViewerExceptHostHeader
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    # Through the validation, so the domain goes on only once ACM has issued its certificate.
    cloudfront_default_certificate = var.domain == ""
    acm_certificate_arn            = var.domain == "" ? null : aws_acm_certificate_validation.domain[0].certificate_arn
    ssl_support_method             = var.domain == "" ? null : "sni-only"
    minimum_protocol_version       = var.domain == "" ? null : "TLSv1.2_2021"
  }
}
