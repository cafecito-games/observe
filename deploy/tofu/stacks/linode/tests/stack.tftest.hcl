mock_provider "linode" {
  mock_resource "linode_instance" {
    defaults = {
      id   = 1001
      ipv4 = ["203.0.113.10"]
    }
  }
  mock_resource "linode_firewall" {
    defaults = { id = 2001 }
  }
}

mock_provider "cloudflare" {
  mock_resource "cloudflare_dns_record" {
    defaults = { id = "dns-record-1" }
  }
}

variables {
  label              = "observe-test"
  region             = "us-ord"
  root_pass          = "test-root-password"
  cloudflare_zone_id = "zone-1"
  hostname           = "observe.example.com"
  observe_version    = "0.4.0"
  query_token        = "test-query-token-with-at-least-32-characters"
  archive_enabled    = false
  data_volume_label  = ""
  public_query       = true
  projects = {
    infrastructure = { id = "1" }
  }
  project_keys = {
    infrastructure = "11111111111111111111111111111111"
  }
}

run "reference_stack_wires_public_module" {
  command = plan

  assert {
    condition     = output.public_ip == "203.0.113.10"
    error_message = "Reference stack must forward the Linode public IP."
  }

  assert {
    condition     = output.query_url == "https://observe.example.com" && output.readiness_url == "https://observe.example.com/v1/readyz"
    error_message = "Reference stack must forward public Query and readiness coordinates."
  }
}
