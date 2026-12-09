output "public_ip" {
  description = "Observe VM public IPv4 address."
  value       = tolist(linode_instance.observe.ipv4)[0]
}

output "hostname" {
  description = "Public Observe hostname."
  value       = var.hostname
}

output "ingest_url" {
  description = "Public ingestion base URL."
  value       = "https://${var.hostname}"
}

output "query_url" {
  description = "Query base URL when public_query is enabled; otherwise use a private tunnel to 127.0.0.1:8081."
  value       = var.public_query ? "https://${var.hostname}" : "http://127.0.0.1:8081"
}

output "readiness_url" {
  description = "Public unauthenticated readiness endpoint suitable for an external uptime monitor."
  value       = "https://${var.hostname}/v1/readyz"
}

output "project_dsns" {
  description = "Sentry-compatible DSNs keyed by project slug. Public project keys are embedded in these values."
  value = {
    for slug in local.sorted_project_slugs : slug => "https://${try(var.project_keys[slug], "")}@${var.hostname}/${var.projects[slug].id}"
  }
  sensitive = true
}

output "archive_bucket" {
  description = "Archive bucket label when archival is enabled."
  value       = var.archive_enabled ? linode_object_storage_bucket.archive[0].label : ""
}

output "data_volume_id" {
  description = "Persistent data volume ID when configured."
  value       = var.data_volume_label != "" ? linode_volume.data[0].id : ""
}

output "rendered_caddyfile" {
  description = "Rendered reverse-proxy configuration for tests and operational inspection."
  value       = module.cloud_init.caddyfile
}

output "cloud_init_user_data" {
  description = "Rendered cloud-init payload for integration tooling. Contains secrets."
  value       = module.cloud_init.user_data
  sensitive   = true
}
