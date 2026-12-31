# Alert Rule Submission Guide

Observe evaluates alert rules from two sources: operator-owned rules in `observe.yaml` and
per-repository rule sets submitted from a service's own `alerts.yaml` via `observe alerts submit`.
Notifications route to named Discord destinations that the operator controls, so a service
repository chooses *where* its alerts go without ever holding a webhook URL, bot token, or channel
ID.

This guide has two halves:

- **[For operators](#for-operators)** — declare notification destinations, enable the write path,
  understand startup checks, and inspect stored rule sets.
- **[For rule authors](#for-rule-authors)** — write `alerts.yaml`, discover destinations, check
  changes before applying them, and wire CI.

For architectural rationale and design alternatives, see the
[Alert Rule Submission design document](superpowers/specs/2026-12-08-alert-rule-submission-design.md).

---

## For operators

Nothing about an existing Observe deployment changes until you opt in. To accept submitted rule sets,
declare named notification destinations and configure an admin token in `observe.yaml`.

### 1. Declare notification destinations (`alerts.notifiers`)

Define destinations under `alerts.notifiers` in `observe.yaml`. Each key is a destination name
matching `^[a-z0-9][a-z0-9_-]{0,63}$`. Every secret stays in an environment variable
(`webhook_url_env` for webhook mode, `bot_token_env` for bot mode) — never inline secrets in
`observe.yaml`.

Exactly **one** destination must carry `default: true`. Startup fails closed if zero or more than
one destination is marked default, or if a referenced secret environment variable is unset or empty.

Observe also resolves each Discord destination's credential while it builds notifiers at startup, so
a webhook URL that is missing or is not a Discord webhook URL, a missing bot token, a bot-mode
destination without `channel_id`, or an unsupported `mode` refuses to boot. Alert delivery problems
surface before the deployment is live rather than on every notification once an alert finally fires.

> **Delivery runs in-process.** Both `mode: webhook` and `mode: bot` post to Discord's REST API
> directly from `observe-server` using the
> [`vox` client library](https://github.com/cafecito-games/vox), so no `vox` binary needs to be
> installed and alerting works unchanged in the distroless container image. Bot mode is HTTP-only
> and never opens a Discord Gateway session. Embeds are clipped to Discord's documented limits and
> markdown is escaped in every embed text slot, because alert summaries and group keys carry
> untrusted telemetry such as captured issue titles and metric label values.

<!-- example-operator-config:start -->
```yaml
server:
  ingest_addr: ":8080"
  query_addr: "127.0.0.1:8081"
  query_token_env: OBSERVE_QUERY_TOKEN
  admin_token_env: OBSERVE_ADMIN_TOKEN

storage:
  data_dir: /var/lib/observe

projects:
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_GAME_SERVER]

alerts:
  eval_interval: 15s
  notifiers:
    game-alerts:
      type: vox
      mode: webhook
      webhook_url_env: DISCORD_GAME_ALERTS_WEBHOOK
      default: true
    infra-critical:
      type: vox
      mode: bot
      bot_token_env: DISCORD_BOT_TOKEN
      channel_id: "123456789012345678"
  rules:
    # Operator-owned infrastructure rules stay here and are never touched by submissions.
    - id: host-disk-full
      type: metric_threshold
      severity: critical
      project: game-server
      metric: host.disk.utilization
      agg: max
      window: 5m
      group_by: [server_id]
      op: ">"
      threshold: 90
      for: 5m
      repeat_interval: 1h
      notify_resolved: true
      notify: infra-critical
```
<!-- example-operator-config:end -->

> **Back-compatibility with singular `alerts.notifier`:** Existing configs that use the singular
> `alerts.notifier` block continue to work unchanged. Observe registers that notifier under the name
> `default` with `default: true`. Defining both `alerts.notifier` and `alerts.notifiers.default` is
> a fail-closed config error.

#### Apple Push Notification service (APNs) destinations

An `apns` notifier delivers alerts to enrolled Apple devices over HTTP/2 using an Apple `.p8`
ECDSA P-256 signing key (`signing_key_env` or `signing_key_file`). Because the iOS/iPadOS app and
native macOS app have distinct APNs topics (bundle IDs), configure `topics` keyed by platform
(`ios`, `macos`) so Observe resolves the `apns-topic` header server-side from each device's stored
platform:

<!-- example-apns-operator-config:start -->
```yaml
server:
  ingest_addr: ":8080"
  query_addr: "127.0.0.1:8081"
  query_token_env: OBSERVE_QUERY_TOKEN
  admin_token_env: OBSERVE_ADMIN_TOKEN

storage:
  data_dir: /var/lib/observe

projects:
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_GAME_SERVER]

alerts:
  eval_interval: 15s
  notifiers:
    game-alerts:
      type: vox
      mode: webhook
      webhook_url_env: DISCORD_GAME_ALERTS_WEBHOOK
      default: true
    apple-push:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      topics:
        ios: com.cafecito.observe
        macos: com.cafecito.observe.mac
      signing_key_env: APNS_SIGNING_KEY
```
<!-- example-apns-operator-config:end -->

- **Per-device topic routing:** Clients declare their `platform` (`ios` or `macos`) when calling
  `POST /v1/devices/push`; the client never asserts its own APNs topic. Observe resolves `apns-topic`
  server-side for each device row.
- **Backwards compatibility:** Existing single-bundle configs that set `bundle_id` (or its alias
  `topic`) continue to work unchanged as the `ios` topic, and pre-upgrade device rows with no stored
  platform resolve to `ios`. You can also keep `bundle_id` for `ios` and add `topics.macos` alongside
  it; setting `bundle_id`/`topic` and `topics.ios` to different values fails closed at startup.
- **Fail-closed registration and error isolation:** Registering a push token for an unsupported
  platform (`400`) or a platform with no configured APNs topic (`422`) is rejected with a
  `body.platform` field path error and never falls back to another platform's topic. If APNs returns
  `DeviceTokenNotForTopic` or `BadDeviceToken`, Observe clears only the failing device's token and
  logs topic mismatches distinctly (`WARN`, `failure_kind=topic_mismatch`) from stale tokens.

### 2. Enable the write path (`server.admin_token_env`)

Rule-set writes (`PUT /v1/alerts/rulesets/{name}` and `DELETE /v1/alerts/rulesets/{name}`) require a
dedicated admin bearer token, separate from `server.query_token_env`. The query token is shared with
Grafana, the TUI, and teammates; none of those should be able to install or delete paging rules.

Configure it in `observe.yaml`:

```yaml
server:
  query_token_env: OBSERVE_QUERY_TOKEN
  admin_token_env: OBSERVE_ADMIN_TOKEN
```

(`server.admin_token` is also accepted for local development or tests, though `admin_token_env` is
recommended in production.)

- **Without an admin token configured**, every write endpoint returns **`501 Not Implemented`**
  (`write path is disabled: configure server.admin_token or server.admin_token_env`). The write path
  never falls open.
- **With an admin token configured**, requests presenting a missing token return `401 Unauthorized`,
  and requests presenting the query token or any wrong token return **`403 Forbidden`**.
- **Read endpoints** (`GET /v1/alerts/rulesets`, `GET /v1/alerts/rulesets/{name}`, and
  `GET /v1/alerts/notifiers`) accept either the query token or the admin token.

### 3. Operator rules stay operator-owned

Rules declared under `alerts.rules` in `observe.yaml` are never modified, overwritten, or pruned by
`observe alerts submit` or `observe alerts rulesets delete`. At the top of each evaluation pass, the
evaluator loads stored rule sets from `meta.db` and unions them with `alerts.rules`.

Submitted rule IDs are qualified as `<ruleset>/<id>`, so they cannot collide with bare operator rule
IDs (rule IDs in `alerts.yaml` forbid `/`). If a submitted rule's qualified ID collides with an
existing rule in `observe.yaml` or another rule set, the server rejects the entire submission with
`409 Conflict`.

### 4. Removing a destination referenced by stored rules

At startup, `observe serve` validates every stored rule in `meta.db` against `alerts.notifiers`. If
any stored rule names a destination that was removed from `observe.yaml`, **the server refuses to
start** and prints every offending rule and destination:

```text
validate stored alert rule sets: stored alert rules reference unknown notifier destinations: game-server/high-error-rate (destination "infra-critical") (configured destinations: game-alerts)
```

Observe fails closed here on purpose: silently falling back to the default destination could route a
critical page to the wrong channel.

**How to fix it:**

1. Temporarily keep the old destination name in `observe.yaml` (it can point at the replacement
   webhook/channel if needed) so the server can start.
2. Update the offending rule set to point at a remaining destination and run `observe alerts submit`,
   or remove the rule set altogether with `observe alerts rulesets delete <name>`.
3. Remove the retired destination from `observe.yaml` and restart `observe serve`.

### 5. Where rule sets live and how to inspect them

Submitted rule sets are stored in the `alert_rulesets` table inside `meta.db` (under
`storage.data_dir`). Each row holds:

- **`name`** — the rule set name (`ruleset` from `alerts.yaml`), primary key.
- **`revision`** — an integer starting at `1` that increments on every successful replace, giving a
  quick signal of whether a rule set has changed.
- **`updated_ts`** — timestamp of the last replace.
- **`source`** — advisory provenance string recorded at submit time. By default the CLI sets this to
  `<user>@<host>, git <short-sha>` inside a Git repository (or `<user>@<host>` outside Git); CI jobs
  can override it with `--source`.
- **`rules_json`** — canonical JSON array of the rule set's rules.

Inspect or delete stored rule sets with the CLI:

```sh
observe alerts rulesets
observe alerts rulesets show game-server
observe alerts rulesets delete game-server --admin-token "$OBSERVE_ADMIN_TOKEN"
```

Example `observe alerts rulesets` output:

```text
NAME         REVISION  RULES  UPDATED               SOURCE
game-server  1         4      2026-12-08T12:37:20Z  alice@workstation, git 7eeefd9
```

### 6. Protecting alerts from anomalous public telemetry (`projects[].anomaly_quarantine`)

When a public project configures `projects[].anomaly_quarantine` in `observe.yaml`, roll it out in
two stages:

1. Start in `mode: observe` to let baselines warm up (`min_baseline_samples`, default `20`;
   observations before warm-up report `observe.ingest.anomalies_detected{outcome="insufficient_baseline"}`
   and are never flagged) and monitor `observe.ingest.anomalies_detected{project_id, outcome="observed"}`.
   In `observe` mode, flagged batches still write to normal partitions and fire normal alert rules.
2. Switch to `mode: isolate` once thresholds are calibrated. Isolated suspect batches are excluded
   atomically from daily partitions and `metric_series`, so `alerts.Evaluator` never sees them and
   false threshold alerts cannot fire. Scrubbed summaries (without IPs, credentials, or raw
   attachment bytes) are stored in `meta.db` under `max_quarantine_bytes` (default `16 MiB`) and
   `ttl` (default `24h`) for authorized operator inspection via `GET /v1/quarantine` (requiring the
   Query bearer token or a device token with the `query` grant). If quarantine storage fills or is
   unavailable, suspect batches are dropped fail-closed with `429` (`quarantine_budget_exhausted`)
   rather than leaking into normal rollups or alerts.

You can alert on anomaly isolation pressure using Observe's built-in self-telemetry metrics on the
reserved `observe` project: `observe.ingest.anomalies_detected` (grouped by `project_id`,
`outcome`), `observe.ingest.quarantine_bytes` (by `project_id`), and
`observe.ingest.project_rejections` (`reason: quarantine_budget_exhausted`).

---

## For rule authors

Check an `alerts.yaml` into your service repository alongside the code it monitors, validate it in
CI, and publish it with `observe alerts submit`.

### Important: `submit` prunes rules removed from `alerts.yaml`

> **Read this before running `observe alerts submit`.**
>
> `observe alerts submit` is a **declarative replace** of the named `ruleset`. Your `alerts.yaml` is
> the source of truth for that rule set:
>
> - Any rule previously stored under that `ruleset` that you **remove from `alerts.yaml` is deleted
>   from the server** on the next submit.
> - Deleting a rule drops its rows from `alert_states`.
> - If a deleted rule was currently **firing**, Observe emits a **resolved** notification to Discord
>   naming the deletion as the cause (`alert_history` is kept as an audit trail).
>
> This is what makes `git revert` + resubmit restore the exact previous server state. If you need to
> submit a subset of rules **without deleting** stored rules that are absent from the file, pass
> **`--prune=false`**:
>
> ```sh
> observe alerts submit --file alerts.yaml --prune=false
> ```
>
> Always run `observe alerts submit --dry-run` first when removing or renaming rules so you can
> review every deletion before it takes effect.

### 1. Discover available notification destinations

Ask the Observe server which destination names exist before writing `alerts.yaml`:

```sh
observe alerts notifiers
```

Real output from a server configured with the two destinations above:

```text
NAME            TYPE  MODE     DEFAULT
game-alerts     vox   webhook  true
infra-critical  vox   bot      false
```

`observe alerts notifiers` works with either your query token (`OBSERVE_TOKEN`) or admin token
(`OBSERVE_ADMIN_TOKEN`) and never exposes webhook URLs, bot tokens, environment variable names, or
channel IDs. Any rule that omits `notify` (and has no top-level `notify:` default) routes to the
destination marked `DEFAULT = true`.

### 2. Write `alerts.yaml`

Start by copying [`server/configs/alerts.example.yaml`](../server/configs/alerts.example.yaml) into your
repository as `alerts.yaml`. It includes one rule of each of Observe's six rule types
(`metric_threshold`, `log_rate`, `new_issue`, `absence`, `percent_change`, and
`seasonal_baseline`), Observe self-telemetry rules, and per-route span-derived latency and
error-rate rules:

<!-- example-alerts-yaml:start -->
```yaml
# Example repository alert rule set for Observe.
# Copy this file to alerts.yaml in your service repository, edit the ruleset,
# project, notify destinations, and rules, then check and submit it with:
#
#   observe alerts validate --file alerts.yaml
#   observe alerts submit --file alerts.yaml --dry-run
#   observe alerts submit --file alerts.yaml
#
# Destinations named in `notify:` are declared by the server operator under
# `alerts.notifiers` in observe.yaml (Discord `vox` webhooks/bots or Apple APNs
# push notifiers with per-platform `topics` for multiple bundle IDs such as
# `ios` and `macos`). Full documentation: docs/alerts.md

ruleset: game-server           # required; ^[a-z0-9][a-z0-9_-]{0,63}$
project: game-server           # default project for rules that omit `project`
notify: game-alerts            # default destination for rules that omit `notify`

rules:
  # 1. metric_threshold: alert when an aggregated metric crosses a threshold.
  - id: tick-overrun-p99       # effective ID becomes game-server/tick-overrun-p99
    type: metric_threshold
    severity: critical
    metric: game.tick.duration_ms
    agg: p99                   # count | sum | rate | avg | min | max | p50 | p95 | p99
    window: 1m                 # lookback window (default: 1m)
    where:
      service: gameserver
    group_by:
      - server_id
    op: ">"                    # > | >= | < | <= | ==
    threshold: 45
    for: 2m                    # condition must hold continuously before firing
    repeat_interval: 30m       # re-notify cadence while firing (default: 1h)
    notify_resolved: true

  # 2. log_rate: alert when matching log lines exceed a count in the window.
  - id: high-error-rate
    type: log_rate
    severity: critical
    levels: [error, fatal]
    service: gameserver
    window: 5m
    op: ">"
    threshold: 20
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical     # per-rule destination override
    mention_role_id: "123456789012345678"

  # 3. new_issue: alert when a previously unseen error group appears.
  - id: new-unhandled-exception
    type: new_issue
    severity: warning
    service: gameserver
    repeat_interval: 1h

  # 4. absence: dead-man switch when a metric stops reporting samples.
  - id: silent-node-1
    type: absence
    severity: critical
    metric: game.players
    where:
      server_id: node-1
    for: 2m
    repeat_interval: 30m
    notify_resolved: true

  # 5. Observe self-telemetry: alert when S3 archive sync fails.
  - id: observe-archive-sync-failed
    type: metric_threshold
    severity: critical
    project: observe
    metric: observe.archive.sync
    agg: sum
    window: 15m
    where:
      outcome: failed
    op: ">"
    threshold: 0
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
    notify: infra-critical

  # 6. Observe self-telemetry: alert when SDKs drop telemetry under rate-limit backoff.
  - id: observe-sdk-ratelimit-backoff
    type: metric_threshold
    severity: warning
    project: observe
    metric: observe.sdk.discarded
    agg: sum
    window: 5m
    where:
      reason: ratelimit_backoff
    op: ">"
    threshold: 0
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 7. Observe self-telemetry: alert when the ingest queue stays saturated.
  - id: observe-ingest-queue-high
    type: metric_threshold
    severity: critical
    project: observe
    metric: observe.ingest.queue_depth
    agg: max
    window: 5m
    op: ">="
    threshold: 1024
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 8. Observe self-telemetry: alert when an alert notifier fails delivery.
  - id: observe-alert-notifier-failed
    type: metric_threshold
    severity: critical
    project: observe
    metric: observe.alerts.notifications
    agg: sum
    window: 5m
    where:
      outcome: failed
    op: ">"
    threshold: 0
    for: 0s
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 9. Observe self-telemetry: alert when ingest rejects traffic by project and reason.
  - id: observe-ingest-project-rejections
    type: metric_threshold
    severity: warning
    project: observe
    metric: observe.ingest.project_rejections
    agg: sum
    window: 5m
    group_by:
      - project_id
      - reason
    op: ">"
    threshold: 0
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 10. Observe self-telemetry: alert when storage disk budget shedding activates.
  - id: observe-storage-disk-budget-shedding
    type: metric_threshold
    severity: critical
    project: observe
    metric: observe.storage.disk_budget_shedding
    agg: max
    window: 5m
    op: ">="
    threshold: 1
    for: 1m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 11. Span-derived latency: alert when per-route HTTP p95 duration exceeds 500 ms.
  - id: http-route-latency-p95
    type: metric_threshold
    severity: warning
    metric: span.duration
    agg: p95
    window: 5m
    where:
      span.op: http.server
    group_by:
      - span.route
    op: ">"
    threshold: 500             # span.duration unit is millisecond
    for: 5m
    repeat_interval: 30m
    notify_resolved: true

  # 12. Span-derived error rate: alert when per-route HTTP errors/second exceeds threshold.
  # Note: agg: rate evaluates absolute errors/second, not error percentage.
  - id: http-route-error-rate
    type: metric_threshold
    severity: critical
    metric: span.calls
    agg: rate
    window: 5m
    where:
      span.op: http.server
      span.outcome: error
    group_by:
      - span.route
    op: ">"
    threshold: 1               # > 1 error/second on any route
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical

  # 13. percent_change: alert when per-route HTTP p95 latency rises >50% versus the previous hour.
  - id: http-route-latency-regression
    type: percent_change
    severity: warning
    metric: span.duration
    agg: p95
    window: 1h
    where:
      span.op: http.server
    group_by:
      - span.route
    baseline: previous         # previous | lag
    op: ">"
    change_percent: 50         # +50% relative increase over baseline
    min_samples: 20            # minimum current-window samples (default: 10, 0 opts out)
    min_baseline_samples: 20   # minimum baseline-window samples (default: 10, 0 opts out)
    floor: 50                  # ignore current values <= 50 ms regardless of % change
    for: 5m
    repeat_interval: 1h
    notify_resolved: true

  # 14. seasonal_baseline: alert when hourly HTTP traffic deviates >30% from the
  #     same hour across the last 4 weeks (served from coarse rollup tiers).
  - id: http-route-traffic-seasonal
    type: seasonal_baseline
    severity: warning
    metric: span.calls
    agg: sum
    window: 1h
    where:
      span.op: http.server
    group_by:
      - span.route
    period: 168h               # fixed duration between prior windows (168h = 7 days)
    periods: 4                 # number of prior periods to compare (1..12)
    baseline_agg: median       # median (default) | avg
    band_percent: 30           # fire when |deviation| > 30% (or use band_absolute)
    min_periods: 3             # minimum usable prior periods required (default: periods)
    min_samples: 20            # minimum current-window samples (default: 10, 0 opts out)
    min_baseline_samples: 20   # minimum samples per prior period (default: 10, 0 opts out)
    floor: 50                  # ignore current values <= 50 regardless of deviation
    for: 15m
    repeat_interval: 1h
    notify_resolved: true
```
<!-- example-alerts-yaml:end -->

#### Naming and effective rule IDs

- **`ruleset`** must match `^[a-z0-9][a-z0-9_-]{0,63}$` (lowercase letters, digits, `-`, `_`; starts
  with a letter or digit; max 64 characters).
- Each rule **`id`** must match the same pattern, must be unique within the file, and **must not
  contain `/`**.
- On the server, every submitted rule's effective ID is **`<ruleset>/<id>`** (for example,
  `game-server/tick-overrun-p99`). That qualified ID is what appears in `observe alerts list`,
  `alert_states`, `alert_history`, and what you pass to `observe alerts test`:
  ```sh
  observe alerts test game-server/tick-overrun-p99
  ```

#### Rule defaults and required fields

Top-level `project` and `notify` apply to any rule that omits them. Unknown YAML fields are rejected
strictly. When omitted on a rule, Observe defaults `severity` to `warning`, `repeat_interval` to
`1h`, `window` to `1m` (for `metric_threshold`, `log_rate`, `percent_change`, and
`seasonal_baseline`), `min_samples` / `min_baseline_samples` to `10` (for `percent_change` and
`seasonal_baseline`, with `floor` defaulting to `0`), and `baseline_agg` to `median` (for
`seasonal_baseline`, with `min_periods` defaulting to `periods`).

| Rule type | Required fields | Optional filters / knobs |
| --- | --- | --- |
| `metric_threshold` | `id`, `metric`, `agg`, `op` (`>`, `>=`, `<`, `<=`, `==`) | `project`, `window`, `where`, `group_by`, `threshold`, `for`, `repeat_interval`, `notify_resolved`, `notify`, `mention_role_id` |
| `log_rate` | `id`, `op` (`>`, `>=`, `<`, `<=`, `==`) | `project`, `levels`, `service`, `server_id`, `q` (FTS5 query), `window`, `threshold`, `for`, `repeat_interval`, `notify_resolved`, `notify`, `mention_role_id` |
| `new_issue` | `id` | `project`, `service`, `repeat_interval`, `notify`, `mention_role_id` |
| `absence` | `id`, `metric` | `project`, `where`, `for`, `repeat_interval`, `notify_resolved`, `notify`, `mention_role_id` |
| `percent_change` | `id`, `baseline` (`previous` \| `lag`), `op` (`>`, `>=`, `<`, `<=`, `==`), `change_percent`, plus either `metric` + `agg` or log selectors (`levels`, `service`, `server_id`, `q`) | `project`, `window`, `lag` (required when `baseline: lag`), `where`, `group_by`, `min_samples` (default `10`), `min_baseline_samples` (default `10`), `floor` (default `0`), `for`, `repeat_interval`, `notify_resolved`, `notify`, `mention_role_id` |
| `seasonal_baseline` | `id`, `metric`, `agg`, `period`, `periods` (`1..12`), plus exactly one of `band_percent` or `band_absolute` | `project`, `window` (default `1m`), `where`, `group_by`, `baseline_agg` (`median` \| `avg`, default `median`), `min_periods` (default `periods`), `min_samples` (default `10`), `min_baseline_samples` (default `10`), `floor` (default `0`), `for`, `repeat_interval`, `notify_resolved`, `notify`, `mention_role_id` |

#### Relative alerting with `percent_change`

`percent_change` compares the current window (`[now-window, now]`) against a baseline window of
equal length:

- **`baseline: previous`** compares against `[now-2*window, now-window]` (`lag` must be omitted).
- **`baseline: lag`** compares against `[now-lag-window, now-lag]` (for example `lag: 24h` or
  `lag: 168h`). `lag` must be at least `window` so the baseline cannot overlap the current window.

Each rule measures either a metric aggregate (`metric` + `agg`, with optional `where` and
`group_by`) **or** a matching log count (`levels`, `service`, `server_id`, `q`, plus optional
`where`) — never both and never neither. Observe computes:

```text
percent_change = ((current - baseline) / |baseline|) * 100
```

and compares the result against `change_percent` using `op`. `change_percent` must be finite and
non-zero; `>` and `>=` require a positive `change_percent`, while `<` and `<=` also allow negative
bounds (such as `op: "<"` with `change_percent: -50` to detect traffic collapses).

Sparse-series guards are first-class parts of the contract so low-volume noise cannot page you:

- **`min_samples`** (default `10`) and **`min_baseline_samples`** (default `10`) require enough
  samples in both the current and baseline windows before a rule can breach. Setting either field
  explicitly to `0` is an author's opt-out for that guard. Note that `percent_change`'s
  `min_baseline_samples` in `alerts.yaml` is unrelated to
  `projects[].anomaly_quarantine.min_baseline_samples` in `observe.yaml`.
- **`floor`** (default `0`, must be `>= 0`) suppresses firing whenever `current <= floor`,
  regardless of percent change. With the default `floor: 0`, a zero current value never fires.
- **Zero / near-zero baseline guard:** when `|baseline| < 1e-12` (including `baseline == 0`),
  percent change is undefined and the rule reports not-breaching without emitting `±Inf` or `NaN`.
- **Clean resolution, never frozen alerts:** every guard reports `breaching: false` through the
  normal evaluation state machine, so a pending rule returns to `ok` and a firing rule resolves
  normally instead of freezing. If `window + lag` (or `2 * window`) exceeds the store's effective
  retention horizon, Observe evaluates normally (the baseline guard keeps it non-breaching) and
  emits a warning log naming the rule ID so structurally inert rules are visible to operators.
- **Quantile accuracy caveat:** `p50`, `p95`, and `p99` aggregates come from DDSketch (~1%
  relative error per window, compounding to roughly ~2% across two windows). For `pNN`
  aggregations, use `change_percent >= 10` so sketch approximation error cannot trigger false
  positives.

#### Seasonal alerting with `seasonal_baseline`

`seasonal_baseline` compares the current window (`[now-window, now)`) against a baseline built
from the same window shifted back across the last `periods` intervals (`[now-k*period-window,
now-k*period)` for `k = 1..periods`, using strict half-open bucket bounds so current and prior
windows always cover identical bucket counts and never double-count boundary buckets). Both current
and historical reads route through Observe's coarse metric rollup tiers (`1h` / `1d`) when
available.

- **Metrics-only (no log form):** unlike `percent_change`, `seasonal_baseline` accepts metric
  rules only (`metric` and `agg` are required, and log selectors `levels`, `service`, `server_id`,
  and `q` are rejected). Coarse rollup tiers are metric rollups only — logs have no coarse tier,
  so multi-week seasonal baselines over logs would be structurally impossible beyond hot daily
  retention.
- **Baseline combination and two-sided tolerance band:** usable prior periods are combined with
  `baseline_agg: median` (default, robust to a single anomalous prior period) or `baseline_agg: avg`.
  Specify exactly one positive finite tolerance band (do not set `op`):
  - **`band_percent`**: computes `((current - baseline) / |baseline|) * 100` and fires when
    `|deviation| > band_percent`. When `|baseline| < 1e-12` (including `baseline == 0`), percent
    deviation is undefined and the rule reports not-breaching.
  - **`band_absolute`**: computes `current - baseline` and fires when `|deviation| > band_absolute`.
- **On-the-fly evaluation and `periods` cap (`1..12`):** baselines are computed on the fly per
  evaluation tick (`1 + periods` narrow reads) rather than materialized in `meta.db`. `periods` is
  capped at **`12`** (`MaxSeasonalPeriods`) to keep evaluation cost bounded without adding
  migrations, backfill jobs, archive interactions, or a second source of truth. Monitor actual
  evaluation cost with `observe.alerts.evaluation_duration_ms{rule_type="seasonal_baseline"}`.
- **History shortfall, guards, and resolution tiling:**
  - `period` must be at least `window` so historical windows cannot overlap.
  - Each prior period must have at least `min_baseline_samples` (default `10`; `0` opts out) to
    count toward the baseline and `min_periods` (default `periods`).
  - If a baseline read lands on history retained only at a coarser resolution that cannot tile
    `window` (for example, `window: 15m` against a day retained only at `1h`), storage returns
    `ErrResolutionUnavailable`; Observe excludes that period, counts it as absent for `min_periods`,
    and logs a warning without silently coarsening or failing the evaluation.
  - If fewer than `min_periods` prior periods are usable, the rule reports not-breaching with an
    explicit history-shortfall summary and logs a per-rule warning naming the usable period count.
  - `min_samples` (default `10`) and `floor` (default `0`, suppressing when `current <= floor`)
    work identically to `percent_change`.
  - If `period * periods + window` exceeds the store's effective metric retention (longest horizon
    across hot daily partitions and enabled coarse rollup tiers), Observe accepts the submission and
    logs a per-rule warning (and increments warning self-telemetry) rather than rejecting it.
- **DST caveat:** `period` is a fixed duration subtracted from `now` (for example `168h`), not a
  civil-calendar or timezone-aware offset. Across a daylight-saving transition, a `168h` period
  shifts by one local hour; holiday and business-hours calendars are out of scope.

### 3. Alerting on span-derived metrics

Services that emit traces/transactions do not need to emit duplicate custom metrics to alert on
endpoint latency, error rate, or traffic silence. Observe's storage writer automatically derives
RED metric series from every decoded root transaction and folds them into the standard 10-second
metric accumulators, so ordinary `metric_threshold` and `absence` rules work on them without a new
rule type.

#### Derived metrics, units, attributes, and aggregations

| Metric | Kind | Unit | Attributes | Meaningful aggregations |
| --- | --- | --- | --- | --- |
| `span.calls` | `counter` | *(none)* | `span.op`, `span.outcome` (`ok` \| `error`), optional `span.route` | `count`, `sum`, `rate` |
| `span.duration` | `distribution` | `millisecond` | `span.op`, optional `span.route` | `p50`, `p95`, `p99`, `avg` (also `min`, `max`) |

- **`span.op`** carries the root transaction's normalized operation (for example `http.server` or
  `grpc.server`). Empty or whitespace-only operations default to `unknown`; values longer than
  `128` bytes or containing control characters are replaced with `invalid` (and counted under
  `observe.storage.span_metrics_dropped` with `reason: invalid_op`).
- **`span.outcome`** is emitted on **`span.calls` only** (not `span.duration`). Empty, `ok`,
  `unknown`, and `unset` transaction statuses map to `ok`; every other status maps to `error`.
- **`span.duration`** is recorded in `millisecond` only when a root transaction carries a finite,
  positive duration (`DurationMs > 0`). Zero or invalid durations still emit `span.calls` while
  incrementing `observe.storage.span_metrics_dropped` (`reason: no_duration` or
  `reason: invalid_duration`).
- Standard promoted dimensions (`service`, `environment`, `release`) are copied from the root
  transaction. `server_id` is omitted by default (`projects[].span_metrics.include_server_id: false`)
  so series cardinality scales with operations and routes rather than fleet size.

> **Absolute error rate, not error percentage:** `metric_threshold` rules cannot express error
> *percentage* (ratio) thresholds yet (deferred follow-up, Open decision 4 on `#565`). Pointing a
> rule at `span.calls` with `where: {span.op: http.server, span.outcome: error}` and `agg: rate`
> evaluates **absolute errors per second** over the rule's `window`. Do not write a threshold
> expecting a percentage — for example, `threshold: 1` means more than 1 error/second on a route,
> not a 1% error ratio, which would mis-tune low-traffic endpoints.

#### Route templating (`span.route`) and failure modes

Observe selects the first safe route candidate for each root transaction in this precedence order:

1. `contexts.trace.data["http.route"]` (set automatically by `sdk/go/observehttp.Middleware` from
   Go 1.22+ `http.Request.Pattern` or a configured `RouteNamer`).
2. `tags["route"]`
3. Transaction `Name`

Every candidate is validated fail-closed before it is attached as `span.route`. **Rejected
candidates are omitted — never normalized or truncated** — so raw dynamic paths cannot explode
`metric_series` cardinality. A candidate is rejected if it:

- is empty or whitespace-only;
- is invalid UTF-8 or contains any control character;
- exceeds `256` bytes;
- looks like a raw URL containing a scheme separator (`://`), query string (`?`), or fragment
  (`#`); or
- contains dynamic tokens altered by `NormalizeMessage` — UUIDs, ULIDs, prefixed or bare hex
  IDs/addresses, bare numbers, or leading/trailing/repeated whitespace.

<!-- span-route-accepted-examples:start -->
- **Accepted `span.route` examples:** `/orders/{id}`, `GET /orders/{id}`, `/health`, `/api/users/:userId`, `__other__`
<!-- span-route-accepted-examples:end -->
<!-- span-route-rejected-examples:start -->
- **Rejected (omitted) examples:** `/orders/12345`, `/orders/550e8400-e29b-41d4-a716-446655440000`, `https://api.example.com/orders`, `/orders?page=1`, `/orders#top`
<!-- span-route-rejected-examples:end -->

#### Route budget (`max_routes`) and the `__other__` overflow bucket

Each project's `projects[].span_metrics.max_routes` caps the number of distinct `span.route` values
tracked per `(project, span.op)` pair in the storage writer (default `100`; set `0` to disable
`span.route` completely). Once a `(project, span.op)` pair reaches `max_routes`, any additional
unseen routes collapse into the explicit overflow value `__other__`, and Observe increments
`observe.storage.span_metrics_dropped{reason=route_budget}`. Monitor active distinct tracked routes
per project with `observe.storage.span_metrics_routes` on the reserved `observe` project.

#### Reserved `span.` prefix and `origin: derived`

The `span.` metric name prefix is reserved for server-derived series; client-submitted
`trace_metric` items starting with `span.` are rejected at HTTP ingest. In `GET /v1/metrics/names`
and `observe metrics names`, derived span metrics report `origin: derived` (while client-submitted
metrics report `origin: ingested`).

#### Dead-man alerting ("endpoint went quiet") with `absence`

Because `span.calls` emits a counter sample on every root transaction, an ordinary `absence` rule
pointing at `metric: span.calls` detects when an endpoint or operation stops receiving traffic:

```yaml
  - id: checkout-endpoint-quiet
    type: absence
    severity: warning
    metric: span.calls
    where:
      span.op: http.server
      span.route: /checkout
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
```

#### Upgrade behavior and `storage.max_series_per_project`

`projects[].span_metrics.enabled` defaults to **`true`** when omitted, so upgrading Observe enables
`span.calls` and `span.duration` derivation immediately for every project without config changes
(set `enabled: false` per project in `observe.yaml` to opt out). Derived series share the project's
`storage.max_series_per_project` ceiling with directly ingested metrics. If a project exhausts its
series budget, Observe drops derived samples rather than dropping transactions and reports
`observe.storage.span_metrics_dropped{reason=series_budget}` on the reserved `observe` project.

### 4. `validate` vs. `submit --dry-run`

Observe gives you two checks before mutating server state. Use both:

| Check | Needs server & admin token? | What it catches |
| --- | --- | --- |
| `observe alerts validate` | **No** (100% offline) | YAML syntax errors, unknown fields, invalid `ruleset` or rule `id`, `/` in rule `id`, duplicate rule IDs, missing required fields per rule type, invalid operators, negative durations. |
| `observe alerts submit --dry-run` | **Yes** (`OBSERVE_URL` + `OBSERVE_ADMIN_TOKEN`) | Everything `validate` catches, **plus** unknown `notify` destinations (`422` listing valid names), collisions with `observe.yaml` or other rule sets (`409`), and a full preview of `created` / `updated` / `deleted` / `unchanged` rules and any firing rules that would resolve — without writing anything. |

Both commands default `--file` to `./alerts.yaml`, and every command supports `--json`.

#### Example: local validation

```sh
observe alerts validate --file server/configs/alerts.example.yaml
```

```text
Valid rule set "game-server" (14 rules) in server/configs/alerts.example.yaml
```

#### Example: initial `--dry-run`

```sh
export OBSERVE_URL="https://observe.internal:8081"
export OBSERVE_ADMIN_TOKEN="..."

observe alerts submit --file server/configs/alerts.example.yaml --dry-run
```

```text
Ruleset "game-server" (revision 1, dry run — no changes applied)
ACTION   RULE
created  high-error-rate
created  http-route-error-rate
created  http-route-latency-p95
created  http-route-latency-regression
created  http-route-traffic-seasonal
created  new-unhandled-exception
created  observe-alert-notifier-failed
created  observe-archive-sync-failed
created  observe-ingest-project-rejections
created  observe-ingest-queue-high
created  observe-sdk-ratelimit-backoff
created  observe-storage-disk-budget-shedding
created  silent-node-1
created  tick-overrun-p99
```

#### Example: `--dry-run` after editing one rule and removing another

```sh
observe alerts submit --file alerts.yaml --dry-run
```

```text
Ruleset "game-server" (revision 2, dry run — no changes applied)
ACTION     RULE
updated    tick-overrun-p99
deleted    silent-node-1
unchanged  high-error-rate
unchanged  new-unhandled-exception

Note: 1 rule would be pruned (pass --prune=false to keep absent rules).
```

When the diff looks right, drop `--dry-run` to apply it:

```sh
observe alerts submit --file alerts.yaml
```

Submissions are idempotent, and the evaluator picks up the new rule set on its next `eval_interval`
tick.

### 5. CI recipe

Validate `alerts.yaml` on every pull request with **no credentials**, and submit on merge to `main`
using `OBSERVE_URL` and `OBSERVE_ADMIN_TOKEN` repository secrets.

Example GitHub Actions workflow (`.github/workflows/alerts.yaml`):

```yaml
name: Alerts

on:
  pull_request:
    paths: ["alerts.yaml"]
  push:
    branches: ["main"]
    paths: ["alerts.yaml"]

jobs:
  validate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.26"
      - run: go install github.com/cafecito-games/observe/cmd/observe@latest
      - run: observe alerts validate --file alerts.yaml

  submit:
    if: github.event_name == 'push' && github.ref == 'refs/heads/main'
    needs: validate
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.26"
      - run: go install github.com/cafecito-games/observe/cmd/observe@latest
      - env:
          OBSERVE_URL: ${{ secrets.OBSERVE_URL }}
          OBSERVE_ADMIN_TOKEN: ${{ secrets.OBSERVE_ADMIN_TOKEN }}
        run: |
          observe alerts submit \
            --file alerts.yaml \
            --source "github-actions, git ${GITHUB_SHA::7}"
```

If your CI runners can reach the Observe Query listener on pull requests, you can also add a
`observe alerts submit --file alerts.yaml --dry-run` step in the PR job to catch unknown destination
names and preview rule deletions before merge.
