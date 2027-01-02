terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

variable "endpoint" {
  type    = string
  default = "http://localhost:4566"
}

# Fake credentials, everything points to the local emulator
provider "aws" {
  region                      = "eu-central-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true

  endpoints {
    ec2 = var.endpoint
    iam = var.endpoint
    s3  = var.endpoint
    sts = var.endpoint
  }
}

module "network" {
  source = "../../modules/network"
}

module "s3" {
  source      = "../../modules/s3"
  bucket_name = "paws-invoices-demo"
}

module "iam" {
  source     = "../../modules/iam"
  bucket_arn = module.s3.bucket_arn
}

module "compute" {
  source            = "../../modules/compute-k3s"
  ami_id            = "ami-12345678" # placeholder for the emulator
  subnet_id         = module.network.subnet_id
  security_group_id = module.network.security_group_id
  instance_profile  = module.iam.instance_profile
}