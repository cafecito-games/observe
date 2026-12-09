output "user_data" {
  description = "Rendered cloud-init user data. Contains secrets and must be treated as sensitive."
  value       = "#cloud-config\n${yamlencode(local.cloud_config)}"
  sensitive   = true
}

output "caddyfile" {
  description = "Rendered Caddy configuration, exposed for contract tests and deployment tooling."
  value       = local.caddyfile
}

output "observe_service" {
  description = "Rendered Observe systemd unit."
  value       = local.observe_service
}

output "caddy_service" {
  description = "Rendered Caddy systemd unit."
  value       = local.caddy_service
}
