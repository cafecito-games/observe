# Protected Public Ingress and Trusted Telemetry Separation

Public telemetry spans browsers, mobile apps, desktop clients, IoT devices, and backend services
with fundamentally different trust guarantees. A shared Sentry DSN shipped inside a web bundle,
mobile app, or desktop binary is **public by definition**: it routes envelopes to a project, not
authenticates a trustworthy sender. Even after signed sender credentials (`#362`) are introduced,
**authentication identifies a sender, never the truthfulness of a client's reported measurements**—a
compromised or modified client can still submit fabricated values.

`server/configs/example.yaml` (`lines 68–72`) notes that reverse proxies fronting `:8080` should
mirror Observe's request-body timeout, body size limit, and connection cap. This guide provides the
complete deployment architecture, routing matrix, budget sizing formulas, validated anonymous
configuration, and incident runbook so operators can:

- protect origin access behind upstream DDoS and HTTP edge controls,
- keep Query, Admin, live tail WebSockets, CI debug-file publication, and trusted service ingestion
  private,
- isolate authoritative server and host telemetry from untrusted public workloads, and
- run an **anonymous** public telemetry deployment today while clearly distinguishing supported
  controls from planned Epic `#356` enhancements.

---

## Supported today vs. planned controls (Epic `#356`)

Do not assume a proposed control is enforced until it has shipped. The table below distinguishes
what `observe-server` enforces on `main` today from planned Epic `#356` controls.

| Capability | Status | Today on `main` | Planned (`#356`) |
| --- | --- | --- | --- |
| Split Ingest (`:8080`) and Query (`:8081`) listeners | **Supported** | Separate `http.Server` instances; bind `query_addr` to loopback or a private mesh. | — |
| Query, Admin, and CI upload token separation | **Supported** | Distinct `query_token_env`, `admin_token_env`, and per-project `upload_keys_env` (config loader rejects reuse). | — |
| Browser CORS preflight & Loki tail WebSocket origin checks | **Supported** | `projects[].allowed_origins` on Ingest; `server.query_tail_origin_patterns` (empty = same-host only) on Query. | — |
| IP scrubbing (`strip_ip: true`) | **Supported** | Enabled by default; recursively strips `user.ip_address`, `REMOTE_ADDR`, and forwarding headers from decoded payloads; ingest never logs client IPs. | — |
| Connection cap & slow-body deadline | **Supported** | `max_ingest_connections` (512), `max_request_body_duration` (60s), `ReadHeaderTimeout` (10s), `IdleTimeout` (60s). | — |
| Wire/decompressed size & zip-bomb caps | **Supported** | `max_envelope_bytes`, `max_attachment_bytes`, `max_attachments_total_bytes`, plus `Content-Length` pre-check and streaming cap. | — |
| Envelope shape & JSON decode memory caps | **Supported** | `max_envelope_items`, `max_envelope_records`, `max_envelope_json_nodes`, `max_envelope_json_object_members`, `max_envelope_json_array_elements`, `max_envelope_json_depth`. | — |
| In-flight & writer-queue byte budgets | **Supported** | `max_inflight_bytes` (global), `max_project_inflight_bytes` (per project), `storage.max_queued_bytes` (shared writer queue). | Per-project queue budgets (`projects[].queue_budget`) and retained storage quotas (`projects[].storage_quota`) (`#359`). |
| Per-project decoded rate limits | **Supported** | `projects[].rate_limits` (`metrics_per_sec`, `logs_per_sec`, `events_per_min`, `bytes_per_sec`, `items_per_sec`), evaluated **after** body read, decompression, and decode. | Pre-decode instance, project, and per-source request/wire-byte budgets (`server.ingest_ingress`, `projects[].ingress_limits`) with trusted proxy handling (`#357`). |
| Global disk budget & early pruning | **Supported** | `storage.max_disk_bytes` / `resume_disk_bytes` sheds all ingest globally with `429` and prunes oldest past partitions. | Per-project retained storage quotas (`#359`), keeping the global disk guard authoritative. |
| Per-project metric series cap | **Supported** | `storage.max_series_per_project` (default 50,000); over-cap series are dropped and counted in `dropped_on_backpressure`. | Strict metric name/type/value/tag/series contracts (`projects[].metric_contract`) (`#361`). |
| Self-telemetry & `/v1/stats` / `/metrics` | **Supported** | Reserved `observe` project (`id: "0"`), `GET /v1/stats`, and `GET /metrics` with `observe.ingest.rejections{reason=...}` (reason-only, not per-project). | Bounded per-project rejection and saturation metrics (`observe.ingest.project_rejections`, `rejected_bytes`, utilization gauges) (`#360`). |
| Envelope category allowlists per project | **Planned** | All supported Sentry envelope item types are accepted for every project. | Per-project category restrictions (`projects[].allowed_categories`, `403` atomic refusal) (`#358`). |
| Signed/private ingest policies & short-lived sender tokens | **Supported** (`#362`) / **Planned** (`#363`, `#364`) | Public, signed Ed25519 JWS, and private bearer ingest policies (`projects[].ingest_policy`, see [`docs/ingest-auth.md`](ingest-auth.md)); optional issuer-boundary application attestation is evaluated as an external issuer pattern in [`docs/application-attestation-adr.md`](application-attestation-adr.md) (not a built-in server verifier). | Per-subject/session quotas (`#363`), Go SDK refreshable provider (`#364`). |
| In-server project pause & sender blocks | **Supported** | Per-project `projects[].incident_control` (`paused`, optional RFC3339 `pause_until`/`pause_reason` returning `503` + `Retry-After`/`X-Sentry-Rate-Limits`; expiring verified `blocked_subjects` on `signed` projects returning `403`, before body read, leaving Query reads and sibling projects unaffected). | — |
| Anomaly detection & suspect data quarantine | **Planned** | Not built in; isolate untrusted data in separate projects/instances. | Budgeted anomaly detection and suspect data quarantine (`#366`). |

---

## Trust boundaries and routing matrix

`observe-server` exposes two HTTP listeners: **Ingest** (`server.ingest_addr`, default `:8080`,
plain HTTP) and **Query** (`server.query_addr`, default `127.0.0.1:8081`, optional TLS via
`tls_cert_file`/`tls_key_file`).

Two rules anchor every topology:

1. **Keep authoritative telemetry in separate trusted projects (and separate instances when hard
   isolation is required).** Never share a project ID or DSN key between untrusted public clients
   and backend services or `observe-scout`.
2. **Never expose non-envelope paths on the public edge.** The Ingest listener (`:8080`) mounts
   both Sentry envelope ingestion (`/api/{project_id}/envelope`) **and** CI debug-file publication
   (`/v1/debug-files/{debug_id}/symcache`, `/archive/presign-put`, `/archive/confirm`). On `:8080`,
   debug-file routes accept only `projects[].upload_keys_env` or `server.admin_token_env` (never
   `query_token_env`, returning `501` if neither is configured). Even though they require a bearer
   token, **block `/v1/debug-files/*` and all trusted project IDs at the public telemetry edge**.

Walk through this routing matrix when designing firewalls, reverse-proxy rules, and DNS records:

| Traffic class | Listener & path(s) | Auth & origin mechanism | Required network exposure | Edge proxy rule |
| --- | --- | --- | --- | --- |
| **Public client telemetry** (browsers, mobile, desktop, anonymous apps) | Ingest (`:8080`): `POST` and `OPTIONS` `/api/{public_project_id}/envelope` and `/api/{public_project_id}/envelope/` | Public DSN key (`X-Sentry-Auth`, `?sentry_key=`, or envelope header `dsn`) + `projects[].allowed_origins` for browsers | **Public via protected edge** (CDN/WAF/DDoS proxy + TLS termination) | **Allow only** listed public project IDs and `POST`/`OPTIONS`; deny all other paths and methods (`403`/`404`). |
| **Trusted service & host writes** (game servers, backend APIs, `observe-scout`) | Ingest (`:8080`): `POST /api/{trusted_project_id}/envelope/` | Private/internal project DSN key (kept out of client builds) | **Private network / mesh only** (VPC, WireGuard, Tailscale) or dedicated trusted Observe instance | **Block at public edge** (deny trusted project IDs on the public hostname). |
| **CI debug-file publication** (`observe difs upload`) | Ingest (`:8080`) or Query (`:8081`): `PUT /v1/debug-files/{debug_id}/symcache`, `POST .../archive/presign-put`, `POST .../archive/confirm` | Project-scoped `projects[].upload_keys_env` (recommended) or `admin_token_env` | **Private CI path** (private runner mesh, VPN, or dedicated restricted CI ingress) | **Block `/v1/debug-files/*` at public telemetry edge.** |
| **Operator reads & Grafana** (`observe` CLI/TUI, Grafana Prometheus/Loki, Prometheus scrape) | Query (`:8081`): `GET /v1/*`, `POST /v1/metrics/batch`, `GET /v1/logs/tail` (SSE), `/prom/api/v1/*`, `/loki/api/v1/*`, `GET /metrics` | `server.query_token_env` (or enrolled device token with `query` grant on `/v1/*` + `/v1/logs/tail`) | **Private only** (loopback, Tailscale, WireGuard, or internal VPC; never public Internet) | **Never route to public edge.** |
| **Live tail WebSockets** (Grafana / browser Loki tail) | Query (`:8081`): `GET /loki/api/v1/tail` (WebSocket upgrade) | `server.query_token_env` + `server.query_tail_origin_patterns` (empty = same-host & no-Origin only; never `"*"`) | **Private only** (same listener as Query API) | **Never route to public edge.** |
| **Admin & destructive operations** (alert rule sets, dashboards, device enrollment, telemetry deletes) | Query (`:8081`): `PUT`/`DELETE /v1/alerts/rulesets/*`, dashboard writes, `POST /v1/enroll`, `DELETE /v1/{logs,events,traces,issues/*}` | `server.admin_token_env` (fails closed with `501` if unset) | **Private operator/CI network only** | **Never route to public edge.** |
| **Special Query-listener endpoints** (probes, device claim, GitHub App callbacks) | Query (`:8081`): `GET /v1/healthz`, `GET /v1/readyz`, `POST /v1/enroll/claim`, `GET /v1/integrations/github/*` | Unauthenticated (`enroll/claim` and GitHub callbacks use direct-peer IP rate limiters: 10 req/min, burst 10) | **Private / Tailscale** (or dedicated HTTPS endpoint for iOS enrollment via `advertise_url`) | **Never expose on the public telemetry edge.** |
| **Reserved self-telemetry project** (`id: "0"`, `slug: "observe"`) | Ingest (`:8080`): `/api/0/envelope` or `/api/observe/envelope` | Always refused (`401`) on external ingest; written in-process only | Read via Query (`:8081`) only | **Block at public edge.** |

---

## Choosing a deployment topology

Pick the simplest topology whose isolation guarantees match your blast-radius tolerance. Every
topology below states its explicit assumptions, tradeoffs, and fallback plan.

### Topology A: Separate instances (recommended for production mixed public + trusted workloads)

Run **two independent `observe-server` instances** on separate hosts or separate volumes/containers:

- **`observe-public`**: receives untrusted browser, mobile, desktop, and anonymous client
  telemetry behind an upstream DDoS/WAF edge and reverse proxy. Uses tighter envelope/JSON/rate/disk
  budgets and shorter local retention (for example, 3–7 days + optional S3 archival).
- **`observe-trusted`**: receives authoritative backend service telemetry and `observe-scout` host
  metrics/logs strictly over a private network (VPC/WireGuard/Tailscale), with zero public ingress.

```text
Public clients (browsers / mobile / desktop)
  └─ HTTPS ─▶ Upstream DDoS/WAF Edge ─▶ Tunnel / Allowlisted Origin Proxy
                                            └─ HTTP (path allowlist) ─▶ observe-public (:8080)
                                                                           └─ Query (:8081, private)

Trusted services / game servers / observe-scout
  └─ Private mesh (WireGuard / Tailscale / VPC) ─▶ observe-trusted (:8080)
                                                      └─ Query (:8081, private)
```

**When to split instances (decision criteria):** Choose Topology A whenever any of the following
hold:

1. Authoritative backend alerts or SLOs depend on uninterrupted trusted ingestion during a public
   client traffic spike or DDoS event.
2. Public telemetry disk growth could push `storage.max_disk_bytes` into global shedding (which
   currently sheds **all** projects on the instance).
3. Public clients require shorter retention, tighter envelope/JSON caps, or disabled admin write
   paths compared to trusted server projects.
4. You need hard OS/CPU/SQLite-writer/disk-I/O isolation—which remains valuable even after
   per-project in-process quotas (`#357`, `#359`) ship.

- **Explicit assumptions:**
  - Operators can manage two `observe.yaml` files, two data volumes, and two CLI profiles
    (`observe configure --profile public` and `--profile trusted`) or two Grafana data sources.
  - Cross-instance correlation (linking a client crash to a backend trace) happens by querying both
    instances on `trace_id` or through Grafana panels rather than a single SQLite join.
  - `observe-public` itself is monitored by `observe-trusted` (or an external Prometheus scraping
    `observe-public`'s private `GET /metrics`), so alerts still fire if `observe-public` saturates.
- **Operational tradeoffs:** Higher baseline operational footprint (two processes/volumes/backups)
  and split CLI/Grafana views in exchange for hard fault isolation and independent retention/sizing.
- **Fallback plan:** If `observe-public` is overwhelmed or its volume fills, shed or pause the
  public edge route (`429` with `Retry-After`) or stop `observe-public` entirely; `observe-trusted`
  continues ingesting, querying, and alerting with zero interruption.

### Topology B: Single instance, dual-path ingress (lower overhead, shared blast radius)

Run **one `observe-server` instance** with separate trusted and public projects and two distinct
ingress paths into `:8080`:

- **Public path:** Upstream DDoS/WAF edge → reverse proxy (path-restricted strictly to public
  project IDs) → `observe-server` `:8080`.
- **Private path:** Trusted services and `observe-scout` connect directly to `observe-server`
  `:8080` over loopback, VPC, WireGuard, or Tailscale, bypassing the public edge.
- **Query/Admin path:** Bound to `127.0.0.1:8081` or private interface only.

- **Explicit assumptions:**
  - Public traffic volume is modest and well-bounded by **edge WAF rate limits** before requests
    reach `observe-server` (remember: `projects[].rate_limits` on `main` run *after* decode).
  - You accept that on `main` a severe public spike bypassing edge limits shares one
    `max_ingest_connections` pool, one global `max_inflight_bytes` budget, one
    `storage.max_queued_bytes` writer queue, two ingest worker goroutines, daily SQLite partitions,
    and one global `storage.max_disk_bytes` guard (which sheds **all** projects when tripped).
  - Authoritative metrics stay on dedicated trusted projects with private DSN keys never embedded
    in public clients.
- **Operational tradeoffs:** Single binary, single disk volume, and unified queries across client
  and server projects, at the cost of shared saturation and disk-budget blast radius.
- **Fallback plan:** Immediately trip an edge-proxy kill switch returning `429` for public project
  routes (`/api/{public_project_id}/envelope*`). Because trusted services bypass the public proxy,
  trusted ingestion recovers as soon as the in-flight/writer queues drain (typically seconds). If
  public noise recurs, migrate public projects onto a dedicated `observe-public` instance
  (Topology A).

### Topology C: Anonymous public deployment with current settings

Observe supports anonymous public telemetry today without user accounts, login flows, or IP
retention:

- Set `strip_ip: true` on every public project (this is the default when omitted, but set it
  explicitly in configuration to make the privacy contract auditable).
- Restrict browser projects with explicit `allowed_origins` (never `*`).
- Enforce tight `rate_limits`, envelope/JSON shape limits, and `storage.max_disk_bytes`.
- **Explicit assumptions:**
  - Any client holding the public DSN key can submit syntactically valid telemetry—including forged
    metric values, spoofed versions, or synthetic crashes. Never use public project data for
    billing, security decisions, or authoritative SLO paging.
  - Because `observe-server` neither stores nor rate-limits by client IP on ingest today, per-client
    abuse throttling depends on the upstream edge proxy/WAF until `#357` (per-source pre-decode
    budgets) and `#362`/`#363` (signed short-lived sender credentials and subject quotas) ship.
- **Fallback plan:** When anonymous spam degrades signal quality, tighten edge WAF rules/challenges
  on the public route, lower the project's `rate_limits`, or shed the public project at the edge
  until the abusive wave ends or signed ingest (`#362`) is adopted.

---

## Upstream network & HTTP DDoS protection and restricted origin access

A single Go binary backed by SQLite cannot absorb volumetric L3/L4 floods or massive HTTP L7
botnets on its own: even before application parsing, NIC bandwidth, TCP/TLS handshakes, and
`max_ingest_connections` kernel backlog saturation will starve legitimate traffic.

### 1. Place an upstream DDoS / WAF edge in front of public ingestion

Route the public telemetry hostname (for example, `ingest.example.com`) through an upstream edge
provider capable of absorbing L3/L4 floods and enforcing L7 HTTP rules before traffic reaches your
origin:

- **L3/L4 protection:** SYN flood mitigation, UDP/amplification drop, and anycast absorption at the
  provider edge.
- **L7 HTTP controls:**
  - Allow **only** `POST` and `OPTIONS` to `/api/{public_project_id}/envelope` and
    `/api/{public_project_id}/envelope/` (normalize/reject double slashes and path traversal).
  - Deny every other path—explicitly including `/v1/*`, `/v1/debug-files/*`, `/api/0/*`,
    `/api/observe/*`, and trusted project IDs—with `403` or `404` at the edge.
  - Enforce per-IP and per-ASN request-rate, body-size, and header-size rules at the edge, sized
    for shared NAT (mobile carriers, offices, universities—avoid overly aggressive 1–2 req/min IP
    limits that break shared egress IPs).
  - Require a valid `X-Sentry-Auth` header or `sentry_key` query parameter at the edge if your SDKs
    always send one (note: self-authenticated envelopes carrying the DSN only inside the body
    cannot be checked at the edge without body inspection, and also force `observe-server` to
    decompress the body before authentication—prefer `X-Sentry-Auth` or `?sentry_key=` in clients).

### 2. Restrict direct origin access

An upstream DDoS provider is ineffective if an attacker discovers the origin's public IP and sends
traffic straight to `:8080` or `:443`. Choose one of these origin-restriction patterns:

1. **Outbound-only tunnel (preferred when available):** Run a tunnel daemon (such as Cloudflare
   Tunnel or an equivalent reverse tunnel) on the host connecting outbound to the edge, and bind
   `observe-server` `ingest_addr` to `127.0.0.1:8080` (or a private mesh address for dual-path
   Topology B). The origin exposes **zero** public inbound ports.
2. **Firewall allowlist + origin authentication on a local reverse proxy:** If the origin must
   accept inbound HTTPS from the edge:
   - Restrict host/cloud firewall inbound `:443` strictly to the upstream provider's published
     egress IP CIDRs; block `:8080` and `:8081` from all public interfaces.
   - Terminate TLS at a local reverse proxy (Nginx, Caddy, Envoy, HAProxy) listening on `:443`,
     verify **Authenticated Origin Pulls (mTLS)** or a rotated origin-secret header injected by the
     edge, and proxy valid requests to `observe-server` on `127.0.0.1:8080` (or private IP).
     (`observe-server` itself does **not** verify mTLS client certs or custom edge-secret headers
     on `:8080` today.)
   - Keep the origin IP out of public DNS (`A`/`AAAA`, `MX`, `SPF`, `TXT`) and avoid serving public
     certificates directly from a discoverable origin IP.

- **Explicit assumption:** The edge provider's egress CIDR list is kept automatically updated (or an
  outbound tunnel is used so IP drift cannot lock out or expose the origin).
- **Fallback plan (origin IP leak):** If direct-to-origin traffic bypasses the edge, block all
  non-edge source IPs at the host/cloud firewall immediately; if the volumetric flood still saturates
  the host's NIC, migrate the origin to a fresh IP address or switch to an outbound-only tunnel.

---

## Private Query, Admin, and trusted ingestion

Keep every control-plane and trusted-producer surface off the public Internet:

1. **Bind `query_addr` privately:**
   - Host installs: keep `server.query_addr: "127.0.0.1:8081"` (or a specific WireGuard/Tailscale
     IP such as `"100.x.y.z:8081"`).
   - Container installs: `server/configs/container.yaml` binds `query_addr: ":8081"` inside the
     container; publish it only on loopback (`-p 127.0.0.1:8081:8081`), on a private mesh interface,
     or on an internal Docker network reachable only by Grafana/CLI jump hosts.
2. **Enforce strict token separation:**
   - `server.query_token_env`: read-only queries, `/v1/stats`, `/metrics`, Grafana Prometheus/Loki.
     Never set `query_auth: none` on any listener reachable off loopback.
   - `server.admin_token_env`: alert rule-set writes, dashboard writes, device enrollment/revocation,
     and telemetry `DELETE` endpoints. Omit it completely on public-facing instances that do not
     need remote admin writes (write endpoints then fail closed with `501 Not Implemented`).
   - `projects[].upload_keys_env`: CI-only debug-file symcache publication. Keep distinct from
     query, admin, and DSN public keys (the config loader enforces non-reuse at startup).
3. **Lock down browser WebSockets on Query:** Keep `server.query_tail_origin_patterns: []` unless a
   specific browser origin requires Loki live tail WebSockets; never configure `"*"`.
4. **Keep trusted ingestion on a private path:** Point `observe-scout`, game servers, and backend
   services at a private/mesh endpoint (or `observe-trusted` in Topology A) so public edge outages,
   WAF rules, or DDoS mitigation never block authoritative server telemetry.

- **Explicit assumption:** Private mesh peers (Tailscale/WireGuard/VPC) are authenticated at the
  network layer in addition to Observe's bearer tokens and DSN keys.
- **Fallback plan:** If the private VPN/mesh is degraded during an incident, operators can access
  the Query API over SSH port-forwarding (`ssh -L 8081:127.0.0.1:8081 <host>`) or inspect
  sealed/synced `.db.zst` archives offline with `observe logs query --db <file.db.zst>` without
  ever exposing `:8081` publicly.

---

## Reverse proxy hardening and client identity handling

### TLS termination contract

- **`server.ingest_addr` (`:8080`) speaks plain HTTP only.** `server.tls_cert_file` and
  `server.tls_key_file` configure TLS (minimum TLS 1.2) **only on the Query listener**
  (`server.query_addr`), not on the Ingest listener.
- Therefore, **TLS for public ingestion must be terminated at the upstream edge / reverse proxy**
  (enforce TLS 1.2+ / TLS 1.3 and HSTS on the public hostname). Keep the hop from reverse proxy to
  `observe-server` `:8080` on loopback (`127.0.0.1:8080`) or inside an encrypted private mesh/tunnel.
- For iOS/device enrollment (`observe enroll`), `server.advertise_url` **requires `https://`**;
  leave `server.enrollment_allow_insecure_loopback: false` in production.

### Proxy identity handling and `strip_ip: true` privacy

1. **Current ingest behavior (`main`):**
   - `POST /api/{project_id}/envelope/` does **not** read `X-Forwarded-For`, `Forwarded`,
     `CF-Connecting-IP`, or `r.RemoteAddr` for rate limiting or attribution. All ingest rate limits
     are currently per-project (`projects[].rate_limits`), and `ingest.go` never logs client IPs.
   - When `strip_ip: true` (the default), `protocol.Scrub*` recursively deletes `user.ip_address`
     (including `"{{auto}}"`), `request.env.REMOTE_ADDR`, and IP-bearing headers (`X-Forwarded-For`,
     `X-Real-IP`, `CF-Connecting-IP`, `True-Client-IP`, `Forwarded`, etc.) from decoded telemetry.
2. **Current Query-listener IP-limited endpoints (`main`):**
   - `POST /v1/enroll/claim` and `/v1/integrations/github/*` callbacks enforce an in-process
     per-IP token bucket (`10 req/min`, burst `10`) keyed strictly on `remoteIPFromAddr(r.RemoteAddr)`.
   - They deliberately ignore `X-Forwarded-For` to prevent spoofing. Putting a reverse proxy in
     front of `:8081` collapses all callers into the proxy's single `RemoteAddr` bucket unless the
     proxy enforces per-client limits itself.
3. **Required edge-proxy header hygiene:**
   - At the outermost trusted edge proxy, **strip or overwrite** (never blindly append to)
     client-supplied `X-Forwarded-For` and `Forwarded` headers so spoofed client headers never
     reach origin services or logs. For anonymous deployments, clear both headers before forwarding
     to `:8080` and disable or anonymize client IP logging in reverse-proxy access logs.
   - Enforce **header size limits** (for example, `client_header_buffer_size` and
     `large_client_header_buffers` in Nginx) to reject oversized-header memory/CPU abuse before it
     reaches Observe.
   - Never treat `Origin` or `User-Agent` headers as authentication; browsers enforce CORS
     (`allowed_origins`), but non-browser scripts can spoof or omit `Origin` freely.
4. **Planned behavior (`#357`):**
   - Epic `#356` issue `#357` plans pre-decode per-source budgets with an explicit trusted-proxy
     CIDR list (`server.ingest_ingress.trusted_proxies`), parsing the rightmost untrusted hop in
     `Forwarded`/`X-Forwarded-For` and failing closed to `r.RemoteAddr` for untrusted peers. Until
     `#357` lands, enforce per-source limits at the upstream edge proxy/WAF.

- **Explicit assumption:** Shared NAT egresses (carrier-grade NAT, corporate proxies, gaming cafes)
  aggregate many legitimate clients behind one IP address; edge per-IP thresholds must leave enough
  headroom for bursts from shared NATs.
- **Fallback plan:** If an edge per-IP rule causes false-positive `429`s for mobile/NAT users,
  raise the per-IP burst ceiling and shift enforcement toward per-ASN anomaly rules, body/path
  restrictions, and (once available) signed per-subject quotas (`#362`/`#363`).

### Aligning proxy limits with Observe limits

`server/configs/example.yaml` (`lines 68–72`) notes three limits to mirror at your reverse proxy.
Keep proxy limits **at or below** Observe's limits so hostile traffic is dropped before consuming
Observe goroutines or admission budgets:

| Control | Observe setting (`observe.yaml`) | Default | Public-edge recommendation | Notes & invariants |
| --- | --- | --- | --- | --- |
| **Max body size** | `server.max_envelope_bytes` | `20971520` (20 MiB) | `1048576`–`2097152` (1–2 MiB) for metrics/logs/errors; up to `5242880`–`10485760` if crash minidumps are needed | Set proxy `client_max_body_size` **<=** `max_envelope_bytes`. Observe enforces this on both wire bytes and decompressed bytes (zip-bomb cap). Must be `<= max_project_inflight_bytes` and `<= storage.max_queued_bytes`. |
| **Request body timeout** | `server.max_request_body_duration` | `60s` | `15s`–`30s` on public edge | Set proxy body read timeout **<=** `max_request_body_duration`. Observe also sets `ReadHeaderTimeout: 10s` and `IdleTimeout: 60s`. |
| **Header size limits** | Go `http.Server` default (`1 MiB`) | `1 MiB` | `8 KiB`–`16 KiB` total header buffer at proxy | Envelopes carry only small auth/content headers; tight proxy header caps stop header-flood abuse early. |
| **Concurrent connections** | `server.max_ingest_connections` | `512` | `256`–`512` total; per-IP cap at proxy (e.g. `16`–`32`) | Excess connections stay in the kernel backlog. Keep proxy upstream keepalive pool well below `max_ingest_connections` (e.g. `32`–`64`) so keepalives do not exhaust slots. |
| **In-flight memory budget** | `server.max_inflight_bytes` / `server.max_project_inflight_bytes` | `128 MiB` / `32 MiB` | Public instance: e.g. `64 MiB` global / `16 MiB` per project | Byte reservation claimed *while reading* the body and grown to decompressed size. Must satisfy `max_envelope_bytes <= max_project_inflight_bytes <= max_inflight_bytes`. |
| **Writer queue bytes** | `storage.max_queued_bytes` | `128 MiB` | `64 MiB`–`128 MiB` | Shared across all projects on an instance. Must be `>= max_envelope_bytes`. |
| **Envelope decode shape** | `max_envelope_items`, `max_envelope_records`, `max_envelope_json_nodes`, `max_envelope_json_object_members`, `max_envelope_json_array_elements`, `max_envelope_json_depth` | `1024`, `20000`, `1000000`, `512`, `20000`, `64` | Tighten `max_envelope_json_nodes` (e.g. `200000`) and `max_envelope_records` (e.g. `2000`–`5000`) on public instances | **Lower `max_envelope_json_nodes` first to tighten decode memory:** decoded Go values cost ~250–1000 bytes/node, so structure dominates allocation more than raw wire size. |
| **Attachment caps** | `server.max_attachment_bytes` / `server.max_attachments_total_bytes` | `10 MiB` / `20 MiB` | Lower to match client need (e.g. `1 MiB` / `2 MiB`) | Must satisfy `max_attachment_bytes <= max_attachments_total_bytes`. |

### Illustrative reverse proxy snippet (Nginx)

This illustrative snippet fronts public projects `"2"` (`web-app`) and `"3"` (`mobile-app`) from
the validated config below, blocks trusted project `"1"` (`game-server`), reserved project `"0"`,
and `/v1/debug-files/*`, enforces header/body/timeout/connection caps, and strips spoofed
forwarding headers. Adapt TLS certificates and origin-authentication directives (such as
`ssl_client_certificate` for Authenticated Origin Pulls) to your edge provider.

> **Do not key per-IP limits on raw `$binary_remote_addr` behind a tunnel or CDN without
> `real_ip` restoration:** When traffic arrives from a local tunnel daemon (`127.0.0.1`) or a small
> set of CDN egress IPs, raw `$binary_remote_addr` collapses every independent client into one
> bucket. Enforce per-client-IP rate limits at the **outermost edge WAF** (which sees the real
> client IP directly) and apply a **total-origin connection cap** at the local proxy, or enable
> `set_real_ip_from` + `real_ip_header` strictly for verified edge CIDRs / loopback tunnel before
> applying per-client zones.

```nginx
# Total-origin connection cap keyed on $server_name (stays below Observe's
# max_ingest_connections: 256 while reserving slots for private trusted writes
# in Topology B, without collapsing tunneled users into a single per-IP bucket).
limit_conn_zone $server_name zone=observe_total_conn:1m;

# Optional per-client zones: ONLY enable these if you either terminate clients
# directly at this proxy OR configure trusted set_real_ip_from + real_ip_header
# below so $binary_remote_addr reflects the verified end-client IP.
# limit_conn_zone $binary_remote_addr zone=observe_client_conn:10m;
# limit_req_zone  $binary_remote_addr zone=observe_client_req:20m rate=10r/s;

upstream observe_public_ingest {
    server 127.0.0.1:8080;
    keepalive 32;
}

server {
    listen 443 ssl http2;
    server_name ingest.example.com;

    # Terminate TLS >= 1.2 here; restrict source IPs at firewall or use an outbound tunnel.
    ssl_protocols TLSv1.2 TLSv1.3;
    # ssl_certificate ...;
    # ssl_certificate_key ...;

    # If enforcing per-client limits here behind an authenticated CDN/tunnel,
    # restore the real client IP ONLY from verified edge CIDRs or loopback tunnel:
    # set_real_ip_from 127.0.0.1;
    # real_ip_header CF-Connecting-IP;
    # real_ip_recursive off;

    # Mirror Observe limits (at or below observe.yaml values) and bound request headers.
    client_max_body_size 2m;
    client_header_buffer_size 4k;
    large_client_header_buffers 2 8k;
    client_header_timeout 10s;
    client_body_timeout 20s;
    keepalive_timeout 60s;

    # Allow ONLY public projects "2" (web-app) and "3" (mobile-app) envelope ingestion & CORS.
    location ~ ^/api/(2|3)/envelope/?$ {
        limit_except POST OPTIONS { deny all; }
        limit_conn observe_total_conn 128;
        # If set_real_ip_from is configured (or clients connect directly):
        # limit_conn observe_client_conn 20;
        # limit_req  zone=observe_client_req burst=40 nodelay;

        proxy_http_version 1.1;
        # Keep ALL proxy_set_header directives in this location block: in Nginx,
        # declaring any proxy_set_header in a location suppresses server-level
        # proxy_set_header inheritance.
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For "";
        proxy_set_header Forwarded "";
        proxy_set_header X-Real-IP "";
        proxy_set_header CF-Connecting-IP "";

        proxy_connect_timeout 5s;
        proxy_send_timeout 20s;
        proxy_read_timeout 20s;
        proxy_pass http://observe_public_ingest;
    }

    # Block trusted project "1", reserved project "0", /v1/debug-files/*, and everything else.
    location / {
        return 404;
    }
}
```

- **Explicit limitation:** On `main`, `projects[].rate_limits` are evaluated **after** body read,
  decompression, and decoding (`server/internal/server/ingest.go`). Without edge/proxy rate limits
  in front of `:8080`, a flood of valid-DSN envelopes still pays CPU and memory up to
  `max_inflight_bytes` and `max_ingest_connections` before hitting per-project `429`s. Epic `#356`
  issue `#357` adds pre-decode instance/project/source budgets in `observe-server`.

---

## Budget sizing from observed traffic

Never pick rate, memory, or disk budgets blindly. Measure a baseline window (ideally 24–72 hours
covering peak user hours and a release rollout) using `GET /v1/stats`, `GET /metrics`, and the
reserved `observe` self-telemetry project:

```sh
# Current totals, active series, queue depth, inflight/queued bytes, disk usage, and rejection counts
observe stats --url http://127.0.0.1:8081 --token "$OBSERVE_QUERY_TOKEN" --json

# Observed ingest item rates by kind (counters are stored as per-interval deltas in project "observe")
observe metrics query observe.ingest.items --project observe --agg sum --group-by kind --since 24h --step 5m

# Observed peak in-flight and writer-queue bytes
observe metrics query observe.ingest.inflight_bytes --project observe --agg max --since 24h --step 5m
observe metrics query observe.ingest.queued_bytes   --project observe --agg max --since 24h --step 5m

# Observed local disk usage by partition and active series count
observe metrics query observe.storage.disk_bytes --project observe --agg max --group-by partition --since 24h --step 1h
observe metrics query observe.storage.series     --project observe --agg max --since 24h --step 15m
```

### Sizing formulas

1. **Per-project `rate_limits` (`metrics_per_sec`, `logs_per_sec`, `events_per_min`, `bytes_per_sec`, `items_per_sec`):**
   - Set sustained rates to **2x–3x observed p99 peak** legitimate traffic per public project.
   - **Check the 10-second burst floor:** Per-second buckets hold `10 * rate_per_sec` burst tokens
     (`events_per_min` holds `events_per_min` tokens). Observe rejects any single envelope whose
     cost exceeds the bucket's total capacity with **`413 Request Entity Too Large`**
     (`rate_limit_batch_oversize`), even on an idle bucket:
     - `bytes_per_sec >= max(2.5 * peak_bytes_per_sec, ceil(max_client_envelope_bytes / 10))`
       (note: `bytes_per_sec` is charged on `max(len(rawBody), len(decompressedBody))`, which also
       bounds attachments, feedback, transactions, sessions, and client reports).
     - `items_per_sec >= max(2.5 * peak_records_per_sec, ceil(max_client_batch_records / 10))`.
     - `metrics_per_sec >= max(2.5 * peak_metrics_per_sec, ceil(max_client_metrics_per_envelope / 10))`
       and similarly for `logs_per_sec`.
2. **Envelope shape & Go decode memory amplification:**
   - Decoded Go values allocate roughly **250–1,000 bytes per JSON node** depending on object width
     (see `server/internal/config/config.go`). A 20 MiB envelope can expand ~70x if unconstrained.
   - Pick `max_envelope_records` from the largest legitimate SDK batch (plus ~2x margin), then set
     `max_envelope_json_nodes` to roughly `max_envelope_records * (avg_attrs_per_record * 3 + 10)`
     with headroom, keeping `concurrent_decoders * max_envelope_json_nodes * 1 KiB` comfortably
     within host RAM.
   - Maintain loader invariants:
     `max_envelope_bytes <= max_project_inflight_bytes <= max_inflight_bytes` and
     `max_envelope_bytes <= storage.max_queued_bytes`.
3. **Disk budget & SQLite/FTS5/WAL overhead (`storage.max_disk_bytes` / `resume_disk_bytes`):**
   - Raw telemetry wire bytes are **not** 1:1 with on-disk bytes: SQLite b-tree pages, FTS5 full-text
     log indexes, metric DDSketch blobs, and active `-wal`/`-shm` files commonly multiply compressed
     wire bytes by **2x–5x** before archival. Always size from **measured** `partitions[].size_bytes`
     in `GET /v1/stats` rather than raw wire volume.
   - Required volume size: `retention_days * peak_daily_disk_bytes * 1.35` (at least 25–35% free
     headroom for WAL spikes, `meta.db`, and filesystem reserve; add another `1 * peak_daily_disk_bytes`
     if `compact_on_seal: true`).
   - Set `storage.max_disk_bytes` to **70–80% of the dedicated volume** and `resume_disk_bytes` to
     **90–95%** of `max_disk_bytes` (defaults to 95% when omitted).
   - Remember disk-pressure early pruning (`PruneForDiskPressure`, sampled every 30s) prunes the
     oldest past daily partitions down to `resume_disk_bytes`, **never** prunes today's partition,
     keeps at least 1 partition on disk, and **skips** unarchived days when
     `storage.archive.require_before_delete: true`.
4. **Metric series cap (`storage.max_series_per_project`):**
   - Set to **2x–3x observed steady-state series** for the largest project on the instance (default
     `50000`).

### Worked sizing example

Suppose a 72-hour baseline on a 4 GiB RAM / 60 GiB data-volume host shows two public projects
(`web-app` peaking at `180 KiB/s`, `350 records/s`, `150 metrics/s`, `70 logs/s`, `90 errors/min`,
max client envelope `1.2 MiB` / `800 records`; `mobile-app` peaking at `90 KiB/s`, `200 records/s`,
`100 metrics/s`, `35 logs/s`, `90 errors/min`, max client envelope `1.5 MiB` / `600 records`),
steady-state `3,200` active metric series per project, and `3.8 GiB/day` measured SQLite + FTS5 +
attachment disk growth (7-day retention):

- **Envelope & shape caps:** Largest legitimate envelope is `1.5 MiB` / `800 records` → set
  `max_envelope_bytes: 2097152` (2 MiB), `max_attachment_bytes: 1048576` (1 MiB),
  `max_attachments_total_bytes: 2097152` (2 MiB), `max_envelope_records: 2000`,
  `max_envelope_json_nodes: 200000` (worst-case decode ~160–200 MiB per envelope at 800–1,000 B/node,
  leaving generous headroom on a 4 GiB host with 2 ingest workers), `max_envelope_items: 256`,
  `max_envelope_json_object_members: 256`, `max_envelope_json_array_elements: 2000`,
  `max_envelope_json_depth: 32`.
- **In-flight & writer queue budgets:** With `max_envelope_bytes = 2 MiB`, set
  `max_project_inflight_bytes: 16777216` (16 MiB, up to 8 max-size envelopes per project),
  `max_inflight_bytes: 67108864` (64 MiB global), and `storage.max_queued_bytes: 67108864` (64 MiB).
- **Per-project `rate_limits`:**
  - `web-app`: `2.5 * 180 KiB/s = 450 KiB/s` → round to `bytes_per_sec: 524288` (512 KiB/s; 10s
    burst = `5 MiB >= 2 MiB`); `items_per_sec: 1000` (10s burst = `10,000 >= 2,000`);
    `metrics_per_sec: 500`; `logs_per_sec: 200`; `events_per_min: 300`.
  - `mobile-app`: `2.5 * 90 KiB/s = 225 KiB/s`, and 10s burst must admit `2 MiB` (`>= 209715 B/s`)
    → set `bytes_per_sec: 262144` (256 KiB/s; 10s burst = `2.5 MiB >= 2 MiB`); `items_per_sec: 600`;
    `metrics_per_sec: 300`; `logs_per_sec: 100`; `events_per_min: 300`.
- **Disk & series budgets:** `7 days * 3.8 GiB/day = 26.6 GiB` steady state; on a 60 GiB volume,
  set `storage.max_disk_bytes: 42949672960` (40 GiB ≈ 67% of volume, leaving 20 GiB for WAL/OS),
  `resume_disk_bytes: 38654705664` (36 GiB, 90%), `compact_on_seal: false`, and
  `storage.max_series_per_project: 10000` (~3x steady-state `3,200`).

- **Explicit assumption:** Baseline traffic was collected under normal operation without an active
  incident or client retry storm.
- **Fallback plan:** If a legitimate release trips `rate_limit` or `rate_limit_batch_oversize`
  (`413`), inspect `observe.ingest.rejections` by `reason` and client-side `observe.sdk.discarded`
  to distinguish an oversized SDK batch from sustained volume growth, then raise only the affected
  limit (or reduce SDK batch size) rather than removing limits altogether.

---

## Validated anonymous public deployment configuration

The configuration below is a complete, runnable `observe.yaml` using **only settings supported
today on `main`**. It demonstrates:

- split listeners (`ingest_addr` bound to a private/loopback interface behind a local TLS reverse
  proxy or tunnel; `query_addr` bound strictly to `127.0.0.1:8081` with `query_token_env` enabled
  and `query_tail_origin_patterns: []`),
- **separate trusted and public projects** (`game-server` on the private ingest path vs. anonymous
  public projects `web-app` with `allowed_origins` and `mobile-app` on the public edge, each with
  `strip_ip: true` and calibrated `rate_limits`),
- tightened `max_envelope_*` shape caps, `max_request_body_duration`, `max_ingest_connections`,
  `max_inflight_bytes`, `max_project_inflight_bytes`, `storage.max_queued_bytes`, and
  `storage.max_disk_bytes` / `resume_disk_bytes` derived from the worked sizing example above, and
- built-in alert rules watching `observe` self-telemetry for disk shedding, backpressure drops,
  in-flight saturation, and series cap pressure.

> **Deployment note:** For hard blast-radius isolation (Topology A), split the `projects` list
> across two independent `observe-server` instances—run `web-app` and `mobile-app` on
> `observe-public` (omitting `admin_token_env`) and `game-server` on `observe-trusted` with zero
> public ingress.
>
<<<<<<< HEAD
> **Controls omitted from this anonymous-mode YAML:** `projects[].ingest_policy` (`#362`, supported;
> see [`docs/ingest-auth.md`](ingest-auth.md)) is intentionally omitted so this example remains a
> pure anonymous `public` deployment. Planned controls not yet shipped—`projects[].metric_contract`
> (`#361`), per-subject quotas (`#363`), project pause/sender blocks (`#365`), and quarantine
> (`#366`)—are rejected by `KnownFields(true)` until those issues ship. (Optional pre-decode
> `server.ingest_ingress` / `projects[].ingress_limits` from `#357`, per-project
> `projects[].allowed_categories` from `#358`, and per-project `projects[].queue_budget` /
> `projects[].storage_quota` from `#359` are supported on `main` and can be layered onto this
> baseline.)
=======
> **Optional/planned controls not included in this validated anonymous YAML:** `server.ingest_ingress`
> and `projects[].ingress_limits` (`#357`), `projects[].allowed_categories` (`#358`),
> `projects[].queue_budget` and `projects[].storage_quota` (`#359`), `projects[].ingest_policy`
> (`#362`), and `projects[].incident_control` (`#365`) are omitted from this minimal anonymous
> baseline; `projects[].metric_contract` (`#361`), per-subject quotas (`#363`), and quarantine
> (`#366`) are **planned** and rejected by `KnownFields(true)` until those issues ship.
>>>>>>> e69c10f (feat(server): allow operators to pause projects and block verified senders)

This block is validated automatically against `config.Parse` (`KnownFields(true)`) by
`server/internal/config/public_ingress_doc_test.go`.

<!-- example-public-ingress:start -->
```yaml
server:
  # Local/private ingest listener: public projects ("2", "3") enter through a
  # path-restricted TLS reverse proxy or outbound tunnel; trusted project ("1")
  # enters directly over a private mesh (or runs on a separate observe-trusted instance).
  ingest_addr: "127.0.0.1:8080"

  # Private Query listener only. Keep query_token_env set; omit admin_token_env
  # where remote admin writes are not required (write paths fail closed with 501).
  query_addr: "127.0.0.1:8081"
  query_token_env: OBSERVE_QUERY_TOKEN
  query_tail_origin_patterns: []
  enrollment_allow_insecure_loopback: false

  # Tightened envelope and slow-body bounds for untrusted public clients.
  # Mirror max_envelope_bytes and max_request_body_duration (or lower) at the proxy.
  max_envelope_bytes: 2097152          # 2 MiB (wire and decompressed cap)
  max_attachment_bytes: 1048576        # 1 MiB per attachment
  max_attachments_total_bytes: 2097152 # 2 MiB combined per envelope
  max_request_body_duration: 20s
  max_ingest_connections: 256

  # In-flight memory reservation budgets (max_envelope_bytes <= project <= global).
  max_inflight_bytes: 67108864         # 64 MiB global
  max_project_inflight_bytes: 16777216 # 16 MiB per project

  # Tightened JSON decode shape bounds to cap worst-case decode heap allocation.
  max_envelope_items: 256
  max_envelope_records: 2000
  max_envelope_json_nodes: 200000
  max_envelope_json_object_members: 256
  max_envelope_json_array_elements: 2000
  max_envelope_json_depth: 32

storage:
  data_dir: /var/lib/observe
  retention_days: 7
  max_series_per_project: 10000
  flush_interval: 500ms
  compact_on_seal: false
  max_queued_bytes: 67108864           # 64 MiB shared writer queue

  # Hard disk ceiling (~67% of a 60 GiB dedicated data volume).
  max_disk_bytes: 42949672960          # 40 GiB
  resume_disk_bytes: 38654705664       # 36 GiB (90%)

self_telemetry:
  enabled: true
  interval: 60s

projects:
  # Trusted backend project: private DSN key, blocked at the public edge proxy.
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_GAME_SERVER]
    strip_ip: true

  # Anonymous public browser project: strict allowed_origins + bounded rate limits.
  - id: "2"
    slug: web-app
    public_keys_env: [OBSERVE_KEY_WEB_APP]
    strip_ip: true
    allowed_origins:
      - "https://app.example.com"
      - "https://www.example.com"
    rate_limits:
      metrics_per_sec: 500
      logs_per_sec: 200
      events_per_min: 300
      # 10s burst capacity = 5 MiB (> max_envelope_bytes of 2 MiB).
      bytes_per_sec: 524288            # 512 KiB/s sustained
      # 10s burst capacity = 10,000 records (> max_envelope_records of 2,000).
      items_per_sec: 1000

  # Anonymous public mobile project: non-browser clients + bounded rate limits.
  - id: "3"
    slug: mobile-app
    public_keys_env: [OBSERVE_KEY_MOBILE_APP]
    strip_ip: true
    rate_limits:
      metrics_per_sec: 300
      logs_per_sec: 100
      events_per_min: 300
      # 10s burst capacity = 2.5 MiB (> max_envelope_bytes of 2 MiB).
      bytes_per_sec: 262144            # 256 KiB/s sustained
      items_per_sec: 600

alerts:
  eval_interval: 30s
  notifiers:
    ops-ingress:
      type: vox
      mode: webhook
      webhook_url_env: DISCORD_OPS_INGRESS_WEBHOOK
      default: true
  rules:
    - id: public-ingest-disk-shedding
      type: metric_threshold
      severity: critical
      project: observe
      metric: observe.ingest.rejections
      where:
        reason: disk_budget
      agg: sum
      window: 5m
      op: ">"
      threshold: 0
      for: 0s
      repeat_interval: 15m
      notify_resolved: true

    - id: public-ingest-capacity-shedding
      type: metric_threshold
      severity: warning
      project: observe
      metric: observe.ingest.dropped_on_backpressure
      agg: sum
      window: 5m
      op: ">"
      threshold: 100
      for: 2m
      repeat_interval: 30m
      notify_resolved: true

    - id: public-ingest-inflight-pressure
      type: metric_threshold
      severity: warning
      project: observe
      metric: observe.ingest.inflight_bytes
      agg: max
      window: 5m
      op: ">"
      threshold: 50331648              # 48 MiB (75% of 64 MiB global budget)
      for: 2m
      repeat_interval: 30m
      notify_resolved: true

    - id: public-ingest-series-near-cap
      type: metric_threshold
      severity: warning
      project: observe
      metric: observe.storage.series
      agg: max
      window: 5m
      op: ">"
      threshold: 24000                 # 80% of 30,000 combined across 3 projects
      for: 5m
      repeat_interval: 1h
      notify_resolved: true
```
<!-- example-public-ingress:end -->

Validate any customized `observe.yaml` before deploying by running `observe-server` startup checks
in staging (startup fails closed on unknown YAML fields, missing secret environment variables,
reused upload/query/admin/public keys, or inconsistent byte budgets).

---

## Alerting, shedding, and incident recovery

### 1. What to alert on (and where)

Watch **both** external edge telemetry and Observe's internal self-telemetry:

- **Edge / reverse proxy signals:** sudden spike in `4xx`/`429`/`5xx`, WAF mitigation triggers,
  upstream timeouts, and bandwidth/request-rate surges per hostname and path.
- **Observe self-telemetry (`project: observe`, `GET /v1/stats`, and `GET /metrics`):**
  - `observe.ingest.rejections` grouped by `reason` (`global_inflight_bytes`,
    `project_inflight_bytes`, `content_length_too_large`, `body_too_large`, `body_read_timeout`,
    `rate_limit`, `rate_limit_batch_oversize`, `queue_full`, `disk_budget`, `decode_failed`,
    `unauthorized`, `unknown_project`).
    - *Limitation today:* `observe.ingest.rejections` is labeled only by `reason`, not by project.
      Per-project rejection and saturation metrics (`observe.ingest.project_rejections`,
      `rejected_bytes`, and utilization gauges) are planned in `#360`.
  - `observe.ingest.dropped_on_backpressure`: counts envelopes rejected for rate limits, queue full,
    byte budgets, or disk budget, **plus** metric series dropped for `max_series_per_project`.
  - `observe.ingest.inflight_bytes`, `observe.ingest.queued_bytes`, `observe.ingest.queue_depth`:
    leading indicators of saturation before clients see `429`s.
  - `observe.storage.disk_bytes` (by `partition`) and `observe.storage.series`.
  - `observe.archive.sync{outcome="failed"}`: critical when `require_before_delete: true`, because
    upload failures prevent disk-pressure pruning from deleting past days.
- **Verify trusted projects stay healthy under load:** Run an `absence` alert rule on a steady
  trusted server metric (such as `game.players` or `host.scout.uptime_seconds`) so any accidental
  shared-instance impact on trusted writes pages immediately.
- **External liveness check:** Do not rely solely on in-process alerts from an instance that is
  under attack. Scrape `GET /metrics` (or poll `GET /v1/healthz` and `GET /v1/stats`) from a
  separate trusted monitoring stack or your `observe-trusted` host via `observe-scout`.

### 2. Graduated shedding playbook

Escalate only as far as needed to protect origin availability and trusted telemetry:

1. **Level 1 — Verify automatic Observe guards are holding:**
   - Run `observe stats --json` (over the private Query listener) and inspect `ingest_rejections`,
     `ingest_inflight_bytes`, `ingest_queued_bytes`, `queue_depth`, and `total_disk_bytes`.
   - Confirm trusted project telemetry is still advancing (e.g.
     `observe metrics query host.scout.uptime_seconds --project game-server --agg max --since 5m --step 1m`).
   - If rejections are confined to `rate_limit` or `project_inflight_bytes` and `queued_bytes` /
     `total_disk_bytes` are stable, automatic shedding is containing the burst.
2. **Level 2 — Tighten upstream edge / WAF rules:**
   - Lower per-IP / per-ASN request thresholds or enable managed bot/challenge rules on the affected
     public route (`/api/{public_project_id}/envelope`).
   - Block abusive ASNs, countries (if product geography allows), or malformed user agents at the
     edge before bytes reach the origin.
   - Temporarily lower proxy `client_max_body_size` if large attachment floods are driving
     `bytes_per_sec` or disk usage.
3. **Level 3 — Selective emergency pause or verified sender block (`projects[].incident_control`):**
   - **In-server project pause (all modes: `public`, `signed`, `private`):** Add
     `incident_control` under the affected project in `observe.yaml` and restart `observe-server`:
     ```yaml
     projects:
       - id: "2"
         slug: game-client
         incident_control:
           paused: true
           pause_until: "2026-12-12T00:00:00Z"   # optional RFC3339 auto-resume
           pause_reason: "incident-42"           # optional <= 128 bytes
     ```
     While active (`paused: true` and `pause_until` unset or `now < pause_until`), Observe rejects
     writes for that project immediately after pre-decode ingress checks and **before** authentication
     or body reading (0 body bytes read, 0 reservations held) with `503 Service Unavailable`,
     `Retry-After` (`60` when indefinite, or clamped `[1, 300]` seconds until `pause_until`),
     `X-Sentry-Rate-Limits: <retry>::project`, and `{"error": "project ingestion is paused"}`.
   - **Temporary verified sender blocks (`mode: signed` projects):** Block individual authenticated
     `(issuer, subject)` senders without disrupting other users on the same project:
     ```yaml
     incident_control:
       blocked_subjects:
         - issuer: auth.example.com              # must match ingest_policy.issuers[].id
           subject: "user-12345"                 # 1..256 bytes, no leading/trailing space or control chars
           until: "2026-12-12T01:00:00Z"         # required RFC3339 expiry
           reason: "client-loop"                 # optional <= 128 bytes
     ```
     Matching verified senders are rejected after Ed25519 signature/claim verification and **before**
     body reading (0 body bytes read) with `403 Forbidden` (`{"error": "sender is temporarily blocked"}`).
     Forged or expired tokens claiming the blocked subject still fail with `401 Unauthorized` first.
   - **Automatic expiry & restarts:** Once the clock reaches `pause_until` or `until`, normal policy
     checks resume automatically without another restart. Already-expired valid RFC3339 timestamps
     remain valid on config load so restarts after expiry boot cleanly.
   - **Rollback without data loss or key rotation:** Set `paused: false` (clearing
     `pause_until`/`pause_reason`), remove the `blocked_subjects` entry, or remove
     `incident_control` entirely and restart. Ingestion resumes immediately with all previously
     stored telemetry intact and without rotating any DSN, issuer, or private keys. Query API reads
     (`/v1/*`, `/metrics`, `/prom/api/v1/*`, `/loki/api/v1/*`) and sibling projects remain 100%
     available throughout.
   - **Audit logs & sanitized rejection counters:** On startup, `observe-server` logs structured
     `WARN` (active rules) or `INFO` (expired rules only) audit entries containing `project_id`,
     `paused`, optional `pause_until`, optional `pause_reason`, `active_blocked_subjects`, and
     `expired_blocked_subjects`. Observe **never** emits raw `Subject` strings, tokens,
     `Authorization` headers, or client IPs in logs, HTTP errors, `/metrics`, or `/v1/stats`.
     Monitor enforcement via `observe.ingest.rejections{reason="project_paused|sender_blocked"}`,
     `observe.ingest.project_rejections{project_id,reason}`,
     `observe.ingest.rejected_bytes{project_id,reason}`, and `GET /v1/stats`.
   - **Edge-proxy complement (zero-restart emergency lever):** You can also return `429 Too Many Requests`
     with `Retry-After: 300` and `X-Sentry-Rate-Limits: 300::project` directly at the edge proxy for
     `/api/{public_project_id}/envelope*` while preparing a config rollout.
4. **Level 4 — Disk exhaustion containment (`reason=disk_budget`):**
   - Check `observe stats --json` for `total_disk_bytes` and per-day `partitions` sizes.
   - Check whether `storage.archive.require_before_delete` is blocking early pruning during an S3
     outage:
     - **On a dedicated public-only instance (`observe-public` in Topology A):** if S3 is down and
       you accept permanently dropping unarchived public partitions to restore ingest, you may
       temporarily set `require_before_delete: false` and restart, or expand the volume.
     - **On a shared instance (Topology B):** **do not** disable `require_before_delete: true` if
       unarchived trusted telemetry must be preserved—`require_before_delete` and daily SQLite
       partitions are **instance-wide**, so disabling the guard allows disk-pressure pruning to
       permanently delete unarchived partitions containing **both** trusted and public data.
       Instead, shed public ingress at the edge immediately, expand the disk volume (and raise
       `storage.max_disk_bytes` safely below physical capacity), or copy unarchived partition files
       to safe backup storage before allowing pruning.
   - Remember `storage.max_disk_bytes` sheds **all** projects on the instance once triggered, and
     early pruning will never delete today's active partition. On a shared instance, stop the public
     flood at the edge first; if today's partition alone exceeded `max_disk_bytes`, expand the volume
     or raise `max_disk_bytes` temporarily while shedding public ingress so trusted writes resume.
   - If abusive logs/events/traces polluted a project and you need targeted cleanup (on an instance
     with `admin_token_env` enabled), use the Admin `DELETE /v1/{logs,events,traces,issues/*}`
     endpoints.
5. **Fallback when public load outstrips a single instance:**
   - Keep the public route shed at the edge, provision a dedicated `observe-public` host/volume
     (Topology A) with its own `observe.yaml` and public project keys, repoint the public edge
     upstream to `observe-public`, and remove the public projects from `observe-trusted` so trusted
     writes never share an instance with untrusted traffic again.

### 3. Recovery checklist

1. Confirm at the edge/WAF that abusive request rates have subsided.
2. Lift emergency edge blocks **gradually**: start with tighter-than-normal edge rate limits for
   10–15 minutes to absorb queued SDK retries and client backoff expiry waves.
3. Confirm via `observe stats --json`:
   - `ingest_inflight_bytes`, `ingest_queued_bytes`, and `queue_depth` have returned to baseline;
   - `ingest_rejections` counters for `global_inflight_bytes`, `queue_full`, and `disk_budget` have
     stopped increasing;
   - `total_disk_bytes < resume_disk_bytes`.
4. Verify trusted telemetry continuity (`observe metrics query` / `observe logs query` on trusted
   projects) and confirm no alert rules silently stopped evaluating.
5. Record peak observed rates, rejection reasons, and attack signatures; adjust `rate_limits`,
   `max_envelope_json_nodes`, or edge rules—and if a shared instance experienced trusted-workload
   impact, migrate public projects to a dedicated `observe-public` instance (Topology A).

---

## Scenario matrix: assumptions and fallback plans

Every scenario in scope carries explicit assumptions and a concrete fallback when primary controls
are degraded or bypassed.

| Scenario | Primary control today | Explicit assumptions | Planned enhancement | Fallback plan |
| --- | --- | --- | --- | --- |
| **Volumetric L3/L4 network flood** | Upstream DDoS provider + outbound tunnel (or strict edge-CIDR firewall allowlist). | Origin IP is hidden from public DNS and cannot be saturated directly. | Out of scope for Observe (always upstream). | Drop non-edge traffic at cloud/host firewall; rotate origin IP or move behind an outbound tunnel. |
| **HTTP L7 envelope flood with valid public DSN** | Upstream WAF/proxy per-IP/ASN rate limits + path allowlist + Observe `rate_limits` (`429` + `Retry-After`). | Edge limits trigger before `observe-server` pays post-decode CPU/memory; shared NAT headroom is budgeted. | Pre-decode instance/project/source budgets (`#357`); signed sender quotas (`#362`, `#363`). | Trip edge-proxy `429` + `Retry-After` kill switch for `/api/{public_project_id}/envelope*`. |
| **Slow-body trickle / connection or header exhaustion** | Proxy header caps, body timeout, and per-IP connection cap aligned at/below `max_request_body_duration` and `max_ingest_connections`. | Proxy closes slow clients before forwarding or buffering indefinitely; keepalive pool `< max_ingest_connections`. | Pre-decode streaming wire-byte budgets (`#357`). | Tighten proxy `client_body_timeout` (e.g. `10s`), header buffers, and per-IP `limit_conn`; drop offending ASNs at edge. |
| **Zip-bomb or deeply nested JSON memory attack** | `max_envelope_bytes` (wire + decompressed), `max_envelope_json_nodes`, `max_envelope_json_object_members`, `max_envelope_json_depth`, `max_inflight_bytes`. | Proxy enforces `client_max_body_size <= max_envelope_bytes`; `max_envelope_json_nodes` sized for host RAM. | Pre-decode wire budgets (`#357`) and category allowlists (`#358`). | Lower `max_envelope_json_nodes` and `max_envelope_bytes` on the public instance and mirror at proxy. |
| **High-cardinality metrics or disk-fill abuse** | `storage.max_series_per_project`, `bytes_per_sec`, `storage.max_disk_bytes` / `resume_disk_bytes` with 30s early pruning, `compact_on_seal: false`. | `max_disk_bytes` leaves 20–30% volume headroom; today's partition alone fits below `max_disk_bytes`. | Per-project storage quotas (`#359`), metric contracts (`#361`), quarantine (`#366`). | Shed public project at edge; verify `require_before_delete` isn't stalling pruning; expand disk or split public instance. |
| **Forged or poisoned client measurements** | Separate trusted projects/instances; never drive billing, security, or authoritative SLOs from public projects. | Any client can lie about its own measurements—even with signed credentials (`#362`) or external issuer-boundary attestation ([`docs/application-attestation-adr.md`](application-attestation-adr.md)), auth proves sender/app evidence, not truth. | Strict metric contracts (`#361`), anomaly detection & quarantine (`#366`). | Exclude affected public project/release from dashboards and alerts; quarantine or delete poisoned time range via Admin API. |
| **Noisy public project threatening trusted telemetry** | Separate `observe-public` and `observe-trusted` instances (Topology A); separate projects, `projects[].incident_control` (`paused: true` / `blocked_subjects`), and private ingest path in Topology B. | Trusted services never route through the public edge and never share a DSN key with public clients. | Per-project queue and storage quotas (`#359`), per-project rejection metrics (`#360`). | Immediately shed public route at edge or pause the noisy project via `incident_control`; migrate public projects onto a dedicated `observe-public` instance. |
| **Origin IP leak or direct-to-origin bypass** | Outbound tunnel (zero inbound ports) or firewall allowlist + proxy mTLS/origin-secret verification. | Firewall rules stay synced with edge egress CIDRs; origin IP is absent from DNS/certs. | — | Block all non-edge IPs at firewall immediately; re-IP the origin or switch to an outbound tunnel. |
| **Unauthorized Query, Admin, live tail WS, or CI upload access** | Private `query_addr`, `query_tail_origin_patterns: []`, separate `query_token_env` / `admin_token_env` / `upload_keys_env`, edge blocks `/v1/*` and `/v1/debug-files/*`. | Private mesh is healthy; `query_auth: none` is never enabled off loopback; `admin_token_env` omitted where unused. | — | Revoke/rotate compromised token env var and restart; restrict access to SSH loopback forwarding until rotated. |
| **Shared NAT false positives under edge rate limits** | Calibrated edge burst headroom + `X-Sentry-Rate-Limits` SDK backoff. | Legitimate mobile/office users share egress IPs; bursts are bounded by client SDK batching. | Signed per-subject and per-session quotas (`#362`, `#363`). | Raise edge per-IP burst, shift blocking to ASN/path/body rules, and adopt signed ingest once available. |
| **S3 archive outage during disk pressure** | `archive.require_before_delete: false` on dedicated public-only instances (`observe-public`), `true` on trusted/shared instances + alert on `observe.archive.sync{outcome="failed"}`. | Public anonymous telemetry on a dedicated instance is disposable if S3 is unreachable; shared partitions hold both trusted and public data. | Per-project storage quotas (`#359`). | Shed public ingest at edge immediately; on `observe-public` only, disabling `require_before_delete` is an option if uptime outweighs cold archive completeness; on a shared instance, keep `require_before_delete: true` and expand volume / back up partitions instead. |
| **Monitoring blind spot during saturation** | External scrape of `GET /metrics` or `observe-scout` reporting into `observe-trusted`. | Alerting for `observe-public` does not depend solely on `observe-public` staying unsaturated. | Per-project saturation metrics (`#360`). | Poll `/v1/healthz` and `/v1/stats` over SSH/private mesh and inspect edge provider dashboards directly. |
