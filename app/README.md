# Observe for iOS

Native iOS client for Observe (iPhone-first, iPad-adaptive), implemented as a SwiftPM package with a thin Xcode app shell. See [`docs/superpowers/specs/2026-12-08-ios-app-design.md`](../docs/superpowers/specs/2026-12-08-ios-app-design.md) for the architecture and product design.

## Dashboard Widget Showcase

Observe for iOS renders all **28 version-1 dashboard widget types** natively with SwiftUI, Swift Charts, local Mermaid layout engines, offline Natural Earth vector boundaries, and WCAG AA Dark and Light palettes. Every screenshot below is rendered directly from the production SwiftUI views (`DashboardWidgetCardShell` + `DashboardWidgetRendererRegistry.allWidgets()`) and automatically adapts to your GitHub color scheme.

See [`docs/dashboards.md`](../docs/dashboards.md) for the complete dashboard YAML schema reference, and run `task app:render-showcase` on macOS to regenerate all 14 Dark and Light showcase images deterministically.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/hero-dashboard-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/hero-dashboard-light.png">
  <img alt="Observe iOS Dashboard Showcase — Checkout & Edge API Overview" src="docs/images/widgets/hero-dashboard-dark.png" width="100%">
</picture>

### 1. Core KPIs & Breakdowns

Covers `stat` (target progress bar, historical delta, and sparkline), `meter` (`linear` and `radial` gauge styles), `pie` (`donut` ring with window total), `bar` (`vertical` `grouped` bars), and `table` (multi-column service SLO table with inline sparklines and severity colouring).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-core-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-core-light.png">
  <img alt="Observe iOS Core KPIs and Breakdowns widgets: stat, meter, pie, bar, table" src="docs/images/widgets/gallery-core-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: core-kpis
title: Core KPIs & Breakdowns
project: observe-prod
range: 1h
queries:
  svc_rps: { metric: http.server.rps, group_by: [service], agg: rate }
  svc_p99: { metric: http.server.duration, group_by: [service], agg: p99 }
  svc_err: { metric: http.server.error_pct, group_by: [service], agg: avg }
sections:
  - id: kpis
    title: Core KPIs
    rows:
      - height: compact
        widgets:
          - type: stat
            title: API Availability
            span: 4
            metric: http.availability.pct
            agg: avg
            unit: "%"
            target: 99.9
            compare_offset: 24h
            compare_display: both
            trend_polarity: higher_is_better
            sparkline: true
            colour_by: { warn_below: 99.8, critical_below: 99.5 }
          - type: meter
            title: Checkout Memory
            span: 4
            metric: runtime.memory.used_gb
            agg: avg
            unit: GB
            of: 64
            style: linear
            colour_by: { warn_above: 50, critical_above: 60 }
          - type: meter
            title: DB Connection Pool
            span: 4
            metric: pg.pool.utilization
            agg: avg
            unit: "%"
            of: 100
            style: radial
            colour_by: { warn_above: 75, critical_above: 90 }
      - height: medium
        widgets:
          - type: pie
            title: Requests by Service
            span: 5
            metric: http.requests.total
            group_by: [service]
            agg: sum
            unit: req
            pie_style: donut
            show_total: true
          - type: bar
            title: Throughput by Region & Status
            span: 7
            metric: http.responses.rate
            group_by: [region, status]
            agg: avg
            unit: req/s
            orientation: vertical
            bar_mode: grouped
            category_by: region
            series_by: status
      - height: medium
        widgets:
          - type: table
            title: Service SLO Breakdown
            span: 12
            limit: 5
            sort: { column: rps, direction: desc }
            columns:
              - { id: rps, label: Throughput, query: svc_rps, unit: req/s, sparkline: true }
              - id: p99
                label: p99 Latency
                query: svc_p99
                unit: ms
                sparkline: true
                colour_by: { warn_above: 150, critical_above: 250 }
              - id: err
                label: Error Rate
                query: svc_err
                unit: "%"
                colour_by: { warn_above: 0.5, critical_above: 1.5 }
```

</details>

### 2. Time Series & Trends

Covers `timeseries` (multi-series with dashed `compare: 24h` baseline overlay plus `deployment` and `incident` `annotations`), `stacked_area` (`stack_mode: percent` 100% normalized share), `quantile_band` (`p50`/`p95`/`p99` fan), and `timeseries` with horizontal `threshold` reference lines.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-timeseries-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-timeseries-light.png">
  <img alt="Observe iOS Time Series and Trends widgets: timeseries with compare and annotations, stacked_area, quantile_band, threshold" src="docs/images/widgets/gallery-timeseries-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: timeseries-trends
title: Time Series & Trends
project: observe-prod
range: 1h
queries:
  deploys: { source: logs, q: deploy }
  incidents: { source: logs, levels: [error], q: incident }
sections:
  - id: trends
    title: Trends
    rows:
      - height: tall
        widgets:
          - type: timeseries
            title: Checkout p99 Latency
            span: 6
            metric: http.server.duration
            group_by: [region]
            agg: p99
            step: 3m
            unit: ms
            compare: 24h
            annotations:
              - { query: deploys, kind: deployment, label: Deploys }
              - { query: incidents, kind: incident, label: Incidents }
          - type: stacked_area
            title: Traffic Share by Service (100%)
            span: 6
            metric: http.requests.count
            group_by: [service]
            agg: sum
            step: 3m
            unit: req
            stack_mode: percent
      - height: medium
        widgets:
          - type: quantile_band
            title: API Latency Percentiles
            span: 6
            metric: http.server.duration
            aggs: [p50, p95, p99]
            step: 3m
            unit: ms
          - type: timeseries
            title: Error Budget Burn Rate
            span: 6
            metric: slo.error_budget.burn_rate
            agg: avg
            step: 3m
            unit: x
            threshold: { op: ">", value: 2.0, label: "Page threshold (2x)" }
```

</details>

### 3. Distributions & Correlation

Covers `histogram` (both frequency `bars` and cumulative `cdf` curves from DDSketch distributions), `box_plot` (grouped quartile whiskers by route), `heatmap` (`heatmap_mode: distribution` time-sliced latency density), `scatter` (paired `x_query`/`y_query` throughput vs latency), and `calendar_heatmap` (90-day UTC activity grid).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-distributions-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-distributions-light.png">
  <img alt="Observe iOS Distributions and Correlation widgets: histogram bars and CDF, box_plot, distribution heatmap, scatter, calendar_heatmap" src="docs/images/widgets/gallery-distributions-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: distributions
title: Distributions & Correlation
project: observe-prod
range: 1h
queries:
  throughput_rps: { metric: http.server.rps, group_by: [service], agg: rate }
  latency_p99: { metric: http.server.duration, group_by: [service], agg: p99 }
sections:
  - id: distributions
    title: Distributions
    rows:
      - height: medium
        widgets:
          - type: histogram
            title: Checkout Latency Histogram
            span: 6
            metric: http.server.duration
            unit: ms
            histogram_mode: bars
          - type: histogram
            title: Cumulative Latency (CDF)
            span: 6
            metric: http.server.duration
            group_by: [region]
            unit: ms
            histogram_mode: cdf
      - height: medium
        widgets:
          - type: box_plot
            title: Endpoint Latency Quartiles
            span: 6
            metric: http.server.duration
            group_by: [route]
            unit: ms
          - type: heatmap
            title: Latency Distribution Over Time
            span: 6
            metric: http.server.duration
            heatmap_mode: distribution
            step: 5m
            unit: ms
      - height: tall
        widgets:
          - type: scatter
            title: Throughput vs p99 Latency
            span: 6
            step: 5m
            x_query: throughput_rps
            y_query: latency_p99
            x_label: Throughput
            y_label: p99 Latency
            x_unit: req/s
            y_unit: ms
          - type: calendar_heatmap
            title: 90-Day Deploy & Incident Activity
            span: 6
            range: 2160h
            metric: deployments.daily.count
            agg: sum
            unit: deploys
            time_zone: UTC
            week_start: monday
```

</details>

### 4. Operations, Logs, Alerts & Traces

Covers `state_timeline` (disjoint `state_map` availability bands), `status_grid` (freshness-gated severity tiles), `log_volume` (stacked log rates), `log_stream` (live SSE tail), `alert_status` and `alert_list` (firing/pending/healthy monitors), `issue_list` (unresolved error groups with 24h sparklines), `transactions` (slowest endpoints), and `session_health` (crash-free release adoption).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-operations-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-operations-light.png">
  <img alt="Observe iOS Operations, Logs, Alerts and Traces widgets: state_timeline, status_grid, log_volume, log_stream, alert_status, alert_list, issue_list, transactions, session_health" src="docs/images/widgets/gallery-operations-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: operations
title: Operations, Logs, Alerts & Traces
project: observe-prod
range: 1h
sections:
  - id: ops
    title: Operations
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            title: Service Availability Timeline
            span: 7
            metric: service.probe.state
            group_by: [service]
            agg: last
            step: 5m
            state_map:
              - { value: 1, label: Healthy, tone: healthy }
              - { value: 2, label: Degraded, tone: warning }
              - { value: 3, label: Maintenance, tone: info }
              - { value: 0, label: Down, tone: critical }
          - type: status_grid
            title: Regional Edge Nodes
            span: 5
            metric: edge.node.cpu
            group_by: [region]
            agg: last
            unit: "%"
            freshness: 5m
            status_sort: severity
            tile_values: true
            colour_by: { warn_above: 75, critical_above: 90 }
      - height: medium
        widgets:
          - { type: log_volume, title: Structured Log Volume, span: 5, levels: [info, warn, error] }
          - { type: log_stream, title: Live Checkout Logs, span: 7, levels: [info, warn, error], limit: 40 }
      - height: medium
        widgets:
          - { type: alert_status, title: Alert Status, span: 4 }
          - { type: alert_list, title: Active Alert Rules, span: 8, limit: 4 }
      - height: medium
        widgets:
          - { type: issue_list, title: Top Unresolved Issues, span: 4, status: unresolved, order_by: events, limit: 3 }
          - { type: transactions, title: Slowest Endpoints, span: 4, limit: 4 }
          - { type: session_health, title: iOS Release Health, span: 4, project: observe-ios, env: prod, limit: 3 }
```

</details>

### 5. Mermaid Diagrams & Trace Topology

Covers `diagram` across all four locally rendered Mermaid syntaxes (`flowchart`, `architecture-beta`, `sequenceDiagram`, and `stateDiagram-v2`) with live metric overlays and threshold tinting (zero `WKWebView`, zero network fetches), plus `service_graph` for trace-derived service dependencies.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-diagrams-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-diagrams-light.png">
  <img alt="Observe iOS Mermaid Diagrams and Trace Topology widgets: flowchart, architecture-beta, sequenceDiagram, stateDiagram-v2, and service_graph" src="docs/images/widgets/gallery-diagrams-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: topology
title: Mermaid Diagrams & Trace Topology
project: observe-prod
range: 1h
queries:
  edge_p95: { metric: edge.request.duration, agg: p95 }
  checkout_p99: { metric: http.server.duration, agg: p99 }
  checkout_rps: { metric: http.server.rps, agg: rate }
  stripe_p95: { metric: stripe.authorize.duration, agg: p95 }
  db_p95: { metric: db.query.duration, agg: p95 }
sections:
  - id: topology
    title: Topology
    rows:
      - height: tall
        widgets:
          - type: diagram
            title: Checkout Pipeline (flowchart)
            span: 6
            mermaid: |
              flowchart LR
                edge[Edge Gateway] req@--> api[Checkout API]
                api pay@--> stripe[Payments]
                api inv@--> stock[(Inventory)]
            bindings:
              - { target: edge, query: edge_p95, unit: ms, warn_above: 60 }
              - { target: api, query: checkout_p99, unit: ms, warn_above: 140 }
              - { target: req, query: checkout_rps, unit: req/s }
          - type: diagram
            title: Payment Authorization (sequenceDiagram)
            span: 6
            mermaid: |
              sequenceDiagram
                participant API as Checkout
                participant Pay as Stripe
                participant DB as Ledger
                %% observe-id: authorize
                API->>Pay: Authorize Card
                Pay-->>API: Approved
                %% observe-id: commit
                API->>DB: Write Order
                DB-->>API: Committed
            bindings:
              - { target: API, query: checkout_p99, unit: ms, warn_above: 140 }
              - { target: authorize, query: stripe_p95, unit: ms, warn_above: 180 }
              - { target: commit, query: db_p95, unit: ms, warn_above: 30 }
      - height: tall
        widgets:
          - type: service_graph
            title: Trace-Derived Service Dependencies
            span: 12
            limit: 12
```

</details>

### 6. Analysis, Geography & Notes

Covers `treemap` (two-level `service`/`pod` squarified hierarchy), `funnel` (ordered conversion stages with step conversion and drop-off rates), `geo_map` (100% offline Natural Earth choropleth over `world`, `us_states`, or `europe` ISO codes with ranked list), and `note` (sanitized GitHub-Flavored Markdown runbooks with headings, code, lists, and tables).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/widgets/gallery-analysis-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/widgets/gallery-analysis-light.png">
  <img alt="Observe iOS Analysis, Geography and Notes widgets: treemap, funnel, geo_map, and Markdown note" src="docs/images/widgets/gallery-analysis-dark.png" width="100%">
</picture>

<details>
<summary>Example YAML</summary>

```yaml
version: 1
dashboard: analysis
title: Analysis, Geography & Notes
project: observe-prod
range: 1h
queries:
  stage_cart: { metric: checkout.funnel.cart, agg: sum }
  stage_shipping: { metric: checkout.funnel.shipping, agg: sum }
  stage_payment: { metric: checkout.funnel.payment, agg: sum }
  stage_confirmed: { metric: checkout.funnel.confirmed, agg: sum }
sections:
  - id: analysis
    title: Analysis
    rows:
      - height: tall
        widgets:
          - type: treemap
            title: Cluster Memory by Service & Pod
            span: 6
            metric: k8s.pod.memory.used_bytes
            group_by: [service, pod]
            agg: sum
            unit: bytes
            treemap_colour: parent
          - type: funnel
            title: Checkout Conversion Funnel
            span: 6
            unit: sessions
            funnel_layout: vertical
            steps:
              - { id: cart, label: Cart Viewed, query: stage_cart }
              - { id: shipping, label: Shipping Entered, query: stage_shipping }
              - { id: payment, label: Payment Attempted, query: stage_payment }
              - { id: confirmed, label: Order Confirmed, query: stage_confirmed }
      - height: tall
        widgets:
          - type: geo_map
            title: Global Edge p95 Latency
            span: 8
            metric: edge.request.duration
            group_by: [country]
            map_scope: world
            region_dimension: country
            top: 8
            agg: p95
            unit: ms
          - type: note
            title: Checkout Runbook
            span: 4
            markdown: |
              ### On-Call Runbook · `checkout-api`

              - Verify `payments/stripe-5xx` alert status
              - Compare `us-east` vs `eu-west` p99 latency

              | Severity | Target SLO | Escalation |
              | --- | --- | --- |
              | Warning | `p99 > 150ms` | `#checkout-ops` |
              | Critical | `p99 > 250ms` | PagerDuty Primary |
```

</details>

## Package Layout

- `Package.swift` — Swift 6 package targeting iOS 18+ and macOS 26+ with strict concurrency enabled as a compiler error (`swiftLanguageModes: [.v6]`).
- `Sources/ObserveKit/` — `ObserveClient`, generated OpenAPI DTOs, domain models, `TimeRange`, and `Loadable`. Foundation-only; no SwiftUI/UIKit dependency.
- `Sources/ObserveUI/` — design tokens, `ObserveChart` Swift Charts wrapper, and shared UI components. Depends on `ObserveKit`.
- `Sources/ObserveFeatures/` — `@MainActor @Observable` stores and SwiftUI views. Depends on `ObserveKit` and `ObserveUI`.
- `Sources/ObserveTestKit/` — test-only fakes and contract fixtures (not exported as a library product so the app target cannot link it). Depends on `ObserveKit`.
- `Tests/` — Swift Testing (`import Testing`, `@Test`, `#expect`) test targets for all four modules (`ObserveKitTests`, `ObserveUITests`, `ObserveFeaturesTests`, `ObserveTestKitTests`).
- `App/` — XcodeGen project (`App/project.yml`, regenerated via `task app:project`) generating three targets from the local `..` SwiftPM package: `ObserveApp` (iOS 18+, `games.cafecito.platform.observe`), `ObserveMacApp` (macOS 26+, `games.cafecito.platform.observe.mac`), and `ObserveWidgets` (multiplatform iOS + macOS widget extension). Subsequent feature work lives inside `Sources/` and `Tests/` and does not require editing the Xcode project.

## Commands

Run from the repository root on macOS (Xcode 27+ / Swift 6+, Task, SwiftLint, XcodeGen):

- `task app:check-xcode` — verifies the active Xcode meets the minimum Xcode 27.0+ floor (runs automatically before build, test, and project generation tasks).
- `task app:build` — builds `ObserveApp`, then prepares all four SwiftPM test targets for one available iOS Simulator.
- `task app:test` — runs all four Swift Testing suites on an available iOS Simulator (override with `IOS_DESTINATION='platform=iOS Simulator,name=...'`).
- `task app:test:without-building` — runs suites already prepared by `task app:build`; CI uses this to avoid compiling the package graph twice.
- `task app:mac:build` — builds `ObserveMacApp` (plus embedded `ObserveWidgets.appex`), then prepares all four SwiftPM test targets natively for macOS (`platform=macOS`).
- `task app:mac:test` — runs all four Swift Testing suites natively on macOS (`platform=macOS`).
- `task app:mac:test:without-building` — runs macOS suites already prepared by `task app:mac:build`; `mac-checks` CI uses this to avoid compiling the package graph twice.
- `task app:render-showcase` — renders all 7 dashboard widget showcase compositions in Dark and Light modes (14 PNGs covering all 28 widget types) into `app/docs/images/widgets/` using the production SwiftUI views on an iOS Simulator.
- `task app:lint` — runs `swiftlint lint --strict --config .swiftlint.yml`.
- `task app:format` — formats all Swift files in `app/` using `swift format`.
- `task app:format:check` — verifies Swift formatting without modifying files.
- `task app:project` — regenerates `app/App/ObserveApp.xcodeproj` from `app/App/project.yml`.
- `task app:fastlane:test` — syntax-checks Fastlane Ruby files and runs helper unit tests (no Apple credentials needed).
- `task app:fastlane:dry-run` — runs `fastlane ios dry_run` to validate the iOS SDK floor, AppIcon asset, Ruby syntax, and helper tests without Apple credentials.
- `task app:mac:fastlane:dry-run` — runs `fastlane mac dry_run` to validate the macOS SDK floor, Mac `project.yml`/entitlements/Sparkle alignment, Ruby syntax, helper tests, appcast tests, and notarization and appcast command construction without Apple credentials.
- `task app:match:setup` — provisions or updates the App Store provisioning profiles for `games.cafecito.platform.observe` and `games.cafecito.platform.observe.widgets` in `cafecito-games/ios-certificates` (`readonly:false`) via Boveda.
- `task app:match:readonly` — syncs the App Store certificate and provisioning profiles read-only via Boveda.
- `task app:match:refresh` — force-regenerates the App Store provisioning profiles (`readonly:false force:true`) after an App ID capability change.
- `task app:testflight` — builds a signed Release `.ipa` and uploads **Observe GuardTower** (`games.cafecito.platform.observe`) to **internal TestFlight** via Boveda.
- `task app:mac:match:setup` / `task app:mac:match:readonly` — provisions or read-only syncs the Developer ID Application certificate and Direct macOS provisioning profiles for `games.cafecito.platform.observe.mac` and `games.cafecito.platform.observe.mac.widgets`.
- `task app:mac:build:signed` — builds and Developer ID signs `Observe.app` + embedded `ObserveWidgets.appex` via Fastlane and Boveda.
- `task app:mac:dmg` — packages a built `Observe.app` into a drag-to-Applications `.dmg` (`Observe.dmg`) with custom Retina backdrop, Finder layout, and volume icon.
- `task app:mac:notarize` — notarizes and staples `Observe.app`, packages `Observe.zip` and signed `Observe.dmg`, and notarizes + staples `Observe.dmg` via Apple `notarytool --wait` (supports `dry_run:true`).
- `task app:mac:appcast` — EdDSA-signs the stapled `Observe-<version>.zip` with the Sparkle key from Boveda and writes `appcast.xml` (supports `dry_run:true`).
- `task app:mac:verify` — verifies a built `.dmg`, `.zip`, or `.app` via `app/scripts/verify-mac-artifact.sh` (`codesign --verify --deep --strict`, Hardened Runtime, entitlements, the embedded Sparkle updater and its `SU*` Info.plist keys, `Applications` symlink, `stapler validate`, `spctl --assess`, and `--smoke-launch`).
- `task app:fixtures` — **Linux or macOS (Go 1.26+, no Xcode required)**: starts a live `observe-server`, seeds known telemetry, and captures populated, deterministic cross-midnight (`logs_midnight*.json`), and empty JSON contract fixtures into `app/Sources/ObserveTestKit/Fixtures/`. To refresh only the deterministic UTC-midnight fixtures without touching existing populated fixtures, run `go run -trimpath ./internal/tools capture-ios-fixtures --only-midnight --out ../app/Sources/ObserveTestKit/Fixtures` from `server/`. Drift against the live server is checked by `go test ./internal/tools/...` (`task server:test:race`).

All `xcodebuild` commands and Fastlane archive/IPA outputs write to `app/.build/` (`app/.build/DerivedData` and `app/.build/fastlane`, both gitignored) instead of `~/Library/Developer/Xcode/DerivedData`, keeping worktrees self-contained.

## TestFlight Publishing (Internal Only)

**Observe GuardTower** (`games.cafecito.platform.observe`) is distributed to **internal TestFlight testers only**. `app/fastlane/Fastfile` sets `distribute_external: false`, `notify_external_testers: false`, and `skip_waiting_for_build_processing: true`, and never attaches external beta groups.

See [`docs/runbooks/ios-signing.md`](../docs/runbooks/ios-signing.md) for iOS signing/TestFlight setup and [`docs/runbooks/mac-signing.md`](../docs/runbooks/mac-signing.md) for macOS Developer ID signing, notarization, stapling, clean-machine verification, and Mac signing canary triage.

### Prerequisites

- Xcode 27+ (matching `app/App/project.yml`; iPhoneOS and macOS SDK 27.0+ enforced by `ObserveFastlane::MIN_IOS_SDK_VERSION` and `ObserveFastlane::MIN_MACOS_SDK_VERSION` in `app/fastlane/release_helpers.rb`)
- Fastlane (`app/fastlane/.fastlane-version` pins the CI version), XcodeGen, and the Boveda CLI (`boveda`) enrolled against `https://vault.uzir.net` (or exported Fastlane env vars)
- SSH access to `git@github.com:cafecito-games/ios-certificates.git` (or override via `MATCH_GIT_URL`)

### Boveda Secret Layout

`app/scripts/with-ios-secrets.sh` fetches only the required secrets via `boveda secret get --out-file --mode 0600` from project `cafecito` (`OBSERVE_BOVEDA_PROJECT`), environment `prod` (`OBSERVE_BOVEDA_ENV`), path `/signing/apple` (`OBSERVE_BOVEDA_PATH`), and optional `OBSERVE_BOVEDA_PROFILE`:

| Boveda key (`cafecito/prod/signing/apple`) | Fastlane / CI env var | Notes |
| --- | --- | --- |
| `appstore_connect_key_id` | `APP_STORE_CONNECT_API_KEY_ID` | App Store Connect Team API Key ID |
| `appstore_connect_issuer_id` | `APP_STORE_CONNECT_API_KEY_ISSUER_ID` | App Store Connect Issuer UUID |
| `appstore_connect_private_key_base64` | `APP_STORE_CONNECT_API_KEY_PATH` | Decoded to a mode-0600 temp `.p8` file and removed on exit |
| `match_password` | `MATCH_PASSWORD` | Passphrase decrypting `cafecito-games/ios-certificates` |
| `match_ssh_private_key_base64` | `MATCH_SSH_PRIVATE_KEY` | Base64-encoded read-only deploy key for CI access to `ios-certificates` |

`APPLE_TEAM_ID` is optional: when not explicitly set, Fastlane resolves it automatically from `match` (`sigh_games.cafecito.platform.observe_appstore_team-id`). Local Debug and iOS Simulator builds (`task app:build`, `task app:test`) remain completely unsigned and require zero Apple credentials.

### Publishing from a Mac

First-time provisioning of the App Store profile for `games.cafecito.platform.observe` (requires write access to `cafecito-games/ios-certificates`):

```sh
task app:match:setup
```

Build and upload to internal TestFlight (auto-increments `CURRENT_PROJECT_VERSION` from `latest_testflight_build_number + 1`, falling back to `1` on the first upload):

```sh
task app:testflight
```

Override marketing version or build number when needed:

```sh
VERSION=0.2.0 task app:testflight
VERSION=0.2.0 BUILD_NUMBER=42 task app:testflight
```

### GitHub Actions Release Pipeline

- `.github/workflows/pr-checks.yml` gates PRs touching `app/` with both `ios-checks` and `mac-checks` on `xcode-27`, using `.github/scripts/select-xcode.sh` for fail-closed SDK-floor selection.
- `.github/workflows/ios-testflight.yml` runs on `xcode-27` via `workflow_dispatch` or `workflow_call`, pins Fastlane from `app/fastlane/.fastlane-version`, selects an Xcode satisfying `ObserveFastlane::MIN_IOS_SDK_VERSION`, builds/uploads to internal TestFlight, and retains `*.dSYM.zip` for 90 days.
- `.github/workflows/mac-release.yml` runs on `xcode-27` via `workflow_dispatch` or `workflow_call` (with optional `dry_run` and `upload_to_release` inputs), builds, Developer ID signs, notarizes, and staples `Observe-<version>.dmg` (drag-to-Applications installer) and `Observe-<version>.zip`, verifies Gatekeeper (`spctl --assess`), stapling, strict code signatures, and a clean-machine launch in a separate credential-free `verify-clean-machine` job, EdDSA-signs the `.zip` and generates the Sparkle `appcast.xml`, and optionally attaches the verified assets and the appcast to GitHub Release `v<version>`. `.github/workflows/release.yml` calls it for every non-prerelease tag when the repository variable `MAC_RELEASE_ENABLED` is `true`.
- Both release workflows and the signing canary share the protected `ios-release` environment. Authentication uses Boveda OIDC (`cafecito-games/boveda/action` with `vars.BOVEDA_URL`, `vars.BOVEDA_IDENTITY_ID`, and optional `vars.BOVEDA_PROJECT` defaulting to `cafecito`, `vars.BOVEDA_ENV` defaulting to `prod`, `vars.BOVEDA_PATH` defaulting to `/signing/apple`), falling back to direct environment secrets `APPSTORE_CONNECT_KEY_ID`, `APPSTORE_CONNECT_ISSUER_ID`, `APPSTORE_CONNECT_PRIVATE_KEY_BASE64`, `MATCH_PASSWORD`, and `MATCH_SSH_PRIVATE_KEY` (plus optional `APPLE_TEAM_ID` / `MATCH_KEYCHAIN_PASSWORD`).
- `.github/workflows/release.yml` calls `ios-testflight.yml` after `goreleaser` only when repository variable `IOS_TESTFLIGHT_ENABLED` is set to `true`, so Linux Go and Docker releases remain unaffected if iOS signing secrets are not yet configured.
- `.github/workflows/ios-signing-canary.yml` runs monthly and on demand on `xcode-27`, running parallel iOS (`signing-canary`) and macOS (`mac-signing-canary`) read-only signing syncs and signed Release archives without uploading or notarizing, opening or updating an alert issue on failure.

### App Icon

`app/App/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png` is a deterministic 1024×1024 opaque RGB PNG generated by `python3 app/scripts/generate-app-icon.py`.

## Isolation from Go CI

`app/` sits completely outside the Go module graph (no `go.mod` reference and no `embed` path). `task ci` remains Go-only and runs on Linux without requiring a Mac.

## Policies

### Versioning

Unlike `sdk/go` (`sdk/go/vX.Y.Z`) and `scout` (`scout/vX.Y.Z`), which are Go modules consumed via `go get`, the Apple apps are distributed through TestFlight, the App Store, and notarized macOS builds, and generate their client directly from this repository's OpenAPI document. They are **versioned with the Observe server** (root `vX.Y.Z` release tags, with `MARKETING_VERSION` aligned to the server version monotonically increasing `CURRENT_PROJECT_VERSION` build numbers on iOS, and a macOS `CFBundleVersion` equal to `MARKETING_VERSION` because Sparkle orders updates by it) rather than carrying separate `app/vX.Y.Z` tags.

### Copyright Headers

Every Swift source file in `app/` carries the same MIT SPDX header as Go files:

```swift
// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT
```

For `app/Package.swift`, `// swift-tools-version: 6.0` remains on line 1 as required by SwiftPM, followed immediately by the two-line copyright header. Enforcement lives in `app/.swiftlint.yml` (`file_header` rule, run via `task app:lint`); the Go-specific `task header:check` and `task header:fix` commands remain Go-only.
