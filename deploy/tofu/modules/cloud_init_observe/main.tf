locals {
  data_volume_device_path = var.data_volume_label != "" ? "/dev/disk/by-id/scsi-0Linode_Volume_${var.data_volume_label}" : ""

  caddyfile = join("\n", compact([
    "${var.hostname} {",
    "\tencode zstd gzip",
    "",
    "\thandle /api/* {",
    "\t\treverse_proxy 127.0.0.1:8080",
    "\t}",
    "",
    "\thandle /v1/healthz {",
    "\t\treverse_proxy 127.0.0.1:8081",
    "\t}",
    "",
    "\thandle /v1/readyz {",
    "\t\treverse_proxy 127.0.0.1:8081",
    "\t}",
    var.public_query ? <<-EOT

	handle /v1/* {
		reverse_proxy 127.0.0.1:8081
	}

	handle /prom/* {
		reverse_proxy 127.0.0.1:8081
	}

	handle /loki/* {
		reverse_proxy 127.0.0.1:8081
	}
EOT
    : "",
    "",
    "\thandle {",
    "\t\trespond 404",
    "\t}",
    "}",
    "",
  ]))

  observe_service = templatefile("${path.module}/templates/observe.service.tftpl", {
    observe_image = var.observe_image
  })
  caddy_service = templatefile("${path.module}/templates/observe-caddy.service.tftpl", {
    caddy_image = var.caddy_image
  })
  bootstrap = templatefile("${path.module}/templates/bootstrap.sh.tftpl", {
    data_volume_device_path = local.data_volume_device_path
    observe_version         = var.observe_version
  })

  cloud_config = {
    write_files = [
      {
        path        = "/etc/observe/observe.yaml"
        owner       = "root:root"
        permissions = "0644"
        content     = var.observe_config
      },
      {
        path        = "/etc/observe/observe.env"
        owner       = "root:root"
        permissions = "0600"
        content     = var.observe_env
      },
      {
        path        = "/etc/observe/Caddyfile"
        owner       = "root:root"
        permissions = "0644"
        content     = local.caddyfile
      },
      {
        path        = "/usr/local/share/observe-deploy/observe-scout.yaml"
        owner       = "root:root"
        permissions = "0644"
        content     = var.scout_config
      },
      {
        path        = "/usr/local/share/observe-deploy/observe-scout.env"
        owner       = "root:root"
        permissions = "0600"
        content     = var.scout_env
      },
      {
        path        = "/etc/systemd/system/observe.service"
        owner       = "root:root"
        permissions = "0644"
        content     = local.observe_service
      },
      {
        path        = "/etc/systemd/system/observe-caddy.service"
        owner       = "root:root"
        permissions = "0644"
        content     = local.caddy_service
      },
      {
        path        = "/usr/local/sbin/bootstrap-observe"
        owner       = "root:root"
        permissions = "0750"
        content     = local.bootstrap
      },
      {
        path        = "/root/.ssh/authorized_keys"
        owner       = "root:root"
        permissions = "0600"
        content     = var.deploy_ssh_public_key != "" ? "${var.deploy_ssh_public_key}\n" : ""
      },
    ]
    runcmd = [
      ["/usr/local/sbin/bootstrap-observe"],
    ]
  }
}
