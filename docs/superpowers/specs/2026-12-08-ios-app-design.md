# Observe for iOS — design

Date: 2026-12-08
Status: approved design, pending implementation plan
Mockups: https://claude.ai/artifact/Y4JEQ6F9feRQUBRRECmKaj

## Purpose

A native iOS client for Observe whose primary job is **on-call triage**: see what is
firing, understand why, and confirm it recovered. Exploration of the full Query API is
present from day one but secondary, and the architecture is shaped so the remaining query
capabilities can be added without reshaping anything.

Non-goals for this design: editing alert rules, server administration, ingest
configuration, and any write path beyond issue status.

## Decisions

| Decision | Choice | Why |
| --- | --- | --- |
| Primary job | On-call triage companion | Alerts and issues are the front door; exploration is a peer tab, not the centerpiece. |
| Devices | iPhone first, iPad adaptive | One set of screens; `NavigationSplitView` and size classes give iPad a sidebar without iPad-only code. |
| Alert delivery | Polling in v1, APNs designed and phased | Push needs Go work; the app's alert layer sits behind a protocol so push drops in later. |
| Persistence | Config on device, telemetry live | Keychain and SwiftData hold connection profiles, saved queries, pinned charts and bookmarks. Telemetry is fetched live into an in-memory cache and never written to disk. |
| Enrollment | QR, minted by any signed-in CLI | `observe enroll --profile P --qr` runs on a laptop; the phone gets its own revocable token. |
| Location | `app/` in this repository (originally `ios`) | Matches `sdk/go` and `scout` as a nested, independently tagged component; app and server changes land together. |
| Charts | Swift Charts behind one wrapper | Native gestures and accessibility; the wrapper is the single place chart taste lives. |
| Client code | Generated from OpenAPI 3.1 via `swift-openapi-generator` | DTOs and request plumbing are boilerplate; SSE, pinning and domain mapping stay hand-written. |
| Spec authorship | Hand-authored now, Huma as a tracked follow-on | Keeps milestone 1 off the critical path of a server refactor; a CI contract test controls drift meanwhile. |

## Architecture

Six layers, each depending only on the one below it, through a protocol. Swift 6 strict
concurrency throughout: views and stores on `@MainActor`, the client its own actor,
everything crossing between them `Sendable`.

1. **SwiftUI views** — `@MainActor`. Layout, gestures and navigation only. No
   `URLSession`, no wire types, no formatting decisions.
2. **Observable stores** — `@MainActor @Observable`. One per screen. Each owns its state
   as a `Loadable<T>` phase, calls services, and is the only thing a view talks to.
3. **Service protocols** — `Sendable`, `async throws`. `AlertService`, `IssueService`,
   `LogService`, `MetricService`, `TraceService`, `SessionService`, `EnrollmentService`.
   This is the test seam: TTL caching and in-flight request coalescing live here, and
   tests inject fakes so no test touches the network.
4. **ObserveClient** — `actor`. Wraps the generated client: bearer auth, cursor
   pagination, retry with backoff, certificate pinning, sole ownership of one
   `URLSession`, and the hand-written SSE log tail as an `AsyncThrowingStream`.
5. **DTOs to domain models** — the DTOs are generated from the OpenAPI document; the
   mapping into `Sendable` domain types is hand-written and lives here, so a change to the
   wire stops at this layer. See "Generating the client from OpenAPI".
6. **Observe Query API** — the existing Go service. Reads are unchanged in behaviour; one
   parameter encoding is corrected and an OpenAPI document is added.

### Units and their boundaries

Each unit below can be understood, used and tested without reading the others.

- `ObserveClient` — given a base URL, a token and a pinned fingerprint, performs one
  typed request or opens one stream. Depends on `Foundation` only. Knows nothing about
  screens, caching or SwiftData.
- `TimeRange` — a value type covering both relative (`last 1h`) and absolute windows,
  threaded through every query so a drill-down inherits the window it came from. Converts
  to the Query API's `from`/`to`/`step` parameters in one place.
- `Loadable<T>` — `idle | loading | loaded(T) | failed(ObserveError)`. Every store exposes
  its state this way, so every screen handles loading and failure identically.
- `ObserveChart` — one Swift Charts wrapper owning axes, number formats, legend layout,
  the severity palette and threshold bands. Screens hand it series and a `TimeRange`.
- Each service — a protocol with a live implementation over `ObserveClient` and a fake in
  `ObserveTestKit`. Consumers depend on the protocol, never the implementation.

### SPM targets

- `ObserveKit` — client, DTOs, domain models, `TimeRange`, `Loadable`.
- `ObserveUI` — design tokens, `ObserveChart`, shared components.
- `ObserveFeatures` — stores and views, one module-internal folder per feature.
- `ObserveTestKit` — fakes and fixtures, used by tests only.

Tests use **Swift Testing** (`import Testing`, `@Test`, `#expect`), not XCTest.

## Screens and flow

Five tabs, each its own navigation stack: **Now**, **Issues**, **Logs**, **Metrics**,
**Traces**. Enrollment happens once, before the tabs. Every drill-down carries its time
window forward.

- **Now** — firing, pending and healthy counts; firing rules as cards with value against
  threshold and a sparkline; pending; resolved today.
- **Alert detail** — the rule's series with threshold line and a rule-state timeline;
  range selector; current, peak and baseline; and the correlated logs, issue and slowest
  trace in that window.
- **Issues** — status segmented control, search, filter chips, rows with event counts and
  a 24h sparkline. Swipe to resolve or ignore (`PATCH /v1/issues/{group_id}`).
- **Issue detail** — events per hour, latest event's tags and exception, links to trace
  and to the logs for that trace.
- **Logs** — live tail over SSE with a pause control, query field, level chips, a volume
  histogram, and rows that expand to attributes plus trace and issue links.
- **Metrics** — the query builder: metric name, aggregations, group-by, where clauses,
  top-k and step, over a multi-series chart with a legend. "Alert on this" hands the query
  to a prefilled rule draft.
- **Trace** — span waterfall with a ruler, service legend, error spans marked, and a
  selected-span panel with attributes and a link to that span's logs.

Push notifications deep-link straight to Alert detail, bypassing the tabs.

## Enrollment

`observe enroll --profile prod --qr` runs wherever the CLI is already signed in — a
laptop is fine, no shell on the server. The CLI uses its profile's own authentication to
ask the server for a single-use enrollment code, then renders a QR locally as Unicode
half-blocks.

The QR carries the server URL, the code and the server's certificate fingerprint. The app
scans it, posts the code, and receives **its own token** — so revoking the phone with
`observe devices revoke <id>` does not touch the CLI profile, and no long-lived secret is
ever displayed. The code is single-use with a 5 minute TTL. The app stores the token and
the pinned fingerprint in the Keychain.

**Reachability:** the QR must carry the URL *the phone* can reach. When the profile's URL
is loopback or otherwise unreachable from another host, the CLI must either take
`--advertise-url` or refuse and explain why. This is a requirement, not an open question:
silently encoding an unreachable URL produces a failure the user cannot diagnose.

## Server-side work this requires

Go changes, to land alongside the app:

- `observe enroll --profile P --qr`, with `--advertise-url` and the unreachable-URL check.
- `observe devices list` and `observe devices revoke <id>`.
- `POST /v1/enroll/claim` — trades a single-use code for a device token.
- `POST /v1/devices` — registers an APNs token (push phase).
- `internal/alerts` — an APNs delivery channel beside the existing `vox` Discord channel.
- `meta.db` — `enroll_codes` and `devices` tables.
- `/v1/logs` — replace `attr.<name>=value` with a repeated `attr=key=value` parameter,
  matching `/v1/metrics/query`'s `where`.
- An OpenAPI 3.1 document for `/v1/*`, plus a contract test validating a live server
  against it.

Device tokens are scoped to query, issue-status and alert-push. They cannot change alert
rules or server configuration.

## Generating the client from OpenAPI

The DTO layer and the request plumbing are boilerplate, and boilerplate kept by hand
drifts. Both are generated from an OpenAPI 3.1 description of the Query API.

**Generator: Apple's `swift-openapi-generator`.** It runs as a SwiftPM build plugin, so no
generated source is committed, and it emits `Sendable` types and `async throws` methods
that suit Swift 6. Its `ClientTransport` abstraction sits exactly where layer 4 already
is. `openapi-generator`'s Swift output was rejected: verbose, not `Sendable`-correct, and
not built around structured concurrency.

**Generated:** the DTOs of layer 5, and the typed request methods of layer 4.

**Still hand-written, deliberately:**

- The SSE log tail. OpenAPI 3.1 cannot usefully describe `text/event-stream`, and no
  generator produces a usable `AsyncThrowingStream`. `/v1/logs/tail` keeps its own client.
- Certificate pinning. A `URLSession` delegate concern, below the transport.
- The DTO-to-domain mapping. Generated types must not reach the stores, or a spec change
  becomes a UI change.

### API changes this requires first

These are defects in the current query surface, worth fixing on their own merits:

1. **`/v1/logs` attribute filters use dynamic parameter names** — `attr.<name>=value`.
   OpenAPI 3.1 cannot express "any parameter prefixed `attr.`", and Huma cannot bind it to
   an input struct without a custom resolver. Change it to a repeated fixed-name
   parameter, `attr=key=value`.
2. **The two endpoints disagree.** `/v1/metrics/query` already expresses the same idea as
   repeated `where=key=value`, which is expressible. Harmonize on that form.
3. **`step` is Go's duration string** (`1m0s`). Keep it, specify it as a `string` with its
   format documented; the Swift side formats it in one place.

### Drift control, and Huma

A hand-authored spec rots, which is the whole argument for generating it from the server.
Two steps, sequenced so the app is not blocked on a server refactor:

- **Now:** commit the OpenAPI 3.1 document, and add a CI contract test that validates
  responses from a live `observe serve` against it. This reuses the fixtures the testing
  section already calls for, and is a precondition for trusting a hand-authored spec.
- **Follow-on, its own spec:** migrate the Query API to [Huma](https://huma.rocks) so the
  description is generated from the handlers and cannot drift. Deliberately not part of
  milestone 1, because it touches all 18 handlers and their tests, changes error bodies to
  RFC 7807 — breaking `pkg/client`'s error parsing and the CLI's `--json` output — and
  must exclude `/prom/api/v1/*` and `/loki/api/v1/*`, which have to match Prometheus and
  Loki exactly and therefore cannot go through a framework that owns response shape.

Doing Huma first is a defensible alternative. The cost is a later milestone 1, not
discarded work: the OpenAPI document and the generated client are the same either way.

## Error handling

`ObserveError` distinguishes cases the UI must treat differently: unreachable host,
certificate fingerprint mismatch, unauthorized or revoked token, rate limited, bad
request, and server error. Fingerprint mismatch and revoked token are not retried and
surface as a blocking state that offers re-enrollment. Everything else retries with
backoff inside `ObserveClient`, and reaches the store as a `failed` phase carrying a
message and a retry action. The SSE tail reconnects with backoff and shows a
reconnecting state rather than emptying the list.

## Testing

- **Unit, Swift Testing.** Query parameter encoding against the Go handlers' expectations;
  DTO-to-domain mapping, including absent and null fields; `TimeRange` conversion; SSE
  frame decoding, including partial frames and mid-stream errors; `Loadable` transitions;
  TTL cache expiry and in-flight coalescing.
- **Store tests.** Each store driven against a fake service: success, failure, retry,
  cancellation on disappear, and window inheritance on drill-down.
- **Contract tests.** Fixtures captured from a live `observe serve` and committed, so
  decoding and mapping are tested against real server output rather than hand-written
  JSON. On the Go side, a CI test validates a live server's responses against the
  committed OpenAPI document, so the hand-authored description cannot drift unnoticed.
  Generated DTOs are not themselves unit-tested; the mapping out of them is.
- **Enrollment tests.** Code claim success, expired code, reused code, fingerprint
  mismatch, unreachable advertised URL.
- No test performs real network I/O.

## Decomposition

This design is larger than one implementation plan. It is built in milestones, each with
its own plan:

1. **Enrollment, Now, Alert detail.** The app shell, `ObserveKit` through the alert
   service, `ObserveChart`, and the Go enrollment work. Proves all six layers end to end
   and is genuinely useful on call.
2. **Issues and Issue detail**, including the status write path.
3. **Logs**, including the SSE tail and reconnection.
4. **Metrics explorer** and the query builder.
5. **Traces**, and the trace and span links from every other screen.
6. **Push**: APNs channel, device registration, deep linking.
7. **Huma migration** of the Query API, replacing the hand-authored OpenAPI document with
   one generated from the handlers.
8. **iPad layout**, saved queries and pinned charts.

Milestone 1 therefore includes, on the Go side: the enrollment command and endpoints, the
`/v1/logs` attribute parameter fix, the OpenAPI document for `/v1/*`, and the contract
test. The implementation plan that follows this spec covers milestone 1 only.
