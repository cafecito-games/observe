# ADR: Optional Application Attestation for Signed Telemetry Issuers

- **Status:** Accepted (v1: external issuer-boundary attestation; zero Observe runtime or wire changes)
- **Tracking:** Issue `#368` (Epic `#356`)
- **Anchored Contracts:**
  - `#362` Signed & private ingest policies: [`docs/ingest-auth.md`](ingest-auth.md), `server/internal/server/ingest_auth.go` (`VerifiedIngestIdentity` at lines `47–57`, `ingestTokenClaims` at lines `307–317`, `decodeStrictIngestTokenJSON` / `decoder.DisallowUnknownFields()` at lines `495–509`), and `server/internal/config/ingest_policy.go`
  - `#367` Protected public ingress & trusted telemetry separation: [`docs/public-ingress.md`](public-ingress.md)
  - `#357` Pre-decode ingest request and wire-byte budgets: `server.ingest_ingress`, `projects[].ingress_limits` (`server/internal/config/ingress_limits.go`)
  - `#358` Per-project envelope category allowlists: `projects[].allowed_categories` (`server/internal/config/categories.go`)
  - `#359` Per-project queue budgets and retained storage quotas: `projects[].queue_budget`, `projects[].storage_quota` (`server/internal/config/project_isolation.go`)

---

## 1. Context & Residual Limits

With `#362` merged ([`docs/ingest-auth.md`](ingest-auth.md)), Observe supports per-project issuer-backed Ed25519 sender credentials (`projects[].ingest_policy.mode: signed`). On every `POST /api/{project_id}/envelope/`, `observe-server` verifies the compact JWS signature, `iss`, `aud`, `sub`, `project_id`, `iat`, `exp`, optional `nbf`, optional `sid`, and optional `scopes` offline **before** reading, decompressing, or decoding the request body, with zero Sentry DSN fallback (`401 Unauthorized`).

However, a valid issuer-signed `sub` only proves that the operator's external authentication backend recognized an account or session at mint time. It provides **no cryptographic evidence** that telemetry originated from an unmodified first-party application binary running on a genuine device rather than a script, headless bot, or repackaged client replaying a stolen account credential.

This ADR evaluates whether and how operators should layer optional platform application attestation (Apple App Attest, Google Play Integrity) onto signed telemetry minting, how unsupported environments (web browsers, desktop, CLI, sideloaded/dev builds) should fall back safely, and whether `observe-server` or `sdk/go` requires any wire or runtime changes.

### What Application Attestation Can and Cannot Prove (Residual Limits)

Treat application attestation strictly as an **abuse-cost multiplier**, never as proof of telemetry integrity:

- **What attestation *can* do:** Raise the operational cost of automated/scripted telemetry floods, off-device replay of stolen account tokens, and trivially repackaged client binaries by requiring hardware-backed or platform-verified app/device assertions before the issuer mints a high-trust Observe ingest token.
- **What attestation *cannot* prove:**
  - **Measurement truthfulness:** Attestation cannot prove that reported metric values, log lines, crash stacktraces, or gameplay/client state are honest. A compromised, rooted, or jailbroken device, a dynamically hooked process (for example, Frida or a debugger attached to a signed binary), or local memory/UI tampering can still emit syntactically valid, attested envelopes containing fabricated measurements.
  - **Benign account intent:** A malicious user running an unmodified first-party app on a genuine unrooted device still passes attestation.
  - **Replacement for workload isolation:** Client telemetry remains untrusted even when signed and attested. Never drive billing, security authorization, anti-cheat verdicts, or authoritative backend SLO paging from client-reported telemetry; keep authoritative server/host telemetry isolated in separate trusted projects or instances ([`docs/public-ingress.md`](public-ingress.md)).

### Supported Today on `main` vs. External Patterns vs. Proposals

Do not confuse operator-implemented issuer patterns or deferred proposals with built-in `observe-server` features:

| Capability | Status | Details |
| --- | --- | --- |
| Signed Ed25519 ingest tokens (`mode: signed`), multi-issuer `issuers[]`, `kid` rotation, `audience`, `max_token_ttl` (default `15m`, max `24h`), `clock_skew` (default `30s`, max `5m`), `scopes` narrowing (8 canonical categories), strict unknown-field and duplicate-key rejection (`DisallowUnknownFields()`), zero DSN fallback, `4096`-byte token cap | **Supported today (`main`, `#362`)** | Authoritative contract in [`docs/ingest-auth.md`](ingest-auth.md), `server/internal/server/ingest_auth.go`, and `server/internal/config/ingest_policy.go`. |
| Pre-decode request/wire-byte budgets (`server.ingest_ingress`, `projects[].ingress_limits`), per-project category allowlists (`projects[].allowed_categories`), post-decode `projects[].rate_limits`, per-project `projects[].queue_budget` and `projects[].storage_quota`, bounded per-project rejection/saturation metrics (`#360`), and `strip_ip: true` | **Supported today (`main`, `#357`, `#358`, `#359`, `#360`)** | Enforced and reported per project (and globally) in `observe-server`. |
| Apple App Attest / Google Play Integrity verification, single-use challenge nonces, and attestation-tiered minting into distinct Observe `iss` / `project_id` / `scopes` / `exp` | **External issuer pattern (recommended v1; zero Observe changes)** | Implemented in the operator's external authentication/token-issuance backend; consumes Observe's existing `#362` contract unchanged. |
| Metric contracts (`#361`), per-subject/session quotas (`#363`), Go SDK refreshable `CredentialProvider` (`#364`), project pause & verified sender blocks (`#365`), anomaly detection & quarantine (`#366`) | **Planned (Epic `#356`, not yet merged on `main`)** | Downstream Observe controls designed to consume `VerifiedIngestIdentity` and per-project isolation without coupling `observe-server` to platform attestation APIs. |
| Optional bounded `attestation` claim in `ingestTokenClaims` / `VerifiedIngestIdentity` | **Proposed / deferred (NOT supported today)** | Any unknown claim in the JWS header or payload is currently rejected with `401 Unauthorized` (`invalid_payload_json`) by `decodeStrictIngestTokenJSON` (`server/internal/server/ingest_auth.go:500`). |
| Native Apple App Attest or Google Play Integrity verification inside `observe-server` | **Rejected** | Violates offline hot-path verification, pure-Go minimal dependency boundaries, and zero-PII ingest isolation. |

---

## 2. Architectural Boundary: Issuer Boundary vs. Observe Ingest Server

### Why Attestation Verification Belongs at the External Token Issuer

Verify platform attestation evidence at the **operator's external token issuer** (when minting short-lived `#362` Ed25519 tokens), **never** inside `observe-server` on `POST /api/{project_id}/envelope/`:

1. **Preserves offline, low-latency Ed25519 verification on ingest:** Today `observe-server` authenticates signed envelopes with a single local `ed25519.Verify` call (`server/internal/server/ingest_auth.go:389`) using preloaded public keys—zero outbound network calls, zero external availability dependencies, and sub-millisecond pre-body admission. Moving attestation verification into Observe would put Google Play Integrity RPCs (or certificate-chain / CBOR verification and replay-nonce database round trips) on the telemetry ingest hot path.
2. **Keeps `observe-server` pure Go (`CGO_ENABLED=0`) with minimal dependencies:** Keeping attestation out of `observe-server` avoids pulling CBOR/COSE/ASN.1 App Attest parsers, Apple App Attest Root CA maintenance, Google OAuth2/Play Integrity API clients, and GCP service-account credentials into Observe's ingest binary.
3. **Respects the strict `#362` wire contract:** `decodeStrictIngestTokenJSON` (`server/internal/server/ingest_auth.go:495-509`) enforces `checkNoDuplicateJSONKeys` and `decoder.DisallowUnknownFields()` (line `500`), and `extractStrictIngestBearerToken` caps bearer tokens at `4096` bytes (`config.MaxIngestBearerTokenBytes`). Raw CBOR attestation objects, `x5c` certificate chains, or Play Integrity JWTs do not belong in ingest bearer tokens or HTTP headers on every envelope upload.
4. **Co-locates attestation state with account ownership:** Attestation verification requires durable server-side state—single-use challenge nonces, registered App Attest `(subject, key_id, public_key, sign_count)` records, app bundle/package allowlists, release signing-certificate digests, and platform developer credentials. That state naturally belongs in the authentication backend that already owns user sessions (`sub`/`sid`), app releases, and token minting.

### Expressing Attestation Tiers to Observe Today (Zero Wire Changes)

An external issuer can express attestation outcomes to `observe-server` **today on `main`** using four existing `#362`/`#357`/`#359` mechanisms with **zero** Observe code or wire changes:

1. **Separate Observe projects (recommended for quota, storage, and dashboard isolation):**
   - Mint attested mobile tokens with `project_id` set to the attested project's canonical `projects[].id` (for example, `"10"` for `slug: mobile-attested`) and fallback/unattested tokens with `project_id` set to a separate lower-trust project's canonical `projects[].id` (for example, `"11"` for `slug: mobile-fallback`).
   - Because `projects[].ingress_limits` (`#357`), `projects[].allowed_categories` (`#358`), `projects[].rate_limits`, `projects[].queue_budget` (`#359`), and `projects[].storage_quota` (`#359`) are enforced **per project** on `main`, splitting projects immediately grants independent request/wire-byte caps, category restrictions, writer-queue caps, retained-storage ceilings, alert rules, and query separation.
   - Always mint the canonical `project.id`—**never** the human-readable `slug`—in the JWS `project_id` claim (`docs/ingest-auth.md:113`). Cross-project isolation is enforced in two stages:
     - When projects use distinct issuers (as in the illustrative YAML below, where project `"10"` trusts only `auth.example.com/attested` and project `"11"` trusts only `auth.example.com/unattested`), presenting a `"11"` fallback token to `/api/10/envelope/` fails **before** project authorization with **`401 Unauthorized`** (`untrusted_issuer`, `server/internal/server/ingest_auth.go:376-378`).
     - When a token is signed by an issuer trusted on the destination project (for example, a token carrying a slug like `"mobile-attested"` instead of `"10"`, or a cross-project token when two projects share an issuer), Observe verifies the signature first and then enforces `claims.ProjectID == project.ID`, rejecting mismatches with **`403 Forbidden`** (`project_mismatch`, `ingest_policy_forbidden`, `server/internal/server/ingest_auth.go:449-451`).
2. **Distinct `iss` IDs with separate Ed25519 signing keys:**
   - Configure distinct issuer IDs such as `auth.example.com/attested` and `auth.example.com/unattested`, each backed by its own Ed25519 key pair (`projects[].ingest_policy.issuers[]`).
   - Even when paired with separate projects, distinct issuer IDs isolate key-compromise blast radius: compromising the unattested signing key cannot forge tokens accepted by an attested-only project.
   - If an operator intentionally accepts both issuers on a **single** project (using Observe's multi-issuer `ingest_policy.issuers[]` support), distinct `iss` IDs still allow instant kill-switch removal of `auth.example.com/unattested` from `observe.yaml` without disrupting attested clients and populate `VerifiedIngestIdentity.Issuer` (`server/internal/server/ingest_auth.go:50`) for downstream `#363`/`#365` controls. **Caveat:** on `main` today, multiple issuers on the *same* project share that project's `ingress_limits`, `rate_limits`, `queue_budget`, and `storage_quota`; use separate projects whenever hard Observe-side quota isolation is needed.
3. **Shorter `exp` (token lifetime) for lower-trust tiers:**
   - Observe enforces `exp > iat`, `(exp - iat) <= max_token_ttl`, and `now <= exp + clock_skew` (`max_token_ttl` defaults to `15m`, max `24h`; `clock_skew` defaults to `30s`, max `5m`, and must satisfy `clock_skew <= max_token_ttl`).
   - Mint `10m–15m` tokens for attested clients and shorter `2m–5m` tokens for unattested fallback clients (with `max_token_ttl: 5m` on the fallback project) to shrink abuse and revocation windows.
4. **Narrower `scopes` for lower-trust tiers:**
   - `scopes` narrows allowed canonical envelope categories (`trace_metric`, `log`, `event`, `attachment`, `feedback`, `transaction`, `session`, `client_report`). Remember exact `#362` semantics (`docs/ingest-auth.md:118`, `server/internal/server/ingest_auth.go:453-461,599-630`): omitting `scopes` leaves categories unrestricted by the token; explicit `[]` denies all envelopes (`403`); unknown or empty scope strings fail with `403`; and when `scopes` is non-nil, unknown envelope item types are also rejected (`403`).
   - Example: grant attested clients full telemetry categories (including `trace_metric`, `log`, `attachment`, `transaction`), while restricting unattested fallback clients to `["event", "session", "client_report"]` (blocking high-volume metrics, logs, and binary attachments).

#### Illustrative Observe Configuration (Uses Only Supported `#362`/`#357`/`#359` Fields)

The illustrative `projects` excerpt below shows how an operator separates an attested mobile project from an unattested fallback project today with zero wire changes:

```yaml
projects:
  # Attested mobile telemetry: accepts ONLY auth.example.com/attested keys.
  - id: "10"
    slug: mobile-attested
    strip_ip: true
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: 15m
      clock_skew: 30s
      issuers:
        - id: auth.example.com/attested
          keys:
            - kid: attested-2026-q4
              public_key_env: OBSERVE_ATTESTED_ISSUER_KEY_2026_Q4
    ingress_limits:
      requests_per_sec: 400
      bytes_per_sec: 1048576
    rate_limits:
      metrics_per_sec: 1000
      logs_per_sec: 400
      events_per_min: 600
      bytes_per_sec: 1048576
      items_per_sec: 2000
    queue_budget:
      max_queued_bytes: 33554432
      max_outstanding_envelopes: 512
    storage_quota:
      max_retained_bytes: 21474836480  # 20 GiB

  # Unattested / portable fallback: separate project, separate issuer key,
  # shorter max_token_ttl, and stricter ingress/rate/queue/storage budgets.
  - id: "11"
    slug: mobile-fallback
    strip_ip: true
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: 5m
      clock_skew: 30s
      issuers:
        - id: auth.example.com/unattested
          keys:
            - kid: unattested-2026-q4
              public_key_env: OBSERVE_UNATTESTED_ISSUER_KEY_2026_Q4
    ingress_limits:
      requests_per_sec: 50
      bytes_per_sec: 131072
    rate_limits:
      metrics_per_sec: 50
      logs_per_sec: 25
      events_per_min: 120
      bytes_per_sec: 131072
      items_per_sec: 150
    queue_budget:
      max_queued_bytes: 4194304
      max_outstanding_envelopes: 64
    storage_quota:
      max_retained_bytes: 2147483648   # 2 GiB
```

### What an Opt-In Future Wire Extension Would Require (Deferred Proposal)

If Observe ever needed to branch directly on attestation tier **inside a single project** (without encoding tiers into separate projects or distinct `iss` strings), an opt-in wire extension would require:

1. **Strict schema update before issuer emission:** Because `decodeStrictIngestTokenJSON` calls `decoder.DisallowUnknownFields()` (`server/internal/server/ingest_auth.go:500`), adding any new payload claim (such as an optional bounded `attestation` string enum) requires updating `ingestTokenClaims` (`lines 307–317`) and `VerifiedIngestIdentity` (`lines 47–57`) and rolling out `observe-server` **before** any issuer emits the claim; otherwise tokens fail closed with `401 Unauthorized` (`invalid_payload_json`).
2. **Closed, bounded, privacy-preserving representation:** The claim would have to be a tiny closed enum (for example, `"hardware"` / `"platform"` / `"none"`), strictly bounded in length, never carrying raw certificates, hardware identifiers, or vendor verdict blobs, keeping tokens well under the `4096`-byte limit.
3. **Clear Observe-side consumer:** Adding a claim without an Observe runtime consumer (such as tier-aware `#363` quota selection or `#366` quarantine weighting) adds wire complexity for zero enforcement value. See [Section 7.2](#72-concrete-triggers-for-a-future-observe-wire-extension) for concrete triggers.

---

## 3. Platform Evidence Comparison

| Dimension | Apple App Attest (DeviceCheck) | Google Play Integrity API | Portable Fallback (Web / Desktop / CLI / Unsupported) |
| --- | --- | --- | --- |
| **Target platforms** | iOS 14+, iPadOS 14+, macOS 14+, tvOS 15+, watchOS 9+ (Apple Silicon / Secure Enclave hardware) | Android devices with Google Play Services (Android 5.0+; `MEETS_STRONG_INTEGRITY` requires hardware-backed boot/system integrity, plus a recent security update on Android 13+, and does not by itself enforce an Android 13 minimum OS version) | Web browsers, Linux/Windows desktop, unsigned/CLI macOS tools, sideloaded/FOSS Android without Play Services, dev/CI/emulators |
| **Root of trust** | Hardware-backed P-256 key generated inside Apple Secure Enclave; initial CBOR attestation chained via `x5c` to Apple App Attest Root CA | Google Play Services + Android hardware-backed Keystore / Play Protect backend verdicts | External user/session authentication (`#362` `sub`/`sid`) + optional out-of-band anti-automation friction (WebAuthn/passkeys, Turnstile, account reputation) |
| **Per-mint vendor RPC dependency** | **None after initial key registration.** Device contacts Apple once during `attestKey`; subsequent per-mint `generateAssertion` calls verify **100% offline** at the issuer. | **Yes (Google-hosted `decodeIntegrityToken` RPC)** for every newly fetched Play Integrity token, unless the issuer amortizes via a bounded device-key session. | **None** (or optional third-party Turnstile/challenge API outside Observe). |
| **Issuer verification inputs & state** | Pinned Apple App Attest Root CA; durable store of `(subject, key_id, public_key, sign_count, app_id)`; single-use challenge nonces. | GCP service account + `playintegrity.googleapis.com` client; expected `packageName` and release `certificateSha256Digest`; single-use challenge nonces. | Standard auth session store + optional WebAuthn credential / challenge verification state. |
| **Replay defense** | Atomic single-use server challenge nonce + strictly monotonic `signCount` (`newCount > storedCount`) + signature over `SHA-256(authData \|\| SHA-256(clientData))`. | Atomic single-use server challenge (`requestHash` in Standard / `nonce` in Classic) + `timestampMillis` freshness window check. | Short-lived `#362` `exp` (`2m–5m`), session revocation at issuer, per-project/source budgets (`#357`, `#359`, upcoming `#363`). |
| **Direct vendor API cost & quotas** | **$0 per-call RPC fee** (requires Apple Developer Program membership). | Default free quota tier (typically 10,000 requests/day per app; higher tiers require Google Play Console quota approval and GCP/Play management). | **$0** for core `#362` auth (or provider cost if using optional managed challenge/WAF). |
| **Vendor outage blast radius** | **Low for steady-state users:** existing attested keys keep minting offline; only *new installs / fresh key registrations* fail during an Apple `attestKey` outage. | **High if called on every mint:** a Play Integrity RPC or Play Services outage blocks every token refresh unless bounded session-key amortization is used. | **Independent of Apple/Google.** Bounded by operator's own auth backend and edge WAF. |
| **Maintenance burden** | CBOR/COSE/ASN.1 `x5c` parser, Apple Root CA pin tracking, handling `appattest` vs. `appattestdevelop` AAGUIDs, optional Apple receipt refresh. | Google Play Console setup, GCP service-account rotation, Play Integrity verdict taxonomy & SDK updates, quota monitoring. | Minimal protocol maintenance; higher ongoing abuse-tuning effort (WAF/rate limits/quotas). |

### 3.1 Apple App Attest (iOS / iPadOS / macOS DeviceCheck)

Apple's `DCAppAttestService` binds a hardware-backed ECDSA P-256 key in the Secure Enclave to a specific first-party app bundle:

1. **Key generation & initial attestation (once per install / key lifecycle):**
   - Client calls `generateKey` to create a non-exportable P-256 key (`key_id`), fetches a single-use server challenge nonce from the issuer, hashes it (`clientDataHash = SHA-256(challenge)`), calls `attestKey(key_id, clientDataHash)`, and submits `(attestation_object, key_id, challenge)` alongside its authenticated session.
   - The device obtains a CBOR attestation object (`fmt: "apple-appattest"`) from Apple containing `attStmt.x5c` (leaf + intermediate certificate chain) and `authData`.
   - The issuer atomically consumes `challenge`, computes `clientDataHash = SHA-256(challenge)`, and verifies **offline** against a pinned **Apple App Attest Root CA**:
     - Validates the `x5c` chain and validity window;
     - Computes `nonce = SHA-256(authData || clientDataHash)` and verifies it matches the leaf certificate's Apple nonce extension (OID `1.2.840.113635.100.8.2`);
     - Confirms `credentialId == SHA-256(uncompressed leaf public key)` and `key_id == base64(credentialId)`;
     - Confirms `rpIdHash == SHA-256("<AppIDPrefix>.<BundleID>")` (the full App ID; `<AppIDPrefix>` is usually the Team ID, but can differ for legacy or transferred apps—configure the exact App ID prefix from Apple Developer rather than assuming it always equals the current Team ID);
     - Confirms `signCount == 0`;
     - Confirms the AAGUID equals production `"appattest\x00\x00\x00\x00\x00\x00\x00"` (16 bytes) and **rejects** development `"appattestdevelop"` in production environments.
   - On success, the issuer persists `(subject, key_id, public_key, sign_count = 0, app_id)`.
2. **Per-mint assertions (every `#362` token refresh):**
   - Client fetches a fresh single-use challenge from the issuer, builds serialized `client_data` containing the challenge (and request binding such as target `project_id`), computes `clientDataHash = SHA-256(client_data)`, calls `generateAssertion(key_id, clientDataHash)`, and submits `(assertion, key_id, client_data)` alongside its authenticated session (because Apple's assertion CBOR carries only `authenticatorData` and `signature`, never `client_data`).
   - The issuer extracts `challenge` from `client_data`, atomically consumes the nonce, and verifies **100% offline** (zero Apple network calls): parses CBOR `authenticatorData` and `signature`, verifies `rpIdHash == SHA-256("<AppIDPrefix>.<BundleID>")`, checks strictly monotonic `signCount > storedCount`, computes `clientDataHash = SHA-256(client_data)` over the exact submitted `client_data` bytes, verifies the ECDSA P-256 signature over `SHA-256(authenticatorData || clientDataHash)` using the stored `public_key`, and atomically updates `storedCount = signCount`.
3. **Optional fraud-metric receipts:** Apple also exposes a server-to-server receipt refresh endpoint for anomaly/fraud risk signals. That endpoint is optional and introduces an Apple RPC dependency; most telemetry issuers do not need it on the minting path.

### 3.2 Google Play Integrity API (Android)

Google Play Integrity evaluates whether telemetry originates from an unmodified Play-distributed APK on a certified Android device:

1. **Standard vs. Classic requests:**
   - **Standard requests (recommended for telemetry issuers):** The client warms up an integrity token provider once per app lifecycle (`prepareIntegrityToken` with the operator's Google Cloud project number) and then requests low-latency integrity tokens per mint bound to a `requestHash` derived from the server challenge.
   - **Classic requests:** Single-shot request with a raw server-supplied `nonce`; higher latency and stricter throttling, intended for infrequent high-value actions rather than periodic 10–15 minute telemetry refreshes.
2. **Decryption & verdict verification:**
   - Modern integrations use **Google-hosted decryption**: the issuer sends the client's integrity token to `playintegrity.googleapis.com` (`decodeIntegrityToken`) authenticated with a GCP service account and receives the verified JSON payload (self-managed local decryption keys are legacy/restricted by Google for new integrations).
   - The issuer validates:
     - `requestDetails.requestPackageName == expectedPackageName`;
     - `requestDetails.requestHash` (Standard) or `requestDetails.nonce` (Classic) matches the bound single-use server challenge;
     - `requestDetails.timestampMillis` lies within the freshness window (for example, `<= 60–120s`, accounting for bounded clock drift);
     - `appIntegrity.appRecognitionVerdict == "PLAY_RECOGNIZED"`, `appIntegrity.packageName == expectedPackageName`, and `appIntegrity.certificateSha256Digest` contains the expected release signing certificate digest;
     - `deviceIntegrity.deviceRecognitionVerdict` meets the operator's configured bar—typically `MEETS_DEVICE_INTEGRITY` (certified Android device) or `MEETS_STRONG_INTEGRITY` (hardware-backed boot/system integrity on a certified Android device; on Android 13+ it additionally requires a recent security update, while qualifying Android 12 and earlier devices with hardware-backed boot integrity can still receive `MEETS_STRONG_INTEGRITY` without that recent security-update check). If an operator needs a minimum Android OS version (such as Android 13+), check `deviceAttributes.sdkVersion` explicitly rather than relying on `MEETS_STRONG_INTEGRITY` alone. Reject `UNEVALUATED` or empty verdicts under required policies.
     - `accountDetails.appLicensingVerdict` is optional (useful only for paid/Play-licensed apps) and **must never** be forwarded to Observe.
3. **Quota & amortization tradeoff:** Calling `decodeIntegrityToken` on every 10-minute `#362` refresh scales linearly with concurrent devices (for example, 10,000 active devices refreshing every 10 minutes generates ~1.44M RPCs/day, far above default daily Play Integrity quotas). Operators with high concurrency should either request a higher Play Integrity quota tier or combine Play Integrity at session start with a device-held Android Keystore signing key (re-running Play Integrity on a bounded cadence such as every few hours or on anomaly signals while verifying fresh key-bound assertions on every `10m–15m` token mint). Explicitly account for that re-attestation window in threat modeling.

### 3.3 Portable Fallback for Unsupported Environments

Browsers, Linux and Windows desktop clients, macOS CLI/unsigned builds, sideloaded or de-Googled Android builds, and CI/emulator environments cannot produce App Attest or Play Integrity evidence.

Rather than blocking those clients unconditionally or weakening attested projects, route unsupported environments through an explicit **portable fallback path**:

- **Authentication:** Standard `#362` issuer-authenticated sessions (`sub`/`sid`, Ed25519 JWS) with shorter `exp` (`2m–5m`) and narrower `scopes` (for example, `["event", "session", "client_report"]`).
- **Observe-side containment:** Route fallback tokens explicitly to a separate lower-trust issuer (`auth.example.com/unattested`) and the canonical `project_id` of a dedicated lower-quota project (for example, `project_id: "11"` for `slug: mobile-fallback`) guarded by tighter `ingress_limits` (`#357`), `allowed_categories` (`#358`), `rate_limits`, `queue_budget` (`#359`), `storage_quota` (`#359`), and upstream WAF/edge rules ([`docs/public-ingress.md`](public-ingress.md)), plus upcoming `#363` per-subject/session quotas.
- **Optional issuer-side friction (strictly outside Observe):** Operators facing automated browser/desktop abuse can layer WebAuthn/passkey-backed sessions, Cloudflare Turnstile or equivalent anti-bot challenges at login/mint, or account-age/reputation gating inside the external issuer.
- **Non-disguise invariant:** Unsupported clients are **never** issued tokens signed by `auth.example.com/attested` or routed to the attested project (`project_id: "10"` / `slug: mobile-attested`). Their lower trust tier remains explicit and auditable.

---

## 4. Issuer Validation Protocol & Freshness

```text
  Client App                     External Token Issuer                    Observe Ingest (:8080)
  ──────────                     ─────────────────────                    ──────────────────────
      │                                    │                                        │
      │ 1. POST /telemetry-auth/challenge  │                                        │
      │    (user session + app_id + key_id)│                                        │
      ├───────────────────────────────────>│                                        │
      │                                    │ Mint CSPRNG nonce (>=128-bit, TTL<=120s)
      │ 2. { challenge, expires_at }       │ Bind to (sub, app_id, key_id)          │
      │<───────────────────────────────────┤                                        │
      │                                    │                                        │
      │ 3. Generate platform proof         │                                        │
      │    (App Attest assertion OR        │                                        │
      │     Play Integrity token bound     │                                        │
      │     to challenge)                  │                                        │
      │                                    │                                        │
      │ 4. POST /telemetry-auth/token      │                                        │
      │    (session + proof + key_id +     │                                        │
      │     client_data / challenge)       │                                        │
      ├───────────────────────────────────>│                                        │
      │                                    │ Extract challenge from request /       │
      │                                    │ client_data; atomic single-use consume │
      │                                    │ Verify platform proof, app ID,         │
      │                                    │ freshness/monotonic counter            │
      │                                    │ Apply decision matrix (Section 6)      │
      │ 5. { token, project_id, exp }      │ Sign #362 JWS (iss, aud, sub, sid,     │
      │<───────────────────────────────────┤ project_id, iat, exp<=15m, scopes)     │
      │                                    │                                        │
      │ 6. POST /api/{project_id}/envelope/                                         │
      │    Authorization: Bearer <token>   │                                        │
      ├────────────────────────────────────────────────────────────────────────────>│
      │                                    │               Offline Ed25519 verify   │
      │                                    │               DisallowUnknownFields()  │
      │                                    │               project_id + scopes +    │
      │                                    │               ingress/rate/queue caps  │
      │ 7. 200 OK (or 401 / 403 / 429)     │                                        │
      │<────────────────────────────────────────────────────────────────────────────┤
```

### Challenge Nonce & Binding Requirements

1. **Entropy & lifetime:** Generate challenges using a CSPRNG with at least `128` bits of entropy (`16–32` random bytes, base64url-encoded). Cap challenge TTL at **`<= 60–120s`** (short enough to bound replay/relay windows, long enough for mobile network RTTs).
2. **Server-side binding:** Store each pending challenge keyed by nonce and bound to `(subject, app_id/bundle_id, key_id, platform, policy_mode, issued_at, expires_at)`. Never accept a challenge generated for one account, app bundle, or key ID when presented by another.
3. **Explicit challenge / `client_data` transmission & atomic consumption:** `POST /telemetry-auth/token` MUST transmit the bound `client_data` (carrying `challenge` and request bindings for Apple App Attest assertions, because Apple's assertion object contains only `authenticatorData` and `signature`) or `challenge` (for initial `attestKey` and Google Play Integrity). The issuer extracts `challenge`, consumes it with an atomic read-and-delete operation (for example, Redis `GETDEL` or a single SQL `DELETE ... RETURNING`) **before** or atomically with proof verification so concurrent replay attempts fail closed, and computes `clientDataHash = SHA-256(client_data)` (App Attest) or the expected `requestHash`/`nonce` (Play Integrity) directly from the submitted payload.

### Replay & Freshness Checks

- **Apple App Attest:**
  - Initial `attestKey`: require `signCount == 0`, valid `x5c` chain to pinned Apple App Attest Root CA, exact `rpIdHash`, production `aaguid`, and exact nonce OID match against `SHA-256(authData || clientDataHash)`.
  - Per-mint `generateAssertion`: verify signature with the stored key for `(subject, key_id)`, require exact `rpIdHash`, and enforce strictly monotonic `signCount > storedCount` via an atomic compare-and-swap / conditional SQL `UPDATE ... WHERE sign_count < $new` so concurrent replays of the same assertion fail closed.
- **Google Play Integrity:**
  - Verify `requestDetails.requestHash` (Standard) or `requestDetails.nonce` (Classic) equals the expected hash/value derived from the consumed single-use challenge.
  - Enforce a bounded freshness window on `requestDetails.timestampMillis` (for example, `|now - timestampMillis| <= 60–120s`, aligned with challenge TTL; reject future timestamps beyond small clock drift).
  - Verify `requestPackageName`, `appRecognitionVerdict == "PLAY_RECOGNIZED"`, release `certificateSha256Digest`, and configured minimum `deviceRecognitionVerdict` (plus `deviceAttributes.sdkVersion` if enforcing a minimum Android OS version).

### Binding to Short-Lived `#362` Ingest Tokens

- **Token lifetime (`max_token_ttl`):** Keep `ingest_policy.max_token_ttl <= 15m` (Observe's default in `docs/ingest-auth.md:46,232` and `server/internal/config/ingest_policy.go:42`; hard upper cap is `24h`), with `clock_skew: 30s` (hard cap `5m`, and must satisfy `clock_skew <= max_token_ttl`). Use `10m–15m` `exp` for attested tokens and `2m–5m` for fallback tokens.
- **Claims hygiene:** Emit **only** the strict `#362` claim set (`iss`, `aud`, `sub`, `project_id`, `iat`, `exp`, optional `nbf`, optional `sid`, optional `scopes`) and header (`alg: "EdDSA"`, `typ: "observe-ingest+jwt"`, `kid`) so `decodeStrictIngestTokenJSON` (`DisallowUnknownFields()`, `server/internal/server/ingest_auth.go:500`) accepts every token cleanly.
- **Refresh cadence & endpoint routing:** Because tiered policies can route a client to different Observe projects (for example, `"10"` when attested vs. `"11"` on fallback), the issuer should return the minted token's target `project_id` alongside the token so the client posts to the matching `/api/{project_id}/envelope/` route (posting a fallback token signed by `auth.example.com/unattested` to `/api/10/envelope/` returns `401 untrusted_issuer`). Clients should refresh proactively before `exp` (for example, via a `30s` refresh leeway as planned for Go SDK `#364`, or equivalent mobile SDK refresh callbacks). On Observe `401`, perform at most one fresh challenge + re-mint attempt before backing off (updating the target `project_id` if the issuer routed to fallback); on Observe `403` (`project_mismatch` or `scopes` refusal), do not retry in a tight loop.

---

## 5. Privacy, Operational Cost & Outage Behavior

### 5.1 Privacy & Data Minimization

Attestation evidence contains sensitive device, certificate, and platform-account artifacts that **must stop at the issuer boundary**:

- **Never propagate into Observe JWS claims, envelopes, logs, or metrics:**
  - Hardware identifiers, IDFA/IDFV, Android ID, SSAID, IMEI, MAC addresses, or device serial numbers;
  - Raw App Attest CBOR objects, `x5c` leaf/intermediate certificates, or device public keys;
  - Raw Google Play Integrity tokens or `accountDetails` (`appLicensingVerdict`, user licensing/billing status).
- **Pseudonymous Observe claims:** Keep `sub` and `sid` opaque, pseudonymous, bounded strings (`1..256` bytes, no leading/trailing whitespace or control characters per `server/internal/server/ingest_auth.go:396-407`). Rotate or scope `sid` per session so it cannot act as a permanent cross-session hardware tracker.
- **Observe IP & secret hygiene:** Keep `strip_ip: true` on every public and signed Observe project (`docs/public-ingress.md:34`). Observe already suppresses raw `Authorization` headers and JWS tokens from responses and logs (`docs/ingest-auth.md:133`, `server/internal/server/ingest_auth.go:656-665`); apply the same redaction rule at the issuer for challenge nonces, raw attestation payloads, and minted tokens.
- **Minimal issuer retention:** Immediately delete consumed/expired challenge nonces. Retain only `(subject, key_id, public_key, sign_count, app_id, last_seen_at)` for active App Attest keys (discarding raw `x5c` certificates after verification) and prune inactive keys after a bounded TTL (for example, 30–90 days).

### 5.2 Operational Cost & Complexity

| Cost / Complexity Factor | Apple App Attest | Google Play Integrity | Portable Fallback |
| --- | --- | --- | --- |
| **Per-request vendor fees / quotas** | $0 per-call RPC fee; offline assertion verification scales on issuer CPU alone. | Free default daily quota (~10k/day); production scale requires Play Console quota increase approval and ongoing quota alerting. | $0 vendor attestation fees (optional Turnstile/WAF costs if adopted). |
| **Issuer state & storage** | Moderate: durable key registry (`subject`, `key_id`, P-256 pubkey, atomic `sign_count`) + short-lived nonce store. | Low-to-moderate: short-lived nonce store + optional session-key table if amortizing RPCs. | Low: existing user/session store only. |
| **Setup & ongoing maintenance** | Apple Developer account, CBOR/`x5c` verifier, Apple App Attest Root CA pin updates, prod vs. dev AAGUID handling. | Play Console linking, GCP project + service account key/workload-identity rotation, verdict taxonomy & Play Services SDK tracking. | No platform-vendor coupling; requires periodic rate-limit/WAF tuning. |

### 5.3 Outage & Degradation Behavior

Platform attestation services and local device keystores can fail independently of Observe:

- **Apple App Attest outage:** Because assertions verify offline once registered, **existing attested installs continue renewing `#362` tokens without interruption**. Only *brand-new installs or newly rotated device keys* calling `attestKey` fail until Apple recovers.
- **Google Play Integrity outage (or Play Services failure on device):** Blocks fresh integrity token issuance and `decodeIntegrityToken` verification immediately. If the issuer uses bounded Android Keystore session-key amortization, active sessions survive until their re-attestation deadline; otherwise every Android refresh hits `Unavailable`.
- **Policy-driven degradation:**
  - **Under Opt-in / Tiered Policy:** The issuer may degrade `Unavailable` requests onto the **separate unattested tier** (`auth.example.com/unattested`, fallback `project_id`, shorter `exp`, narrower `scopes`), bounded by an explicit **fallback circuit-breaker / capacity ceiling** and a dedicated outage metric/alert. Because fallback routes to a separate project with its own `ingress_limits`, `rate_limits`, `queue_budget`, and `storage_quota`, an upstream outage (or an attacker intentionally inducing synthetic attestation failures on their own device) **cannot** exhaust attested project budgets.
  - **Under Required Policy:** **Fail closed.** The issuer refuses to mint any Observe ingest token and returns `503 Service Unavailable` with `Retry-After` on transient upstream outages (or `403 Forbidden` on permanent device/platform inability). Client SDKs buffer or drop telemetry locally within their bounded queues until attestation recovers.

---

## 6. Policy Decision Matrix (No Silent Downgrade)

> **Fail-Closed Invariants (Non-Negotiable):**
> 1. **Required policies MUST NEVER silently downgrade** on `Unavailable`, `Unsupported`, `Expired / Stale / Replayed`, or `Mismatched` evidence. The issuer MUST mint **zero** Observe ingest tokens, MUST NOT route to a fallback issuer or project, and Observe's `ingest_policy.mode: signed` independently enforces **zero** Sentry DSN fallback (`401 Unauthorized`).
> 2. **Opt-in / Tiered policies MUST NEVER disguise fallback traffic as attested**, and **MUST NEVER downgrade active replay or mismatch failures** (`Expired / Stale / Replayed` or `Mismatched`) into unattested token issuance. Only explicitly configured `Unsupported` environments and circuit-breaker-bounded `Unavailable` outages may route to the separate lower-trust fallback tier.

Every evidence state below defines the **HTTP / issuer outcome**, **Observe token / project / scope routing**, **quota tier**, and **audit / alert signal** for both policy modes. In every minted JWS, `project_id` MUST equal the target project's canonical `projects[].id` (matching the illustrative config in [Section 2](#2-architectural-boundary-issuer-boundary-vs-observe-ingest-server): `"10"` for `slug: mobile-attested`, `"11"` for `slug: mobile-fallback`), never the project `slug` (`docs/ingest-auth.md:113`, `server/internal/server/ingest_auth.go:449-451`):

| Evidence State | Opt-in / Tiered Policy | Required Policy (Fail-Closed — No Silent Downgrade) |
| --- | --- | --- |
| **1. `Valid`**<br>*(Fresh bound challenge consumed; valid App Attest assertion/attestation or Play Integrity verdict meeting policy; app ID, signing cert, and monotonic counter match)* | **HTTP:** `200 OK` (mint token).<br>**Routing:** `iss: auth.example.com/attested`, attested canonical `project_id` (e.g. `"10"` for `slug: mobile-attested`), full configured `scopes` (or omitted), `exp` `10m–15m` (`<= max_token_ttl`).<br>**Quota tier:** Attested project budgets (`ingress_limits`, `rate_limits`, `queue_budget`, `storage_quota`).<br>**Audit / Alert:** Increment `issuer.attestation.mint{outcome="valid", tier="attested", platform=...}`; no alert. | **HTTP:** `200 OK` (mint token).<br>**Routing:** `iss: auth.example.com/attested`, attested canonical `project_id` (e.g. `"10"` for `slug: mobile-attested`), full configured `scopes` (or omitted), `exp` `10m–15m` (`<= max_token_ttl`).<br>**Quota tier:** Attested project budgets.<br>**Audit / Alert:** Increment `issuer.attestation.mint{outcome="valid", tier="attested", platform=...}`; no alert. |
| **2. `Unavailable`**<br>*(Upstream Apple/Google outage, RPC timeout, Play Integrity quota exhaustion, or transient device keystore failure)* | **HTTP:** `200 OK` with explicit fallback token while fallback circuit breaker has headroom; `503 Service Unavailable` + `Retry-After` if fallback cap is saturated.<br>**Routing:** `iss: auth.example.com/unattested`, separate fallback canonical `project_id` (e.g. `"11"` for `slug: mobile-fallback`), narrowed `scopes` (e.g. `["event", "session", "client_report"]`), shorter `exp` (`2m–5m`). Never routed to attested `iss`/`project_id`.<br>**Quota tier:** Strict fallback project budgets (isolated from attested project).<br>**Audit / Alert:** Increment `issuer.attestation.degraded{reason="unavailable", platform=...}`; page/warn on sustained rate above baseline or upstream RPC error spike. | **HTTP:** `503 Service Unavailable` + `Retry-After` (transient upstream/quota outage) or `403 Forbidden` (non-retryable device hardware failure).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`; zero Observe DSN fallback.<br>**Quota tier:** None (refused at issuer before Observe).<br>**Audit / Alert:** Increment `issuer.attestation.refused{policy="required", reason="unavailable", platform=...}`; **high-severity alert** on upstream outage so operators know telemetry is halted by design. |
| **3. `Unsupported`**<br>*(Web browser, Linux/Windows desktop, CLI, unsigned/dev/emulator build, or Android without Play Services)* | **HTTP:** `200 OK` (mint explicit fallback token after standard `#362` user/session auth + optional issuer-side friction).<br>**Routing:** `iss: auth.example.com/unattested`, separate fallback canonical `project_id` (e.g. `"11"` for `slug: mobile-fallback`, or the canonical ID of a dedicated fallback project such as `desktop-fallback`), narrowed `scopes` (e.g. `["event", "session", "client_report"]`), shorter `exp` (`2m–5m`). Never disguised as attested.<br>**Quota tier:** Strict fallback project budgets (plus optional edge/issuer friction).<br>**Audit / Alert:** Increment `issuer.attestation.mint{outcome="unsupported_fallback", tier="unattested", platform=...}`; alert only on unexpected fallback share surge (possible spoofing of mobile traffic as unsupported). | **HTTP:** `403 Forbidden` (static policy error; non-retryable).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`; zero Observe DSN fallback.<br>**Quota tier:** None (refused at issuer before Observe).<br>**Audit / Alert:** Increment `issuer.attestation.refused{policy="required", reason="unsupported", platform=...}`; warn if spike indicates misconfigured client release or unauthorized non-mobile client targeting a required project. |
| **4. `Expired / Stale / Replayed`**<br>*(Expired challenge nonce, already-consumed nonce replay, stale Play Integrity `timestampMillis`, or non-monotonic App Attest `signCount <= storedCount`)* | **HTTP:** `401 Unauthorized` (static error prompting client to request a fresh challenge and retry at most once; **never** silently downgrade to unattested).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`.<br>**Quota tier:** None (refused at issuer; rate-limit repeated failures per `sub`/source).<br>**Audit / Alert:** Increment `issuer.attestation.refused{reason="expired_or_replayed", subreason=nonce_expired\|nonce_replayed\|counter_replay\|stale_timestamp}`; alert on `nonce_replayed` or `counter_replay` spikes (active replay attack or broken client concurrency). | **HTTP:** `401 Unauthorized` (static error; **never** silently downgrade).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`; zero Observe DSN fallback.<br>**Quota tier:** None (refused at issuer; rate-limit repeated failures per `sub`/source).<br>**Audit / Alert:** Increment `issuer.attestation.refused{policy="required", reason="expired_or_replayed", subreason=...}`; alert on replay spikes (`nonce_replayed`, `counter_replay`) and consider revoking the affected `key_id` or escalating `sub` review. |
| **5. `Mismatched`**<br>*(Wrong app ID / `rpIdHash` / package name, wrong release signing cert digest, `appattestdevelop` AAGUID in prod, challenge/hash mismatch, unknown `key_id`, invalid signature or `x5c` chain, or failed Play Integrity `appRecognitionVerdict` / `deviceRecognitionVerdict`)* | **HTTP:** `403 Forbidden` (hard refusal; **never** silently downgrade tampered or mismatched evidence to unattested).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`.<br>**Quota tier:** None (refused at issuer; apply strict per-`sub` lockout/cooldown on repeated mismatches).<br>**Audit / Alert:** Increment `issuer.attestation.refused{reason="mismatched", subreason=app_id\|cert_digest\|aaguid\|signature\|verdict\|nonce_binding}`; **security alert** on sustained spikes (tampered/repackaged binary or spoofed client) and record bounded metadata (`sub`, `app_id`, `subreason`—never raw tokens or hardware IDs). | **HTTP:** `403 Forbidden` (hard refusal; **never** silently downgrade).<br>**Routing:** **No token minted**; no fallback `iss`/`project_id`; zero Observe DSN fallback.<br>**Quota tier:** None (refused at issuer; apply strict per-`sub` lockout/cooldown on repeated mismatches).<br>**Audit / Alert:** Increment `issuer.attestation.refused{policy="required", reason="mismatched", subreason=...}`; **high-severity security alert** on sustained spikes; flag `sub` for issuer revocation (and future Observe `#365` verified sender block once shipped). |

---

## 7. Recommendation & Follow-Up Integration Plan

### 7.1 Decision (Go / No-Go)

1. **GO — Adopt optional issuer-boundary application attestation in v1 with zero Observe runtime or wire changes:**
   - Operators who need stronger guarantees against scripted/replayed mobile telemetry should implement Apple App Attest and/or Google Play Integrity verification in their **external token issuer**, mapping outcomes strictly via the [Section 6 Decision Matrix](#6-policy-decision-matrix-no-silent-downgrade) onto Observe's existing `#362`/`#357`/`#358`/`#359` primitives: separate Observe projects (`id: "10"` / `mobile-attested` vs. `id: "11"` / `mobile-fallback`), distinct Ed25519 issuer IDs (`auth.example.com/attested` vs. `auth.example.com/unattested`), tighter `max_token_ttl`/`exp`, and narrowed `scopes`.
   - Zero changes to `observe-server` or `sdk/go` are required to deploy this architecture today.
2. **NO-GO (Permanent) — Do not verify Apple App Attest or Google Play Integrity inside `observe-server`:**
   - Keeps Observe's ingest hot path offline, stateless, `CGO_ENABLED=0` minimal-dependency, and decoupled from Apple/Google outages and developer credentials.
3. **DEFER — Do not extend the `#362` JWS claim schema yet:**
   - Keep `ingestTokenClaims` (`server/internal/server/ingest_auth.go:307-317`) and `decodeStrictIngestTokenJSON` (`DisallowUnknownFields()`, line `500`) unchanged in v1.

### 7.2 Concrete Triggers for a Future Observe Wire Extension

Revisit adding an optional bounded attestation claim (for example, an optional closed-enum field in `ingestTokenClaims` and `VerifiedIngestIdentity`) **only** if one or more of the following concrete operational triggers occur:

1. **Single-project consolidation requirement with Observe-side branching:** Operators have a hard product requirement to keep attested and unattested clients in the **same** Observe project (for unified issue grouping, release health, and queries) **and** require `observe-server` itself to apply differentiated per-subject quotas (`#363`), quarantine/sampling (`#366`), or query-time trust filtering by attestation tier in a way that cannot be expressed cleanly via `VerifiedIngestIdentity.Issuer` alone.
2. **Issuer-ID cardinality explosion:** Encoding combinations of identity provider, environment, and attestation level into distinct `iss` strings creates unmanageable key-rotation overhead across `projects[].ingest_policy.issuers[]` in `observe.yaml`.

If a trigger is met, the follow-up wire-extension issue MUST enforce:
- a small closed enum (never raw evidence blobs, certificates, or hardware identifiers),
- staged rollout (`observe-server` updated to accept the optional claim **before** issuers emit it, because `DisallowUnknownFields()` rejects unknown claims with `401`),
- preservation of the `4096`-byte bearer token ceiling and zero-PII redaction contract, and
- an active Observe-side consumer (no inert claims).

### 7.3 Follow-Up Integration Plan

#### External Issuer & Client Work (Outside Observe Repository)

1. **Challenge & nonce service:** Implement CSPRNG single-use challenges (`>= 128` bits, TTL `<= 60–120s`), bound to `(subject, app_id/bundle_id, key_id)`, with atomic single-use consumption.
2. **Apple App Attest verifier:** Pin Apple App Attest Root CA, implement CBOR/`x5c` registration verification (`rpIdHash`, production `aaguid`, `signCount == 0`, nonce OID) and offline assertion verification with atomic monotonic `signCount` persistence.
3. **Google Play Integrity verifier:** Configure Google Play Console + GCP service account for Standard requests (`decodeIntegrityToken`), enforce `timestampMillis` freshness, `requestPackageName`, release `certificateSha256Digest`, and `deviceRecognitionVerdict`, and set up daily quota monitoring (plus optional bounded Android Keystore session-key amortization if concurrent device counts exceed Play Integrity quotas).
4. **Tiered Observe project & key provisioning:** Provision distinct Ed25519 signing key pairs for `auth.example.com/attested` and `auth.example.com/unattested`, configure separate attested and fallback Observe projects with calibrated `ingress_limits`, `rate_limits`, `queue_budget`, `storage_quota`, and `max_token_ttl`, and wire alerts for `issuer.attestation.degraded` and `issuer.attestation.refused`.
5. **Client refresh integration:** Integrate platform attestation calls into mobile client token-refresh hooks so short-lived (`<= 15m`) `#362` tokens renew seamlessly with bounded retry on `401` and no tight retry loops on `403`.

#### Observe Ecosystem Alignment (Tracked Under Epic `#356`)

These Observe capabilities compose cleanly with issuer-boundary attestation without adding attestation verification to `observe-server`:

- **`#360` (Per-project rejection & saturation metrics — supported on `main`):** Gives operators separate visibility into rejection rates and saturation for `mobile-attested` (`id: "10"`) vs. `mobile-fallback` (`id: "11"`).
- **`#364` (Go SDK refreshable `CredentialProvider` — planned):** Enables Go-based clients (and serves as the reference refresh/redaction pattern for mobile SDKs) to refresh short-lived `#362` tokens proactively before `exp`.
- **`#363` (Per-subject / per-session quotas — planned):** Consumes `VerifiedIngestIdentity` (`ProjectID`, `Issuer`, `Subject`, `SessionID`) to contain noisy or compromised accounts within both attested and fallback projects.
- **`#365` (Project pause & verified sender blocking — planned):** Lets operators quickly block an abusive verified `(iss, sub)` or pause a flooded fallback project without restarting `observe-server` or impacting attested projects.
- **`#366` (Anomaly detection & suspect data quarantine — planned):** Mitigates the fundamental residual limit of attestation—detecting and isolating fabricated or anomalous measurements even when submitted by a genuinely attested client.
