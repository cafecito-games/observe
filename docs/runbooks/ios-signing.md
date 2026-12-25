# iOS Signing and TestFlight Runbook

Copyright (c) 2026 Cafecito Games LLC  
SPDX-License-Identifier: MIT

This runbook covers code signing and internal TestFlight publishing for
**Observe GuardTower** (`games.cafecito.platform.observe`).

For macOS Developer ID signing, notarization, stapling, and clean-machine
verification, see [`docs/runbooks/mac-signing.md`](mac-signing.md).

## Release model

Observe iOS releases use the root server version (`vX.Y.Z`). The Release
workflow passes that version to Fastlane, which strips the leading `v`, assigns
the next TestFlight build number, creates a signed archive, and uploads it for
internal testing only.

The checked-in `MARKETING_VERSION` is a local default. Production releases
must receive their version from the root Release workflow or an explicit
`version` input to the iOS TestFlight workflow.

## Signing inventory

| Item | Value |
| --- | --- |
| Bundle identifier (app) | `games.cafecito.platform.observe` |
| Bundle identifier (widgets) | `games.cafecito.platform.observe.widgets` |
| App Group (iOS) | `group.games.cafecito.platform.observe` |
| App name | Observe GuardTower |
| Xcode project | `app/App/ObserveApp.xcodeproj` generated from `app/App/project.yml` |
| Scheme and targets | `ObserveApp` (embeds `ObserveWidgets`) |
| Match repository | `git@github.com:cafecito-games/ios-certificates.git` |
| Provisioning profiles | `match AppStore games.cafecito.platform.observe`, `match AppStore games.cafecito.platform.observe.widgets` |
| Distribution | Internal TestFlight only |
| Required iPhoneOS SDK | `ObserveFastlane::MIN_IOS_SDK_VERSION` (`27.0+`, hosted `xcode-27`) |

The `ObserveApp` App Store profile must include Push Notifications (`aps-environment`) and App Groups (`group.games.cafecito.platform.observe`); the `ObserveWidgets` App Store profile must include App Groups (`group.games.cafecito.platform.observe`).

## GitHub environment

Both iOS workflows use the protected `ios-release` environment. It should:

- allow deployments from `main` and root `v*` release tags;
- require a maintainer approval before credentials are released; and
- authenticate to Boveda over GitHub OIDC (`vars.BOVEDA_URL`, `vars.BOVEDA_IDENTITY_ID`, optional `vars.BOVEDA_PROJECT` defaulting to `cafecito`, `vars.BOVEDA_ENV` defaulting to `prod`, `vars.BOVEDA_PATH` defaulting to `/signing/apple`), or supply the direct fallback environment secrets below.

| Environment secret (fallback) | Boveda `cafecito` `prod` `/signing/apple` key | Required |
| --- | --- | --- |
| `APPSTORE_CONNECT_KEY_ID` | `appstore_connect_key_id` | Yes |
| `APPSTORE_CONNECT_ISSUER_ID` | `appstore_connect_issuer_id` | Yes |
| `APPSTORE_CONNECT_PRIVATE_KEY_BASE64` | `appstore_connect_private_key_base64` | Yes |
| `MATCH_PASSWORD` | `match_password` | Yes |
| `MATCH_SSH_PRIVATE_KEY` | `match_ssh_private_key_base64` | Yes |
| `APPLE_TEAM_ID` | `apple_team_id` | Optional |
| `MATCH_KEYCHAIN_PASSWORD` | — | Optional |

The environment is necessary because Observe is public and the Cafecito Games
organization App Store Connect secrets are scoped to private repositories.
Private keys are written to mode-`0600` files under the GitHub runner temporary
directory and removed in an `always()` cleanup step.

## First-time setup

Before the first upload, confirm all of the following:

1. Apple Developer contains explicit App IDs for
   `games.cafecito.platform.observe` (Push Notifications + App Group
   `group.games.cafecito.platform.observe`) and
   `games.cafecito.platform.observe.widgets` (App Group
   `group.games.cafecito.platform.observe`).
2. App Store Connect contains an iOS app record for Observe GuardTower using
   that bundle identifier.
3. An internal testing group exists and contains the intended testers.
4. The App Store provisioning profile exists in
   `cafecito-games/ios-certificates` and includes the current entitlements.
5. The protected GitHub environment contains all five required secrets.

Provision or refresh the App Store profile from a maintainer Mac with write
access to the match repository:

```sh
task app:match:setup
```

After changing App ID capabilities, force a new profile:

```sh
task app:match:refresh
```

## Validation and publishing

Credential-free validation:

```sh
task app:fastlane:test
task app:fastlane:dry-run
```

Read-only signing validation from a configured maintainer Mac:

```sh
task app:match:readonly
```

Local internal TestFlight upload:

```sh
VERSION=0.7.1 task app:testflight
```

The preferred production path is the root **Release** workflow. Dispatch it
with the desired semantic-version increment after `IOS_TESTFLIGHT_ENABLED` is
set to `true`; the iOS upload runs after GoReleaser succeeds and uses the exact
release commit and tag.

The standalone **iOS TestFlight** workflow is useful for retrying an iOS upload
without creating another root tag. Always supply the root release version when
using it directly.

## Signing canary

The **Apple Signing Canary** (`.github/workflows/ios-signing-canary.yml`) runs
monthly and can also be dispatched manually. Its `signing-canary` job performs
a read-only match sync and builds a signed Release IPA without uploading it
(alongside the parallel `mac-signing-canary` job documented in
[`docs/runbooks/mac-signing.md`](mac-signing.md)). On failure it opens or
updates an `iOS signing canary failed` issue.

When the canary fails:

1. Inspect the failed step and confirm the `ios-release` environment was
   approved.
2. Check the Apple Distribution certificate and Observe App Store profile for
   expiry or invalidation.
3. Confirm the App Store Connect key still has App Manager or Admin access.
4. Confirm the match deploy key still has read access to
   `cafecito-games/ios-certificates`.
5. Refresh the profile if App ID capabilities changed.
6. Re-run the canary before closing the alert issue.

## Certificate renewal

Use a maintainer Mac with write access to the match repository. Run
`task app:match:setup` to let match create or update signing material. Avoid
using destructive match commands unless the certificate has been explicitly
revoked and coordinated across every Cafecito Games iOS app sharing it.
