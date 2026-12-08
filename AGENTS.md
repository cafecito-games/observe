# Repository Guidelines

## Project Structure and Module Organization

- `cmd/observe/` contains the Cobra CLI (`serve`, `tui`, `top`, `describe`, `stats`, `projects`, `metrics`, `logs`, `issues`, `events`, `feedback`, `traces`, `sessions`, `alerts`, `archive`) with universal `--json` output and strict stdout/stderr separation.
- `pkg/client/` exposes the Go HTTP client for Observe's Query API and SSE live log tailing.
- `internal/model/` defines shared domain records, query filters, and response types.
- `internal/config/` loads and fail-closed validates `observe.yaml` and environment secrets.
- `internal/protocol/` implements Sentry envelope framing, DSN authentication, compression, IP scrubbing, fingerprinting, and item decoders (`trace_metric`, `log`, `event`, `attachment`, `feedback`, `user_report`, `transaction`, `session`, `client_report`).
- `internal/sketch/` implements a pure-Go mergeable DDSketch with compact binary encoding for metric quantiles.
- `internal/storage/` implements daily-partitioned pure-Go SQLite (`modernc.org/sqlite`), `meta.db`, 10-second/1-minute metric rollups, FTS5 log search, attachment storage, retention pruning, and offline archive querying.
- `internal/archive/` compresses sealed daily partitions and attachments with `zstd` and syncs them to S3-compatible Linode Object Storage.
- `internal/alerts/` evaluates metric threshold, log rate, new issue, and absence rules, parses and validates submitted `alerts.yaml` rule sets, reloads stored rule sets with prune-on-delete resolution, and routes Discord notifications via `vox` through a named notifier registry.
- `internal/grafana/` exposes Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`) compatible read APIs.
- `internal/charts/` renders pure-Go Unicode Braille line charts, sparklines, and horizontal bar charts.
- `internal/tui/` implements the Bubble Tea interactive TUI (`observe tui` / `observe top`).
- `internal/server/` wires the split Ingest (`:8080`) and Query (`:8081`) HTTP servers, rate limiting, CORS, and graceful shutdown.
- `internal/sdkintegration/` holds the black-box round trip that runs the Go SDK as a separate process against a live server and reads every record back through the Query API (`task sdk:integration`).
- `internal/scoutintegration/` holds the black-box round trip that runs `observe-scout` as a separate process against a live server and reads host metrics, logs, and scraped series back through the Query API (`task scout:integration`).
- `internal/alertsintegration/` holds the black-box round trip that submits alert rule sets via the real `observe` CLI binary against a live server and verifies evaluation, per-destination notification routing, and prune-on-delete resolution (`task alerts:integration`).
- `sdk/go/` is the first-party Go producer SDK: an independently versioned nested module (`github.com/cafecito-games/observe/sdk/go`, tagged `sdk/go/vX.Y.Z`) with no third-party runtime dependencies (`testify` is test-only), no Sentry-named public API, and the envelope wire format confined to its internal `wire` package.
- `scout/` is the Linux host telemetry agent (`observe-scout`): an independently versioned nested module (`github.com/cafecito-games/observe/scout`, tagged `scout/vX.Y.Z`) containing host collectors (`collect/`), monotonic counter delta tracking (`collect/delta/`), allowlisted Prometheus `/metrics` scraping (`collect/promscrape/`), content-fingerprinted log tailing (`tail/` and `tail/checkpoint/`), `sdk/go` publishing (`publish/`), fail-closed YAML configuration (`config/`), native package assets (`packaging/`), and the Cobra CLI (`cmd/observe-scout/`).
- `ios/` is the native iOS client (versioned with the Observe server rather than independently tagged, and completely outside the Go module graph): a Swift 6 SwiftPM package with four targets (`ObserveKit`, `ObserveUI`, `ObserveFeatures`, and test-only `ObserveTestKit`), Swift Testing suites, and a thin Xcode app shell in `ios/App/` (`ObserveApp`, generated from `ios/App/project.yml`).

## Build, Test, and Development Commands

Use Go 1.26 or later, Task, and golangci-lint v2. Run these commands from the repository root.

- `task ci` runs formatting checks, module tidiness, copyright header checks, vet, lint, race tests, and a `CGO_ENABLED=0` build, for the root module, `sdk/go`, and `scout/`.
- `task build` compiles all packages with `CGO_ENABLED=0`.
- `task test` runs the full test suite without caching; `task test:race` runs with `-race`.
- `task format` formats Go files and tidies module dependencies.
- `task header:fix` adds missing MIT copyright headers (`Copyright (c) 2026 Cafecito Games LLC` / `SPDX-License-Identifier: MIT`).
- `task sdk:build`, `sdk:test`, `sdk:test:race`, `sdk:vet`, `sdk:lint`, `sdk:header:check`, and `sdk:tidy:check` operate on `sdk/go` alone, always with `GOWORK=off`. `task sdk:integration` runs the live round trip.
- `task scout:build`, `scout:test`, `scout:test:race`, `scout:vet`, `scout:lint`, `scout:header:check`, and `scout:tidy:check` operate on `scout/` alone, always with `GOWORK=off`. `task scout:integration` runs the live round trip. Never commit a `go.work` or a parent-to-child `replace` directive.
- `task ios:build`, `ios:test`, `ios:lint`, `ios:format`, `ios:format:check`, and `ios:project` operate on `ios/` on macOS using Xcode (`xcodebuild` with local `ios/.build/DerivedData`), SwiftLint, `swift format`, and XcodeGen. These are intentionally excluded from `task ci` so Go CI stays Linux-only.

## Coding Style and Naming

Use tabs for Go indentation and standard Go naming. Use MixedCaps for identifiers, avoid uncommon abbreviations in variable names, and document exported symbols in `pkg/`, `sdk/go`, and `scout/`. Every Go file must begin with the standard Cafecito Games LLC MIT license header. Keep all runtime code `CGO_ENABLED=0` pure Go. Swift files in `ios/` use 4-space indentation (`swift format`), Swift 6 strict concurrency as an error, Swift Testing (`import Testing`), and the same MIT copyright header enforced by `task ios:lint` (after `// swift-tools-version: 6.0` in `ios/Package.swift`).
