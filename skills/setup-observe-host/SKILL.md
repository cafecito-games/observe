---
name: setup-observe-host
description: Install and set up observe-scout (github.com/cafecito-games/observe/scout) on a Linux host — choose an install route (.deb, .rpm, release tarball, or go install), configure the Observe project and ingestion key, write observe-scout.yaml and its 0600 env file, validate fail-closed, enable the hardened systemd unit, and verify host metrics and logs arrive end to end through the Observe Query API. Use when asked to monitor a Linux host, install observe-scout, collect host metrics or tail host log files into Observe, or scrape a Prometheus exporter into Observe.
---

# Set up Observe Scout on a Linux host

`observe-scout` is a single static `CGO_ENABLED=0` Linux binary that publishes ~30 host metric
series, tails log files with rotation handling, and optionally scrapes Prometheus `/metrics`
endpoints through a mandatory allowlist — delivering everything to an Observe ingest server over
the Sentry envelope protocol.

Work through the four steps in order. Each has a reference file; read it before running its
commands rather than improvising from memory.

| Step | Reference |
| --- | --- |
| 1. Install `observe-scout` (`.deb`, `.rpm`, tarball, or `go install`) | [references/install.md](references/install.md) |
| 2. Create project/key on the server, write config & env file, and `validate` | [references/configure.md](references/configure.md) |
| 3. Configure permissions and enable the `systemd` unit | [references/service.md](references/service.md) |
| 4. Prove host metrics (and logs) arrived through the Query API | [references/verify.md](references/verify.md) |

## Ask before you install

Four choices change everything downstream, and you cannot infer them all from the host. Ask the
user, in one message, before installing anything (unless they already gave you the answers):

1. **Where is the Observe server?** You need the ingest URL (`observe.endpoint`, e.g.
   `https://observe.internal:8080`), the target project ID and slug (or whether to add a dedicated
   `host` project on the server), and how to reach the Query API (`OBSERVE_URL` + `OBSERVE_TOKEN`)
   for Step 4 verification.
2. **Which install route?** Recommend **`.deb`** on Debian/Ubuntu, **`.rpm`** on
   RHEL/Fedora/Rocky/Alma, and the **release tarball** only when no package manager is available.
3. **Which log files (if any) should be tailed?** Ask for file paths/globs, format
   (`plain` | `json` | `logfmt`), and service names. Note that scout reads files only — **journald
   is not supported** (`sdjournal` requires CGO).
4. **Any Prometheus `/metrics` exporters on this host to scrape?** If yes, get the local URL
   (e.g. `http://127.0.0.1:9187/metrics`) so you can inspect it with `observe-scout scrape --dry-run`
   and build an explicit `allow` list.

## Four things that fail silently

These are the exact failure modes this skill exists to prevent:

**1. Running `observe-scout` with no data arriving in Observe.** A bad project key, wrong project
ID, or blocked firewall lets `systemd` keep the service `active (running)` while envelopes fail
delivery in the background. Step 4 is **not** complete until you read a real `host.cpu.utilization`
and `host.scout.uptime_seconds` sample back through the Observe Query API. Treat "no data" as a
**failed setup**, never report success optimistically.

**2. Unreadable log files do not crash startup.** Scout runs unprivileged as `observe-scout`. On
Debian/Ubuntu the package adds it to `adm`; on RHEL-family distros or for custom app log groups,
files may be unreadable. Scout stays up and reports the count in `host.scout.unreadable_files`.
Check `observe-scout health --json` and fix permissions with a `SupplementaryGroups=` drop-in or
ACLs before finishing.

**3. Zero-match log globs are a warning, not an error.** A typo in `logs.sources[].paths` passes
`validate` with a warning and reports `host.scout.sources_matched == 0`. Inspect warnings from
`observe-scout validate --json` and confirm `sources_matched >= 1` for every active log source.

**4. Unfiltered Prometheus scraping is forbidden.** Every `metrics.scrape` entry requires an
explicit, non-empty `allow` list with no `*` wildcards to stay inside Observe's ~120 series/server
budget. Always discover metric names first with `observe-scout scrape --url <url> --dry-run`.

## Secret hygiene

- Never inline the project key in `observe-scout.yaml`. Always reference it by variable name via
  `observe.project_key_env` (default `OBSERVE_SCOUT_PROJECT_KEY`).
- Store the key in `/etc/observe-scout/observe-scout.env` owned by `observe-scout:observe-scout`
  with mode `0600`.
- Never echo the project key or `OBSERVE_TOKEN` into the transcript, logs, shell history, or final
  summary.
- Use the project's **public ingestion key** (`public_keys_env` on the server), never the server's
  Query API bearer token (`OBSERVE_QUERY_TOKEN`).

## Operational contracts

Authoritative details live in [`docs/scout.md`](../../docs/scout.md):

- Log delivery is **at-least-once** (checkpoint written only after `sdk.Flush()` succeeds; see
  [At-least-once delivery and duplicate window](../../docs/scout.md#at-least-once-delivery-and-duplicate-window)).
- Under backpressure, **logs pause** without advancing offsets while **metrics drop and gap** (see
  [Metrics gap vs. logs pause](../../docs/scout.md#metrics-gap-vs-logs-pause)).

## When it is working

Hand back only non-secret operational details:

- installed version (`observe-scout version --json`) and install route;
- config path (`/etc/observe-scout/observe-scout.yaml`), env file path
  (`/etc/observe-scout/observe-scout.env`), checkpoint path (`/var/lib/observe-scout/offsets.json`),
  and service management commands (`systemctl status|restart observe-scout`);
- verified `server_id`, project slug, and the Query API readback confirmation (host metrics,
  `host.scout.uptime_seconds`, and any configured log sources or scrape targets);
- suggested server-side alert rules (`absence` dead-man switch and `sources_matched == 0`) from
  `docs/scout.md`.

For setting up the Observe server itself, use the separate **`setup-observe`** skill. For querying
metrics, logs, and alerts once data is flowing, use the **`observe`** skill.
