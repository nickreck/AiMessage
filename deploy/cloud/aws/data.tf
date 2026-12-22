data "aws_partition" "current" {}

# The database lives on its own volume. Destroying it is blocked, and if the block is lifted a
# final snapshot is kept.
resource "aws_ebs_volume" "data" {
  availability_zone = aws_subnet.private.availability_zone
  size              = 8
  type              = "gp3"
  encrypted         = true
  final_snapshot    = true

  tags = {
    Name                 = "guild-cloud-data"
    "guild-cloud:backup" = "guild-cloud"
  }

  lifecycle {
    prevent_destroy = true
  }
}

resource "aws_volume_attachment" "data" {
  instance_id = aws_instance.service.id
  volume_id   = aws_ebs_volume.data.id
  device_name = "/dev/sdf"
}

data "aws_iam_policy_document" "dlm_assume" {
  statement {
    effect  = "Allow"
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["dlm.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "snapshots" {
  description        = "Lets Data Lifecycle Manager snapshot the Guild cloud data volume"
  assume_role_policy = data.aws_iam_policy_document.dlm_assume.json
}

resource "aws_iam_role_policy_attachment" "snapshots" {
  role       = aws_iam_role.snapshots.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/service-role/AWSDataLifecycleManagerServiceRole"
}

resource "aws_dlm_lifecycle_policy" "data" {
  description        = "Daily snapshots of the Guild cloud data volume kept for 7 days"
  state              = "ENABLED"
  execution_role_arn = aws_iam_role.snapshots.arn

  policy_details {
    policy_type    = "EBS_SNAPSHOT_MANAGEMENT"
    resource_types = ["VOLUME"]
    target_tags    = { "guild-cloud:backup" = "guild-cloud" }

    schedule {
      name      = "daily"
      copy_tags = true

      create_rule {
        interval      = 24
        interval_unit = "HOURS"
        times         = ["07:00"]
      }

      retain_rule {
        count = 7
      }
    }
  }
}
