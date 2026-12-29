# Log Identity, Pagination, Timestamps, and Delivery Guarantees

This document is the consumer reference for Observe's structured log contract across the Query API
([`api/openapi.yaml`](../api/openapi.yaml)), the CLI (`observe logs`), the Go Query and Producer
SDKs ([`sdk/go`](../sdk/go/README.md)), [`observe-scout`](scout.md), and the native Apple client
([`app/`](../app/README.md)).

Every API described here reflects the behavior shipped on `main` (including composite opaque log
cursors, composite `(utc_partition_day, id)` persisted identity, range-scoped
`Client.FlushWithResult`, and explicit `observe-scout` log publisher recovery transitions). Legacy
compatibility paths for older clients and servers are called out explicitly where they differ.

---

## Cross-component terminology

| Concept | OpenAPI / HTTP Query API | Go Query Client (`sdk/go/client`) | CLI (`observe`) | iOS (`ObserveKit` / `ObserveFeatures`) | Producer / Agent (`sdk/go`, `scout`) |
| --- | --- | --- | --- | --- | --- |
| Persisted row ID (partition-local) | `LogRecord.id` (`int64`, positive) | `client.LogRecord.ID` | `id` in `--json` | `LogRecord.recordID` (`Int64?`) | Assigned by server on SQLite insert |
| Persisted log identity (global) | `(utc_partition_day, id)` | `(rec.Timestamp.UTC().Format("2006-01-02"), rec.ID)` | Derived from `timestamp` (UTC) + `id` | `PersistedLogRecordID(utcPartitionDay, recordID)` (`"YYYY-MM-DD:<id>"`), exposed via `LogRecord.persistedID` | — |
| Live SSE log record (ID-less) | `GET /v1/logs/tail` `data:` JSON (`id` omitted) | `client.TailLogs` (`rec.ID == 0`) | `observe logs tail` (`id` omitted in `--json`) | `LogRecord.recordID == nil` (`LogEntry.id = "live:<arrivalSequence>"`) | Broadcast on ingest enqueue before SQLite write |
| Timestamp | `LogRecord.timestamp` (`RFC3339Nano`, UTC); storage `ts_ns` (`int64`) | `client.LogRecord.Timestamp` (`time.Time`, UTC) | `--from` / `--to` (`RFC3339Nano`, `RFC3339`, or `YYYY-MM-DD`) | `LogRecord.timestamp` (`Date`, decoded by `ObserveDateTranscoder`) | `observe.LogRecord.Timestamp` (`time.Time`, UTC) |
| Pagination cursor | `cursor` query param / `LogPage.next_cursor` (`string`) | `client.LogQuery.Cursor` / `client.LogPage.NextCursor` | `observe logs query --cursor <token>` | `LogQuery.cursor` / `LogPageSequence` | — |
| Delivery confirmation | — | — | — | — | `sdk/go`: `Client.Flush`, `Client.FlushWithResult` (`FlushOptions`, `FlushResult`, `Client.Sequence`) |
| Durability & replay | — | — | — | — | `scout/publish`: `LogPublisher`, `LogPublisherState`, `ResetClient`, `checkpoint.Store` |

---

## Persisted vs. live log identity and UTC daily partitions

### Daily SQLite partitions

Observe stores persisted structured logs in one SQLite database file per UTC Gregorian calendar day:

```text
<data_dir>/YYYY-MM-DD.db
```

Each partition file owns its own `logs` table with:

```sql
CREATE TABLE IF NOT EXISTS logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_ns       INTEGER NOT NULL,
    project_id  TEXT NOT NULL,
    ...
);
```

Because SQLite's `AUTOINCREMENT` sequence lives inside each daily partition file, `logs.id` starts
at `1` in every new UTC day. **A bare numeric `id` is unique only within a single UTC partition
day, never across days.**

### Global persisted identity: `(utc_partition_day, id)`

Persisted log records returned by `GET /v1/logs` and `GET /v1/traces/{trace_id}` carry a positive
integer `id` (`>= 1`). Consumers that cache, merge, deduplicate, or key UI state by persisted log
identity **must** key on the composite pair:

```text
(utc_partition_day, id)
```

where `utc_partition_day` is the `YYYY-MM-DD` Gregorian calendar date of `timestamp` in **UTC**
(strictly independent of the client's local time zone, calendar, or locale). The canonical string
form used by iOS (`PersistedLogRecordID.description`) is `"YYYY-MM-DD:<id>"`.

### Live SSE log records (`GET /v1/logs/tail`)

`GET /v1/logs/tail` streams newly ingested logs over Server-Sent Events (`text/event-stream`).
The server broadcasts each `LogRecord` to live subscribers at ingest enqueue time **before** the
writer goroutine persists the batch into SQLite. Consequently:

- Live SSE records do **not** have a persisted SQLite row ID: `id` is `0` in Go and omitted on the
  wire (`json:"id,omitempty"`).
- Consumers merging historical pages (`GET /v1/logs`) with a live tail (`GET /v1/logs/tail`) must
  distinguish persisted records (`id > 0`, keyed by `(utc_partition_day, id)`) from ID-less live
  records (`id` absent or `0`).
- Never deduplicate ID-less live records solely by `(timestamp, body)`: two distinct log lines can
  legitimately share the exact same nanosecond timestamp and identical message body. On iOS,
  `ObserveFeatures.LogEntry` assigns persisted rows `"YYYY-MM-DD:<recordID>"` and ID-less live rows
  a unique store-local `"live:<arrivalSequence>"` so distinct live rows are never collapsed.

### Example 1: Cross-midnight identity

Two logs arrive one nanosecond apart across UTC midnight, and both happen to receive row `id: 42`
in their respective daily SQLite partitions (`2026-12-07.db` and `2026-12-08.db`):

```json
{
  "logs": [
    {
      "id": 42,
      "timestamp": "2026-12-08T00:00:00Z",
      "project_id": "1",
      "level": "error",
      "severity": 17,
      "service": "matchmaker",
      "body": "queue timeout"
    },
    {
      "id": 42,
      "timestamp": "2026-12-07T23:59:59.999999999Z",
      "project_id": "1",
      "level": "error",
      "severity": 17,
      "service": "matchmaker",
      "body": "queue timeout"
    }
  ],
  "has_more": false
}
```

- **Wrong (bare `id`):** Keying a dictionary or list view by `record.id` (`42`) collapses both
  records into one entry and silently drops one of them.
- **Wrong (local calendar day):** On a device in `America/New_York` (`UTC-5`), both timestamps fall
  on local date `2026-12-07` (`18:59:59.999999999-05:00` and `19:00:00-05:00`), so deriving the
  day in local time *still* collides at `2026-12-07:42`.
- **Correct (UTC partition day + `id`):** Computing `utc_partition_day` in UTC yields
  `2026-12-08:42` and `2026-12-07:42` (matching iOS `PersistedLogRecordID`), keeping both rows
  distinct regardless of device time zone.

---

## Timestamp precision and query boundaries

### Storage and wire representations

- **Storage (`ts_ns`):** Every persisted log row stores its timestamp as a 64-bit signed integer of
  Unix nanoseconds in UTC (`time.Time.UTC().UnixNano()`).
- **Wire JSON (`LogRecord.timestamp`):** Serialized by Go's `encoding/json` as UTC RFC 3339 with up
  to nanosecond precision (`time.RFC3339Nano`). Trailing fractional zeros (and the decimal point
  when sub-second nanoseconds are zero) are omitted—for example, `"2026-12-07T15:30:00.123456789Z"`
  vs. `"2026-12-08T00:00:00Z"`.
- **Query parameters (`from`, `to`):** The server parses `from` and `to` in order as:
  1. `RFC3339Nano` (1–9 fractional digits, any timezone offset converted to UTC),
  2. `RFC3339` (whole seconds, converted to UTC), or
  3. Numeric Unix epoch seconds parsed as IEEE 754 `float64` and rounded to nanoseconds.

> **Precision caveat:** An IEEE 754 `float64` has 53 bits of significand (~15–17 decimal digits).
> At current Unix timestamps (~`1.79e9` seconds), `float64` cannot represent single nanoseconds
> (resolution degrades to roughly hundreds of nanoseconds). Always pass `RFC3339Nano` strings for
> `from` and `to` when exact nanosecond boundaries matter. Similarly, clients whose native date type
> uses `float64` seconds (such as Swift's `Foundation.Date` via `ObserveDateTranscoder`) lose
> nanosecond resolution on round-trip; those clients **must** paginate using the server's opaque
> `next_cursor` rather than synthesizing cursors from decoded `Date` values.

### Query window and limit boundaries

| Endpoint / Surface | `from` bound | `to` bound | When omitted | When `from > to` | `limit` |
| --- | --- | --- | --- | --- | --- |
| `GET /v1/logs` | Inclusive (`ts_ns >= from`) | Inclusive (`ts_ns <= to`) | Unbounded on omitted side (scans retained partitions matching the remaining bound, or all retained partitions if both omitted) | Returns `200` with empty page (`{"logs": [], "has_more": false}`) | `<= 0` or omitted defaults to `100`; values `> 5000` are capped at `5000` |
| `GET /v1/logs/facets` | Inclusive (`ts_ns >= from`) | Inclusive (`ts_ns <= to`) | `to` defaults to server `now` (UTC); `from` defaults to `to - 1h` | Fails closed with `400` (`query window is reversed`) | `field_limit` default `32` (max `100`); `value_limit` default `20` (max `100`) |
| `GET /v1/logs/tail` (SSE) | Inclusive per live record (`timestamp >= from`) | Inclusive per live record (`timestamp <= to`) | Unbounded on omitted side (omitting `to` keeps the live stream open-ended) | Stream stays open and matches no records | Not used for live streaming (`cursor` is still validated fail-closed with `400` if malformed) |
| `observe logs query` (CLI) | Inclusive (`RFC3339Nano`, `RFC3339`, or `YYYY-MM-DD` UTC midnight) | Inclusive (`RFC3339Nano`, `RFC3339`, or `YYYY-MM-DD` UTC midnight) | `--to` defaults to `now` (UTC); `--from` defaults to `--to` minus `--since` (`1h` default); offline `--db` mode with no time flags scans the full archive | Fails closed locally with exit code `2` | Default `100` |

`GET /v1/traces/{trace_id}` scans all retained UTC daily partitions for matching `trace_id` rows and
returns `logs` sorted chronologically ascending by timestamp (not paginated).

---

## Sort order, ties, and cursor pagination

### Deterministic total order

`GET /v1/logs` traverses retained UTC daily partitions **newest-first** (`YYYY-MM-DD` descending)
and orders rows within each partition by:

```sql
ORDER BY l.ts_ns DESC, l.id DESC
```

Even though `id` resets to `1` in each daily partition, `(ts_ns DESC, id DESC)` defines a strict
global total order across all retained logs:

- Within one UTC partition day, `id` is strictly unique (`PRIMARY KEY AUTOINCREMENT`), so rows
  sharing an identical `ts_ns` are ordered deterministically by `id DESC`.
- Across different UTC partition days, every row in an earlier day has strictly smaller `ts_ns`
  than every row in a later day (`day1_ts_ns < day2_ts_ns`), so partition boundaries never produce
  cross-day `ts_ns` ties.

### Composite opaque cursor format

When `has_more` is `true`—either because at least one older matching record remains after the page,
or because a full-text search (`q`) reached its per-request 5 s scan budget before exhausting the
window—`GET /v1/logs` returns `next_cursor`, a canonical unpadded URL-safe base64
(`base64.RawURLEncoding`) encoding of a compact JSON keyset token:

```json
{"v":1,"t":<ts_ns>,"id":<row_id>}
```

where `v` is the cursor format version (`1`), `t` is the last returned row's (or, on a
budget-limited search page, the last scanned row's) `ts_ns` (`>= 0`), and `id` is its
partition-local `logs.id` (`> 0`).

- **Treat `next_cursor` as opaque.** Clients must pass `next_cursor` back verbatim as the `cursor`
  query parameter alongside the **same** filters and `[from, to]` window. Do not parse, mutate, or
  construct cursor tokens on the client.
- **Follow empty pages while `has_more: true`.** A budget-limited text search may return fewer than
  `limit` records—or `"logs": []`—with `has_more: true` and a `next_cursor` strictly older than the
  request's cursor. Clients must keep following `next_cursor` across empty pages rather than
  treating them as "no matches", and must tolerate an empty final page (`"logs": []`,
  `has_more: false`) once the remaining window is scanned.
- **Strict keyset advancement:** On the server, a v1 cursor narrows partition selection to
  `effectiveTo = min(to, time.Unix(0, t).UTC())` and applies:

  ```sql
  WHERE l.ts_ns <= ? AND (l.ts_ns < ? OR l.id < ?)
  ```

  Inside the cursor's UTC day, rows at `ts_ns == t` continue cleanly at `id < cursor.id`. Once
  traversal crosses into any earlier UTC day, every row in that partition satisfies `l.ts_ns < t`,
  so the earlier day's independent `AUTOINCREMENT` `id` values are never mis-filtered by
  `cursor.id`.
- **Window interaction:** If `cursor.t < from` (the cursor is already strictly older than `from`),
  `GET /v1/logs` returns an empty page (`{"logs": [], "has_more": false}`).
- **Fail-closed validation:** Empty/whitespace-only, padded base64, non-canonical JSON, unknown
  fields, trailing JSON tokens, non-positive `id`, negative `t`, or unsupported `v` values all fail
  closed with `400 Bad Request`. Duplicate `cursor` query parameters also return `400`.

### Legacy numeric cursor compatibility

Older Observe servers returned an integer `next_cursor` containing only `ts_ns`, and older clients
may still send a non-negative decimal integer string in `cursor`. Both directions remain supported
for smooth rollouts:

- **Server receiving legacy `cursor`:**
  - `cursor=0` is treated as no cursor (returns the first page).
  - Any positive ASCII decimal integer (e.g., `cursor=1796657400123456789`) filters strictly
    `l.ts_ns < cursor`. **Limitation:** if more than `limit` logs share that exact nanosecond
    timestamp, a legacy timestamp-only cursor skips the remaining tied rows. Always prefer the
    server's opaque `next_cursor` string.
- **Clients decoding legacy server responses:** `sdk/go/client` (`LogPage.UnmarshalJSON`) and the
  CLI (`observe logs query`) decode both canonical opaque string `next_cursor` values and legacy
  integer `next_cursor` values (treating `0` or `null` as empty).

### Example 2: Tied timestamps paginated with opaque cursors

Suppose partition `2026-12-07.db` contains five matching logs: one older record at
`2026-12-07T15:30:00.123456788Z` (`id: 1`) followed by four records ingested at the exact same
nanosecond `2026-12-07T15:30:00.123456789Z` (`ts_ns = 1796657400123456789`, `id: 2, 3, 4, 5`).

Paginating with `limit=2` over `[2026-12-07T15:29:59Z, 2026-12-07T15:30:01Z]`:

**Page 1 request:**

```http
GET /v1/logs?project=1&from=2026-12-07T15:29:59Z&to=2026-12-07T15:30:01Z&limit=2
```

**Page 1 response:**

```json
{
  "logs": [
    { "id": 5, "timestamp": "2026-12-07T15:30:00.123456789Z", "project_id": "1", "level": "error", "severity": 17, "body": "tied-4" },
    { "id": 4, "timestamp": "2026-12-07T15:30:00.123456789Z", "project_id": "1", "level": "error", "severity": 17, "body": "tied-3" }
  ],
  "next_cursor": "eyJ2IjoxLCJ0IjoxNzk2NjU3NDAwMTIzNDU2Nzg5LCJpZCI6NH0",
  "has_more": true
}
```

`next_cursor` encodes `{"v":1,"t":1796657400123456789,"id":4}` (the last record on Page 1).

**Page 2 request (passing `next_cursor` verbatim):**

```http
GET /v1/logs?project=1&from=2026-12-07T15:29:59Z&to=2026-12-07T15:30:01Z&limit=2&cursor=eyJ2IjoxLCJ0IjoxNzk2NjU3NDAwMTIzNDU2Nzg5LCJpZCI6NH0
```

**Page 2 response:**

```json
{
  "logs": [
    { "id": 3, "timestamp": "2026-12-07T15:30:00.123456789Z", "project_id": "1", "level": "error", "severity": 17, "body": "tied-2" },
    { "id": 2, "timestamp": "2026-12-07T15:30:00.123456789Z", "project_id": "1", "level": "error", "severity": 17, "body": "tied-1" }
  ],
  "next_cursor": "eyJ2IjoxLCJ0IjoxNzk2NjU3NDAwMTIzNDU2Nzg5LCJpZCI6Mn0",
  "has_more": true
}
```

The server evaluated `ts_ns <= 1796657400123456789 AND (ts_ns < 1796657400123456789 OR id < 4)`,
returning `id: 3` and `id: 2` without skipping or duplicating any tied rows. (By contrast, a legacy
numeric cursor `cursor=1796657400123456789` would evaluate `ts_ns < 1796657400123456789`, skipping
`tied-2` and `tied-1` and jumping straight to `older-1`.)

**Page 3 request:**

```http
GET /v1/logs?project=1&from=2026-12-07T15:29:59Z&to=2026-12-07T15:30:01Z&limit=2&cursor=eyJ2IjoxLCJ0IjoxNzk2NjU3NDAwMTIzNDU2Nzg5LCJpZCI6Mn0
```

**Page 3 response:**

```json
{
  "logs": [
    { "id": 1, "timestamp": "2026-12-07T15:30:00.123456788Z", "project_id": "1", "level": "error", "severity": 17, "body": "older-1" }
  ],
  "has_more": false
}
```

The same mechanism works identically across a UTC midnight boundary: if Page 1 ends on `id: 1` at
`2026-12-08T00:00:00Z` (`next_cursor = "eyJ2IjoxLCJ0IjoxNzk2Njg4MDAwMDAwMDAwMDAwLCJpZCI6MX0"`),
Page 2 finds no remaining rows in `2026-12-08.db` and steps into `2026-12-07.db`, where every row
at `<= 2026-12-07T23:59:59.999999999Z` satisfies `l.ts_ns < 1796688000000000000` regardless of its
partition-local `id`.

---

## Delivery, retries, flush guarantees, and checkpointing

Observe ingestion (`POST /api/{project_id}/envelope/`) is **at-least-once** with no general
server-side idempotency ledger. Producers and agents must handle three distinct failure modes
cleanly: transient retries, caller wait expiry while delivery is still in flight, and ambiguous
terminal failures where an HTTP timeout may have occurred *after* the server persisted the batch.

### Go Producer SDK (`sdk/go`)

See [`sdk/go/README.md`](../sdk/go/README.md#flush-shutdown-and-stats) for full configuration and
API reference. Key guarantees:

- **Retry policy:** Each envelope is serialized once and reused byte-for-byte across up to
  `MaxAttempts` (default `3`) attempts, each bounded by `RequestTimeout` (default `10s`). Retries
  cover HTTP `408`, `425`, `429`, `5xx`, and transient network/timeout errors with exponential
  backoff + jitter, honoring `Retry-After` and `X-Sentry-Rate-Limits` delays in full. Canceling a
  `Flush`, `FlushWithResult`, or `Shutdown` context ends only the caller's wait immediately—it does
  **not** cancel the background delivery worker's backoff sleep or discard pending records.
  Non-retryable `3xx`/`4xx` and permanent network errors fail on the first attempt.
- **`Client.Flush(ctx)`:** Captures the current accepted sequence watermark, waits until the worker
  reaches that watermark, and returns any retained historical failure covering `<= watermark`.
  Because `Client` retains up to `256` failed batches for `Flush`, a permanent failure on an older
  batch causes subsequent `Flush(ctx)` calls on the same `Client` to keep returning that failure.
  If `ctx` expires before the watermark completes, `Flush` returns `ctx.Err()` without discarding
  queued work.
- **`Client.FlushWithResult(ctx, FlushOptions)`:** Evaluates an explicit half-open 1-based sequence
  interval `(AfterSequence, Watermark]` without mutating any shared client cursor:
  - `err == nil` guarantees `Pending == 0`, `Failed == 0`, and `!HistoryTruncated` (every record in
    the range was confirmed delivered).
  - `errors.Is(err, observe.ErrFlushIncomplete)` is true **if and only if** `ctx` expired or was
    canceled while `result.Pending > 0` (also wraps `ctx.Err()`). Pending records remain queued or
    in flight—**do not re-enqueue**; resume waiting on the same `(AfterSequence, result.Watermark]`
    range.
  - `errors.Is(err, observe.ErrDeliveryFailed)` is true when `result.Failed > 0` or bounded failure
    history eviction reached into the range (`result.HistoryTruncated`, also wrapping
    `observe.ErrFailureHistoryTruncated`).
  - **Never** check bare `errors.Is(err, context.DeadlineExceeded)` to tell wait expiry apart from
    HTTP failure: an exhausted `RequestTimeout` delivery failure also wraps
    `context.DeadlineExceeded`. Always classify with `ErrFlushIncomplete` vs. `ErrDeliveryFailed`.
  - If earlier records in the range permanently failed before `ctx` expired while later records
    remained pending, `err` wraps **both** `ErrFlushIncomplete` and `ErrDeliveryFailed`. Keep
    waiting on the same `(AfterSequence, result.Watermark]` until `Pending == 0`, then advance
    `AfterSequence = result.Watermark` and re-enqueue on the same `Client`.

### `observe-scout` checkpoint and recovery guarantees

See [`docs/scout.md`](scout.md#operational-contracts) for operator configuration and metrics.
`scout/publish.LogPublisher` enforces explicit serialized state transitions (`LogPublisherState`):

```text
queued ──(enqueue backpressure)──► retrying ──(enqueued)──► queued
  │                                   ▲  │
  │ (batch full / flush / shutdown)   │  │ (recovered & ready to flush)
  ▼                                   │  ▼
flushing ──(wait timeout or terminal ─┘  flushing
  │         delivery failure)
  │ (Flush == nil: record offsets, clear batch)
  ├──(store == nil or Save == nil)──► queued
  └──(Save failed)──► delivered_save_pending ──(Save == nil)──► queued
                             │       ▲
                             │       └──(Save failed: save-only retry)
                             │ (new record queued)
                             ▼
                           queued (dirtySave retained until next Save)

any non-closed state ──(Shutdown finishes)──► closed
```

Durability invariants:

1. **Checkpoint only after confirmed flush:** File offsets are recorded in `checkpoint.Store` and
   written atomically (`tmp` + `rename` to `logs.checkpoint_path`) **only after** `LogClient.Flush`
   returns `nil`, never on enqueue or while retrying.
2. **Wait timeout vs. terminal failure:**
   - **Ambiguous flush wait timeout (`flushFailureWait`):** If `DefaultLogFlushTimeout` (`30s`) or
     the caller context expires while `Flush` is waiting, the batch stays enqueued in the active
     SDK client—Scout does **not** reset the client or re-enqueue records. The next retry calls
     `Flush` again on the same active client.
   - **Terminal delivery failure (`flushFailureTerminal`):** If `Flush` returns a non-wait delivery
     error while the wait context is still healthy (for example, `sdk/go` exhausted `MaxAttempts`
     under `RequestTimeout` or HTTP `5xx`), Scout invokes `ResetClient` (`managedClient.Reset`) to
     replace the underlying `*observe.Client` (clearing retained historical failures so future
     `Flush` calls can confirm recovery) and rewinds `reenqueueFrom = 0` to replay the uncheckpointed
     batch.
3. **Partial re-enqueue safety:** While replaying a batch after reset or backpressure,
   `reenqueueFrom` advances per accepted record and invalid records (`ErrInvalidTelemetry`) are
   dropped and compacted out, so a mid-replay `ErrQueueFull` resumes at the first un-enqueued record
   without duplicating records already accepted into the new client.
4. **Save-only retry (`delivered_save_pending`):** Once `Flush` succeeds, the batch is cleared
   *before* `checkpoint.Store.Save()` runs. If `Save()` fails (e.g., transient filesystem error),
   Scout transitions to `delivered_save_pending` and retries `Save()` without re-enqueuing or
   re-flushing already-delivered logs.

### Example 3: Ambiguous timeout with possible duplicate delivery and safe checkpointing

Consider a log shipper (or `observe-scout`) reading `/var/log/app.log` from committed checkpoint
offset `4096`. It reads two lines ending at offset `4320`, enqueues them, and flushes:

```text
t =  0.0s  Shipper captures cursor := client.Sequence() (say 100), enqueues 2 logs (seq 101, 102).
t =  0.1s  SDK worker sends POST /api/1/envelope/ (attempt 1, RequestTimeout = 10s).
t =  1.8s  Observe ingest server accepts and persists seq 101 and 102 into 2026-12-07.db
           as rows id=501 and id=502.
t =  1.9s  Network packet drop stalls the HTTP 200 response before it reaches the shipper.
```

Now compare the two possible timeout outcomes:

#### Branch A: Caller wait deadline expires while SDK attempt is still in flight (`t = 2.0s`)

- **With `sdk/go` `FlushWithResult` (2s flush context):**
  - `FlushWithResult(flushCtx, FlushOptions{AfterSequence: 100})` returns `FlushResult{AfterSequence: 100, Watermark: 102, Delivered: 0, Failed: 0, Pending: 2}` and an error wrapping `observe.ErrFlushIncomplete` and `context.DeadlineExceeded`.
  - **Safe action:** Do **not** advance the checkpoint to `4320`, and do **not** re-enqueue the
    batch (records 101 and 102 are still in flight). Call `FlushWithResult` again with
    `FlushOptions{AfterSequence: 100, Watermark: 102}` to keep waiting on the exact same range.
- **With `observe-scout` (`LogPublisher`):**
  - If `DefaultLogFlushTimeout` (`30s`) expires while `Flush` is waiting, Scout classifies the
    failure as `flushFailureWait`, leaves the checkpoint at `4096`, keeps the batch in the active
    client without calling `ResetClient` or re-enqueuing, backs off (`250ms`..`30s`), and calls
    `Flush` again.

#### Branch B: SDK exhausts all HTTP attempts under `RequestTimeout` (`t = ~30s+`)

Suppose the stalled TCP connection times out at `RequestTimeout` (`10s`), retries fail on attempts
2 and 3 (or attempt 1 already persisted before the response was lost and subsequent attempts hit an
outage), and the SDK marks batch `[101, 102]` permanently failed. Delivery is now **ambiguous**:
the server *may* have persisted rows `id=501, 502` on attempt 1, or may never have received them.

- **With `sdk/go` `FlushWithResult`:**
  1. `FlushWithResult` returns `FlushResult{AfterSequence: 100, Watermark: 102, Delivered: 0, Failed: 2, Pending: 0}` and an error wrapping `observe.ErrDeliveryFailed` (and the underlying `context.DeadlineExceeded`).
  2. Notice `Pending == 0` and `!errors.Is(err, observe.ErrFlushIncomplete)`—this distinguishes a
     terminal delivery failure from Branch A.
  3. **Do not advance the checkpoint** (keep offset `4096`). Advance the SDK cursor past the failed
     range (`cursor = result.Watermark`, i.e. `102`), re-enqueue the same two log records on the
     **same** `Client` (getting sequences `103` and `104`), and call
     `FlushWithResult(ctx, FlushOptions{AfterSequence: 102})`.
  4. When the server comes back and accepts the replay, `FlushWithResult` returns `Delivered: 2, Failed: 0, Pending: 0, err == nil`. Now advance the checkpoint atomically to `4320`.
- **With `observe-scout` (`LogPublisher`):**
  1. `client.Flush` returns the retained delivery error while the 30s wait context is still healthy,
     so Scout classifies it as `flushFailureTerminal`.
  2. Scout leaves the checkpoint at `4096`, calls `ResetClient` (replacing the `*observe.Client` so
     the retained historical failure cannot poison future `Flush` calls), sets `reenqueueFrom = 0`,
     re-enqueues the two records into the fresh client, and retries `Flush` with exponential
     backoff.
  3. Once `Flush` returns `nil`, Scout clears the batch, records offset `4320` in
     `checkpoint.Store`, and atomically writes `offsets.json` (entering `delivered_save_pending`
     for save-only retries if disk `Save()` fails).

#### What consumers see in `GET /v1/logs` after ambiguous-timeout replay

Because the server persisted attempt 1 (`id=501, 502`) *and* the replay (`id=503, 504`),
`2026-12-07.db` now contains two copies of those two log lines with distinct partition-local IDs
(`2026-12-07:501` / `2026-12-07:502` and `2026-12-07:503` / `2026-12-07:504`) and the same original
record timestamps (because Scout and `sdk/go` preserve each record's `Timestamp` across replay):

- Both copies are distinct persisted rows under `(utc_partition_day, id)` and paginate cleanly via
  `(ts_ns DESC, id DESC)` opaque cursors even when their nanosecond timestamps match.
- On the producer and agent side, at-least-once delivery avoids silent log loss across network
  timeouts, transient outages, and producer/agent crashes before checkpoint save; downstream
  consumers and log-rate alerts should expect occasional duplicates across delivery failures.
- **Server ingest queue boundary:** Note that `POST /api/{project_id}/envelope/` returns HTTP `200`
  as soon as the server enqueues the decoded envelope in memory, before the background storage
  writer commits it to SQLite. Graceful server shutdown drains the queue, but an abrupt server
  crash (`SIGKILL` or power loss) before the writer flushes to SQLite can still lose in-memory
  queued envelopes even after a producer received HTTP `200` and advanced its checkpoint.
