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

Installed builds update themselves with [Sparkle 2](https://sparkle-project.org/).
The `.dmg` is the first-install artifact; Sparkle downloads the `.zip`. See
[Sparkle updates](#sparkle-updates).

Out of scope for this pipeline: Mac App Store submission and Homebrew cask
distribution.

## Signing inventory

| Item | Value |
| --- | --- |
| Bundle identifier (app) | `games.cafecito.platform.observe.mac` |
| Bundle identifier (widgets) | `games.cafecito.platform.observe.mac.widgets` |
| App Group (macOS) | `$(TeamIdentifierPrefix)group.games.cafecito.platform.observe` |
| Keychain Access Group (macOS) | `$(AppIdentifierPrefix)games.cafecito.platform.observe.mac` |
| Entitlements (app) | `app/App/Mac/ObserveMacApp.entitlements` (App Sandbox, outgoing network client, App Group, Keychain access group, Sparkle mach-lookup exception) |
| Entitlements (widgets) | `app/App/Widgets/ObserveWidgetsMac.entitlements` (App Sandbox, App Group) |
| Signing identity | `Developer ID Application` (Hardened Runtime + secure `--timestamp`) |
| Xcode project | `app/App/ObserveApp.xcodeproj` generated from `app/App/project.yml` |
| Scheme and targets | `ObserveMacApp` (product `Observe.app`, embeds `ObserveWidgets` at `Contents/PlugIns/ObserveWidgets.appex`) |
| Match repository | `git@github.com:cafecito-games/ios-certificates.git` |
| Provisioning profiles | `match Direct games.cafecito.platform.observe.mac macos`, `match Direct games.cafecito.platform.observe.mac.widgets macos` |
| Export method | `developer-id` (`signingStyle: manual`) |
| Build number | `CFBundleVersion` equals `CFBundleShortVersionString` (`X.Y.Z`) for the app and widgets; `project.yml` derives it from `MARKETING_VERSION` |
| Update framework | Sparkle `2.11.1`, pinned by `exactVersion` in `project.yml`, linked by `ObserveMacApp` only |
| Update feed (`SUFeedURL`) | `https://github.com/cafecito-games/observe/releases/latest/download/appcast.xml` |
| Update signing key | Sparkle EdDSA key pair; public half is `SUPublicEDKey` in `project.yml` |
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
| `SPARKLE_EDDSA_PRIVATE_KEY` | `sparkle_eddsa_private_key` | `fastlane mac appcast` (`mac-release.yml` only) | Yes, for macOS releases |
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
4. The Sparkle EdDSA private key exists in Boveda as
   `sparkle_eddsa_private_key`, the `observe-ci-apple-signing` identity can
   read it, and its public half is committed as `SUPublicEDKey` (see
   [EdDSA key provisioning and rotation](#eddsa-key-provisioning-and-rotation)).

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

EdDSA-sign the stapled `Observe-<version>.zip` and write
`app/.build/fastlane/appcast.xml` (the notarize step must have produced the
versioned zip with `output_zip:.build/fastlane/Observe-<version>.zip`):

```sh
VERSION=0.20.0 task app:mac:appcast
```

Verify a built `.dmg`, `.zip`, or `.app` artifact (checks DMG signature/staple/
Gatekeeper open policy and `Applications -> /Applications` symlink when given a
`.dmg`, checks `Observe.app` bundle layout/name/IDs, `codesign --verify --deep
--strict`, Hardened Runtime, Developer ID authority, secure timestamp,
entitlements, the embedded Sparkle framework and helpers, the `SU*` Info.plist
keys, that `CFBundleVersion` equals `CFBundleShortVersionString`, `xcrun
stapler validate`, `spctl --assess --type execute -vv`, and clean-machine
launch smoke test):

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
   It then EdDSA-signs the stapled `.zip` with `fastlane mac appcast` and adds
   `appcast.xml` to the same artifact. Setting `dry_run: true` skips
   credentials, notarization, and EdDSA signing and runs preflight +
   notarization and appcast dry-runs + unsigned macOS build verification.
2. **`verify-clean-machine`** (NO `environment`, NO secrets, NO keychain): runs
   on a fresh `xcode-27` runner that has never seen the Developer ID signing
   identity, downloads the stapled artifacts, and runs
   `app/scripts/verify-mac-artifact.sh --require-notarized --smoke-launch` on
   `Observe-<version>.dmg` (verifying DMG signature/staple/Gatekeeper,
   `Applications` symlink, `Observe.app` + `ObserveWidgets.appex` signatures,
   and clean-`HOME` launch smoke test) plus `verify-mac-artifact.sh
   --require-notarized` on `Observe-<version>.zip`. It also runs
   `app/scripts/verify-mac-appcast.py`, which checks the feed's EdDSA
   signature against the `SUPublicEDKey` inside the zip without any secret.
3. **`publish-release-assets`** (optional, enabled via `upload_to_release: true`):
   attaches the verified `Observe-<version>.dmg` and `Observe-<version>.zip`
   directly to GitHub Release `v<version>` via `gh release upload --clobber`,
   then uploads `appcast.xml` in a separate, final step.

The `Release` workflow (`.github/workflows/release.yml`) calls this workflow
from its `publish-mac-release` job with `upload_to_release: true` when the
repository variable `MAC_RELEASE_ENABLED` is `true` and the tag has no
prerelease suffix. A failed or skipped macOS job never affects the Go
binaries, Docker images, Go module tags, or TestFlight.

## Sparkle updates

`ObserveMacApp` embeds Sparkle 2 and checks the feed daily
(`SUEnableAutomaticChecks`), asks before installing (`SUAutomaticallyUpdate` is
`false`), and exposes **Observe ▸ Check for Updates…** plus two toggles under
**Settings ▸ General ▸ Updates**. Debug builds never start the updater.

Each update is verified twice before it is installed: Sparkle checks the
archive's EdDSA signature against `SUPublicEDKey`, and checks that the new app
is signed by the same Developer ID as the running one.

### How a release reaches installed builds

1. `publish-release-assets` uploads `Observe-<version>.zip`, then
   `appcast.xml`, to GitHub Release `v<version>`.
2. Installed builds read
   `https://github.com/cafecito-games/observe/releases/latest/download/appcast.xml`.
   GitHub serves the asset from whichever release it marks **Latest**, which
   excludes drafts and prereleases.
3. The feed has one item. Its enclosure points at
   `https://github.com/cafecito-games/observe/releases/download/v<version>/Observe-<version>.zip`.

Sparkle orders versions by `CFBundleVersion`, which is why the macOS build
number is the release version. A rebuild of an already-released version is
not offered to builds that already have that version.

### Feed-unavailable window

GoReleaser publishes the GitHub release before the macOS job finishes, so the
feed URL returns 404 from that moment until `appcast.xml` is attached (about
45 minutes). It stays 404 for a release whose macOS job failed, or one cut
while `MAC_RELEASE_ENABLED` was off. During that window scheduled checks fail
silently and **Check for Updates…** shows Sparkle's error dialog. Nothing is
installed, and the next successful check recovers on its own.

To close the window after a failed macOS job, re-run it: dispatch
`mac-release.yml` with `version` set to the release tag and
`upload_to_release: true`. The run replaces the `.dmg`, `.zip`, and
`appcast.xml` together.

### EdDSA key provisioning and rotation

The key pair was generated on 2026-12-25 with Sparkle 2.11.1's `generate_keys`
under Keychain account `cafecito-games.Observe`. Boveda
(`cafecito/prod/signing/apple/sparkle_eddsa_private_key`) holds the private
key in the format `generate_keys -x` exports. It is never committed, and in CI
it exists only as a mode-`0600` file under `$RUNNER_TEMP` that the cleanup
step removes.

To provision a key from scratch (new repository or lost key), using the
Sparkle tools from `app/.build/DerivedData/SourcePackages/artifacts/sparkle/Sparkle/bin`
after any macOS build:

```sh
umask 077
generate_keys --account cafecito-games.Observe            # prints the public key
generate_keys --account cafecito-games.Observe -x sparkle.key
boveda secret set sparkle_eddsa_private_key \
  --project cafecito --env prod --path /signing/apple --from-file sparkle.key
rm sparkle.key
```

Commit the printed public key as `SUPublicEDKey` in `app/App/project.yml`, run
`task app:project`, and confirm `observe-ci-apple-signing` can read the
secret:

```sh
boveda identity policy check observe-ci-apple-signing --action read \
  --project cafecito --env prod \
  --path /signing/apple/sparkle_eddsa_private_key --listener workload --json
```

Rotation rules:

- Sparkle accepts an update that changes **either** the EdDSA key **or** the
  Developer ID certificate, never both in one release. Rotate one, ship a
  release, and wait for installs to move before rotating the other.
- To rotate the EdDSA key: generate a new pair, store the new private key in
  Boveda, commit the new public key, and release. Installed builds cannot
  verify that release with their old public key, so Sparkle accepts it on the
  strength of the unchanged Developer ID signature. Keep the Developer ID
  certificate unchanged for that release.
- If the private key is lost, installed builds can still take one update that
  changes the EdDSA key, because Sparkle falls back to the unchanged
  Developer ID signature. If both are lost, users reinstall from the `.dmg`.
- If the private key leaks, rotate it. The Developer ID check still stops an
  attacker's archive unless that certificate is compromised too.

### Update rehearsal

Run this before `MAC_RELEASE_ENABLED` is first set, and after changing the
Sparkle version, entitlements, or signing setup. It needs a maintainer Mac
with Boveda access. `N` and `N+1` are two versions that are both higher than
anything installed, for example `0.90.0` and `0.90.1`.

1. Create a throwaway GitHub release on a tag that does **not** start with
   `v`, so the `Release` workflow does not run and no version is burned:

   ```sh
   gh release create mac-update-rehearsal --repo cafecito-games/observe \
     --prerelease --title "macOS update rehearsal" --notes "Temporary."
   FEED=https://github.com/cafecito-games/observe/releases/download/mac-update-rehearsal/appcast.xml
   ```

2. Build, notarize, and install `N` with the feed overridden:

   ```sh
   VERSION=N task app:mac:build:signed -- feed_url:$FEED
   task app:mac:notarize -- output_zip:.build/fastlane/Observe-N.zip
   task app:mac:verify -- --artifact .build/fastlane/Observe.dmg \
     --require-notarized --require-developer-id --expected-feed-url $FEED
   ```

   Drag `Observe.app` from the `.dmg` to `/Applications` and launch it once.

3. Build and notarize `N+1` the same way, then sign it:

   ```sh
   VERSION=N+1 task app:mac:appcast
   ```

   The generated enclosure URL points at release `vN+1`, which does not exist.
   For the rehearsal only, edit the `url` in `appcast.xml` to
   `https://github.com/cafecito-games/observe/releases/download/mac-update-rehearsal/Observe-N+1.zip`.
   The signature covers the archive, not the feed, so it stays valid.

4. Upload the archive first, then the feed:

   ```sh
   gh release upload mac-update-rehearsal .build/fastlane/Observe-N+1.zip --repo cafecito-games/observe
   gh release upload mac-update-rehearsal .build/fastlane/appcast.xml --repo cafecito-games/observe
   ```

5. In the installed `N`, choose **Observe ▸ Check for Updates…**. Confirm it
   offers `N+1`, installs it, relaunches, and that **Settings ▸ General**
   shows `N+1`. Confirm the widget extension updated too:

   ```sh
   defaults read /Applications/Observe.app/Contents/PlugIns/ObserveWidgets.appex/Contents/Info CFBundleVersion
   ```

6. Negative case: reinstall `N`, append a byte to a copy of
   `Observe-N+1.zip`, upload it with `--clobber`, and check again. Sparkle
   must refuse the update and leave `N` running.

7. Delete the rehearsal release and tag:

   ```sh
   gh release delete mac-update-rehearsal --repo cafecito-games/observe --cleanup-tag --yes
   ```

Rehearsal builds carry a non-production feed URL. Never attach them to a real
release; `verify-mac-artifact.sh` rejects them unless `--expected-feed-url` is
passed.

After the first real release with `MAC_RELEASE_ENABLED=true`, confirm the
production feed:

```sh
curl -fsSL https://github.com/cafecito-games/observe/releases/latest/download/appcast.xml
```

### Debugging update failures

- **Check for Updates… is disabled.** The build is a Debug build, or its
  Info.plist lacks an `https` `SUFeedURL` or a `SUPublicEDKey`.
- **"An error occurred in retrieving update information."** The feed is 404;
  see [Feed-unavailable window](#feed-unavailable-window).
- **The update is "improperly signed".** The archive on the release is not the
  one that was signed. Re-run the macOS release job so the `.zip` and
  `appcast.xml` come from one run.
- **Installation fails under App Sandbox.** Confirm the mach-lookup
  entitlement and `SUEnableInstallerLauncherService` with
  `task app:mac:verify`, and that nothing added `--deep` to the signing flags:
  it strips the entitlements Sparkle's helpers are signed with.
- **A newer release is not offered.** Compare the installed
  `CFBundleVersion` with the feed's `sparkle:version`. Builds older than
  `0.20.0` have `CFBundleVersion` `1` and no Sparkle; replace them by hand
  once.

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
