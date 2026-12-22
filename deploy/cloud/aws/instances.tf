# Both instances use the latest Amazon Linux 2023 arm64 image when they are created and keep it
# afterwards (ignore_changes), since a new image would replace them.
data "aws_ssm_parameter" "image" {
  name = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64"
}

data "aws_iam_policy_document" "ec2_assume" {
  statement {
    effect  = "Allow"
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "nat" {
  description        = "Guild cloud NAT instance: Systems Manager access only"
  assume_role_policy = data.aws_iam_policy_document.ec2_assume.json
}

resource "aws_iam_role_policy_attachment" "nat_ssm" {
  role       = aws_iam_role.nat.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_instance_profile" "nat" {
  role = aws_iam_role.nat.name
}

# The NAT is a micro, not a nano: nat-setup.sh installs iptables with dnf, and on a nano's 512 MB
# dnf is killed for lack of memory, so the NAT never forwards and the service host stays offline.
resource "aws_instance" "nat" {
  ami                    = nonsensitive(data.aws_ssm_parameter.image.value)
  instance_type          = "t4g.micro"
  iam_instance_profile   = aws_iam_instance_profile.nat.name
  subnet_id              = aws_subnet.public.id
  vpc_security_group_ids = [aws_security_group.nat.id]

  associate_public_ip_address = true
  source_dest_check           = false
  user_data                   = file("${path.module}/nat-setup.sh")
  # User data runs only on an instance's first boot, so a changed nat-setup.sh needs a new NAT.
  user_data_replace_on_change = true

  metadata_options {
    http_endpoint = "enabled"
    http_tokens   = "required"
  }

  root_block_device {
    volume_type           = "gp3"
    encrypted             = true
    delete_on_termination = true
  }

  tags = { Name = "guild-cloud-nat" }

  depends_on = [aws_route.public_default]

  lifecycle {
    ignore_changes = [ami]
  }
}

resource "aws_iam_role" "service" {
  description        = "Guild cloud service host: Systems Manager access and reading its releases"
  assume_role_policy = data.aws_iam_policy_document.ec2_assume.json
}

resource "aws_iam_role_policy_attachment" "service_ssm" {
  role       = aws_iam_role.service.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_role_policy" "service_read_releases" {
  name = "read-releases"
  role = aws_iam_role.service.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = "s3:GetObject"
      Resource = "${aws_s3_bucket.deploy.arn}/releases/*"
    }]
  })
}

resource "aws_iam_instance_profile" "service" {
  role = aws_iam_role.service.name
}

resource "aws_instance" "service" {
  ami                    = nonsensitive(data.aws_ssm_parameter.image.value)
  instance_type          = "t4g.micro"
  iam_instance_profile   = aws_iam_instance_profile.service.name
  subnet_id              = aws_subnet.private.id
  vpc_security_group_ids = [aws_security_group.service.id]

  associate_public_ip_address = false

  metadata_options {
    http_endpoint = "enabled"
    http_tokens   = "required"
  }

  root_block_device {
    volume_type           = "gp3"
    encrypted             = true
    delete_on_termination = true
  }

  tags = { Name = "guild-cloud" }

  depends_on = [aws_route.private_default, aws_route_table_association.private]

  lifecycle {
    ignore_changes = [ami]
  }
}
