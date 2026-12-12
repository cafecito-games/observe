# Observe Scout

[![Go Reference](https://pkg.go.dev/badge/github.com/cafecito-games/observe/scout.svg)](https://pkg.go.dev/github.com/cafecito-games/observe/scout)

`observe-scout` is the resident Linux host telemetry agent for
[Observe](https://github.com/cafecito-games/observe). It samples host metrics (~30 series by
default), tails log files with rotation handling, and optionally scrapes Prometheus `/metrics`
endpoints through a mandatory allowlist — delivering everything to an Observe ingest server over
the Sentry envelope protocol via [`sdk/go`](../sdk/go).

- **Independently versioned.** A nested module (`github.com/cafecito-games/observe/scout`, tagged
  `scout/vX.Y.Z`) so edge hosts never carry the Observe server, SQLite engine, TUI, or S3 archiver.
- **Pure Go, `CGO_ENABLED=0`.** Single static Linux binary (`amd64` / `arm64`) packaged as `.deb`,
  `.rpm`, and `.tar.gz` with a hardened `systemd` unit.
- **Bounded by design.** ~30 default host series (inside Observe's ~120 series/server budget),
  mandatory non-wildcard `allow` lists on Prometheus scrape targets, and interface/filesystem
  exclusions out of the box.
- **Observable failures.** Always-on `host.scout.*` self-observability series and local
  `observe-scout health --json` surface unreadable files, zero-match globs, collector errors, and
  flush failures instead of failing silently.

> **Operator reference:** For installation, full configuration defaults, `host.scout.*` series
> meanings, alert rules, log permissions, the at-least-once delivery contract, and troubleshooting,
> see [`docs/scout.md`](../docs/scout.md).

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/observe-scout` | Cobra CLI (`run`, `validate`, `health`, `scrape`, `version`), universal `--json`, strict stdout/stderr separation |
| `config` | YAML loading with unknown-field rejection, default application, env-referenced secrets, and fail-closed validation |
| `collect` | `Collector` and `Sink` interfaces, Linux host collectors (`cpu`, `memory`, `load`, `disk`, `network`, `host`), always-on `scout` self-observability, and panic-isolated runner |
| `collect/delta` | Monotonic-counter delta calculation with reset detection and stale-key eviction |
| `collect/promscrape` | Pure-Go Prometheus text exposition (`0.0.4`) parser, mandatory allowlist/label filter, and `--dry-run` preview |
| `tail` | Content-fingerprinted log file tailer with rotation/truncation handling, multiline joining, and `plain`/`json`/`logfmt` parsing |
| `tail/checkpoint` | Atomic `tmp` + `rename` offset persistence keyed by opening-byte fingerprint and file size |
| `publish` | Only package that imports `sdk/go`; adapts metrics and checkpoint-after-flush log batches to the SDK |
| `packaging` | Default config, env file, hardened `systemd` unit, and package maintainer scripts |

Neither `collect` nor `tail` imports `sdk/go`, so both are unit-testable with in-memory doubles and
no network.

## CLI commands

```sh
observe-scout run --config /etc/observe-scout/observe-scout.yaml
observe-scout validate --config /etc/observe-scout/observe-scout.yaml --json
observe-scout health --config /etc/observe-scout/observe-scout.yaml --json
observe-scout scrape --url http://127.0.0.1:9187/metrics --dry-run --json
observe-scout version --json
```

Exit codes: `0` success, `1` runtime or validation failure, `2` usage or flag error.

## Operational contracts

Key behavioral contracts — documented authoritatively in [`docs/scout.md`](../docs/scout.md):

- **At-least-once log delivery and recovery:** Checkpoints advance only after `sdk.Flush()`
  succeeds, with explicit state transitions (`queued`, `flushing`, `retrying`,
  `delivered_save_pending`, `closed`) distinguishing ambiguous flush wait timeouts from terminal
  delivery failures that trigger `ResetClient` and batch replay. See
  [At-least-once delivery and duplicate window](../docs/scout.md#at-least-once-delivery-and-duplicate-window)
  and [`docs/logs.md`](../docs/logs.md).
- **Metrics gap vs. logs pause:** Under backpressure, metrics drop while logs pause without
  advancing offsets. See
  [Metrics gap vs. logs pause](../docs/scout.md#metrics-gap-vs-logs-pause).
- **No journald support:** Scout reads files only; `sdjournal` requires CGO and Observe stays
  `CGO_ENABLED=0`. See [Why journald is not supported](../docs/scout.md#why-journald-is-not-supported).

## Versioning

`scout/` is versioned independently of the root server module and `sdk/go`:

- Module tags use `scout/vX.Y.Z` (`go get github.com/cafecito-games/observe/scout@vX.Y.Z`).
- Release `.deb`, `.rpm`, and `.tar.gz` artifacts are versioned from the root release tag `vX.Y.Z`.

## Development

From the repository root (every `scout:*` target runs with `GOWORK=off`):

```sh
task scout:build         # CGO_ENABLED=0 build
task scout:test          # unit tests
task scout:test:race     # unit tests with race detector
task scout:vet           # go vet
task scout:lint          # golangci-lint (including exported symbol doc checks)
task scout:header:check  # MIT license header check
task scout:tidy:check    # verify go.mod/go.sum and print module graph
task scout:integration   # black-box end-to-end test against a live Observe server
task ci                  # full CI across root, sdk/go, and scout
```

Never commit a `go.work` file or a parent-to-child `replace` directive.

## License

MIT. See [LICENSE](../LICENSE).
