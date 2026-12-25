# macOS Developer ID Signing, Notarization, and Verification Runbook

Copyright (c) 2026 Cafecito Games LLC  
SPDX-License-Identifier: MIT

This runbook covers Developer ID code signing, Apple notarization, stapling,
clean-machine Gatekeeper verification, and signing canary triage for
**Observe for macOS** (`games.cafecito.platform.observe.mac`) and its embedded
WidgetKit extension (`games.cafecito.platform.observe.mac.widgets`).

For iOS App Store signing and TestFlight distribution, see
[`docs/runbooks/ios-signing.md`](ios-signing.md).

## Distribution model

Observe for macOS is distributed directly outside the Mac App Store as a
**Developer ID-signed, Apple-notarized, and stapled** `Observe.app` bundle
packaged in a drag-to-Applications `.dmg` installer (`Observe-<version>.dmg`,
with an `Applications` symlink, custom Retina backdrop, and volume icon) as
well as a stapled `.zip` archive (`Observe-<version>.zip`).

Out of scope for this pipeline: Mac App Store submission, Sparkle or any
self-update mechanism, and Homebrew cask distribution.

## Signing inventory

| Item | Value |
| --- | --- |
| Bundle identifier (app) | `games.cafecito.platform.observe.mac` |
| Bundle identifier (widgets) | `games.cafecito.platform.observe.mac.widgets` |
| App Group (macOS) | `$(TeamIdentifierPrefix)group.games.cafecito.platform.observe` |
| Keychain Access Group (macOS) | `$(AppIdentifierPrefix)games.cafecito.platform.observe.mac` |
| Entitlements (app) | `app/App/Mac/ObserveMacApp.entitlements` (App Sandbox, outgoing network client, App Group, Keychain access group) |
| Entitlements (widgets) | `app/App/Widgets/ObserveWidgetsMac.entitlements` (App Sandbox, App Group) |
| Signing identity | `Developer ID Application` (Hardened Runtime + secure `--timestamp`) |
| Xcode project | `app/App/ObserveApp.xcodeproj` generated from `app/App/project.yml` |
| Scheme and targets | `ObserveMacApp` (product `Observe.app`, embeds `ObserveWidgets` at `Contents/PlugIns/ObserveWidgets.appex`) |
| Match repository | `git@github.com:cafecito-games/ios-certificates.git` |
| Provisioning profiles | `match Direct games.cafecito.platform.observe.mac macos`, `match Direct games.cafecito.platform.observe.mac.widgets macos` |
| Export method | `developer-id` (`signingStyle: manual`) |
| Required macOS SDK | `ObserveFastlane::MIN_MACOS_SDK_VERSION` (`27.0+`, hosted `xcode-27`) |

Both `ObserveMacApp` and `ObserveWidgets` enable Hardened Runtime
(`ENABLE_HARDENED_RUNTIME = YES`) and App Sandbox. Direct distribution builds
require Developer ID provisioning profiles because both targets use restricted
entitlements (App Groups and Keychain Access Groups).

## GitHub environment and secrets

The macOS release workflow (`.github/workflows/mac-release.yml`) and the
`mac-signing-canary` job in `.github/workflows/ios-signing-canary.yml` reuse
the same protected `ios-release` GitHub environment and Boveda
`cafecito/prod/signing/apple` secret layout as iOS (`vars.BOVEDA_URL`,
`vars.BOVEDA_IDENTITY_ID`, optional `vars.BOVEDA_PROJECT` defaulting to
`cafecito`, and optional `vars.BOVEDA_PATH` defaulting to `/signing/apple`).
The App Store Connect Team API key authenticates both `fastlane match` and
`xcrun notarytool`.

| Environment secret (fallback) | Boveda `cafecito` `prod` `/signing/apple` key | Used by | Required |
| --- | --- | --- | --- |
| `APPSTORE_CONNECT_KEY_ID` | `appstore_connect_key_id` | `match`, `notarytool` | Yes |
| `APPSTORE_CONNECT_ISSUER_ID` | `appstore_connect_issuer_id` | `match`, `notarytool` | Yes |
| `APPSTORE_CONNECT_PRIVATE_KEY_BASE64` | `appstore_connect_private_key_base64` | `match`, `notarytool` | Yes |
| `MATCH_PASSWORD` | `match_password` | `match` | Yes |
| `MATCH_SSH_PRIVATE_KEY` | `match_ssh_private_key_base64` | `match` | Yes |
| `APPLE_TEAM_ID` | `apple_team_id` | `xcodebuild` export | Optional |
| `MATCH_KEYCHAIN_PASSWORD` | — | ephemeral CI keychain | Optional |

In CI, private keys are materialized only as mode-`0600` files under
`$RUNNER_TEMP` and deleted in an `always()` cleanup step. The clean-machine
verification job (`verify-clean-machine`) deliberately runs **without** the
`ios-release` environment or any Apple credentials.

## First-time setup

Before the first signed macOS build or notarization run, confirm all of the
following:

1. Apple Developer contains explicit macOS App IDs for
   `games.cafecito.platform.observe.mac` (App Groups:
   `group.games.cafecito.platform.observe`) and
   `games.cafecito.platform.observe.mac.widgets` (App Groups:
   `group.games.cafecito.platform.observe`).
2. A valid **Developer ID Application** certificate exists in
   `cafecito-games/ios-certificates` (encrypted via `fastlane match`), along
   with Direct distribution provisioning profiles for both Mac bundle
   identifiers.
3. The protected `ios-release` GitHub environment configures Boveda OIDC
   variables (`BOVEDA_URL`, `BOVEDA_IDENTITY_ID`, optional `BOVEDA_PROJECT`)
   or the five fallback secrets.

Provision or update Developer ID signing assets from a maintainer Mac with
write access to `cafecito-games/ios-certificates`:

```sh
task app:mac:match:setup
```

## Local validation, signing, notarization, and verification

Credential-free preflight (validates macOS SDK floor, `project.yml` +
entitlements alignment, Ruby syntax, helper unit tests, and notarization
command construction without contacting Apple):

```sh
task app:fastlane:test
task app:mac:fastlane:dry-run
```

Standalone notarization dry-run (prints planned `xcrun notarytool`, `stapler`,
and `ditto` commands without contacting Apple):

```sh
task app:mac:notarize -- dry_run:true
```

Read-only Developer ID signing sync from a configured maintainer Mac:

```sh
task app:mac:match:readonly
```

Build and Developer ID sign `Observe.app` + embedded `ObserveWidgets.appex`
(verifies `codesign --verify --deep --strict` on both and packages
`app/.build/fastlane/Observe.zip`):

```sh
VERSION=0.19.0 task app:mac:build:signed
```

Package `Observe.app` locally into a drag-to-Applications `.dmg` without
notarizing:

```sh
task app:mac:dmg
```

Submit `Observe.zip` to Apple Notary service (`xcrun notarytool submit --wait`),
staple and validate `Observe.app`, re-zip `Observe.zip`, package and Developer
ID sign `Observe.dmg`, submit `Observe.dmg` to Apple Notary service, and staple
+ validate `Observe.dmg`:

```sh
task app:mac:notarize
```

Verify a built `.dmg`, `.zip`, or `.app` artifact (checks DMG signature/staple/
Gatekeeper open policy and `Applications -> /Applications` symlink when given a
`.dmg`, checks `Observe.app` bundle layout/name/IDs, `codesign --verify --deep
--strict`, Hardened Runtime, Developer ID authority, secure timestamp,
entitlements, `xcrun stapler validate`, `spctl --assess --type execute -vv`,
and clean-machine launch smoke test):

```sh
task app:mac:verify -- --artifact .build/fastlane/Observe.dmg --require-notarized --smoke-launch
```

For local ad-hoc or non-notarized builds (verifies `codesign`, Hardened
Runtime, entitlements, and smoke launch without requiring Apple notarization):

```sh
task app:mac:verify -- --artifact /path/to/Observe.app --allow-unnotarized --smoke-launch
```

## GitHub Actions release and clean-machine verification

`.github/workflows/mac-release.yml` runs on `xcode-27` via `workflow_dispatch`
or `workflow_call`:

1. **`build-and-notarize`** (`environment: ios-release`): selects Xcode via
   `.github/scripts/select-xcode.sh --sdk macosx`, runs helper tests and
   `fastlane mac dry_run`, syncs Developer ID assets read-only, builds and
   signs `Observe.app` + `ObserveWidgets.appex`, notarizes and staples
   `Observe.app`, packages `Observe-<version>.zip` and signed
   `Observe-<version>.dmg`, notarizes and staples `Observe-<version>.dmg`, and
   uploads the stapled `.dmg`, `.zip`, and `*.dSYM.zip` artifacts. Setting
   `dry_run: true` skips credentials/notarization and runs preflight +
   notarization dry-run + unsigned macOS build verification.
2. **`verify-clean-machine`** (NO `environment`, NO secrets, NO keychain): runs
   on a fresh `xcode-27` runner that has never seen the Developer ID signing
   identity, downloads the stapled artifacts, and runs
   `app/scripts/verify-mac-artifact.sh --require-notarized --smoke-launch` on
   `Observe-<version>.dmg` (verifying DMG signature/staple/Gatekeeper,
   `Applications` symlink, `Observe.app` + `ObserveWidgets.appex` signatures,
   and clean-`HOME` launch smoke test) plus `verify-mac-artifact.sh
   --require-notarized` on `Observe-<version>.zip`.
3. **`publish-release-assets`** (optional, enabled via `upload_to_release: true`):
   attaches the verified `Observe-<version>.dmg` and `Observe-<version>.zip`
   directly to GitHub Release `v<version>` via `gh release upload --clobber`.

## Debugging notarization failures

When `xcrun notarytool submit --wait` returns a non-`Accepted` status,
`fastlane mac notarize` automatically runs `xcrun notarytool log <id>` and
prints Apple's JSON diagnostics before failing. Common causes:

- Missing Hardened Runtime (`flags=...runtime`) on the app or embedded
  `ObserveWidgets.appex`.
- Missing secure timestamp (`--timestamp`).
- Unsigned nested binaries or mismatched Team IDs between `Observe.app`
  and `ObserveWidgets.appex`.
- Unresolved `$(TeamIdentifierPrefix)` / `$(AppIdentifierPrefix)` entitlements
  due to missing Direct distribution provisioning profiles.

To inspect a previous submission manually:

```sh
xcrun notarytool log <submission-id> \
  --key /path/to/AuthKey.p8 \
  --key-id <KEY_ID> \
  --issuer <ISSUER_UUID>
```

## macOS signing canary triage

The **Apple Signing Canary** (`.github/workflows/ios-signing-canary.yml`) runs
monthly (`0 9 1 * *`) and on demand via `workflow_dispatch`. Its parallel
`mac-signing-canary` job runs `fastlane mac match_developer_id readonly:true`,
`fastlane mac build readonly:true`, and `verify-mac-artifact.sh
--require-developer-id --allow-unnotarized` (verifying both `Observe.app`
and `ObserveWidgets.appex` Developer ID signatures without notarizing or
uploading). On failure it opens or updates a `macOS signing canary failed`
issue.

When the macOS canary fails:

1. Inspect the failed workflow run and confirm the `ios-release` environment
   deployment was approved.
2. Check whether the Developer ID Application certificate or Direct
   distribution provisioning profiles in `cafecito-games/ios-certificates` have
   expired or been invalidated.
3. Confirm the App Store Connect API key and match deploy key in Boveda
   (`cafecito/prod/signing/apple`) or GitHub Actions secrets are still valid.
4. Confirm the `xcode-27` runner satisfies
   `ObserveFastlane::MIN_MACOS_SDK_VERSION` (see the available SDK inventory
   printed by `.github/scripts/select-xcode.sh`).
5. Renew/refresh signing assets from a maintainer Mac with
   `task app:mac:match:setup` (never run destructive match nukes against a
   shared Developer ID certificate unless explicitly coordinated across all
   Cafecito Games Mac apps).
6. Re-run the **Apple Signing Canary** workflow via `workflow_dispatch` before
   closing the alert issue.
