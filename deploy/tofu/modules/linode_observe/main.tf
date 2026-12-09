locals {
  observe_image        = var.observe_image != "" ? var.observe_image : "ghcr.io/cafecito-games/observe:v${var.observe_version}"
  archive_region       = var.archive_region != "" ? var.archive_region : var.region
  archive_bucket_name  = var.archive_bucket_label != "" ? var.archive_bucket_label : "${var.label}-archive"
  archive_endpoint     = var.archive_enabled ? "https://${trimsuffix(trimprefix(linode_object_storage_bucket.archive[0].hostname, "${linode_object_storage_bucket.archive[0].label}."), "/")}" : ""
  archive_s3_region    = var.archive_enabled ? replace(trimprefix(local.archive_endpoint, "https://"), ".linodeobjects.com", "") : ""
  sorted_project_slugs = sort(keys(var.projects))
  project_env_names = {
    for index, slug in local.sorted_project_slugs : slug => "OBSERVE_PROJECT_KEY_${index + 1}"
  }
  rendered_projects = [
    for slug in local.sorted_project_slugs : merge(
      {
        id              = var.projects[slug].id
        slug            = slug
        public_keys_env = [local.project_env_names[slug]]
        strip_ip        = var.projects[slug].strip_ip
      },
      length(var.projects[slug].allowed_origins) > 0 ? {
        allowed_origins = var.projects[slug].allowed_origins
      } : {},
      anytrue([
        var.projects[slug].rate_limits.metrics_per_sec > 0,
        var.projects[slug].rate_limits.logs_per_sec > 0,
        var.projects[slug].rate_limits.events_per_min > 0,
        var.projects[slug].rate_limits.bytes_per_sec > 0,
        var.projects[slug].rate_limits.items_per_sec > 0,
        ]) ? {
        rate_limits = var.projects[slug].rate_limits
      } : {},
    )
  ]
  observe_config = yamlencode({
    server = {
      ingest_addr     = "127.0.0.1:8080"
      query_addr      = "127.0.0.1:8081"
      query_token_env = "OBSERVE_QUERY_TOKEN"
    }
    storage = merge(
      {
        data_dir               = "/var/lib/observe"
        retention_days         = var.retention_days
        max_series_per_project = var.max_series_per_project
        flush_interval         = "500ms"
      },
      var.archive_enabled ? {
        archive = {
          enabled               = true
          endpoint              = local.archive_endpoint
          region                = local.archive_s3_region
          bucket                = linode_object_storage_bucket.archive[0].label
          prefix                = var.archive_prefix
          access_key_env        = "OBSERVE_ARCHIVE_ACCESS_KEY"
          secret_key_env        = "OBSERVE_ARCHIVE_SECRET_KEY"
          require_before_delete = var.archive_require_before_delete
        }
      } : {},
    )
    projects = local.rendered_projects
  })
  observe_env_lines = concat(
    ["OBSERVE_QUERY_TOKEN=${var.query_token}"],
    [for slug in local.sorted_project_slugs : "${local.project_env_names[slug]}=${try(var.project_keys[slug], "")}"],
    var.archive_enabled ? [
      "OBSERVE_ARCHIVE_ACCESS_KEY=${linode_object_storage_key.archive[0].access_key}",
      "OBSERVE_ARCHIVE_SECRET_KEY=${linode_object_storage_key.archive[0].secret_key}",
    ] : [],
  )
  observe_env = "${join("\n", local.observe_env_lines)}\n"

  scout_project_id = try(var.projects[var.scout_project].id, "")
  scout_config = yamlencode({
    observe = {
      endpoint        = "https://${var.hostname}"
      project_id      = local.scout_project_id
      project_key_env = "OBSERVE_SCOUT_PROJECT_KEY"
      environment     = var.environment
      service         = "observe-host"
    }
    metrics = {
      interval   = "10s"
      collectors = ["cpu", "memory", "load", "disk", "network", "host"]
      disk = {
        ignore_fs_types = ["tmpfs", "devtmpfs", "overlay", "squashfs"]
      }
      network = {
        ignore_interfaces = ["lo", "veth*", "docker*"]
      }
    }
    logs = {
      checkpoint_path   = "/var/lib/observe-scout/offsets.json"
      fingerprint_bytes = 1024
      sources           = []
    }
  })
  scout_env = "OBSERVE_SCOUT_PROJECT_KEY=${try(var.project_keys[var.scout_project], "")}\n"

  ssh_ipv4 = distinct(concat(var.ssh_allowed_ipv4, var.vpc_subnet_cidr != "" ? [var.vpc_subnet_cidr] : []))
}

check "project_keys_match_projects" {
  assert {
    condition     = sort(keys(var.project_keys)) == local.sorted_project_slugs
    error_message = "project_keys must contain exactly the same keys as projects."
  }
}

check "project_ids_are_unique" {
  assert {
    condition     = length(distinct([for project in values(var.projects) : project.id])) == length(var.projects)
    error_message = "every Observe project must have a unique id."
  }
}

check "project_keys_are_valid" {
  assert {
    condition = alltrue([
      for key in values(var.project_keys) : length(key) >= 16 && !strcontains(key, "\n") && !strcontains(key, "\r")
    ])
    error_message = "project keys must be at least 16 characters and contain no newlines."
  }
}

check "scout_project_exists" {
  assert {
    condition     = contains(local.sorted_project_slugs, var.scout_project)
    error_message = "scout_project must name one of the configured projects."
  }
}

check "vpc_configuration_complete" {
  assert {
    condition     = var.vpc_subnet_id == "" || var.vpc_ip != ""
    error_message = "vpc_ip is required when vpc_subnet_id is set."
  }
}

module "cloud_init" {
  source = "../cloud_init_observe"

  hostname              = var.hostname
  observe_image         = local.observe_image
  caddy_image           = var.caddy_image
  observe_version       = var.observe_version
  observe_config        = local.observe_config
  observe_env           = local.observe_env
  scout_config          = local.scout_config
  scout_env             = local.scout_env
  data_volume_label     = var.data_volume_label
  deploy_ssh_public_key = var.deploy_ssh_public_key
  public_query          = var.public_query
}

resource "linode_instance" "observe" {
  label     = var.label
  region    = var.region
  type      = var.instance_type
  image     = var.image
  root_pass = var.root_pass

  interface {
    purpose = "public"
  }

  dynamic "interface" {
    for_each = var.vpc_subnet_id != "" ? [var.vpc_subnet_id] : []
    content {
      purpose   = "vpc"
      subnet_id = interface.value
      ipv4 {
        vpc = var.vpc_ip
      }
    }
  }

  metadata {
    user_data = base64encode(module.cloud_init.user_data)
  }

  lifecycle {
    ignore_changes = [metadata]
  }
}

resource "linode_volume" "data" {
  count = var.data_volume_label != "" ? 1 : 0

  label     = var.data_volume_label
  region    = var.region
  size      = var.data_volume_size_gb > 0 ? var.data_volume_size_gb : null
  linode_id = linode_instance.observe.id

  lifecycle {
    prevent_destroy = true
  }
}

resource "linode_firewall" "observe" {
  label = "${var.label}-fw"

  inbound_policy  = "DROP"
  outbound_policy = "ACCEPT"

  inbound {
    label    = "allow-http"
    action   = "ACCEPT"
    protocol = "TCP"
    ports    = "80"
    ipv4     = ["0.0.0.0/0"]
    ipv6     = ["::/0"]
  }

  inbound {
    label    = "allow-https"
    action   = "ACCEPT"
    protocol = "TCP"
    ports    = "443"
    ipv4     = ["0.0.0.0/0"]
    ipv6     = ["::/0"]
  }

  dynamic "inbound" {
    for_each = length(local.ssh_ipv4) > 0 ? [1] : []
    content {
      label    = "allow-ssh-ipv4"
      action   = "ACCEPT"
      protocol = "TCP"
      ports    = "22"
      ipv4     = local.ssh_ipv4
    }
  }

  dynamic "inbound" {
    for_each = length(var.ssh_allowed_ipv6) > 0 ? [1] : []
    content {
      label    = "allow-ssh-ipv6"
      action   = "ACCEPT"
      protocol = "TCP"
      ports    = "22"
      ipv6     = var.ssh_allowed_ipv6
    }
  }

  linodes = [linode_instance.observe.id]
}

resource "cloudflare_dns_record" "observe" {
  zone_id = var.cloudflare_zone_id
  name    = var.hostname
  type    = "A"
  content = tolist(linode_instance.observe.ipv4)[0]
  ttl     = var.cloudflare_ttl
  proxied = var.cloudflare_proxied
}

resource "linode_object_storage_bucket" "archive" {
  count = var.archive_enabled ? 1 : 0

  region = local.archive_region
  label  = local.archive_bucket_name
  acl    = "private"
}

resource "linode_object_storage_key" "archive" {
  count = var.archive_enabled ? 1 : 0

  label = "${local.archive_bucket_name}-observe"

  bucket_access {
    bucket_name = linode_object_storage_bucket.archive[0].label
    region      = local.archive_region
    permissions = "read_write"
  }
}
