# Ingest Authentication Policies & Wire Contract

Observe supports three explicit per-project ingest policies (`projects[].ingest_policy.mode`):

| Mode | Authentication | Intended clients | DSN fallback |
| --- | --- | --- | --- |
| `public` (default when omitted) | Shared Sentry DSN public key (`X-Sentry-Auth`, `?sentry_key=`, or envelope header `dsn`) | Anonymous browsers, legacy Sentry SDKs | N/A (DSN is primary) |
| `signed` | Short-lived Ed25519 compact JWS (`Authorization: Bearer <token>`) | Authenticated game/mobile/desktop clients with an external auth backend | Never (`401`) |
| `private` | Confidential service bearer key (`Authorization: Bearer <key>`) | Trusted backend services on a private network | Never (`401`) |

When `projects[].ingest_policy` is omitted, Observe preserves legacy `public` DSN authentication unchanged.

---

## Configuration (`observe.yaml`)

- `public_keys` / `public_keys_env` remain required for `public` (and unconfigured) projects, and are optional for `signed` and `private` projects.
- Configuration validation fails closed on unknown modes, conflicting cross-mode settings, missing issuers/keys, invalid Ed25519 public keys, duplicate issuer IDs or `kid`s, `clock_skew > 5m`, `clock_skew > max_token_ttl`, unresolved environment variables, or any `private_keys` value equal to `server.query_token`, `server.admin_token`, `projects[].public_keys`, or `projects[].upload_keys`.

<!-- example-ingest-policy:start -->
```yaml
server:
  ingest_addr: ":8080"
  query_addr: "127.0.0.1:8081"
  query_token_env: OBSERVE_QUERY_TOKEN

storage:
  data_dir: /var/lib/observe

projects:
  - id: "1"
    slug: game-server
    strip_ip: true
    ingest_policy:
      mode: private
      private_keys_env: [OBSERVE_PRIVATE_INGEST_KEY_GAME_SERVER]

  - id: "2"
    slug: game-client
    strip_ip: true
    allowed_origins:
      - "https://play.example.com"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: 15m
      clock_skew: 30s
      issuers:
        - id: auth.example.com
          keys:
            - kid: 2026-q3
              public_key_env: OBSERVE_ISSUER_KEY_2026_Q3
            - kid: 2026-q4
              public_key_env: OBSERVE_ISSUER_KEY_2026_Q4

  - id: "3"
    slug: web-app
    public_keys_env: [OBSERVE_KEY_WEB_APP]
    strip_ip: true
```
<!-- example-ingest-policy:end -->

### Ed25519 public key formats

Each key entry under `issuers[].keys[]` must specify **exactly one** of `public_key`, `public_key_env`, or `public_key_file` (maximum file size `64 KiB`). Supported key encodings:

- PKIX PEM (`-----BEGIN PUBLIC KEY-----` containing an Ed25519 SubjectPublicKeyInfo)
- Raw 32-byte Ed25519 public key encoded as unpadded/padded base64url, standard base64, or 64-character hex

---

## Wire Contract

This wire contract is authoritative for `observe-server`, Go SDK credential refresh, per-sender quotas, verified sender blocking, and attestation extensions. For optional application attestation at the external token issuer boundary (Apple App Attest, Google Play Integrity, and portable fallback using this contract unchanged in v1 — not a built-in `observe-server` verifier), see [`docs/application-attestation-adr.md`](application-attestation-adr.md).

### HTTP transport & CORS

- Endpoint: `POST /api/{project_id}/envelope/` (and `/api/{project_id}/envelope`)
- Header (for `signed` and `private` modes):
  ```http
  Authorization: Bearer <token>
  ```
- Multiple `Authorization` headers are treated as ambiguous and refused with `401 Unauthorized`.
- Standard Sentry DSN credentials (`X-Sentry-Auth`, `?sentry_key=`, envelope header `dsn`) **never** grant access in `signed` or `private` mode (zero DSN fallback). When a valid `Authorization: Bearer` credential is present, co-located Sentry DSN headers are ignored for auth so standard Sentry/Observe envelope transports continue to work.
- CORS preflight (`OPTIONS /api/{project_id}/envelope[/]`) returns:
  ```http
  Access-Control-Allow-Headers: Content-Type, X-Sentry-Auth, Authorization
  ```
- `signed` and `private` authentication runs **before** reading, reserving, decompressing, or decoding the request body.

### Signed token format (RFC 7515 Compact JWS, EdDSA)

- Encoding: `<base64url(header)>.<base64url(payload)>.<base64url(signature)>` using strict unpadded `base64.RawURLEncoding`.
- Maximum wire token length: `4096` bytes.
- Duplicate JSON keys and unknown fields in header or payload are rejected (`401`).

#### Protected header

| Field | Type | Requirement |
| --- | --- | --- |
| `alg` | string | Required; must equal `"EdDSA"` |
| `typ` | string | Required; must equal `"observe-ingest+jwt"` |
| `kid` | string | Required; non-empty (`<= 128` bytes, no whitespace/control chars) matching an active key on the issuer |
| `crit` | array | Optional; if present and non-empty, rejected (`401`) |

#### Payload claims

| Claim | Type | Requirement |
| --- | --- | --- |
| `iss` | string | Required; exact match to a configured `ingest_policy.issuers[].id` on the target project |
| `aud` | string or `[]string` | Required; must contain `ingest_policy.audience` |
| `sub` | string | Required; sender identity (`1..256` bytes, no leading/trailing whitespace or control chars) |
| `project_id` | string | Required; must equal the target project's canonical `project.id` (mismatch returns `403`) |
| `iat` | integer (Unix seconds) | Required; must satisfy `iat <= now + clock_skew` |
| `exp` | integer (Unix seconds) | Required; must satisfy `exp > iat`, `(exp - iat) <= max_token_ttl`, and `now <= exp + clock_skew` |
| `nbf` | integer (Unix seconds) | Optional; when present, must satisfy `exp > nbf`, `(exp - nbf) <= max_token_ttl`, and `now >= nbf - clock_skew` |
| `sid` | string | Optional; session identifier (`1..256` bytes, no leading/trailing whitespace or control chars when present) |
| `scopes` | `[]string` | Optional; narrows allowed canonical envelope categories (`trace_metric`, `log`, `event`, `attachment`, `feedback`, `transaction`, `session`, `client_report`). Omitted leaves categories unrestricted by the token; explicit `[]` denies all envelopes (`403`); unknown/empty entries fail with `403`. |

#### Signature verification

The Ed25519 signature (`64` bytes) is verified with `ed25519.Verify` over the exact ASCII bytes `<base64url(header)>.<base64url(payload)>` using the configured public key for `(claims.iss, header.kid)` **before** enforcing `project_id` or `scopes` authorization checks.

### HTTP status codes & rejection reasons

| Condition | Status | Headers | Rejection reason |
| --- | --- | --- | --- |
| Missing, malformed, ambiguous (multiple `Authorization` headers), oversized, expired, pre-`nbf`, future-`iat`, over-`max_token_ttl`, wrong `alg`/`typ`/`aud`, non-empty `crit`, unknown `iss`/`kid`, invalid signature, or wrong private key | `401 Unauthorized` | `WWW-Authenticate: Bearer` | `unauthorized` |
| Valid signed token with wrong `project_id` or disallowed/invalid `scopes` | `403 Forbidden` | — | `ingest_policy_forbidden` |

### Secret redaction

Observe never writes raw `Authorization` headers, compact JWS tokens, signatures, private keys, or DSN keys into HTTP error responses or server logs. Error responses use static messages and debug logs record only bounded metadata (`project_id`, `policy_mode`, `reason`, `status`).

---

## Go Issuer Example (stdlib-only)

Your authentication backend mints short-lived tokens for authenticated clients using Go's standard library (`crypto/ed25519`, `encoding/base64`, `encoding/json`):

```go
package issuer

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

type IngestClaims struct {
	Issuer    string    `json:"iss"`
	Audience  string    `json:"aud"`
	Subject   string    `json:"sub"`
	ProjectID string    `json:"project_id"`
	SessionID string    `json:"sid,omitempty"`
	IssuedAt  int64     `json:"iat"`
	NotBefore int64     `json:"nbf,omitempty"`
	ExpiresAt int64     `json:"exp"`
	// Scopes uses *[]string so nil omits the claim (unrestricted by token)
	// while a pointer to an empty slice serializes as "scopes":[] (deny-all).
	Scopes *[]string `json:"scopes,omitempty"`
}

func MintIngestToken(
	signingKey ed25519.PrivateKey,
	keyID string,
	claims IngestClaims,
) (string, error) {
	headerBytes, err := json.Marshal(map[string]string{
		"alg": "EdDSA",
		"typ": "observe-ingest+jwt",
		"kid": keyID,
	})
	if err != nil {
		return "", fmt.Errorf("marshal header: %w", err)
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal claims: %w", err)
	}

	headerPart := base64.RawURLEncoding.EncodeToString(headerBytes)
	payloadPart := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := headerPart + "." + payloadPart
	signature := ed25519.Sign(signingKey, []byte(signingInput))
	signaturePart := base64.RawURLEncoding.EncodeToString(signature)
	return signingInput + "." + signaturePart, nil
}

// Example usage:
//   now := time.Now().UTC()
//   scopes := []string{"trace_metric", "log", "feedback"}
//   token, err := MintIngestToken(privateKey, "2026-q4", IngestClaims{
//       Issuer:    "auth.example.com",
//       Audience:  "observe-ingest",
//       Subject:   userID,
//       ProjectID: "2",
//       SessionID: sessionID,
//       IssuedAt:  now.Unix(),
//       ExpiresAt: now.Add(10 * time.Minute).Unix(),
//       Scopes:    &scopes,
//   })
```

---

## Key Rotation

1. Generate a new Ed25519 key pair with a new unique `kid` (e.g., `2026-q4`).
2. Add the new public key under `projects[].ingest_policy.issuers[].keys[]` alongside the existing key (`2026-q3`) and reload/restart `observe-server`.
3. Switch your issuer to sign newly minted tokens with `2026-q4`.
4. Wait at least `max_token_ttl + 2 * clock_skew` (accounting for both future-issuance skew and expiration skew) for in-flight `2026-q3` tokens to expire.
5. Remove `2026-q3` from `observe.yaml` and reload/restart `observe-server`. Any remaining token referencing `2026-q3` is immediately refused with `401`.

---

## Private Mode Network Requirements

`mode: private` authenticates confidential server-to-server telemetry with static bearer keys (`private_keys` / `private_keys_env`).

- **Never embed a private key in public client binaries, mobile apps, or browser bundles.**
- **Keep private ingest traffic on a private network** (loopback, VPC/private subnet, WireGuard/Tailscale, or TLS/mTLS behind a reverse proxy). If `server.ingest_addr` is internet-reachable for `public`/`signed` projects, isolate `private` projects behind TLS and a dedicated private listener or reverse-proxy ACL.
- **Keep credentials strictly distinct**: Observe rejects startup if any private ingest key matches `server.query_token`, `server.admin_token`, any `projects[].public_keys`, or any `projects[].upload_keys`.
- **Rotate private keys without downtime** by listing both the old and new keys in `private_keys_env`, rolling services to the new key, then removing the old key.

---

## Operational Limits & Rollout

- **Defaults & caps**: `max_token_ttl` defaults to `15m` (maximum `24h`); `clock_skew` defaults to `30s` (maximum `5m`, and must not exceed `max_token_ttl`); bearer token wire size is capped at `4096` bytes.
- **Safe rollout from `public` to `signed` or `private`**:
  1. Deploy clients capable of sending `Authorization: Bearer <credential>` (Observe ignores `Authorization` on `public` projects while DSN auth is still active).
  2. Keep legacy `public_keys` temporarily in `observe.yaml` if you want one-line rollback, then add `ingest_policy: { mode: signed, ... }` (or `mode: private`). Observe stops accepting DSN credentials for that project immediately on restart.
  3. Monitor `unauthorized` and `ingest_policy_forbidden` rejection counters.
  4. Once verified, remove unused `public_keys` / `public_keys_env` from the `signed` or `private` project.

---

## Related Documentation

- [`docs/public-ingress.md`](public-ingress.md) — public ingress topologies, DDoS/origin protection, budget sizing, and incident shedding runbooks.
- [`docs/application-attestation-adr.md`](application-attestation-adr.md) — ADR evaluating optional external issuer-boundary application attestation (Apple App Attest, Google Play Integrity, portable fallback, and fail-closed decision matrix). Attestation verification is an external issuer pattern using this supported `#362` contract unchanged in v1; any future Observe wire-claim extension remains a deferred proposal.
