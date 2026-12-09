terraform {
  required_version = ">= 1.8.0"

  required_providers {
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.0"
    }
    linode = {
      source  = "linode/linode"
      version = "~> 3.0"
    }
  }
}
