variable "label" {
  type    = string
  default = "observe"
}

variable "region" {
  type = string
}

variable "instance_type" {
  type    = string
  default = "g6-nanode-1"
}

variable "image" {
  type    = string
  default = "linode/ubuntu24.04"
}

variable "root_pass" {
  type      = string
  sensitive = true
}

variable "deploy_ssh_public_key" {
  type    = string
  default = ""
}

variable "ssh_allowed_ipv4" {
  type    = list(string)
  default = []
}

variable "ssh_allowed_ipv6" {
  type    = list(string)
  default = []
}

variable "vpc_subnet_id" {
  type    = string
  default = ""
}

variable "vpc_ip" {
  type    = string
  default = ""
}

variable "vpc_subnet_cidr" {
  type    = string
  default = ""
}

variable "data_volume_label" {
  type    = string
  default = "observe-data"
}

variable "data_volume_size_gb" {
  type    = number
  default = 20
}

variable "cloudflare_zone_id" {
  type = string
}

variable "hostname" {
  type = string
}

variable "cloudflare_proxied" {
  type    = bool
  default = false
}

variable "observe_version" {
  type = string
}

variable "observe_image" {
  type    = string
  default = ""
}

variable "caddy_image" {
  type    = string
  default = "caddy:2.10.2-alpine"
}

variable "query_token" {
  type      = string
  sensitive = true
}

variable "projects" {
  type = map(object({
    id              = string
    strip_ip        = optional(bool, true)
    allowed_origins = optional(list(string), [])
    rate_limits = optional(object({
      metrics_per_sec = optional(number, 0)
      logs_per_sec    = optional(number, 0)
      events_per_min  = optional(number, 0)
      bytes_per_sec   = optional(number, 0)
      items_per_sec   = optional(number, 0)
    }), {})
  }))
}

variable "project_keys" {
  type      = map(string)
  sensitive = true
}

variable "scout_project" {
  type    = string
  default = "infrastructure"
}

variable "environment" {
  type    = string
  default = "prod"
}

variable "retention_days" {
  type    = number
  default = 14
}

variable "max_series_per_project" {
  type    = number
  default = 50000
}

variable "public_query" {
  type    = bool
  default = false
}

variable "archive_enabled" {
  type    = bool
  default = true
}

variable "archive_region" {
  type    = string
  default = ""
}

variable "archive_bucket_label" {
  type    = string
  default = ""
}

variable "archive_prefix" {
  type    = string
  default = "observe"
}

variable "archive_require_before_delete" {
  type    = bool
  default = true
}

variable "alerts_eval_interval" {
  description = "Alert rule evaluation interval."
  type        = string
  default     = "15s"
}

variable "alert_notifiers" {
  description = "Alert notification destinations keyed by name. Exactly one must set default = true. Empty deploys without alerting."
  type = map(object({
    type       = optional(string, "vox")
    mode       = optional(string, "webhook")
    channel_id = optional(string, "")
    default    = optional(bool, false)
    key_id     = optional(string, "")
    team_id    = optional(string, "")
    bundle_id  = optional(string, "")
  }))
  default = {}
}

variable "alert_notifier_secrets" {
  description = "Credential per vox or apns alert notifier: Discord webhook URL, Discord bot token, or APNs .p8 PEM key."
  type        = map(string)
  default     = {}
  sensitive   = true
}

variable "alert_rules" {
  description = "Operator-owned alert rules rendered into alerts.rules in observe.yaml."
  type        = any
  default     = []
}
