# Trace filtering for iOS

The interactive mockups are in [`ios-mockups/TraceFilters.html`](ios-mockups/TraceFilters.html).
They deliberately reuse the Logs screen's search field, horizontal chip rail, removable scoped
filters, Clear action, and editor-sheet presentation. The trace-specific additions are outcome
(`errors`) and minimum-duration controls. Direct trace-ID lookup remains a separate `#` action so
the search field has one predictable meaning: filter the current list by transaction name.

## Recommended iOS interaction

- The root Traces screen shows one row per trace, not one row per transaction. A row carries the
  representative transaction name, whole-trace duration, services, span count, error summary,
  abbreviated trace ID, and relative time.
- Search is server-backed and debounced. It searches transaction names; it does not sometimes
  navigate and sometimes filter.
- Common filters stay one tap away as chips: errors, minimum duration, service, and environment.
  Less common filters (operation, release, server, and tags) live in the filter sheet.
- The filter sheet uses contextual values and counts from the active time range. It should not ask
  an on-call user to remember an exact service or release string.
- Empty results preserve the active chips and offer one recovery action, **Clear all filters**.
- The existing global time-range control remains authoritative. Changing it refreshes both the
  results and the available facet values.

## What exists today

The iOS Traces tab calls `GET /v1/transactions` with only `from`, `to`, and `limit=50`, then applies
`traceIDInput` locally to the loaded records. The endpoint currently supports:

| Filter | Server support | Notes |
|---|---:|---|
| Project and time window | Yes | `project`, `from`, `to` |
| Operation | Yes | Exact `op` match |
| Transaction name | Yes | Case-insensitive substring `name` |
| Service and server | Yes | Exact `service` and `server_id` |
| Minimum duration | Yes | `min_ms` |
| Environment and release | No | Both values are already stored on every transaction row |
| Status / errors only | No | Root status is stored; child-span error state is only in compressed payload |
| Tag attributes | No | `tags_json` is stored but is not queryable |
| Maximum duration | No | Only a lower bound exists |
| Pagination / total count | No | `limit` truncates the result with no cursor or `has_more` |
| Contextual facets | No | No transaction equivalent of `GET /v1/logs/facets` |

## The important semantic gap

`GET /v1/transactions` returns transaction events, while the product surface is named **Traces**.
A distributed trace may contain several transaction events with the same `trace_id`, so the current
list can show duplicates and its `duration_ms`, `status`, `service`, and `span_count` describe one
transaction rather than the whole trace. Adding more parameters to this endpoint would make
transaction filtering better, but would not make it proper trace filtering.

Add a list operation at `GET /v1/traces` alongside the existing `GET /v1/traces/{trace_id}`. It
should return stable, cursor-paginated trace summaries grouped by `trace_id`:

```json
{
  "traces": [
    {
      "trace_id": "4f2a91be...",
      "name": "POST /checkout",
      "started_at": "2026-12-10T12:04:01.123Z",
      "duration_ms": 1284,
      "services": ["checkout-api", "postgres", "stripe"],
      "span_count": 9,
      "transaction_count": 3,
      "error_count": 1,
      "environment": "production",
      "release": "2026.12.10"
    }
  ],
  "next_cursor": "opaque-keyset-cursor",
  "has_more": true
}
```

The first contract should support `project`, `from`, `to`, `q`, repeated `service`, `env`,
`release`, repeated `op`, `errors_only`, `min_ms`, `max_ms`, repeated `tag=key=value`, `limit`, and
`cursor`. Filtering by service or operation should mean that *any transaction in the trace* matches;
`errors_only` should mean that any transaction or child span has an error status. Define these
semantics in the OpenAPI descriptions so the UI does not have to guess.

## Server work, in priority order

1. **Trace summaries and truthful error state.** Add `GET /v1/traces`, group by `trace_id`, and
   materialize `has_error`/`error_count` at ingest time. Determining child-span errors by inflating
   every `payload_zstd` during a list query will be too expensive and cannot be indexed.
2. **Keyset pagination.** Return `next_cursor` and `has_more`; use timestamp plus a deterministic
   tie-breaker in the cursor. The iOS list should never filter only the first 50 records.
3. **The promoted filters.** Add environment, release, outcome, and upper duration alongside the
   already-supported name, service, operation, server, and lower duration filters.
4. **Contextual facets.** Add `GET /v1/traces/facets`, modeled on the existing bounded
   `GET /v1/logs/facets`. It should return `matching_traces` plus counted values for service,
   environment, operation, release, server, status/outcome, and discoverable tags. Apply the active
   filters to facet evidence so counts stay contextual. Reuse the existing scan and distinct-value
   budgets and fail closed when a request is too broad.
5. **Queryable tags.** Either normalize tags into a child table at ingest or add bounded JSON
   predicates with appropriate generated indexes for promoted keys. Do not scan and decode arbitrary
   JSON across an unbounded window.
6. **Indexes and migration.** The current table has `(project_id, ts_ns DESC)` and `trace_id`
   indexes only. Add indexes based on measured query plans for the promoted filters, and keep the
   cross-partition merge deterministic. A trace that crosses a daily partition boundary must still
   produce one summary.

If a new trace-summary endpoint is deferred, the minimum viable compatibility step is to extend
`GET /v1/transactions` with environment, release, status/errors, `max_ms`, and cursor pagination,
then move all iOS filtering server-side. That is shippable, but the UI must continue to call the
rows **transactions** and may show the same trace more than once.

## iOS work after the contract exists

- Replace `traceIDInput` with a `TraceFilterState`; keep direct ID lookup as its own action.
- Pass all filters through `ObserveKit.TransactionQuery` or the new `TraceSummaryQuery`; do not keep
  a second local interpretation of the filter.
- Add a cursor-paginated sequence and load-more behavior matching Logs.
- Add a facet service/cache and build the filter sheet from returned values.
- Preserve filter state across refresh and time-range changes, but keep scoped drill-down filters
  isolated from the root Traces tab in the same way scoped Logs already are.
