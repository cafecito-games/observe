# Repository Guidelines

## Project Structure and Module Organization

Observe is a polyglot monorepo with four Go modules wired together via `go.work` (`./cli`, `./scout`, `./sdk/go`, and `./server`), plus an OpenAPI contract in `api/` and a native Swift 6 iOS client in `ios/`:

- `api/` holds the language-neutral OpenAPI 3.1 specification (`openapi.yaml`), generated from `server/cmd/openapi-gen` and consumed by `ios/` via symlink.
- `sdk/go/` (`github.com/cafecito-games/observe/sdk/go`, tagged `sdk/go/vX.Y.Z`) is the first-party Go SDK with no third-party runtime dependencies (`testify` is test-only):
  - Root package (`package observe`) emits metrics, structured logs, errors, and traces (`slogobserve`, `observehttp`, `observetest`), confining the envelope wire format to its internal `wire` package.
  - `sdk/go/client/` (`package client`) is the self-sufficient HTTP and SSE client for Observe's Query and Admin REST APIs. It imports nothing from `server/internal/`.
- `server/` (`github.com/cafecito-games/observe/server`, tagged `server/vX.Y.Z`) contains the Observe server binary (`observe-server`), OpenAPI generator, configs, and server internals (with no TUI, charts, or QR dependencies):
  - `server/cmd/observe-server/` contains the server CLI (`serve`, `archive`, `version`).
  - `server/cmd/openapi-gen/` generates and checks `api/openapi.yaml` from the Huma v2 Query API.
  - `server/configs/` contains annotated `example.yaml`, `container.yaml`, and `alerts.example.yaml`.
  - `server/internal/model/` defines shared domain records, query filters, and response types.
  - `server/internal/config/` loads and fail-closed validates `observe.yaml` and environment secrets.
  - `server/internal/protocol/` implements Sentry envelope framing, DSN authentication, compression, IP scrubbing, fingerprinting, and item decoders (`trace_metric`, `log`, `event`, `attachment`, `feedback`, `user_report`, `transaction`, `session`, `client_report`).
  - `server/internal/sketch/` implements a pure-Go mergeable DDSketch with compact binary encoding for metric quantiles.
  - `server/internal/storage/` implements daily-partitioned pure-Go SQLite (`modernc.org/sqlite`), `meta.db`, 10-second/1-minute metric rollups, FTS5 log search, attachment storage, retention pruning, and offline archive querying.
  - `server/internal/archive/` compresses sealed daily partitions and attachments with `zstd` and syncs them to S3-compatible Linode Object Storage.
  - `server/internal/alerts/` evaluates metric threshold, log rate, new issue, and absence rules, parses and validates submitted `alerts.yaml` rule sets, reloads stored rule sets with prune-on-delete resolution, and routes Discord and APNs notifications through a named notifier registry.
  - `server/internal/grafana/` exposes Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`) compatible read APIs.
  - `server/internal/server/` wires the split Ingest (`:8080`) and Query (`:8081`) HTTP servers, rate limiting, CORS, and graceful shutdown.
  - `server/internal/sdkintegration/`, `server/internal/scoutintegration/`, and `server/internal/alertsintegration/` hold black-box end-to-end integration suites against a live server (`task sdk:integration`, `task scout:integration`, `task alerts:integration`).
- `cli/` (`github.com/cafecito-games/observe/cli`, tagged `cli/vX.Y.Z`) contains the thin `observe` CLI and interactive Bubble Tea TUI (`observe tui` / `observe top`), talking to `observe-server` strictly over HTTP/SSE via `sdk/go/client` (no SQLite or Huma dependencies):
  - `cli/cmd/observe/` contains the Cobra CLI (`configure`, `tui`, `top`, `describe`, `stats`, `projects`, `metrics`, `logs`, `issues`, `events`, `feedback`, `traces`, `sessions`, `alerts`, `send`, `enroll`, `devices`, `version`) with universal `--json` output and strict stdout/stderr separation.
  - `cli/internal/tui/` implements the Bubble Tea interactive TUI.
  - `cli/internal/charts/` renders pure-Go Unicode Braille line charts, sparklines, and horizontal bar charts.
  - `cli/internal/qr/` renders pure-Go terminal QR codes for device enrollment.
  - `cli/internal/alertrules/` parses and validates local `alerts.yaml` files offline for `observe alerts validate` and `apply`.
- `scout/` (`github.com/cafecito-games/observe/scout`, tagged `scout/vX.Y.Z`) is the Linux host telemetry agent (`observe-scout`): host collectors (`collect/`), monotonic counter delta tracking (`collect/delta/`), allowlisted Prometheus `/metrics` scraping (`collect/promscrape/`), content-fingerprinted log tailing (`tail/` and `tail/checkpoint/`), `sdk/go` publishing (`publish/`), fail-closed YAML configuration (`config/`), native package assets (`packaging/`), and the Cobra CLI (`cmd/observe-scout/`).
- `ios/` is the native iOS client (outside the Go module graph): a Swift 6 SwiftPM package with four targets (`ObserveKit`, `ObserveUI`, `ObserveFeatures`, and test-only `ObserveTestKit`), Swift Testing suites, and a thin Xcode app shell in `ios/App/` (`ObserveApp`, generated from `ios/App/project.yml`).

## Build, Test, and Development Commands

Use Go 1.26 or later, Task, and golangci-lint v2. Run these commands from the repository root.

- `task ci` runs OpenAPI drift checks, formatting checks, module tidiness, copyright header checks, vet, lint, race tests, `CGO_ENABLED=0` builds, and the `GOWORK=off` release-order gate across `sdk/go`, `server`, `cli`, and `scout`.
- `task build` compiles all Go modules with `CGO_ENABLED=0` (`sdk:go:build`, `server:build`, `cli:build`, `scout:build`).
- `task test` runs the full test suite without caching; `task test:race` runs with `-race`.
- `task format` formats Go files and tidies module dependencies.
- `task header:fix` adds missing MIT copyright headers (`Copyright (c) 2026 Cafecito Games LLC` / `SPDX-License-Identifier: MIT`).
- `task openapi` regenerates `api/openapi.yaml`; `task openapi:check` verifies it matches the server handlers.
- `task check:release-order` verifies `server/go.mod`, `cli/go.mod`, and `scout/go.mod` contain no `replace` directives and build cleanly with `GOWORK=off`.
- `task sdk:integration`, `task scout:integration`, and `task alerts:integration` run the black-box round trips against a live server.
- `task ios:build`, `task ios:test`, `task ios:lint`, `task ios:format`, `task ios:format:check`, and `task ios:project` operate on `ios/` on macOS using Xcode (`xcodebuild` with local `ios/.build/DerivedData`), SwiftLint, `swift format`, and XcodeGen. These are intentionally excluded from `task ci` so Go CI stays Linux-only.

## Coding Style and Naming

Use tabs for Go indentation and standard Go naming. Use MixedCaps for identifiers, avoid uncommon abbreviations in variable names, and document exported symbols in `sdk/go/`. Every Go file must begin with the standard Cafecito Games LLC MIT license header. Keep all runtime code `CGO_ENABLED=0` pure Go. Never add `replace` directives to any `go.mod` file. Swift files in `ios/` use 4-space indentation (`swift format`), Swift 6 strict concurrency as an error, Swift Testing (`import Testing`), and the same MIT copyright header enforced by `task ios:lint` (after `// swift-tools-version: 6.0` in `ios/Package.swift`).
