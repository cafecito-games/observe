# Alert Rule Submission — Per-Repository `alerts.yaml`

**Status:** Design approved, not yet implemented
**Date:** 2026-12-08
**Scope:** `internal/config`, `internal/model`, `internal/storage`, `internal/alerts`, `internal/server`, `pkg/client`, `cmd/observe`

---

## 1. Purpose

Observe evaluates alert rules today, but only rules the operator hand-writes into the server's
`observe.yaml`. A service repository that emits metrics has no way to carry its own alerting
intent: the rules that protect it live on a different machine, in a different file, in a different
repository, maintained by hand.

This design adds a write path for alert rules. A repository checks in an `alerts.yaml` beside its
code and publishes it with `observe alerts submit`. The server stores it, evaluates it alongside
the operator's own rules, and routes its notifications to named Discord destinations that the
operator controls.

### Goals

- A repository owns its alert rules as a checked-in file, versioned with the code those rules watch.
- `observe alerts submit` publishes that file from a workstation or from CI, idempotently.
- The file is the desired state: deleting a rule from it and resubmitting removes the rule from the
  server.
- A rule chooses where its notifications land, by name, without the repository knowing any Discord
  webhook URL, bot token, or channel ID.
- Nothing about an existing deployment changes until an operator opts in.

### Non-Goals

- **A rule authoring UI.** Rules are YAML, reviewed in pull requests like any other code.
- **New rule types.** The four existing types (`metric_threshold`, `log_rate`, `new_issue`,
  `absence`) are the vocabulary. This design moves where rules live, not what they can express.
- **Multi-tenant authorization.** One admin credential governs all writes. Per-rule-set credentials
  are a deliberate later step (§10).
- **Notifier types beyond `vox`.** The destination registry is the seam that would make a second
  notifier type cheap, but no second type ships here.
- **Rule evaluation changes.** The evaluator's semantics — `for`, `repeat_interval`,
  `notify_resolved`, grouping — are untouched.

---

## 2. Current State

```
observe.yaml ──> config.AlertsConfig.Rules ──> alerts.Evaluator ──> single vox Notifier
                                                      │
                                                      └──> meta.db: alert_states, alert_history
```

- `config.AlertRuleEntry` (`internal/config/config.go:122`) is the rule schema, parsed with
  `KnownFields(true)` and fail-closed validation.
- `Evaluator` captures `cfg.Rules` at construction and iterates it on every pass
  (`internal/alerts/evaluator.go:118`). Rule definitions are immutable for the process lifetime.
- Rule *state* already persists — `model.AlertStore` over `alert_states` and `alert_history`
  (`internal/storage/schema.go:51`). Only the definitions are config-only.
- One notifier, server-wide (`internal/alerts/notifier.go:86`). `vox` in `webhook` or `bot` mode,
  secrets resolved from the server's environment. The only per-rule routing control is
  `mention_role_id`.
- The Query API sits behind a single shared bearer token (`internal/server/query.go:58`) whose
  writes today are limited to `PATCH /v1/issues/{group_id}` and the alert test endpoint.

---

## 3. Settled Decisions

Each was chosen against named alternatives during design. They are constraints on implementation,
not open questions.

1. **Submitted rules are additive; `observe.yaml` rules stay operator-owned and read-only.**
   The server unions the two sets at evaluation time. Host and infrastructure alerting belongs to
   the operator's config; per-service alerting belongs to the service's repository. Rejected:
   migrating config rules into the database (breaks a working deployment for no gain) and keeping
   submissions in a server-side `alerts.d/` directory (makes atomicity, concurrent submits, and
   "what is deployed right now" harder to answer than a table does).

2. **The unit of submission is a named rule set, replaced declaratively.**
   The file declares `ruleset: <name>`. A submission creates and updates the rules it declares and
   deletes the rules the server holds under that name but the file no longer declares. This is the
   only option under which `git revert` on the file plus a resubmit restores the previous server
   state. Rejected: keying rule sets by project ID (same mechanism, worse key — breaks when one
   repository reports to two projects or two repositories share one) and per-rule upsert with
   explicit deletes (the file stops being the source of truth and drift accumulates silently).

3. **Notification destinations are defined server-side and referenced by name.**
   `alerts.notifiers` in `observe.yaml` maps a name to a notifier config; `alerts.yaml` says
   `notify: <name>`. Rejected: inline destinations in the submitted file with secrets by env
   reference — anyone who can submit could then make the server post to an arbitrary Discord
   webhook, which is an exfiltration channel, and naming the env var in the file moves the problem
   rather than solving it. Also rejected: routing by severity alone, which is too coarse past the
   first repository.

4. **Writes require a separate admin token, fail-closed.**
   The query token is handed to Grafana, to the TUI, and to teammates; none of those should be able
   to install a rule that pages people. Absent an `admin_token`, the write endpoints refuse rather
   than falling open.

5. **The evaluator reloads rule sets from the store at the top of each pass.**
   A submit takes effect within one `eval_interval` with no plumbing between the HTTP handler and
   the evaluator, and the database is unambiguously the source of truth, so "what is deployed" and
   "what is evaluating" cannot disagree. Rejected: pushing new rules into the evaluator on submit
   (a second code path that can drift, plus in-flight-pass hazards for latency nobody perceives)
   and revision-gated caching (premature optimization on a microsecond query over tens of rows).

6. **A submitted rule's effective ID is `<ruleset>/<id>`.**
   `alert_states` is keyed on a bare `rule_id` and `observe alerts test` takes a bare ID, but two
   repositories will both want `high-error-rate`. Qualifying submitted IDs makes collision with an
   operator's config rule structurally impossible, since rule IDs in files reject `/`.

7. **The CLI parses and validates locally; the server re-validates.**
   A typo produces a local error before anything leaves the workstation, the wire format stays JSON
   like every other endpoint, and `observe alerts validate` works in CI with no server and no
   token. The server never trusts the client, so the thin-client argument for server-side YAML
   parsing buys nothing.

8. **Pruning a rule deletes its `alert_states` rows and emits a resolved notification if it was
   firing.** `alert_history` is retained as an audit trail. A "FIRING" message in Discord with no
   corresponding rule is a worse failure than an extra resolve.

9. **Validation is all-or-nothing.** One bad rule rejects the whole submission. A half-applied rule
   set is a state no file can describe.

10. **One validation implementation, shared.** The same function validates config rules and
    submitted rules, so the two cannot drift.

---

## 4. Target Architecture

```
repo/alerts.yaml
      │  observe alerts submit  (parse + validate locally)
      ▼
PUT /v1/alerts/rulesets/{name}    [admin token]
      │  re-validate, diff, replace atomically
      ▼
meta.db: alert_rulesets ─────┐
                             ├──> alerts.Evaluator (reload each pass)
observe.yaml alerts.rules ───┘           │
                                         ├──> notifier registry ──> game-alerts   (webhook)
                                         │                      └─> infra-critical (bot)
                                         └──> meta.db: alert_states, alert_history
```

---

## 5. The `alerts.yaml` File

```yaml
ruleset: oakhaven-server        # required; the authoritative set name
project: oakhaven               # default project for rules that omit it
notify: game-alerts             # default destination for rules that omit it

rules:
  - id: high-error-rate
    type: log_rate
    severity: critical
    levels: [error, fatal]
    window: 5m
    op: ">"
    threshold: 20
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical      # per-rule override
    mention_role_id: "1234"
```

Each entry under `rules:` is `config.AlertRuleEntry` — same field names, same `yaml` tags — plus
one new field, `notify`. A rule is therefore copy-pasteable between `observe.yaml` and a
repository's `alerts.yaml`. The alternative, a parallel rule type for submitted rules, would drift
from the config type on the first new field.

**Parsing rules.** Strict `KnownFields(true)`, consistent with `config.Parse`. A `ruleset` name
matches `^[a-z0-9][a-z0-9_-]{0,63}$`. A rule `id` matches the same pattern and may not contain `/`.
Rule IDs must be unique within the file. `project` and `notify` at the top level are defaults
applied to any rule that omits them; a rule with neither an explicit nor a default `notify` uses
the server's default destination.

**Where the type lives.** `internal/alerts/ruleset.go` — a `RuleSetFile` type with `ParseRuleSet`
and `Validate`. `internal/alerts` already imports `internal/config`, and both the CLI and the
server import `internal/alerts`, so this is the one place both sides can share.

---

## 6. Storage

One new table in `meta.db`, rules stored as canonical JSON per set:

```sql
CREATE TABLE IF NOT EXISTS alert_rulesets (
    name       TEXT PRIMARY KEY,
    revision   INTEGER NOT NULL DEFAULT 1,
    updated_ts INTEGER NOT NULL,
    source     TEXT NOT NULL DEFAULT '',  -- "csueiras@workstation, git 7eeefd9"
    rules_json TEXT NOT NULL
);
```

A blob rather than a row per rule: replacement is one atomic statement, the table needs no
migration when `AlertRuleEntry` grows a field, and nothing queries rules by attribute in SQL — the
evaluator wants every rule on every pass regardless. `revision` increments on each successful
replace, giving a cheap "did this change" signal for operators and a future caching hook. `source`
is advisory provenance, so the origin of a rule is answerable six months later.

```go
// AlertRuleSet is a named, declaratively replaced collection of submitted alert rules.
type AlertRuleSet struct {
    Name      string                  `json:"name"`
    Revision  int64                   `json:"revision"`
    UpdatedAt time.Time               `json:"updated_at"`
    Source    string                  `json:"source,omitempty"`
    Rules     []config.AlertRuleEntry `json:"rules"`
}

// AlertRuleSetStore persists submitted alert rule sets in meta.db.
type AlertRuleSetStore interface {
    ListAlertRuleSets(ctx context.Context) ([]AlertRuleSet, error)
    GetAlertRuleSet(ctx context.Context, name string) (AlertRuleSet, bool, error)
    PutAlertRuleSet(ctx context.Context, set AlertRuleSet) error
    DeleteAlertRuleSet(ctx context.Context, name string) error
    DeleteAlertStates(ctx context.Context, ruleIDs []string) error
}
```

`model.AlertRuleSet` carrying `config.AlertRuleEntry` puts the record where shared domain records
already live. Note that `internal/model` and `internal/config` are both leaf packages today with no
internal imports, so this makes `model` depend on `config` for the first time; there is no cycle,
since nothing in `config` references `model`. If keeping `model` a leaf is preferred, `AlertRuleSet`
and `AlertRuleSetStore` may live in `internal/alerts` instead — `internal/storage` satisfies the
interface implicitly either way. Pick one in the storage issue and do not define the type twice.

---

## 7. Named Destinations

```yaml
alerts:
  eval_interval: 30s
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
      channel_id: "1234567890"
  rules: [...]                   # unchanged, operator-owned
```

`NotifierConfig` gains a `Default bool` field and becomes the value type of an
`alerts.notifiers` map. Destination names match `^[a-z0-9][a-z0-9_-]{0,63}$`.

**Back-compatibility.** The existing singular `alerts.notifier:` keeps working and registers as the
destination named `default`, implicitly carrying `default: true`. Defining both the singular form
and a `notifiers.default` key is a fail-closed config error, as is more than one destination
marked `default: true`, or a `notifiers` map with no default.

**Registry.** `internal/alerts` gains a `NotifierRegistry` — a `map[string]Notifier` plus the
default name — built once at startup from config. `NewNotifier` stays as the per-destination
constructor. `Notification` gains a `Destination string` field carrying the resolved name, so the
field is available for logging and for the delivery record.

---

## 8. Query API

Writes require the admin token. Rule-set reads accept either the admin or the query token. The
notifier listing accepts either.

| Endpoint | Purpose |
|---|---|
| `GET /v1/alerts/rulesets` | names, revisions, rule counts, `updated_at`, `source` |
| `GET /v1/alerts/rulesets/{name}` | the full stored set |
| `PUT /v1/alerts/rulesets/{name}` | declarative replace. Body `{rules, source}`; `?prune=false`, `?dry_run=1` |
| `DELETE /v1/alerts/rulesets/{name}` | drop the set and prune its state |
| `GET /v1/alerts/notifiers` | destination names, type, mode, which is default |

`GET /v1/alerts/notifiers` **never** returns a webhook URL, bot token, env var name, or channel ID.
It exists so a rule author can discover the names they may target, and that requires nothing more
than the names.

`PUT` returns the diff it applied, or would apply under `dry_run`:

```json
{"ruleset":"oakhaven-server","revision":4,"dry_run":false,
 "created":["high-error-rate"],"updated":["p99-latency"],
 "deleted":["old-rule"],"unchanged":["disk-absence"],
 "resolved_notifications":["old-rule"]}
```

Rule names in the diff are unqualified, as the author wrote them.

**Status codes.**

- `400` — malformed body, invalid rule, invalid rule set name, rule ID containing `/`, duplicate
  rule ID within the submission.
- `403` — missing or wrong admin token on a write.
- `409` — a submitted rule's qualified ID collides with a rule in another set or in `observe.yaml`.
- `422` — `notify` names an unknown destination. The response lists the valid names.
- `501` — no admin token configured on the server, so the write path is disabled.

`PUT` is idempotent, which is what makes an unattended resubmit from CI safe. `dry_run` runs every
validation and computes the full diff while writing nothing.

---

## 9. Evaluator Changes

`EvaluateOnce` loads submitted rule sets at the top of each pass, qualifies their IDs, unions them
with `cfg.Rules`, and evaluates the result. Consequences to implement deliberately:

- **State pruning.** Rules that have vanished since the previous pass — pruned by a submit, or
  removed with the whole set — have their `alert_states` rows deleted and their `stateKey` entries
  dropped from the in-memory map. A rule that was `firing` emits one resolved notification first,
  with a summary naming the deletion as the cause.
- **Qualified IDs surface everywhere.** `alert_states.rule_id`, `alert_history.rule_id`,
  `observe alerts list`, and `observe alerts test <ruleset>/<id>`.
- **Destination resolution.** The evaluator resolves `rule.Notify` through the registry, falling
  back to the default destination when empty.
- **A store read failure does not clear rules.** If loading rule sets fails, the pass logs the
  error and evaluates the config rules it already holds rather than treating the submitted set as
  empty — the alternative silently resolves every submitted alert on a transient database error.

**Startup validation.** A stored rule referencing a destination that is no longer in `observe.yaml`
makes the server refuse to start, listing the offending rules. Falling back to the default
destination would deliver critical alerts to the wrong channel, which is worse than not booting.

**Notify failures** stay per-destination and do not abort the pass; they are recorded in
`alert_history.notify_error` as they are today.

---

## 10. CLI

```
observe alerts submit --file alerts.yaml [--dry-run] [--prune=false] [--source ...]
observe alerts validate --file alerts.yaml        # local only, no server, no token
observe alerts rulesets                           # list
observe alerts rulesets show <name>
observe alerts rulesets delete <name>
observe alerts notifiers                          # what a repo may target
observe alerts list | test <rule_id>              # unchanged
```

- `--file` defaults to `./alerts.yaml`, making the common case a bare `observe alerts submit`.
- `submit` prints the diff as a table. `--dry-run` prints the same table and changes nothing, which
  makes it the natural CI check alongside `validate`.
- `--prune` defaults to true; `--prune=false` suppresses only the deletion half of the replace.
- `--source` defaults to `<user>@<host>, git <short-sha>` when the working directory is a
  repository, otherwise `<user>@<host>`.
- Every command honors `--json`, like the rest of the CLI.
- The admin token comes from `--admin-token` or `OBSERVE_ADMIN_TOKEN`. Absent, `submit` fails
  before issuing any request, naming both.
- In offline `--db` mode the write commands return a clear "not supported" error, matching
  `archiveBackend.TestAlert` (`cmd/observe/backend.go:45`).

`pkg/client` gains typed methods for each endpoint, since that is where the Query API surface
lives.

---

## 11. Testing

- **`internal/config`** — destination map parsing; singular-form back-compat; duplicate-default,
  no-default, and empty-secret rejection; `notify` field round trip.
- **`internal/alerts` (ruleset)** — strict parse rejecting unknown fields; top-level `project` and
  `notify` defaulting; rule ID and rule set name validation; duplicate rule ID rejection;
  `/` rejected in a rule ID.
- **`internal/storage`** — rule set round trip; revision increment; replace atomicity; state
  pruning by qualified ID; delete of an absent set.
- **`internal/alerts` (evaluator)** — routing to the correct destination; a rule set appearing
  mid-run; resolve-on-delete for a firing rule; qualified IDs in state and history; a store read
  failure leaving config rules evaluating.
- **`internal/server`** — admin-token enforcement, including a query token receiving `403`; `501`
  with no admin token configured; `409` on collision; `422` listing valid destinations; `dry_run`
  mutating nothing; `notifiers` response carrying no secrets.
- **`cmd/observe`** — local `validate` against good and bad fixtures; diff table and `--json`
  shapes; missing-token error; offline-mode refusal.
- **End-to-end** — a live server, a submitted rule set, an ingested series that crosses the
  threshold, and the resulting notification observed through a stub notifier; then a resubmit that
  prunes the rule and the resolved notification that follows.

---

## 12. Out of Scope, Deliberately

- **Per-rule-set tokens.** The right end state once CI submits unattended, and the admin token is
  forward-compatible with it: a rule-set credential becomes a second class checked after the admin
  one. It needs issuance, storage, and rotation to exist first.
- **Rule set ownership metadata beyond `source`.** No owner field, no team field, until something
  reads one.
- **Server-side history of rule set revisions.** `revision` counts; it does not store past bodies.
  Git already holds the file's history, which is the point of checking it in.
- **Importing `observe.yaml` rules into a rule set.** The operator's rules stay where they are.
