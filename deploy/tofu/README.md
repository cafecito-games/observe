# Observe on Linode with OpenTofu

This directory contains Observe's opinionated single-node production deployment. Linode is the
reference provider: the reusable module and checked-in stack provision compute, a default-deny
firewall, optional persistent Block Storage, Cloudflare DNS, private Linode Object Storage
archives, Caddy TLS, and `observe-scout` host telemetry.

The deployment intentionally remains secret-manager-neutral. Boveda, another secret manager, or
an operator may resolve values before invoking OpenTofu. Sensitive inputs and rendered cloud-init
still enter OpenTofu state; use an encrypted, access-controlled remote backend and treat state as
a production secret.

## What the stack creates

- One Debian-family Linode VM running Docker.
- Observe and Caddy as pinned containers supervised by systemd.
- `observe-scout` as the matching native release package and hardened systemd service.
- A default-deny Linode firewall exposing only TCP 80/443 and explicitly allowlisted SSH.
- An optional persistent Block Storage volume mounted at `/var/lib/observe`.
- One DNS-only Cloudflare A record so Caddy terminates TLS directly.
- An optional private Object Storage bucket and bucket-scoped read/write key for sealed archives.
- Public `/v1/healthz` and `/v1/readyz`; the authenticated Query API stays private by default.
- Optional Discord and APNs alert notifiers with operator-owned alert rules, off until declared.

Observe's `8080` ingest and `8081` Query listeners bind to loopback and are never opened by the
Linode firewall. Caddy routes `/api/*` to ingest. Set `public_query = true` only when remote CLI,
Grafana, or enrolled-device access is required; bearer authentication remains mandatory.

With the default private Query mode, use an SSH tunnel for operator access:

```sh
ssh -L 8081:127.0.0.1:8081 root@<public-ip>
observe stats --url http://127.0.0.1:8081 --token "$OBSERVE_QUERY_TOKEN"
```

## Requirements

- OpenTofu 1.8 or newer.
- A Linode token with Linodes, Firewalls, Volumes, and Object Storage read/write access.
- A Cloudflare token with DNS edit access to the selected zone.
- An existing remote-state backend for production use.
- A published Observe release. Server and Scout versions are intentionally kept identical.

Provider credentials are read normally from `LINODE_TOKEN` and `CLOUDFLARE_API_TOKEN`.

## Apply the reference stack

```sh
cd deploy/tofu/stacks/linode
cp terraform.tfvars.example terraform.tfvars
# Replace every placeholder. Prefer TF_VAR_* or a Boveda-backed wrapper for secrets.
tofu init
tofu plan
tofu apply
```

The example deliberately shows sensitive fields but `.gitignore` excludes real `*.tfvars` files.
Do not commit root passwords, Query tokens, or project keys.

After apply:

```sh
tofu output readiness_url
tofu output -json project_dsns
curl -fsS "$(tofu output -raw readiness_url)"
```

The cloud-init bootstrap refuses to complete unless local `/v1/readyz` succeeds and an
unauthenticated `/v1/stats` request returns `401`. This catches the most dangerous Query-token
misconfiguration before the host is considered provisioned.

## Alerting

Alerting is off until `alert_notifiers` declares at least one destination. Exactly one must set
`default = true`. Rules go in `alert_rules`, and credentials go in `alert_notifier_secrets`, keyed
by notifier name:

```hcl
alert_notifiers = {
  oncall = { type = "vox", mode = "webhook", default = true }
}

alert_notifier_secrets = {
  oncall = "https://discord.com/api/webhooks/..."
}
```

Each credential is written only to the root-only `/etc/observe/observe.env` and referenced from
`observe.yaml` as `webhook_url_env`, `bot_token_env`, or `signing_key_env`, so no secret is ever
rendered into `observe.yaml`. Supported destinations are `vox` in `webhook` or `bot` mode, `apns`,
and `noop`.

`observe.env` is read by `docker run --env-file`, which is line-oriented, so a multiline APNs `.p8`
PEM is written as a single line of literal `\n` escapes and converted back to newlines by the
server. Paste the key as-is; Discord webhook URLs and bot tokens must be single-line.

Discord delivery runs inside `observe-server` over HTTPS in both modes, so the deployment needs no
`vox` binary on the host or in the container image. `apns` additionally needs `key_id`, `team_id`,
and `bundle_id`.

The stack fails closed before apply if a notifier is missing its credential, if zero or several
destinations are default, if a `bot`-mode destination has no `channel_id`, if an `apns` destination
is incomplete, or if a rule's `notify` names a destination that is not declared. Rule bodies
themselves are validated by `observe-server` at startup.

Rules declared here are operator-owned and are never modified by submitted rule sets. See
[docs/alerts.md](../../docs/alerts.md).

## Persistence and replacement

`data_volume_label` defaults to a persistent Block Storage volume. The volume carries
`/var/lib/observe`, has `prevent_destroy`, and survives instance replacement. Removing it from
configuration requires deliberately removing that lifecycle protection first; this is designed
to make accidental telemetry deletion noisy.

Cloud-init is first-boot configuration. The module ignores metadata drift on a running Linode,
matching the immutable-host model rather than pretending a user-data edit reconfigured the VM.
To apply a new Observe version or rendered runtime configuration, review the plan and replace the
VM while retaining the data volume:

```sh
tofu apply -replace=module.observe.linode_instance.observe
```

This is a single-node deployment and replacement is a maintenance window. Caddy obtains a fresh
certificate after replacement; Observe opens the existing volume and continues from its stored
SQLite partitions.

## Archives are not a complete backup

Observe archive storage contains sealed daily partitions and attachments. It does not by itself
constitute a complete hot backup of `meta.db` or today's open partition. Keep the persistent
volume protected and establish a separate volume/host backup policy appropriate to the deployment.

## External monitoring

Point a monitor outside the Linode failure domain at the `readiness_url` output. Scout reports
host degradation into Observe, but it cannot announce the total loss of its own server. For a
stronger live test, run [`scripts/live-test.sh`](scripts/live-test.sh) after applying an ephemeral
stack; it exercises readiness, authentication, ingest/query round-trip, restart, and persistence.

## Tests

```sh
task tofu:format:check
task tofu:lint
task tofu:test
```

The contract tests use mocked Linode and Cloudflare providers and make no cloud changes. They
assert the public network surface, persistent-volume attachment, archive-key scope, rendered
systemd shutdown behavior, Caddy routing, Scout version alignment, the Query-auth fail-closed
bootstrap check, and that alert notifiers render with environment-backed credentials and fail
closed on misconfiguration.
