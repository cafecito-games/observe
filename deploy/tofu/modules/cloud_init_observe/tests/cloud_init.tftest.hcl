variables {
  hostname              = "observe.example.com"
  observe_image         = "ghcr.io/cafecito-games/observe:v0.4.0"
  caddy_image           = "caddy:2.10.2-alpine"
  observe_version       = "0.4.0"
  observe_config        = "server:\n  ingest_addr: 127.0.0.1:8080\n"
  observe_env           = "OBSERVE_QUERY_TOKEN=test-query-token-with-at-least-32-characters\n"
  scout_config          = "observe:\n  endpoint: https://observe.example.com\n"
  scout_env             = "OBSERVE_SCOUT_PROJECT_KEY=test-project-key\n"
  data_volume_label     = "observe-data"
  deploy_ssh_public_key = "ssh-ed25519 AAAAC3NzaTest observe-deploy"
}

run "private_query_renders_hardened_runtime" {
  command = plan

  assert {
    condition     = strcontains(output.caddyfile, "handle /api/*") && strcontains(output.caddyfile, "handle /v1/readyz")
    error_message = "Caddy must expose ingest and readiness routes."
  }

  assert {
    condition     = !strcontains(output.caddyfile, "handle /v1/*") && !strcontains(output.caddyfile, "handle /prom/*")
    error_message = "Private-query mode must not expose authenticated query routes."
  }

  assert {
    condition     = strcontains(output.observe_service, "--network host") && strcontains(output.observe_service, "--user 65532:65532") && strcontains(output.observe_service, "TimeoutStopSec=40s")
    error_message = "Observe service must use the hardened runtime and preserve the graceful shutdown budget."
  }

  assert {
    condition     = strcontains(nonsensitive(output.user_data), "/dev/disk/by-id/scsi-0Linode_Volume_observe-data")
    error_message = "Cloud-init must mount the named data volume."
  }

  assert {
    condition     = strcontains(nonsensitive(output.user_data), "version='0.4.0'") && strcontains(nonsensitive(output.user_data), "observe-scout_$${version}_linux_$${scout_arch}.deb")
    error_message = "Cloud-init must install the Scout package from the matching Observe release."
  }

  assert {
    condition     = strcontains(nonsensitive(output.user_data), "unauthenticated /v1/stats returned")
    error_message = "Bootstrap must fail closed when Query authentication is disabled."
  }
}

run "public_query_exposes_authenticated_routes" {
  command = plan

  variables {
    public_query = true
  }

  assert {
    condition     = strcontains(output.caddyfile, "handle /v1/*") && strcontains(output.caddyfile, "handle /prom/*") && strcontains(output.caddyfile, "handle /loki/*")
    error_message = "Public-query mode must proxy every authenticated query surface."
  }
}
