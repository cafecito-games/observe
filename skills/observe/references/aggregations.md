# Aggregation Semantics

How a reading is aggregated decides whether it is correct, and the defaults are
right for counters and wrong for gauges. Read this before writing a dashboard
widget, an alert threshold, or any query whose answer is an absolute total.

## Classify the metric first

`observe metrics names --project <project> --json` reports each metric's
`type`. The output is a **bare JSON array**, not an object with a `metrics` key.

| Type | Meaning | Summing over a window |
|---|---|---|
| `counter` | Monotonic event count | **Correct** — "how many in the range" |
| `gauge` | Point-in-time level (bytes used, queue depth, players online) | **Wrong** — adds unrelated instants together |
| `distribution` | Sampled values with quantiles | Use `p50`/`p90`/`p95`/`p99`, or `count` for how many samples |

Never infer the type from the name. `observe.storage.disk_bytes` and
`observe.ingest.envelopes_accepted` read alike and aggregate oppositely.

## A single-value widget reduces twice

A `meter`, `stat` or `gauge` dashboard widget turns a series into one number in
**two** stages. Getting one right and not the other still renders a wrong
figure, and nothing warns you — the document validates and applies cleanly.

**1. Within each bucket** — the query's `agg` combines every sample the bucket
holds, across series *and* across time. A gauge reported once a minute per
series needs `step: 1m`, so a bucket holds exactly one sample per series and
its `sum` is the total at that instant. At `step: 15m` the same `sum` folds in
fifteen samples per series and reads 15x.

**2. Over the window** — the widget then reduces the remaining buckets to one
value using the **widget's** `agg`, which *defaults to the query's*. A 6h range
at `step: 1m` is ~360 buckets, so an inherited `sum` adds all of them.

So a single-value widget over a gauge needs **both** a one-sample `step` **and**
an explicit `agg: last` on the widget:

```yaml
queries:
  disk_total:
    metric: observe.storage.disk_bytes   # gauge, one sample per partition per minute
    agg: sum                             # across partitions -> total at that minute
    step: 1m                             # exactly one sample per partition per bucket

sections:
  - id: capacity
    rows:
      - widgets:
          - type: meter
            title: Volume used
            query: disk_total
            agg: last                     # newest bucket, not the window sum
            of: 21474836480
            unit: bytes
```

Omitting that `agg: last` on a 20 GiB volume holding 1.86 GB rendered
**635 GB, or 2,959%**. The failure scales with the range, so a board that looks
plausible at `range: 15m` is wildly wrong at `range: 6h`.

For a **counter**, the window `sum` is the point — leave it inherited.

### Which reduction am I looking at?

`reduceFiniteValues` (`server/internal/batchmetrics/reduce.go`) is the window
reduction: `last` returns the final point, `sum` adds them, `count` reports how
many buckets had data, `rate` divides the sum by the window's seconds.

`agg_order` is **not** related to this. It only sequences a *formula* against
its operands — whether `agg` runs on each operand before the formula
(`before`, the default) or on the formula's result after it (`after`). It does
nothing for a widget with a plain `query`.

## Cross-check an absolute total before trusting it

Server storage and ingest figures have an authoritative non-dashboard source.
Compare the rendered number against it:

```sh
observe stats --json        # total_disk_bytes, series_count, queue_depth, per-partition sizes
```

A widget reading `observe.storage.disk_bytes` should land on
`total_disk_bytes` to within a page or two. An order-of-magnitude gap is a
reduction bug, not drift.

## Grouped queries

`--group-by` splits one series per distinct value of the named attributes, so a
reading grouped by an attribute the metric does not carry comes back as a single
series with an **empty label** — which looks exactly like no data. Confirm the
attribute exists in the `attributes` map of `observe metrics names` first.

A dimension you forget to group by is silently folded into the aggregate. A CPU
metric carrying a `mode` attribute (`idle`, `user`, `system`, `iowait`, `steal`)
reads near 100% ungrouped because the `idle` series dominates — which reads as a
saturated host. Group by, or filter with `--where mode=user`.

## JSON output shape

Points are nested per requested aggregation, so a multi-agg query returns each
value under its own key:

```json
{"series": [{"labels": {"server_id": "node-1"},
             "points": [{"timestamp": "...", "values": {"p50": 12, "p99": 48}, "count": 15}]}]}
```

Read `points[].values.<agg>`, never `points[].value`. `count` is how many raw
samples the bucket held — useful for confirming a `step` yields one sample per
series, which is what makes stage 1 above correct.
