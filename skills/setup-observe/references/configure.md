# Configuring Observe

One YAML file plus environment variables. Start from [`configs/example.yaml`][example] for a host
install or [`configs/container.yaml`][container] for Docker, then cut everything the user did not
ask for. Archival and alert rules are optional and both add ways to fail closed —
leave them out of a first setup.

## Generate the secrets first

Two kinds, both random, neither ever written into the YAML:

```sh
openssl rand -hex 32    # query token: one per server
openssl rand -hex 16    # DSN public key: one per project (32 hex chars, Sentry's shape)
```

Write them straight into an environment file and never into the transcript:

```sh
install -m 0600 /dev/null /etc/observe/observe.env
{
  printf 'OBSERVE_QUERY_TOKEN=%s\n' "$(openssl rand -hex 32)"
  printf 'OBSERVE_KEY_GAME_SERVER=%s\n' "$(openssl rand -hex 16)"
} >> /etc/observe/observe.env
```

Use `/etc/observe/observe.env` for a system service, `~/.config/observe/env` for a per-user one,
and a `.env` beside `docker-compose.yaml` for Docker. `0600`, owned by whoever runs the server.

## Minimal working config

```yaml
server:
  ingest_addr: ":8080"                  # public: Sentry SDKs post envelopes here
  query_addr: "127.0.0.1:8081"          # host install. In a container use ":8081"
  query_token_env: OBSERVE_QUERY_TOKEN

storage:
  data_dir: /var/lib/observe
  retention_days: 14

projects:
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_GAME_SERVER]
    strip_ip: true
```

That is genuinely all of it. Everything else has a usable default.

## Field reference

### `server`

| Key | Default | Notes |
|---|---|---|
| `ingest_addr` | `:8080` | Sentry envelope endpoint. Needs to be reachable by your SDKs. |
| `query_addr` | `127.0.0.1:8081` | Read API, SSE log tail, Grafana endpoints. **Set `:8081` in a container.** |
| `query_token_env` | — | Name of the variable holding the bearer token. **If it resolves empty, auth is off entirely.** |
| `max_envelope_bytes` | 20 MiB | Decompressed cap; zip-bomb protection. |
| `max_attachment_bytes` | 10 MiB | Per attachment. |
| `queue_size` | 2048 | Ingest queue depth before backpressure drops. |

### `storage`

| Key | Default | Notes |
|---|---|---|
| `data_dir` | `./data` | The default is relative to the working directory — fine for a trial, wrong for a service. Always set it explicitly. Observe creates `partitions/` and `attachments/` and `meta.db` under it. |
| `retention_days` | 14 | Pruning deletes a whole day's file: O(1), no `VACUUM`. |
| `max_series_per_project` | 50000 | Cardinality guard. |
| `flush_interval` | `500ms` | Metric bucket flush cadence. |

### `projects` — the only required section

At least one, or the server refuses to start. Per project:

- `id` — **required**, and must be unique. This is the number in the DSN path and in
  `POST /api/{project_id}/envelope/`. Strings; `"1"`, `"2"` are conventional.
- `slug` — human name used by every CLI `--project` flag. Must be unique. Defaults to `id`.
- `public_keys_env` — list of variable *names*. Each resolves to one accepted DSN public key.
  More than one lets you rotate keys with no downtime.
- `strip_ip` — defaults to **`true`**. Leave it on unless the user asks for client IPs.
- `allowed_origins` — required for browser SDKs; CORS preflight is rejected without it.
- `rate_limits` — optional `metrics_per_sec`, `logs_per_sec`, `events_per_min`.

### Secrets resolve at load time, and failure is loud

`public_keys_env` is read once when the config loads. If the variable is not exported, the key
list is empty and the server **refuses to start**:

```
load config: projects[0] (1): at least one public key is required
```

That message names the project index and id but not the variable, which makes it a confusing
first failure. It almost always means the environment file was not loaded — `EnvironmentFile=`
missing from the unit, `-e` missing from `docker run`, or a shell that never exported it.

This fail-closed behaviour is the *opposite* of `query_token_env`, which fails **open**. Do not
assume a clean startup means both secrets landed; only step 4's `401` check proves the token did.

## Hand out the DSN

```
http://<public_key>@<ingest_host>:8080/<project_id>
```

So project `id: "1"` with `OBSERVE_KEY_GAME_SERVER` set gives
`http://<that key>@observe.internal:8080/1`. Put HTTPS in front of it — a reverse proxy,
Cloudflare Tunnel, or a private mesh — before anything on the public internet uses it, and then
the DSN becomes `https://…` with no port.

Standard Sentry SDKs take it unmodified:

```go
sentry.Init(sentry.ClientOptions{
    Dsn:         os.Getenv("OBSERVE_DSN"),
    Release:     "game-server@1.4.2",
    Environment: "production",
})
```

## The network boundary

Ingest and query have genuinely different exposure, and conflating them is the main way a setup
goes wrong:

- **`:8080` ingest** is meant to be reachable. It is defended by per-project DSN keys, payload
  caps, per-project rate limits, and CORS allowlists.
- **`:8081` query** serves every read API — all logs, all events, all projects — plus the
  Grafana-compatible Prometheus and Loki endpoints, behind *one static bearer token*. Bind it to
  loopback or a private/Tailscale address. If something else must reach it, put it behind a
  reverse proxy with its own authentication rather than widening the bind address.

## Check the config before starting a service

There is no `--dry-run`, so load it in the foreground and watch for a clean start:

```sh
set -a; . /etc/observe/observe.env; set +a
observe serve --config /etc/observe/observe.yaml
```

An invalid config exits non-zero with a `load config: …` line and changes nothing on disk.

A **valid** config, however, prints *nothing at all*: the default `--log-level` is `warn`, and the
startup line is `info`. Silence means it worked. Pass `--log-level info` while setting up so you
can see what it bound:

```
level=INFO msg="starting observe server" ingest_addr=127.0.0.1:8080 query_addr=127.0.0.1:8081 projects=1 alert_rules=0 archive_enabled=false
```

Confirm those addresses and the project count match what you intended, then interrupt it and move
on to [service.md](service.md). Leave `--log-level info` in the service definition; a server that
logs nothing is indistinguishable from a server that never started.

[example]: https://github.com/cafecito-games/observe/blob/main/configs/example.yaml
[container]: https://github.com/cafecito-games/observe/blob/main/configs/container.yaml
