variable "bucket_arn" { type = string }

resource "aws_iam_role" "node" {
  name = "paws-node"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "ec2.amazonaws.com" } }]
  })
}

# Least privilege: only this bucket
resource "aws_iam_role_policy" "s3" {
  name = "paws-invoices"
  role = aws_iam_role.node.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Effect = "Allow", Action = ["s3:ListBucket"], Resource = var.bucket_arn },
      { Effect = "Allow", Action = ["s3:GetObject", "s3:PutObject"], Resource = "${var.bucket_arn}/*" }
    ]
  })
}

resource "aws_iam_instance_profile" "node" {
  name = "paws-node"
  role = aws_iam_role.node.name
}

output "instance_profile" { value = aws_iam_instance_profile.node.name }