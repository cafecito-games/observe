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

run "alerting_is_absent_until_notifiers_are_declared" {
  command = plan

  assert {
    condition     = !strcontains(local.observe_config, "alerts")
    error_message = "observe.yaml must declare no alerts block when no notifier is configured."
  }
}

run "alert_notifiers_and_rules_render_with_env_backed_credentials" {
  command = plan

  variables {
    alert_notifiers = {
      game-alerts = {
        type    = "vox"
        mode    = "webhook"
        default = true
      }
      infra-critical = {
        type       = "vox"
        mode       = "bot"
        channel_id = "123456789012345678"
      }
      ios-oncall = {
        type      = "apns"
        key_id    = "ABC123DEF0"
        team_id   = "TEAM123456"
        bundle_id = "com.cafecito.observe"
      }
    }
    alert_notifier_secrets = {
      game-alerts    = "https://discord.com/api/webhooks/123456789012345678/webhook-token"
      infra-critical = "discord-bot-token"
      ios-oncall     = "-----BEGIN PRIVATE KEY-----\nkey\n-----END PRIVATE KEY-----"
    }
    alert_rules = [
      {
        id              = "host-disk-full"
        type            = "metric_threshold"
        severity        = "critical"
        project         = "infrastructure"
        metric          = "host.disk.utilization"
        agg             = "max"
        window          = "5m"
        op              = ">"
        threshold       = 90
        for             = "5m"
        repeat_interval = "1h"
        notify          = "infra-critical"
      },
    ]
  }

  assert {
    condition = alltrue([
      strcontains(local.observe_config, "\"alerts\":"),
      strcontains(local.observe_config, "\"eval_interval\": \"15s\""),
      strcontains(local.observe_config, "host-disk-full"),
      strcontains(local.observe_config, "\"channel_id\": \"123456789012345678\""),
    ])
    error_message = "observe.yaml must render the alerts block with its notifiers and operator rules."
  }

  assert {
    condition = alltrue([
      strcontains(local.observe_config, "\"webhook_url_env\": \"OBSERVE_ALERT_SECRET_1\""),
      strcontains(local.observe_config, "\"bot_token_env\": \"OBSERVE_ALERT_SECRET_2\""),
      strcontains(local.observe_config, "\"signing_key_env\": \"OBSERVE_ALERT_SECRET_3\""),
    ])
    error_message = "alert credentials must be referenced through environment variables."
  }

  assert {
    condition = alltrue([
      !strcontains(local.observe_config, "webhook-token"),
      !strcontains(local.observe_config, "discord-bot-token"),
      !strcontains(local.observe_config, "BEGIN PRIVATE KEY"),
    ])
    error_message = "observe.yaml must never inline a Discord or APNs credential."
  }

  assert {
    condition = alltrue([
      strcontains(nonsensitive(output.cloud_init_user_data), "OBSERVE_ALERT_SECRET_1"),
      strcontains(nonsensitive(output.cloud_init_user_data), "OBSERVE_ALERT_SECRET_3"),
    ])
    error_message = "alert credentials must reach the host through the root-only environment file."
  }

  # docker run --env-file is line-oriented, so a multiline APNs PEM must be
  # written as a single line of literal \n escapes or the key is truncated.
  assert {
    condition     = strcontains(nonsensitive(local.observe_env), "OBSERVE_ALERT_SECRET_3=-----BEGIN PRIVATE KEY-----\\nkey\\n-----END PRIVATE KEY-----")
    error_message = "a multiline APNs signing key must be escaped onto a single environment-file line."
  }

  assert {
    condition = length([
      for line in split("\n", nonsensitive(local.observe_env)) : line if line != ""
    ]) == 8
    error_message = "every observe.env entry must occupy exactly one line."
  }
}

run "alert_notifiers_require_exactly_one_default" {
  command = plan

  variables {
    alert_notifiers = {
      game-alerts    = { type = "vox", mode = "webhook", default = true }
      infra-critical = { type = "vox", mode = "webhook", default = true }
    }
    alert_notifier_secrets = {
      game-alerts    = "https://discord.com/api/webhooks/1/a"
      infra-critical = "https://discord.com/api/webhooks/2/b"
    }
  }

  expect_failures = [check.exactly_one_default_alert_notifier]
}

run "alert_notifier_secrets_must_cover_every_notifier" {
  command = plan

  variables {
    alert_notifiers = {
      game-alerts = { type = "vox", mode = "webhook", default = true }
    }
    alert_notifier_secrets = {}
  }

  expect_failures = [
    check.alert_notifier_secrets_match_notifiers,
    check.alert_notifier_secrets_are_present,
  ]
}

run "vox_bot_notifiers_must_declare_a_channel" {
  command = plan

  variables {
    alert_notifiers = {
      infra-critical = { type = "vox", mode = "bot", default = true }
    }
    alert_notifier_secrets = {
      infra-critical = "discord-bot-token"
    }
  }

  expect_failures = [check.vox_bot_notifiers_have_channel_id]
}

run "discord_credentials_must_be_single_line" {
  command = plan

  variables {
    alert_notifiers = {
      game-alerts = { type = "vox", mode = "webhook", default = true }
    }
    alert_notifier_secrets = {
      game-alerts = "https://discord.com/api/webhooks/1/a\ntrailing"
    }
  }

  expect_failures = [check.vox_notifier_secrets_are_single_line]
}

run "alert_rules_must_route_to_a_declared_notifier" {
  command = plan

  variables {
    alert_notifiers = {
      game-alerts = { type = "vox", mode = "webhook", default = true }
    }
    alert_notifier_secrets = {
      game-alerts = "https://discord.com/api/webhooks/1/a"
    }
    alert_rules = [
      {
        id     = "typo-destination"
        type   = "new_issue"
        notify = "does-not-exist"
      },
    ]
  }

  expect_failures = [check.alert_rules_reference_known_notifiers]
}
