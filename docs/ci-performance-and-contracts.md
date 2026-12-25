# CI Performance Tracking and Cross-Module Contract Checks

This document describes how Observe runs bounded cross-module contract checks on pull requests, how contract failures surface affected test names and local reproduction commands, and how scheduled performance benchmarks compare against documented baselines with variance reporting.

---

## Workflow Overview and Triggers

| Workflow | File | Triggers | Runner | Purpose |
| --- | --- | --- | --- | --- |
| **PR Checks** | [`.github/workflows/pr-checks.yml`](../.github/workflows/pr-checks.yml) | `pull_request` (all), `push` to `main` (code/CI paths) | Linux (`ubuntu-latest`) for Go; macOS (`xcode-27`) for Swift/iOS/macOS | Required Go build/vet/test/lint/release-snapshot checks, path-scoped bounded contract checks, black-box cross-module integration suites, and PR-gating iOS and native macOS Swift build/contract/unit tests. |
| **Performance Benchmarks** | [`.github/workflows/performance-benchmarks.yml`](../.github/workflows/performance-benchmarks.yml) | `schedule` (`0 6 * * 1-6` daily `smoke`, `0 6 * * 0` weekly `full`) and manual `workflow_dispatch` | Pinned Linux (`ubuntu-24.04`) | Runs deterministic storage benchmarks (`server/internal/tools` `storage-bench`), compares against committed baselines with variance & noise-floor reporting (warn-only), and retains machine-readable artifacts for 90 days. |

Go CI remains strictly Linux-compatible (`ubuntu-latest` / `ubuntu-24.04`). Swift and Xcode contract tests stay isolated on `xcode-27` inside `ios-checks` and `mac-checks`. Both Apple jobs gate pull requests (rather than running schedule-only) because the hosted `xcode-27` Apple Silicon image ships Xcode 27.0/27.1/27.2 with iOS and macOS 27.0/27.2 SDKs, builds the macOS 26 deployment target today, and runs native macOS Swift Testing suites without iOS Simulator boot overhead.

---

## Bounded Cross-Module Contract Checks (`pr-checks.yml`)

`pr-checks.yml` reuses existing jobs and [Taskfile.yml](../Taskfile.yml) targets without duplicating jobs. The `changes` job computes path-scoped outputs so cross-module suites run only when relevant paths change:

| Check / Job | Taskfile Target | Runner | Triggering Paths (`changes` output) | Coverage |
| --- | --- | --- | --- | --- |
| **Build & Vet** — Bounded contract & drift checks | `task contracts:check` (`openapi:check`, `sqlc:check`, `contracts:go`) | `ubuntu-latest` | `contracts`: `server/**`, `cli/**`, `sdk/go/**`, `scout/**`, `symbolic/**`, `api/**`, `app/Sources/ObserveTestKit/Fixtures/**`, `go.work*`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/**` | OpenAPI 3.1 drift (`openapi-gen -check`), `sqlc` drift, live OpenAPI contract validation, committed iOS contract fixture schema validation, live-server midnight log fixture drift (`TestMidnightLogContractFixturesMatchLiveServer`), and sealed live vs restored `.db`/`.db.zst` archive query parity (storage & HTTP Query API). |
| **SDK Integration (black box)** | `task sdk:integration` | `ubuntu-latest` | `sdk_integration`: `server/**`, `sdk/go/**`, `symbolic/**`, `api/**`, `go.work*`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/**` | Separate-process `sdk/go` producer/client round trips (`GOWORK=off`), retry/delivery recovery, UTC-midnight tied-timestamp cursor pagination, log predicates/facets, trace summaries, signed credentials, and native symbolication. |
| **Scout Integration (black box)** | `task scout:integration` | `ubuntu-latest` | `scout_integration`: `server/**`, `scout/**`, `sdk/go/**`, `go.work*`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/**` | Real `observe-scout` binary (`GOWORK=off`), collectors, log rotation/multiline, `SIGTERM`/`SIGKILL` restarts, outage recovery, and checkpoint persistence. |
| **Alerts Integration (black box)** | `task alerts:integration` | `ubuntu-latest` | `alerts_integration`: `server/**`, `cli/**`, `sdk/go/**`, `api/**`, `go.work*`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/**` | Real `observe` CLI rule submission, alert evaluation, webhook routing, and prune-on-delete resolution. |
| **iOS Build, Lint & Test** | `task app:test:without-building` (repro: `task app:test`) | `xcode-27` | `app`: `app/**`, `api/**`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/run-contract-check.sh`, `.github/scripts/select-xcode.sh`, `.github/scripts/check-observekit-imports.sh` | Fail-closed Xcode selection (`iphoneos` SDK 27.0+), `ObserveKit` import guard, Swift format, strict SwiftLint, `ObserveApp` + embedded `ObserveWidgets.appex` build, and iOS Simulator Swift Testing suites including `ObserveContractFixtures`, `LogMidnightContractTests`, and `MidnightLogFixturesTests`. |
| **macOS Build & Test** | `task app:mac:test:without-building` (repro: `task app:mac:test`) | `xcode-27` | `app`: `app/**`, `api/**`, `Taskfile.yml`, `.github/workflows/pr-checks.yml`, `.github/scripts/run-contract-check.sh`, `.github/scripts/select-xcode.sh`, `.github/scripts/check-observekit-imports.sh` | PR-gating native macOS build and test lane: fail-closed Xcode selection (`macosx` SDK 27.0+), Fastlane unit tests & macOS dry-run, `ObserveMacApp` + embedded `ObserveWidgets.appex` build, and native `platform=macOS` Swift Testing suites (avoiding Simulator boot latency for all four SwiftPM test targets). |

All four branch-protection status checks (`Build & Vet`, `Test (race)`, `Lint`, `Release Snapshot`) keep their exact job names and skip-step semantics when no Go files change.

### How Contract Failures Surface Affected Tests and Reproduction Commands

Every bounded contract check, drift check, and integration suite runs through [`.github/scripts/run-contract-check.sh`](../.github/scripts/run-contract-check.sh) (compatible with both Linux bash and macOS bash 3.2+).

When a check fails, the wrapper:

1. Streams full command output without hiding logs, then prints a high-visibility failure banner to `stderr`.
2. Extracts the exact failing leaf test(s) and package(s) (`--- FAIL: <Test>/<Subtest>` for Go tests, filtering out redundant parent test names when a child subtest failed; `Test "..." failed` / `Test Case '...' failed` for Swift Testing / XCTest).
3. Synthesizes exact, copy-pasteable local reproduction commands:
   - Targeted top-level Go test command (including module directory, required environment variables, `-race` when the suite uses the race detector, regex-escaped `-run '^TestFunction$'`, and normalized package path so stateful sibling subtests and slash-containing subtest names always reproduce faithfully).
   - Full Taskfile reproduction command (e.g., `task contracts:go`, `task sdk:integration`, `task app:test`).
   - Remediation command for drift checks (`task openapi` or `task sqlc`).
4. Emits a GitHub Actions `::error::` workflow annotation when `GITHUB_ACTIONS=true`.
5. Appends a structured Markdown section to `$GITHUB_STEP_SUMMARY` so the failing test and local command appear directly on the PR check summary page.

Example failure output for an intentionally failing Go contract check:

```text
======================================================================
CONTRACT CHECK FAILED: Go contract & archive parity tests (exit 1, 2s)
Affected test(s):
  - TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive (./internal/storage)
Targeted local reproduction:
  cd server && go test -v -count=1 -run '^TestSealedLiveVsRestoredArchiveQueryParity$' ./internal/storage
Full local reproduction:
  task contracts:go
======================================================================
```

The wrapper's parsing, annotation, and summary formatting are continuously verified by `TestRunContractCheckScriptSurfacesFailuresAndReproCommands` in [`server/internal/server/contract_check_script_test.go`](../server/internal/server/contract_check_script_test.go).

---

## Scheduled Performance Benchmarks (`performance-benchmarks.yml`)

### Schedule and Manual Dispatch

- **Daily smoke run** (`0 6 * * 1-6`, Monday–Saturday at `06:00 UTC`): runs `task server:bench:storage:smoke` (`count=5`, `benchtime=300ms`, `warmup=2`) to track short-horizon variance and catch allocation/disk regressions quickly.
- **Weekly full run** (`0 6 * * 0`, Sunday at `06:00 UTC`): runs `task server:bench:storage:full` (`count=3`, `benchtime=1s`, `warmup=3`) for full representative storage volumes.
- **Manual `workflow_dispatch`**: lets engineers run either `smoke` or `full` on any branch with optional `count`, `benchtime`, and `warn_threshold_pct` overrides:

```sh
gh workflow run performance-benchmarks.yml -f profile=smoke
gh workflow run performance-benchmarks.yml -f profile=full -f warn_threshold_pct=25
```

### Runner Pinning and Artifact Locations

The job runs on pinned `ubuntu-24.04` (rather than floating `ubuntu-latest`) with `concurrency.cancel-in-progress: false` so scheduled runs execute on a consistent OS image without interruption.

Every run uploads a GitHub Actions artifact retained for **90 days**:

- **Artifact name**: `storage-benchmarks-smoke` or `storage-benchmarks-full`
- **Artifact files**:
  - `storage-bench-<profile>.json` — schema-versioned (`schema_version: "1"`) machine-readable benchmark report with `git` (`commit`, `dirty`), `environment` (`go_version`, `goos`, `goarch`, `gomaxprocs`, `num_cpu`, `cpu_model`, `memory_bytes`, `kernel`, `runner_image`), `run_config`, `fixtures`, raw per-run samples, and repeatability `summary` (`median`, `mean`, `min`, `max`, `stddev`, `cv_percent`).
  - `storage-bench-<profile>.raw.txt` — `benchstat`-compatible raw `go test -bench` output.
  - `storage-bench-comparison-<profile>.json` — machine-readable comparison report against the documented baseline.
  - `storage-bench-comparison-<profile>.md` — Markdown comparison table (also published directly to the workflow run's GitHub Step Summary).

Download artifacts from any run with the GitHub CLI:

```sh
# List recent benchmark runs
gh run list --workflow performance-benchmarks.yml --limit 10

# Download a run's smoke benchmark artifact
gh run download <run-id> -n storage-benchmarks-smoke -D /tmp/ci-bench
```

---

## Baseline Comparison and Variance Methodology

Baseline comparisons run via `task server:bench:storage:compare` (`go run ./internal/tools storage-bench compare`) against the committed baselines:

- Smoke baseline: [`docs/benchmarks/storage-baseline-smoke.json`](benchmarks/storage-baseline-smoke.json)
- Full baseline: [`docs/benchmarks/storage-baseline-full.json`](benchmarks/storage-baseline-full.json)

### Noise Floor and Classification Policy (Warn-Only First)

Because shared CI VMs exhibit timing jitter on disk-fsync-sensitive workloads (documented in [Storage Benchmarks](storage-benchmarks.md#key-baseline-observations-and-repeatability-notes)), **CI runs in warn-only mode (`--enforce=false`)** until longitudinal variance on `ubuntu-24.04` is characterized across multiple scheduled runs:

- **Combined variance**: For each metric, `combined_cv_percent = sqrt(baseline_cv^2 + candidate_cv^2)`.
- **Timing noise floor**: `noise_floor_pct = max(min_noise_floor_pct, noise_multiplier * combined_cv_percent)` (defaults: `min_noise_floor_pct = 10%`, `noise_multiplier = 2.0`).
- **High-variance (`noisy`) detection**: Any benchmark whose baseline or candidate `ns/op` CV exceeds `high_variance_cv_pct` (default `15%`) is classified as `noisy` instead of generating a false-positive timing alarm.
- **Environment comparability**: The comparator checks `profile`, `fixtures`, `goos`/`goarch`, `num_cpu`, `cpu_model`, and `go_version`. When comparing a 4-vCPU `ubuntu-24.04` runner against a workstation-captured baseline, `comparability.comparable` is `false`: timing deltas (`ns/op`) are surfaced as informational only, while hardware-independent deterministic metrics (`B/op`, `allocs/op`, and `disk-amp`) are still evaluated for regressions exceeding `warn_threshold_pct` (default `+20%`).
- **Opt-in enforcement**: `--enforce` fails on comparable, non-noisy timing regressions exceeding `max(warn_threshold_pct, noise_floor_pct)`, on deterministic resource regressions (`B/op`, `allocs/op`, `disk-amp`) exceeding threshold, or on mismatched profiles/fixtures. It does not fail on hardware timing differences alone when no regressions are detected.

---

## Local Reproduction Commands

```sh
# Bounded Go drift + OpenAPI/iOS fixture + archive parity checks (~5s)
task contracts:check

# Cross-module black-box integration suites
task sdk:integration
task scout:integration
task alerts:integration

# iOS Swift contract & unit tests (macOS with Xcode Simulator)
task app:test

# macOS native Swift contract & unit tests (macOS, no simulator boot)
task app:mac:test

# Run smoke storage benchmarks locally and compare against the committed baseline
task server:bench:storage:smoke -- --out /tmp/storage-smoke.json --raw-out /tmp/storage-smoke.txt
task server:bench:storage:compare -- \
  --baseline ../docs/benchmarks/storage-baseline-smoke.json \
  --candidate /tmp/storage-smoke.json \
  --out /tmp/storage-smoke-compare.json \
  --summary-out /tmp/storage-smoke-compare.md

# Compare two downloaded CI artifacts from the same ubuntu-24.04 runner class
task server:bench:storage:compare -- \
  --baseline /tmp/ci-bench-prev/storage-bench-smoke.json \
  --candidate /tmp/ci-bench-curr/storage-bench-smoke.json
```
