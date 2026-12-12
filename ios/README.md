# Observe for iOS

Native iOS client for Observe (iPhone-first, iPad-adaptive), implemented as a SwiftPM package with a thin Xcode app shell. See [`docs/superpowers/specs/2026-12-08-ios-app-design.md`](../docs/superpowers/specs/2026-12-08-ios-app-design.md) for the architecture and product design.

## Package Layout

- `Package.swift` — Swift 6 package targeting iOS 18+ with strict concurrency enabled as a compiler error (`swiftLanguageModes: [.v6]`).
- `Sources/ObserveKit/` — `ObserveClient`, generated OpenAPI DTOs, domain models, `TimeRange`, and `Loadable`. Foundation-only; no SwiftUI/UIKit dependency.
- `Sources/ObserveUI/` — design tokens, `ObserveChart` Swift Charts wrapper, and shared UI components. Depends on `ObserveKit`.
- `Sources/ObserveFeatures/` — `@MainActor @Observable` stores and SwiftUI views. Depends on `ObserveKit` and `ObserveUI`.
- `Sources/ObserveTestKit/` — test-only fakes and contract fixtures (not exported as a library product so the app target cannot link it). Depends on `ObserveKit`.
- `Tests/` — Swift Testing (`import Testing`, `@Test`, `#expect`) test targets for all four modules (`ObserveKitTests`, `ObserveUITests`, `ObserveFeaturesTests`, `ObserveTestKitTests`).
- `App/` — thin Xcode application shell (`ObserveApp`) linking `ObserveFeatures` from the local `..` SwiftPM package. Generated deterministically from `App/project.yml` via XcodeGen (`task ios:project`). Subsequent feature work lives inside `Sources/` and `Tests/` and does not require editing the Xcode project.

## Commands

Run from the repository root on macOS (Xcode 16+ / Swift 6+, Task, SwiftLint, XcodeGen):

- `task ios:build` — builds `ObserveApp`, then prepares all four SwiftPM test targets for one available iOS Simulator.
- `task ios:test` — runs all four Swift Testing suites on an available iOS Simulator (override with `IOS_DESTINATION='platform=iOS Simulator,name=...'`).
- `task ios:test:without-building` — runs suites already prepared by `task ios:build`; CI uses this to avoid compiling the package graph twice.
- `task ios:lint` — runs `swiftlint lint --strict --config .swiftlint.yml`.
- `task ios:format` — formats all Swift files in `ios/` using `swift format`.
- `task ios:format:check` — verifies Swift formatting without modifying files.
- `task ios:project` — regenerates `ios/App/ObserveApp.xcodeproj` from `ios/App/project.yml`.
- `task ios:fastlane:test` — syntax-checks Fastlane Ruby files and runs helper unit tests (no Apple credentials needed).
- `task ios:fastlane:dry-run` — runs `fastlane ios dry_run` to validate the iOS SDK floor, AppIcon asset, Ruby syntax, and helper tests without Apple credentials.
- `task ios:match:setup` — provisions or updates the App Store provisioning profile for `games.cafecito.platform.observe` in `cafecito-games/ios-certificates` (`readonly:false`) via Infisical.
- `task ios:match:readonly` — syncs the App Store certificate and provisioning profile read-only via Infisical.
- `task ios:match:refresh` — force-regenerates the App Store provisioning profile (`readonly:false force:true`) after an App ID capability change.
- `task ios:testflight` — builds a signed Release `.ipa` and uploads **Observe GuardTower** (`games.cafecito.platform.observe`) to **internal TestFlight** via Infisical.
- `task ios:fixtures` — **Linux or macOS (Go 1.26+, no Xcode required)**: starts a live `observe-server`, seeds known telemetry, and captures populated, deterministic cross-midnight (`logs_midnight*.json`), and empty JSON contract fixtures into `ios/Sources/ObserveTestKit/Fixtures/`. To refresh only the deterministic UTC-midnight fixtures without touching existing populated fixtures, run `go run -trimpath ./internal/tools/captureiosfixtures --only-midnight --out ../ios/Sources/ObserveTestKit/Fixtures` from `server/`. Drift against the live server is checked by `go test ./internal/tools/captureiosfixtures/...` (`task server:test:race`).

All `xcodebuild` commands and Fastlane archive/IPA outputs write to `ios/.build/` (`ios/.build/DerivedData` and `ios/.build/fastlane`, both gitignored) instead of `~/Library/Developer/Xcode/DerivedData`, keeping worktrees self-contained.

## TestFlight Publishing (Internal Only)

**Observe GuardTower** (`games.cafecito.platform.observe`) is distributed to **internal TestFlight testers only**. `ios/fastlane/Fastfile` sets `distribute_external: false`, `notify_external_testers: false`, and `skip_waiting_for_build_processing: true`, and never attaches external beta groups.

See [`docs/runbooks/ios-signing.md`](../docs/runbooks/ios-signing.md) for credential ownership, protected-environment setup, first-upload checks, signing canary triage, and certificate renewal.

### Prerequisites

- Xcode 26+ (iPhoneOS SDK 26.0+, enforced by `ObserveFastlane::MIN_IOS_SDK_VERSION` in `ios/fastlane/release_helpers.rb`)
- Fastlane (`ios/fastlane/.fastlane-version` pins the CI version), XcodeGen, and the Infisical CLI (`brew install infisical/get-cli/infisical`)
- SSH access to `git@github.com:cafecito-games/ios-certificates.git` (or override via `MATCH_GIT_URL`)
- Infisical credentials available via the Cafecito credential bridge (`~/.uzir/infisical-env.sh uzirctl`) or exported in the environment (`INFISICAL_PROJECT_ID` + `INFISICAL_CLIENT_ID`/`INFISICAL_CLIENT_SECRET` or `INFISICAL_TOKEN`)

### Infisical Secret Layout

`ios/scripts/with-ios-secrets.sh` loads secrets via `infisical run` from environment `prod`, path `/client/ios` (overridable via `OBSERVE_INFISICAL_PROJECT_ID`, `OBSERVE_INFISICAL_ENV`, and `OBSERVE_INFISICAL_PATH`):

| Infisical key (`/client/ios`) | Fastlane / CI env var | Notes |
| --- | --- | --- |
| `appstore_connect_key_id` | `APP_STORE_CONNECT_API_KEY_ID` | App Store Connect Team API Key ID |
| `appstore_connect_issuer_id` | `APP_STORE_CONNECT_API_KEY_ISSUER_ID` | App Store Connect Issuer UUID |
| `appstore_connect_private_key_base64` | `APP_STORE_CONNECT_API_KEY_CONTENT` / `APP_STORE_CONNECT_API_KEY_P8` | Base64-encoded `.p8` key (kept in memory locally; mode-0600 temp file in CI) |
| `match_password` | `MATCH_PASSWORD` | Passphrase decrypting `cafecito-games/ios-certificates` |
| `match_ssh_private_key_base64` | `MATCH_SSH_PRIVATE_KEY` | Base64-encoded read-only deploy key for CI access to `ios-certificates` |

`APPLE_TEAM_ID` is optional: when not explicitly set, Fastlane resolves it automatically from `match` (`sigh_games.cafecito.platform.observe_appstore_team-id`). Local Debug and iOS Simulator builds (`task ios:build`, `task ios:test`) remain completely unsigned and require zero Apple credentials.

### Publishing from a Mac

First-time provisioning of the App Store profile for `games.cafecito.platform.observe` (requires write access to `cafecito-games/ios-certificates`):

```sh
task ios:match:setup
```

Build and upload to internal TestFlight (auto-increments `CURRENT_PROJECT_VERSION` from `latest_testflight_build_number + 1`, falling back to `1` on the first upload):

```sh
task ios:testflight
```

Override marketing version or build number when needed:

```sh
VERSION=0.2.0 task ios:testflight
VERSION=0.2.0 BUILD_NUMBER=42 task ios:testflight
```

### GitHub Actions Release Pipeline

- `.github/workflows/ios-testflight.yml` runs on `macos-26` via `workflow_dispatch` or `workflow_call`, pins Fastlane from `ios/fastlane/.fastlane-version`, selects an Xcode satisfying `ObserveFastlane::MIN_IOS_SDK_VERSION`, builds/uploads to internal TestFlight, and retains `*.dSYM.zip` for 90 days.
- Both iOS workflows use the protected `ios-release` environment. Authentication supports Infisical OIDC (`vars.INFISICAL_PROJECT_ID`, `vars.INFISICAL_IDENTITY_ID`, optional `vars.INFISICAL_HOST`), Infisical Universal Auth (`secrets.INFISICAL_CLIENT_ID`, `secrets.INFISICAL_CLIENT_SECRET`), or the environment secrets `APPSTORE_CONNECT_KEY_ID`, `APPSTORE_CONNECT_ISSUER_ID`, `APPSTORE_CONNECT_PRIVATE_KEY_BASE64`, `MATCH_PASSWORD`, and `MATCH_SSH_PRIVATE_KEY` (plus optional `APPLE_TEAM_ID` / `MATCH_KEYCHAIN_PASSWORD`).
- `.github/workflows/release.yml` calls `ios-testflight.yml` after `goreleaser` only when repository variable `IOS_TESTFLIGHT_ENABLED` is set to `true`, so Linux Go and Docker releases remain unaffected if iOS signing secrets are not yet configured.
- `.github/workflows/ios-signing-canary.yml` runs monthly and on demand, performs a read-only signing sync and signed archive without uploading, and opens or updates an issue if signing fails.

### App Icon

`ios/App/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png` is a deterministic 1024×1024 opaque RGB PNG generated by `python3 ios/scripts/generate-app-icon.py`.

## Isolation from Go CI

`ios/` sits completely outside the Go module graph (no `go.mod` reference and no `embed` path). `task ci` remains Go-only and runs on Linux without requiring a Mac.

## Policies

### Versioning

Unlike `sdk/go` (`sdk/go/vX.Y.Z`) and `scout` (`scout/vX.Y.Z`), which are Go modules consumed via `go get`, the iOS app is distributed through TestFlight and the App Store and generates its client directly from this repository's OpenAPI document. It is **versioned with the Observe server** (root `vX.Y.Z` release tags, with `MARKETING_VERSION` aligned to the server version and monotonically increasing `CURRENT_PROJECT_VERSION` build numbers) rather than carrying separate `ios/vX.Y.Z` tags.

### Copyright Headers

Every Swift source file in `ios/` carries the same MIT SPDX header as Go files:

```swift
// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT
```

For `ios/Package.swift`, `// swift-tools-version: 6.0` remains on line 1 as required by SwiftPM, followed immediately by the two-line copyright header. Enforcement lives in `ios/.swiftlint.yml` (`file_header` rule, run via `task ios:lint`); the Go-specific `task header:check` and `task header:fix` commands remain Go-only.
