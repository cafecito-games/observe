# Repository Guidelines

## Project Structure and Module Organization

Observe is a polyglot monorepo with seven Go modules wired together via `go.work` (`./cli`, `./integrations/pgxobserve`, `./integrations/zapobserve`, `./scout`, `./sdk/go`, `./server`, and `./symbolic`), plus an OpenAPI contract in `api/` and native Swift 6 Apple clients in `app/`:

- `.github/scripts/` holds the release pipeline and CI guard scripts (`release-modules.sh`, `create-release-tag.sh`, `resolve-release-metadata.sh`, `publish-sdk-tag.sh`, `test-module-release.sh`, `check-observekit-imports.sh`, and `test-observekit-imports.sh`), kept out of the workflow YAML so they can be shellchecked and run locally. The tag-pushing ones take `--dry-run`.
- `api/` holds the language-neutral OpenAPI 3.1 specification (`openapi.yaml`), generated from `server/cmd/openapi-gen` and consumed by `app/` via symlink.
- `sdk/go/` (`github.com/cafecito-games/observe/sdk/go`, tagged `sdk/go/vX.Y.Z`) is the first-party Go SDK with no third-party runtime dependencies (`testify` is test-only):
  - Root package (`package observe`) emits metrics, structured logs, errors, and traces (`slogobserve`, `observehttp`, `observetest`), confining the envelope wire format to its internal `wire` package.
  - `sdk/go/client/` (`package client`) is the self-sufficient HTTP and SSE client for Observe's Query and Admin REST APIs. It imports nothing from `server/internal/`.
  - `sdk/go/dashboard/` (`package dashboard`) is the single definition of the dashboard document: the schema and its Huma struct tags, fail-closed validation, lint warnings, the migration chain, the structural diff, and the formula parser (`formula/`). The server and the CLI both validate with it, so a board one accepts is a board the other accepts. Every field carries matching `yaml` and `json` tags, guarded by a reflection test, because a board is authored as YAML and transported as JSON.
  - `sdk/go/internal/tools/` (`package main`) is the single repository-local internal CLI for `sdk/go` integration probes (`integration`, `log`, `trace`, `delivery`), implemented with the Go standard library only so `sdk/go` retains zero third-party runtime dependencies.
- `integrations/zapobserve/` (`github.com/cafecito-games/observe/integrations/zapobserve`, tagged `integrations/zapobserve/vX.Y.Z`) is the optional pure-Go `go.uber.org/zap` core (`WithClient`, `NewCore`, `Context`) that ships structured, trace-correlated Zap logs through `sdk/go` without adding Zap to `sdk/go`'s dependency graph.
- `integrations/pgxobserve/` (`github.com/cafecito-games/observe/integrations/pgxobserve`, tagged `integrations/pgxobserve/vX.Y.Z`) is the optional pure-Go `github.com/jackc/pgx/v5` tracer (`NewTracer`, `Options`) that records PostgreSQL queries, pool acquisition, connection dialing, batches, and copy operations as child spans with automatic sqlc query naming and no raw SQL payloads, without adding `pgx` to `sdk/go`'s dependency graph.
- `server/` (`github.com/cafecito-games/observe/server`) contains the Observe server binary (`observe-server`), OpenAPI generator, configs, and server internals (with no TUI, charts, or QR dependencies):
  - `server/cmd/observe-server/` contains the server CLI (`serve`, `archive`, `version`).
  - `server/cmd/openapi-gen/` generates and checks `api/openapi.yaml` from the Huma v2 Query API.
  - `server/configs/` contains annotated `example.yaml`, `container.yaml`, `alerts.example.yaml`, and `dashboards.example.yaml`.
  - `server/internal/model/` defines shared domain records, query filters, and response types.
  - `server/internal/config/` loads and fail-closed validates `observe.yaml` and environment secrets.
  - `server/internal/protocol/` implements Sentry envelope framing, DSN authentication, compression, IP scrubbing, fingerprinting, and item decoders (`trace_metric`, `log`, `event`, `attachment`, `feedback`, `user_report`, `transaction`, `session`, `client_report`).
  - `server/internal/sketch/` implements a pure-Go mergeable DDSketch with compact binary encoding for metric quantiles.
  - `server/internal/storage/` implements daily-partitioned pure-Go SQLite (`modernc.org/sqlite`), `meta.db`, 10-second/1-minute metric rollups, FTS5 log search, attachment storage, retention pruning, and offline archive querying.
  - `server/internal/archive/` compresses sealed daily partitions and attachments with `zstd` and syncs them to S3-compatible Linode Object Storage.
  - `server/internal/alerts/` evaluates metric threshold, log rate, new issue, and absence rules, parses and validates submitted `alerts.yaml` rule sets, reloads stored rule sets with prune-on-delete resolution, and routes Discord and APNs notifications through a named notifier registry.
  - `server/internal/grafana/` exposes Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`) compatible read APIs.
  - `server/internal/dashboardstore/` stores dashboard documents in `meta.db` with optimistic concurrency, revision history, and dry-run previews, migrating and validating each submitted document through `sdk/go/dashboard`.
  - `server/internal/difstore/` indexes uploaded native debug information files by `debug_id`, validates their symcaches, and archives the originals for later rebuilds.
  - `server/internal/symbolicate/` resolves native stack frames against stored symcaches under per-event time budgets, with an in-process cache.
  - `server/internal/diagnostics/` assembles scrubbed, size-budgeted issue diagnostic bundles and their deterministic Markdown reports.
  - `server/internal/githubapp/` implements the GitHub App manifest flow, installation JWTs, and issue filing.
  - `server/internal/tools/` (`package main`) is the single repository-local developer CLI for `server/` (`capture-ios-fixtures`, `storage-bench`), kept out of the shipped binary.
  - `server/internal/server/` wires the split Ingest (`:8080`) and Query (`:8081`) HTTP servers, rate limiting, CORS, and graceful shutdown.
  - `server/internal/sdkintegration/`, `server/internal/scoutintegration/`, and `server/internal/alertsintegration/` hold black-box end-to-end integration suites against a live server (`task sdk:integration`, `task scout:integration`, `task alerts:integration`).
- `cli/` (`github.com/cafecito-games/observe/cli`) contains the thin `observe` CLI and interactive Bubble Tea TUI (`observe tui` / `observe top`), talking to `observe-server` strictly over HTTP/SSE via `sdk/go/client` (no SQLite or Huma dependencies):
  - `cli/cmd/observe/` contains the Cobra CLI (`configure`, `tui`, `top`, `describe`, `stats`, `projects`, `metrics`, `logs`, `issues`, `events`, `difs`, `feedback`, `traces`, `sessions`, `alerts`, `dashboards`, `github`, `send`, `enroll`, `devices`, `version`) with universal `--json` output and strict stdout/stderr separation.
  - `cli/internal/tui/` implements the Bubble Tea interactive TUI.
  - `cli/internal/charts/` renders pure-Go Unicode Braille line charts, sparklines, and horizontal bar charts.
  - `cli/internal/qr/` renders pure-Go terminal QR codes for device enrollment.
  - `cli/internal/dashboardspec/` decodes local dashboard YAML files with unknown-field rejection and line and column attribution, walks directories, and compiles canonical JSON for `observe dashboards validate` and `apply`. The schema and validation rules it applies come from `sdk/go/dashboard`, not a local copy.
  - `cli/internal/alertrules/` parses and validates local `alerts.yaml` files offline for `observe alerts validate` and `apply`.
- `scout/` (`github.com/cafecito-games/observe/scout`) is the Linux host telemetry agent (`observe-scout`): host collectors (`collect/`), monotonic counter delta tracking (`collect/delta/`), allowlisted Prometheus `/metrics` scraping (`collect/promscrape/`), content-fingerprinted log tailing (`tail/` and `tail/checkpoint/`), `sdk/go` publishing (`publish/`), fail-closed YAML configuration (`config/`), native package assets (`packaging/`), and the Cobra CLI (`cmd/observe-scout/`).
- `symbolic/` (`github.com/cafecito-games/observe/symbolic`) is the native symbolication library shared by `server` and `cli`: debug identifier parsing (`debugid/`), Itanium C++ ABI symbol demangling (`demangle/`), Mach-O and ELF DWARF readers (`machodwarf/`, `elfdwarf/`), symcache construction (`dwarfbuild/`), and the compact symcache binary format (`symcache/`). Its only runtime dependency is `github.com/ianlancetaylor/demangle`.
- `app/` holds the native Swift 6 Apple clients (outside the Go module graph): one SwiftPM package targeting iOS 18+ and macOS 26+ with four targets (`ObserveKit`, `ObserveUI`, `ObserveFeatures`, and test-only `ObserveTestKit`), Swift Testing suites, and an XcodeGen project in `app/App/` (`app/App/project.yml`) generating three targets (`ObserveApp` for iOS, `ObserveMacApp` for macOS, and multiplatform `ObserveWidgets`):
  - `app/Sources/ObserveKit/` is the UI-framework-free foundation layer (query client, SSE, domain models, formatters, formula engine, Mermaid, credentials, enrollment), mirroring `sdk/go/`'s zero-dependency discipline. `ObserveKit` must never import `SwiftUI`, `UIKit`, or `AppKit` (enforced on every CI run by `task check:observekit-imports` / `.github/scripts/check-observekit-imports.sh`), and Apple-only frameworks sit behind protocol seams with platform implementations in `ObserveUI` or `ObserveFeatures`.

## Build, Test, and Development Commands

Use Go 1.26 or later, Task, golangci-lint v2, and shellcheck. Run these commands from the repository root.

- `task ci` runs sqlc and OpenAPI drift checks, formatting checks, module tidiness, copyright header checks, vet, lint, shell lint, the `ObserveKit` UI-framework import guard and its fixture tests (`check:observekit-imports`, `test:observekit-imports`), module release script fixture tests, `govulncheck`, race tests, `CGO_ENABLED=0` builds, and the `GOWORK=off` release-order gate across `sdk/go`, `integrations/zapobserve`, `integrations/pgxobserve`, `server`, `cli`, `scout`, and `symbolic`.
- `task build` compiles all Go modules with `CGO_ENABLED=0` (`sdk:go:build`, `integrations:zapobserve:build`, `integrations:pgxobserve:build`, `server:build`, `cli:build`, `scout:build`, `symbolic:build`).
- `task test` runs the full test suite without caching; `task test:race` runs with `-race`.
- `task format` formats Go files and tidies module dependencies.
- `task header:fix` adds missing MIT copyright headers (`Copyright (c) 2026 Cafecito Games LLC` / `SPDX-License-Identifier: MIT`).
- `task lint:shell` runs shellcheck over every tracked `*.sh` file, including `.github/scripts/`.
- `task sqlc` regenerates `server/internal/metadb` and `server/internal/partitiondb` from `server/sqlc.yaml` and the SQL files in `server/internal/storage/{schema,queries}`. Commit the generated code. `task sqlc:check` checks for drift.
- `task openapi` regenerates `api/openapi.yaml`; `task openapi:check` verifies it matches the server handlers.
- `task check:release-order` verifies `integrations/zapobserve/go.mod`, `integrations/pgxobserve/go.mod`, `server/go.mod`, `cli/go.mod`, `scout/go.mod`, and `symbolic/go.mod` contain no `replace` directives and build cleanly with `GOWORK=off`.
- `task sdk:integration`, `task scout:integration`, and `task alerts:integration` run the black-box round trips against a live server.
- `task app:build`, `task app:test`, `task app:mac:build`, `task app:mac:test`, `task app:lint`, `task app:format`, `task app:format:check`, `task app:project`, and `task app:check-xcode` operate on `app/` on macOS using Xcode 27+ (`xcodebuild` with local `app/.build/DerivedData`), SwiftLint, `swift format`, and XcodeGen. These are intentionally excluded from `task ci` so Go CI stays Linux-only.
- `task app:testflight` builds a signed Release IPA and uploads it to internal TestFlight through Fastlane and Infisical; `task app:fastlane:dry-run` and `task app:fastlane:test` check the Fastlane setup without Apple credentials, and the `task app:match:*` targets manage signing assets.

## Releases and Module Tags

Releases run through the `Release` GitHub Actions workflow (`workflow_dispatch` with a `patch`/`minor`/`major` increment, or a pushed `v*` tag). Never create release tags by hand: the workflow derives the next version, tags it, and publishes binaries, images, and the GitHub release in one pass.

- `vX.Y.Z` is the umbrella release tag that drives GoReleaser (binaries, Docker images, Homebrew tap) and the GitHub release.
- `sdk/go/vX.Y.Z`, `integrations/zapobserve/vX.Y.Z`, and `integrations/pgxobserve/vX.Y.Z` are the nested module tags the workflow pushes for the same commit (from the shared module list in `.github/scripts/release-modules.sh`), so `go get github.com/cafecito-games/observe/sdk/go@vX.Y.Z`, `go get github.com/cafecito-games/observe/integrations/zapobserve@vX.Y.Z`, and `go get github.com/cafecito-games/observe/integrations/pgxobserve@vX.Y.Z` resolve. `server`, `cli`, `scout`, and `symbolic` ship as binaries and are consumed internally through pseudo-versions.
- The workflow's logic lives in `.github/scripts/`, not inline in `release.yml`. `create-release-tag.sh <increment> --dry-run` reports the version a dispatch would pick without tagging anything, and `publish-sdk-tag.sh <tag> <commit> --dry-run` reports all nested module tags it would push or reuse.
- Module tags are immutable once `proxy.golang.org` and `sum.golang.org` have cached a version, so a version claimed by any release-shaped tag is never reissued: the workflow raises its version floor above every existing `v*`, `sdk/go/v*`, `integrations/zapobserve/v*`, and `integrations/pgxobserve/v*` tag that is not on the release commit, and skips a candidate whose tags already point elsewhere. A hand-made tag therefore permanently burns that version.

## SQL Queries

For new or refactored server queries, choose the tool based on whether the SQL structure changes at runtime.

- **Use sqlc when only values change.** Write named queries in `.sql` files and generate typed Go methods against the appropriate schema (`meta.db` or daily partition). Examples include fetching an alert rule set by name and updating a device by ID. In `INSERT` and upsert `VALUES` lists, name each bound value after its target column with `sqlc.arg('column_name')`. Keep the column and value groups aligned across lines. A variable-length `IN` list alone can usually use `sqlc.slice`. Prefer generated methods. Use sqlc’s exported statements directly for transaction-scoped prepared batches or streaming reads that must enforce scan budgets. Edit the SQL source and regenerate the Go code.
- **Use Squirrel (`github.com/Masterminds/squirrel`) when the structure changes.** Examples include issue searches with optional filters and log queries with conditional joins. Build the whole statement with Squirrel, including the fixed projection and base table. Keep each predicate with its arguments and pass the SQL and arguments from `ToSql()` to `database/sql` after checking the error. Avoid concatenating clauses or maintaining parallel condition and argument slices by hand.
- **For both tools**, bind data values as parameters. Map runtime choices of tables, columns, and sort directions to an explicit allowlist of SQL fragments defined in code. Keep partition selection, historical schema compatibility, and domain conversions in Go.

## Coding Style and Naming

Use tabs for Go indentation and standard Go naming. Use MixedCaps for identifiers, avoid uncommon abbreviations in variable names, and document exported symbols in `sdk/go/`. Every Go file must begin with the standard Cafecito Games LLC MIT license header. Keep all runtime code `CGO_ENABLED=0` pure Go. Never add `replace` directives to any `go.mod` file. Shell scripts use `#!/usr/bin/env bash`, `set -euo pipefail`, 4-space indentation, and the same MIT header, and must pass `task lint:shell`. Swift files in `app/` use 4-space indentation (`swift format`), Swift 6 strict concurrency as an error, Swift Testing (`import Testing`), and the same MIT copyright header enforced by `task app:lint` (after `// swift-tools-version: 6.0` in `app/Package.swift`).
