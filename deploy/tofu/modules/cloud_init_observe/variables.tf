variable "hostname" {
  description = "Public DNS hostname served by Caddy."
  type        = string
}

variable "observe_image" {
  description = "Pinned Observe server container image reference."
  type        = string
}

variable "caddy_image" {
  description = "Pinned Caddy container image reference."
  type        = string
}

variable "observe_version" {
  description = "Observe release version without a leading v, used to install observe-scout."
  type        = string
}

variable "observe_config" {
  description = "Rendered observe.yaml content."
  type        = string
}

variable "observe_env" {
  description = "Rendered root-only Observe environment file."
  type        = string
  sensitive   = true
}

variable "scout_config" {
  description = "Rendered observe-scout.yaml content."
  type        = string
}

variable "scout_env" {
  description = "Rendered root-only Scout environment file."
  type        = string
  sensitive   = true
}

variable "data_volume_label" {
  description = "Optional attached Linode Block Storage volume label. Empty uses the instance root disk."
  type        = string
  default     = ""
}

variable "deploy_ssh_public_key" {
  description = "Optional OpenSSH authorized_keys line for root deployment access."
  type        = string
  default     = ""
}

variable "public_query" {
  description = "Expose authenticated Query, Prometheus, and Loki routes through Caddy."
  type        = bool
  default     = false
}
