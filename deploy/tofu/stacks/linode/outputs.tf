output "public_ip" {
  value = module.observe.public_ip
}

output "ingest_url" {
  value = module.observe.ingest_url
}

output "query_url" {
  value = module.observe.query_url
}

output "readiness_url" {
  value = module.observe.readiness_url
}

output "project_dsns" {
  value     = module.observe.project_dsns
  sensitive = true
}

output "archive_bucket" {
  value = module.observe.archive_bucket
}

output "data_volume_id" {
  value = module.observe.data_volume_id
}
