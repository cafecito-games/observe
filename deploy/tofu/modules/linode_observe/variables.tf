variable "label" {
  description = "Linode instance and resource label prefix."
  type        = string
  default     = "observe"

  validation {
    condition     = can(regex("^[A-Za-z0-9_-]+$", var.label))
    error_message = "label may contain only letters, digits, underscores, and hyphens."
  }
}

variable "region" {
  description = "Linode compute region."
  type        = string
}

variable "instance_type" {
  description = "Linode instance type."
  type        = string
  default     = "g6-nanode-1"
}

variable "image" {
  description = "Linode image slug. The bootstrap currently supports Debian-family images."
  type        = string
  default     = "linode/ubuntu24.04"
}

variable "root_pass" {
  description = "Initial Linode root password."
  type        = string
  sensitive   = true
}

variable "deploy_ssh_public_key" {
  description = "Optional OpenSSH authorized_keys line for deployment access."
  type        = string
  default     = ""
}

variable "ssh_allowed_ipv4" {
  description = "IPv4 CIDRs allowed to reach SSH. Empty disables public IPv4 SSH."
  type        = list(string)
  default     = []
}

variable "ssh_allowed_ipv6" {
  description = "IPv6 CIDRs allowed to reach SSH. Empty disables public IPv6 SSH."
  type        = list(string)
  default     = []
}

variable "vpc_subnet_id" {
  description = "Optional Linode VPC subnet ID."
  type        = string
  default     = ""
}

variable "vpc_ip" {
  description = "Static VPC IPv4 address, required when vpc_subnet_id is set."
  type        = string
  default     = ""
}

variable "vpc_subnet_cidr" {
  description = "Optional VPC CIDR allowed to reach SSH."
  type        = string
  default     = ""
}

variable "data_volume_label" {
  description = "Optional persistent Linode Block Storage volume label. Empty stores data on the instance root disk."
  type        = string
  default     = ""

  validation {
    condition     = var.data_volume_label == "" || can(regex("^[A-Za-z0-9_-]+$", var.data_volume_label))
    error_message = "data_volume_label may contain only letters, digits, underscores, and hyphens."
  }
}

variable "data_volume_size_gb" {
  description = "Block Storage volume size in GB. Zero uses the provider default."
  type        = number
  default     = 0
}

variable "cloudflare_zone_id" {
  description = "Cloudflare zone ID used for the Observe A record."
  type        = string
}

variable "hostname" {
  description = "Fully-qualified public Observe hostname."
  type        = string

  validation {
    condition     = can(regex("^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$", var.hostname))
    error_message = "hostname must be a fully-qualified DNS hostname without a scheme or path."
  }
}

variable "cloudflare_proxied" {
  description = "Proxy the record through Cloudflare. DNS-only is recommended so Caddy terminates TLS directly."
  type        = bool
  default     = false
}

variable "cloudflare_ttl" {
  description = "Cloudflare DNS TTL. Use 1 for automatic."
  type        = number
  default     = 1
}

variable "observe_version" {
  description = "Observe release version without a leading v."
  type        = string

  validation {
    condition     = can(regex("^[0-9]+\\.[0-9]+\\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$", var.observe_version))
    error_message = "observe_version must be a release version without a leading v, for example 0.4.0."
  }
}

variable "observe_image" {
  description = "Optional pinned Observe container image. Empty uses the matching GHCR release tag."
  type        = string
  default     = ""
}

variable "caddy_image" {
  description = "Pinned Caddy container image. Pin a digest in production."
  type        = string
  default     = "caddy:2.10.2-alpine"
}

variable "query_token" {
  description = "Bearer token protecting the Observe Query API."
  type        = string
  sensitive   = true

  validation {
    condition     = length(var.query_token) >= 32 && !strcontains(var.query_token, "\n") && !strcontains(var.query_token, "\r")
    error_message = "query_token must be at least 32 characters and contain no newlines."
  }
}

variable "projects" {
  description = "Observe project definitions keyed by slug. Project keys are supplied separately in project_keys."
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

  validation {
    condition     = length(var.projects) > 0
    error_message = "at least one Observe project is required."
  }
}

variable "project_keys" {
  description = "Project public keys keyed exactly like projects. Values are kept out of observe.yaml."
  type        = map(string)
  sensitive   = true
}

variable "scout_project" {
  description = "Project slug used by observe-scout on the Observe host."
  type        = string
  default     = "infrastructure"
}

variable "environment" {
  description = "Environment label emitted by the host Scout."
  type        = string
  default     = "prod"
}

variable "retention_days" {
  description = "Local Observe retention in days."
  type        = number
  default     = 14
}

variable "max_series_per_project" {
  description = "Maximum unique metric series accepted per project."
  type        = number
  default     = 50000
}

variable "public_query" {
  description = "Expose authenticated Query, Prometheus, and Loki paths through Caddy. Health paths remain public."
  type        = bool
  default     = false
}

variable "archive_enabled" {
  description = "Create a private Linode Object Storage bucket and archive sealed partitions."
  type        = bool
  default     = true
}

variable "archive_region" {
  description = "Linode Object Storage region. Defaults to the compute region when empty."
  type        = string
  default     = ""
}

variable "archive_bucket_label" {
  description = "Linode Object Storage archive bucket label. Defaults to <label>-archive when empty."
  type        = string
  default     = ""
}

variable "archive_prefix" {
  description = "Object key prefix for Observe archives."
  type        = string
  default     = "observe"
}

variable "archive_require_before_delete" {
  description = "Refuse retention deletion until a partition has been archived."
  type        = bool
  default     = true
}

variable "alerts_eval_interval" {
  description = "Alert rule evaluation interval."
  type        = string
  default     = "15s"
}

variable "alert_notifiers" {
  description = <<-EOT
    Alert notification destinations keyed by name, rendered into alerts.notifiers in
    observe.yaml. Exactly one destination must set default = true. Credentials are supplied
    separately in alert_notifier_secrets and reach the server as environment variables, never
    inline in observe.yaml. Leave empty to deploy without alerting.
  EOT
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

  validation {
    condition     = alltrue([for name in keys(var.alert_notifiers) : can(regex("^[a-z0-9][a-z0-9_-]{0,63}$", name))])
    error_message = "alert notifier names must match ^[a-z0-9][a-z0-9_-]{0,63}$."
  }

  validation {
    condition     = alltrue([for notifier in values(var.alert_notifiers) : contains(["vox", "apns", "noop"], notifier.type)])
    error_message = "alert notifier type must be vox, apns, or noop."
  }

  validation {
    condition = alltrue([
      for notifier in values(var.alert_notifiers) :
      notifier.type != "vox" || contains(["webhook", "bot"], notifier.mode)
    ])
    error_message = "vox alert notifiers must use mode webhook or bot."
  }
}

variable "alert_notifier_secrets" {
  description = <<-EOT
    Credential per alert notifier, keyed exactly like the vox and apns entries in
    alert_notifiers: the Discord webhook URL in webhook mode, the Discord bot token in bot
    mode, or the APNs .p8 PEM private key for an apns destination.
  EOT
  type        = map(string)
  default     = {}
  sensitive   = true
}

variable "alert_rules" {
  description = <<-EOT
    Operator-owned alert rules rendered into alerts.rules in observe.yaml. Each entry is an
    alert rule object as documented in server/configs/example.yaml; the server validates rule
    shape fail-closed at startup.
  EOT
  type        = any
  default     = []
}
