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
  mock_resource "linode_volume" {
    defaults = {
      id              = 3001
      filesystem_path = "/dev/disk/by-id/scsi-0Linode_Volume_observe-data"
    }
  }
  mock_resource "linode_object_storage_bucket" {
    defaults = {
      id       = "observe-archive"
      hostname = "observe-prod-archive.us-ord-1.linodeobjects.com"
    }
  }
  mock_resource "linode_object_storage_key" {
    defaults = {
      id         = 4001
      access_key = "test-access-key"
      secret_key = "test-secret-key"
    }
  }
}

mock_provider "cloudflare" {
  mock_resource "cloudflare_dns_record" {
    defaults = { id = "dns-record-1" }
  }
}

variables {
  label                 = "observe-prod"
  region                = "us-ord"
  instance_type         = "g6-nanode-1"
  root_pass             = "test-root-password"
  deploy_ssh_public_key = "ssh-ed25519 AAAAC3NzaTest observe-deploy"
  ssh_allowed_ipv4      = ["198.51.100.4/32"]
  vpc_subnet_id         = "1234"
  vpc_ip                = "10.0.1.9"
  vpc_subnet_cidr       = "10.0.1.0/24"
  data_volume_label     = "observe-data"
  data_volume_size_gb   = 20
  cloudflare_zone_id    = "zone-1"
  hostname              = "observe.example.com"
  observe_version       = "0.4.0"
  query_token           = "test-query-token-with-at-least-32-characters"
  projects = {
    infrastructure = {
      id = "1"
      rate_limits = {
        metrics_per_sec = 2000
      }
    }
    game = {
      id              = "2"
      allowed_origins = ["https://game.example.com"]
    }
  }
  project_keys = {
    infrastructure = "11111111111111111111111111111111"
    game           = "22222222222222222222222222222222"
  }
}

run "plan_builds_opinionated_single_node_stack" {
  command = plan

  assert {
    condition     = linode_firewall.observe.inbound_policy == "DROP" && linode_firewall.observe.outbound_policy == "ACCEPT"
    error_message = "Linode firewall must remain default-deny inbound."
  }

  assert {
    condition = alltrue([
      anytrue([for rule in linode_firewall.observe.inbound : rule.label == "allow-http" && rule.ports == "80"]),
      anytrue([for rule in linode_firewall.observe.inbound : rule.label == "allow-https" && rule.ports == "443"]),
      anytrue([for rule in linode_firewall.observe.inbound : rule.label == "allow-ssh-ipv4" && rule.ports == "22" && contains(rule.ipv4, "10.0.1.0/24")]),
      alltrue([for rule in linode_firewall.observe.inbound : !contains(["8080", "8081"], rule.ports)]),
    ])
    error_message = "Firewall must expose only HTTP/TLS and explicitly scoped SSH, never Observe's origin ports."
  }

  assert {
    condition     = linode_volume.data[0].linode_id == tonumber(linode_instance.observe.id) && linode_volume.data[0].size == 20
    error_message = "Persistent Observe data volume must attach to the VM."
  }

  assert {
    condition = alltrue([
      linode_object_storage_bucket.archive[0].acl == "private",
      one(linode_object_storage_key.archive[0].bucket_access).permissions == "read_write",
    ])
    error_message = "Archive storage must be private and use a bucket-scoped read/write key."
  }

  assert {
    condition     = cloudflare_dns_record.observe.content == "203.0.113.10" && cloudflare_dns_record.observe.proxied == false
    error_message = "Cloudflare DNS must point directly at the Linode by default."
  }

  assert {
    condition     = output.ingest_url == "https://observe.example.com" && output.readiness_url == "https://observe.example.com/v1/readyz"
    error_message = "Deployment outputs must expose stable ingest and readiness coordinates."
  }

  assert {
    condition     = strcontains(nonsensitive(output.cloud_init_user_data), "OBSERVE_ARCHIVE_ACCESS_KEY") && strcontains(nonsensitive(output.cloud_init_user_data), "OBSERVE_SCOUT_PROJECT_KEY")
    error_message = "Runtime bootstrap must receive archive and Scout credentials through root-only environment files."
  }

  assert {
    condition     = local.archive_s3_region == "us-ord-1" && local.archive_endpoint == "https://us-ord-1.linodeobjects.com"
    error_message = "Observe archive signing must use the S3 cluster region derived from the bucket hostname."
  }

  assert {
    condition = alltrue([
      strcontains(local.observe_config, "OBSERVE_PROJECT_KEY_1"),
      strcontains(local.observe_config, "OBSERVE_PROJECT_KEY_2"),
      !strcontains(local.observe_config, "11111111111111111111111111111111"),
      !strcontains(local.observe_config, "22222222222222222222222222222222"),
    ])
    error_message = "observe.yaml must reference environment variables and never inline project keys."
  }
}

run "archive_and_volume_can_be_disabled_for_ephemeral_tests" {
  command = plan

  variables {
    archive_enabled   = false
    data_volume_label = ""
  }

  assert {
    condition     = length(linode_object_storage_bucket.archive) == 0 && length(linode_object_storage_key.archive) == 0 && length(linode_volume.data) == 0
    error_message = "Ephemeral deployments must be able to omit persistent provider resources."
  }
}

run "project_key_set_must_match_projects" {
  command = plan

  variables {
    project_keys = {
      infrastructure = "11111111111111111111111111111111"
    }
  }

  expect_failures = [check.project_keys_match_projects]
}

run "project_ids_must_be_unique" {
  command = plan

  variables {
    projects = {
      infrastructure = { id = "1" }
      game           = { id = "1" }
    }
  }

  expect_failures = [check.project_ids_are_unique]
}
