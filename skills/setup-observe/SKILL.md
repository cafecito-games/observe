---
name: setup-observe
description: Install and set up an Observe observability server (github.com/cafecito-games/observe) on a machine — pick an install route (Docker image, Homebrew, platform release archive, or go install), generate secrets, write observe.yaml, run it persistently under systemd/launchd/Docker, and verify ingest and query end to end. Use when asked to install, set up, deploy, self-host, or stand up Observe, or to point a Sentry SDK at a new Observe server.
---

# Set up Observe

Observe is one static `CGO_ENABLED=0` binary that serves two listeners: **ingest on `:8080`**
(public, Sentry SDKs post envelopes here) and **query on `:8081`** (private, the CLI/TUI/Grafana
read from here). Setting it up means installing one binary or image, writing one YAML file,
putting secrets in the environment, and keeping the process alive.

Work through the four steps in order. Each has a reference file; read it before running its
commands rather than improvising from memory.

| Step | Reference |
|---|---|
| 1. Install the binary or pull the image | [references/install.md](references/install.md) |
| 2. Generate secrets and write `observe.yaml` | [references/configure.md](references/configure.md) |
| 3. Keep it running across reboots | [references/service.md](references/service.md) |
| 4. Prove ingest and query actually work | [references/verify.md](references/verify.md) |

## Ask before you install

Three choices change everything downstream, and you cannot infer them from the machine. Ask the
user, in one message, before installing anything:

1. **What is this for?** A local trial they will throw away, or a server that other machines send
   telemetry to? A trial can run in the foreground out of a scratch directory; a server needs a
   persistent data directory, a service manager, and a considered network boundary.
2. **Which install route?** Recommend **Docker** when the host already runs containers or when
   nothing should touch the host toolchain, and **Homebrew or the release archive** when Observe
   should be a plain host service under `systemd`/`launchd`. See
   [references/install.md](references/install.md) for the full comparison and the platform
   constraints — Homebrew ships a **cask, which is macOS-only**.
3. **Which projects?** Every project in `observe.yaml` gets its own id, slug, and DSN public key.
   Ask what they are sending telemetry from (`game-server`, `web-app`, …). At least one project is
   required; the server refuses to start with none.

Then confirm the install command before running it, and confirm again before publishing any port
on a non-loopback address.

## Four things that fail silently

These are the whole reason this skill exists. Each one leaves you with a server that looks healthy.

**1. An unset query token disables query authentication completely.** `query_token_env` naming an
environment variable that is not actually exported is not an error. The server starts, logs
nothing unusual, and serves the *entire* read API — every log line, every event, every project —
to anyone who can reach `:8081`. Verified behaviour:

```
$ env -u OBSERVE_QUERY_TOKEN observe serve --config observe.yaml   # starts fine
$ curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8081/v1/stats
200
```

Step 4 is not complete until an unauthenticated request returns **401**. Treat a `200` as a
failed setup, not a convenience.

**2. A missing data volume throws away every partition.** `data_dir` holds `meta.db`, one SQLite
partition per day, and all attachments. In Docker, a `docker run` with no `-v` writes to an
anonymous volume that container replacement orphans. Nothing warns you; the data is simply gone
on the next `docker run`.

**3. In a container, `query_addr: "127.0.0.1:8081"` is unreachable.** It is the correct value for
a host install and wrong inside a container, where it means "reachable only from inside this
container." Bind `:8081` in a container and keep the port private at the *network* layer instead.

**4. The server's shutdown budget is 15 seconds; Docker's default grace period is 10.** On
`SIGTERM` Observe stops its listeners, drains the ingest queue, and flushes in-memory metric
buckets. Docker can `SIGKILL` through that and drop the newest buckets. Always pass
`--stop-timeout 30` / `stop_grace_period: 30s` / `TimeoutStopSec=30`.

## Secret hygiene

- Secrets live in the environment, never in `observe.yaml`. The config references them by name:
  `query_token_env`, `public_keys_env`, `access_key_env`, `secret_key_env`, `webhook_url_env`.
  The literal `query_token` and `public_keys` keys exist but are for tests — do not use them.
- Generate secrets yourself; do not ask the user to invent them and do not reuse an example value.
- Write them to one `0600` environment file owned by the service user. Never echo a token, DSN, or
  public key into the transcript, a commit, a shell history line, or a summary. When you need to
  show the user their DSN, tell them where to read it from.

## When it is working

Hand back exactly this, and nothing secret:

- the config path, the data directory, and how to restart the service;
- the DSN *shape* for each project (`http://<public_key>@<host>:8080/<project_id>`) plus where the
  key is stored;
- the two environment variables the CLI needs — `OBSERVE_URL` and `OBSERVE_TOKEN`. Note that the
  server reads its token from `OBSERVE_QUERY_TOKEN` while the client reads `OBSERVE_TOKEN`: two
  different names for the same secret, and a frequent cause of unexplained `401`s.

For querying the server once it is up, use the separate **`observe`** skill, which covers
`metrics`, `logs`, `issues`, `traces`, `alerts`, and offline archive queries. To install
`observe-scout` on Linux hosts to send host metrics and logs to this server, use the
**`setup-observe-host`** skill.
