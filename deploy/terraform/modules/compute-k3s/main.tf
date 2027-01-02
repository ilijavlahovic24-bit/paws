variable "ami_id" { type = string }
variable "subnet_id" { type = string }
variable "security_group_id" { type = string }
variable "instance_profile" { type = string }
variable "instance_type" {
  type    = string
  default = "t3.small"
}

resource "aws_instance" "k3s" {
  ami                    = var.ami_id
  instance_type          = var.instance_type
  subnet_id              = var.subnet_id
  vpc_security_group_ids = [var.security_group_id]
  iam_instance_profile   = var.instance_profile
  user_data              = <<-EOF
    #!/bin/sh
    curl -sfL https://get.k3s.io | sh -
  EOF

  metadata_options {
    http_tokens = "required" # IMDSv2 only
  }

  tags = { Name = "paws-k3s" }
}