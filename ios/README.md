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

- `task ios:build` — builds all four SwiftPM targets (and test targets) plus `ObserveApp` for `generic/platform=iOS Simulator`.
- `task ios:test` — runs all four Swift Testing suites on an available iOS Simulator (override with `IOS_DESTINATION='platform=iOS Simulator,name=...'`).
- `task ios:lint` — runs `swiftlint lint --strict --config .swiftlint.yml`.
- `task ios:format` — formats all Swift files in `ios/` using `swift format`.
- `task ios:format:check` — verifies Swift formatting without modifying files.
- `task ios:project` — regenerates `ios/App/ObserveApp.xcodeproj` from `ios/App/project.yml`.
- `task ios:fixtures` — starts a live `observe serve`, seeds known telemetry, and captures populated and empty JSON contract fixtures into `ios/Sources/ObserveTestKit/Fixtures/`.

All `xcodebuild` commands write build products and SwiftPM caches to `ios/.build/DerivedData` (gitignored) instead of `~/Library/Developer/Xcode/DerivedData`, keeping worktrees self-contained.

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
