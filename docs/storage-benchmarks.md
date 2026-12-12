# Storage and Ingestion Performance Benchmarks

This document describes Observe's repeatable storage and ingestion benchmark suite (`server/internal/storage/`), the machine-readable runner (`server/internal/tools/storagebench`), fixture definitions, and baseline repeatability measurements.

The suite builds on `server/internal/storage/query_metrics_bench_test.go` and covers six storage workloads using deterministic, seeded fixtures and fixed UTC timestamps so measurements remain comparable across indexing, query, and storage engine changes:

1. **Sustained ingestion at multiple rates** (`BenchmarkStorageSustainedIngest`: `LowRate`, `HighRate`, `UnpacedMax`)
2. **Concurrent historical reads** (`BenchmarkStorageConcurrentHistoricalReads`: `ReadOnly`, `ReadUnderIngest`)
3. **Log searches across 1, 7, and 30 days** (`BenchmarkStorageLogSearch`: `FTS_{1d,7d,30d}`, `Structured_{1d,7d,30d}`)
4. **High-cardinality metrics** (`BenchmarkStorageHighCardinalityMetrics`: `Ingest`, `QueryGroupedQuantiles`, `QueryFilteredSeries`, `ListMetricNames`)
5. **Sealing and retention under load** (`BenchmarkStorageSealAndRetentionUnderLoad`: `Standard`, `WithCompaction`)
6. **Large telemetry payloads** (`BenchmarkStorageLargePayloads`: `IngestLargeEventsAndTransactions`, `IngestLargeAttachments`, `ReadLargeEventsAndAttachments`)

It also executes the existing metric scan benchmarks (`BenchmarkQueryMetricsGroupedQuantiles` and `BenchmarkQueryMetricsUngroupedQuantiles`) in the same run.

---

## Commands

Run from the repository root using [Taskfile.yml](../Taskfile.yml):

```bash
# Fast smoke profile for PR / local regression checks (default: count=5, benchtime=300ms, warmup=2)
task server:bench:storage:smoke -- --out ../docs/benchmarks/storage-baseline-smoke.json

# Full representative workload for deeper comparisons and scheduled CI (default: count=3, benchtime=1s, warmup=3)
task server:bench:storage:full -- --out ../docs/benchmarks/storage-baseline-full.json
```

Save both machine-readable JSON and `benchstat`-compatible raw Go benchmark text in one run:

```bash
cd server
go run ./internal/tools/storagebench \
  --profile smoke \
  --count 5 \
  --benchtime 300ms \
  --warmup 2 \
  --out /tmp/storage-smoke.json \
  --raw-out /tmp/storage-smoke.txt
```

Run a subset directly with `go test`:

```bash
cd server
OBSERVE_BENCH_PROFILE=smoke OBSERVE_BENCH_WARMUP=2 \
  go test -run '^$' -bench '^BenchmarkStorageLogSearch' -benchmem -count 5 -benchtime 300ms ./internal/storage
```

### Runner Flags (`server/internal/tools/storagebench`)

| Flag | Default (`smoke`) | Default (`full`) | Description |
| --- | --- | --- | --- |
| `--profile` | `smoke` | `full` | Fixture scale (`smoke` or `full`) |
| `--count` | `5` | `3` | Repeat runs for repeatability statistics (`median`, `mean`, `min`, `max`, `stddev`, `cv_percent`) |
| `--benchtime` | `300ms` | `1s` | Passed to `go test -benchtime` |
| `--warmup` | `2` | `3` | Warmup iterations executed before `b.ResetTimer()` (`OBSERVE_BENCH_WARMUP`) |
| `--bench` | `^Benchmark(Storage\|QueryMetrics)` | `^Benchmark(Storage\|QueryMetrics)` | Benchmark regex passed to `go test -bench` |
| `--timeout` | `15m` | `45m` | Passed to `go test -timeout` |
| `--out` | *(empty)* | *(empty)* | Output path for schema-versioned JSON report |
| `--raw-out` | *(empty)* | *(empty)* | Optional path for raw `go test` output (`benchstat` compatible) |

---

## Deterministic Fixture Specifications

All fixtures use a fixed PRNG seed (`20260390`, `math/rand/v2` PCG) and fixed UTC reference timestamp (`2026-12-10T12:00:00Z`). Exact parameters are defined once in `server/internal/storage/bench_helpers_test.go` and embedded verbatim in the `fixtures` object of every JSON report.

| Workload / Parameter | `smoke` | `full` | Notes |
| --- | --- | --- | --- |
| Warmup iterations | `2` | `3` | Warms SQLite connections, page caches, series cache, and zstd codecs before timing |
| `SustainedIngest` low target rate | `1,000 rec/s` | `2,000 rec/s` | Mixed envelopes (metrics, logs, events, transactions, sessions) |
| `SustainedIngest` high target rate | `5,000 rec/s` | `10,000 rec/s` | Paced burst arrival with periodic flushes |
| `SustainedIngest` window / envelope size | `250 ms` / `50 rec` | `1,000 ms` / `100 rec` | Active partition pre-warmed prior to timing |
| `SustainedIngest` unpaced batch | `2,000 rec` | `10,000 rec` | Maximum writer saturation without inter-arrival sleeps |
| `ConcurrentHistoricalReads` span | `7 days` | `14 days` | Past `N-1` days sealed (`RunMaintenance`), today active |
| `ConcurrentHistoricalReads` data/day | `150` logs, `20` traces, `64` series × `12` buckets | `600` logs, `60` traces, `256` series × `30` buckets | Mix: `QueryMetrics`, `QueryLogs`, `GetTrace` hit, `GetTrace` miss, `QueryTraceSummaries`, `ListIssues` |
| `ConcurrentHistoricalReads` concurrency | `4` readers (`32` ops/iter) | `8` readers (`128` ops/iter) | `ReadUnderIngest` adds a live writer targeting today's partition |
| `LogSearch` partition span | `30 days` | `30 days` | `29` sealed historical days + `1` active day |
| `LogSearch` volume | `200` logs/day (`6,000` total) | `2,000` logs/day (`60,000` total) | `FTS_*` searches rare token (`2` hits/day) forcing full-window scan; `Structured_*` filters `error\|warn` + `service=matchmaker` + `region=us-east-1` (`Limit=100`) |
| `HighCardinalityMetrics` series × buckets × samples | `1,000` × `12` × `2` (`24,000` samples) | `8,000` × `30` × `4` (`960,000` samples) | Distribution metrics within `DefaultMaxQueryMatchedSeries` (`10,000`) |
| `SealAndRetentionUnderLoad` days | `2` expired + `2` retained + today | `4` expired + `4` retained + today | `RetentionDays` equals retained past days; live writer + `2` readers run concurrently on today's partition |
| `SealAndRetentionUnderLoad` data/day | `250` logs, `64` series × `18` buckets | `1,500` logs, `256` series × `60` buckets | `Standard` (`CompactOnSeal=false`) vs `WithCompaction` (`CompactOnSeal=true`) |
| `LargePayloads` event / transaction / attachment | `64 KiB` / `128 KiB` / `256 KiB` (`4` batches) | `256 KiB` / `512 KiB` / `2 MiB` (`10` batches) | Valid structured JSON payloads + pseudo-random binary attachments |

---

## Metric Definitions

Every storage benchmark emits standard Go metrics (`ns/op`, `B/op`, `allocs/op`, and `MB/s` via `b.SetBytes` where payload bytes apply) plus custom `b.ReportMetric` metrics:

- **Latency (`p50-ms/op`, `p95-ms/op`, `p99-ms/op`)**: Nearest-rank percentiles in milliseconds computed over per-operation or per-flush durations inside the timed run (excluding inter-arrival pacing sleep in `SustainedIngest`).
- **Throughput (`records/s`, `samples/s`, `queries/s`, `envelopes/s`, `ops/s`, `MB/s`)**: Committed records, samples, queries, or logical payload bytes per second over wall-clock timed execution.
- **Peak Heap Memory (`peak-heap-MB`)**: Peak heap occupancy (`runtime/metrics` `/memory/classes/heap/objects:bytes` + `/memory/classes/heap/unused:bytes` sampled during execution, plus `runtime.ReadMemStats` `HeapInuse`/`HeapAlloc` after `b.StopTimer()`).
- **Disk Amplification (`disk-amp`, `disk-MB`)**: Ratio of total on-disk bytes across the entire store directory (`meta.db`, daily `.db` partitions, `-wal`/`-shm` sidecars, and attachment files) divided by deterministic uncompressed logical input bytes (`json.Marshal` of telemetry slices plus raw attachment bytes). Values below `1.0x` indicate net compression/rollup reduction (e.g., DDSketch aggregation and zstd payload compression); values above `1.0x` reflect SQLite b-tree/FTS5 index overhead and active WAL files.
- **Maintenance Load Metrics (`ingest-p99-ms`, `query-p99-ms`, `disk-reclaimed-pct`)**: In `BenchmarkStorageSealAndRetentionUnderLoad`, measures live ingest enqueue p99 latency and concurrent query p99 latency during `RunMaintenance`, plus net directory byte change after flushing concurrent live ingest (negative values occur when concurrent WAL growth on today's active partition exceeds the size of small pruned partitions).

---

## Machine-Readable Output Schema

The runner writes JSON with `schema_version: "1"` for automated CI regression tracking:

- `schema_version`, `generated_at`, `profile`, `duration_seconds`
- `git`: `{ "commit", "dirty" }`
- `environment`: `{ "go_version", "goos", "goarch", "gomaxprocs", "num_cpu", "cpu_model", "memory_bytes", "kernel" }`
- `run_config`: `{ "package", "bench_pattern", "count", "benchtime", "warmup_iterations", "timeout", "command" }`
- `fixtures`: exact serialized `benchProfileSpec` from `server/internal/storage`
- `benchmarks[]`: ordered list of entries, each with:
  - `name`, `procs`
  - `runs[]`: raw per-run `iterations`, `ns_per_op`, `bytes_per_op`, `allocs_per_op`, `mb_per_sec`, and `metrics` map
  - `summary`: `{ "count", "median", "mean", "min", "max", "stddev", "cv_percent" }` for `ns_per_op`, allocations, `mb_per_sec`, and every custom metric

Committed baseline reports:

- Smoke baseline JSON: [docs/benchmarks/storage-baseline-smoke.json](benchmarks/storage-baseline-smoke.json)
- Full baseline JSON: [docs/benchmarks/storage-baseline-full.json](benchmarks/storage-baseline-full.json)

---

## Baseline Measurements

### Capture Environment

- **Hardware**: AMD Ryzen 9 8945HS w/ Radeon 780M Graphics (8 cores / 16 logical CPUs), 29.2 GiB RAM (`31,308,931,072` bytes)
- **OS / Kernel**: Linux `6.8.0-147-generic` (`linux/amd64`), local ext4 filesystem
- **Go Version**: `go1.26.12` (`GOMAXPROCS=16`)
- **Base Revision**: `685d7bad168fac670d65b824f961ecf9b7b3bc82`

### Smoke Baseline (`count=5`, `benchtime=300ms`, `warmup=2`, total duration `91.60 s`)

| Benchmark | Median ms/op | Min–Max ms/op | CV% | p95 ms | p99 ms | Throughput | Peak Heap MB | Disk Amp | B/op / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `BenchmarkQueryMetricsGroupedQuantiles` | 58.34 | 14.48–61.56 | 51.86% | - | - | - | - | - | 3012.4 KiB / 105,092 |
| `BenchmarkQueryMetricsUngroupedQuantiles` | 11.52 | 11.36–11.86 | 1.98% | - | - | - | - | - | 1959.9 KiB / 100,895 |
| `BenchmarkStorageSustainedIngest/LowRate` | 202.72 | 202.41–203.35 | 0.18% | 4.02 | 4.02 | 1,233.0 rec/s (0.44 MB/s) | 29.6 | 12.66x | 853.2 KiB / 17,421 |
| `BenchmarkStorageSustainedIngest/HighRate` | 243.13 | 242.35–243.90 | 0.25% | 6.44 | 6.44 | 5,141.0 rec/s (1.85 MB/s) | 36.4 | 5.58x | 3856.0 KiB / 77,647 |
| `BenchmarkStorageSustainedIngest/UnpacedMax` | 41.60 | 39.63–42.74 | 2.86% | 20.92 | 22.41 | 48,079.0 rec/s (17.33 MB/s) | 54.9 | 2.14x | 5118.4 KiB / 102,013 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadOnly` | 50.61 | 41.85–68.92 | 20.10% | 19.89 | 21.67 | 632.3 q/s | 49.0 | 0.97x | 9786.0 KiB / 213,598 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadUnderIngest` | 54.62 | 47.08–95.59 | 32.81% | 21.13 | 23.39 | 585.8 q/s | 45.5 | 0.97x | 12135.2 KiB / 261,788 |
| `BenchmarkStorageLogSearch/FTS_1d` | 11.92 | 11.76–14.49 | 9.41% | 12.72 | 13.49 | 83.9 q/s | 29.6 | 3.60x | 36.1 KiB / 319 |
| `BenchmarkStorageLogSearch/Structured_1d` | 0.18 | 0.17–0.29 | 24.57% | 0.21 | 0.25 | 5,589.0 q/s | 32.7 | 3.60x | 54.8 KiB / 836 |
| `BenchmarkStorageLogSearch/FTS_7d` | 12.43 | 12.02–14.32 | 7.36% | 13.67 | 13.86 | 80.5 q/s | 30.7 | 3.60x | 99.9 KiB / 1,734 |
| `BenchmarkStorageLogSearch/Structured_7d` | 1.19 | 1.03–1.50 | 15.78% | 1.56 | 2.28 | 842.5 q/s | 40.5 | 3.60x | 221.1 KiB / 5,068 |
| `BenchmarkStorageLogSearch/FTS_30d` | 27.19 | 26.85–27.48 | 0.87% | 28.73 | 28.73 | 36.8 q/s | 37.3 | 3.60x | 793.8 KiB / 22,428 |
| `BenchmarkStorageLogSearch/Structured_30d` | 15.80 | 15.31–17.02 | 4.68% | 17.78 | 17.83 | 63.3 q/s | 30.4 | 3.60x | 1238.4 KiB / 34,900 |
| `BenchmarkStorageHighCardinalityMetrics/Ingest` | 169.82 | 167.81–200.56 | 7.80% | 69.30 | 72.74 | 141,332.0 samples/s (45.02 MB/s) | 80.5 | 2.06x | 58739.7 KiB / 1,159,057 |
| `BenchmarkStorageHighCardinalityMetrics/QueryGroupedQuantiles` | 18.54 | 18.00–19.16 | 2.28% | 19.96 | 19.96 | 53.9 q/s | 37.5 | 2.05x | 4807.2 KiB / 174,952 |
| `BenchmarkStorageHighCardinalityMetrics/QueryFilteredSeries` | 4.16 | 4.06–4.31 | 2.24% | 4.88 | 5.23 | 240.3 q/s | 52.7 | 2.05x | 950.3 KiB / 44,177 |
| `BenchmarkStorageHighCardinalityMetrics/ListMetricNames` | 0.31 | 0.30–0.31 | 0.71% | 0.34 | 0.62 | 3,256.0 q/s | 51.0 | 2.05x | 140.7 KiB / 57 |
| `BenchmarkStorageSealAndRetentionUnderLoad/Standard` | 105.83 | 105.24–108.71 | 1.34% | 108.50 | 108.50 | 9.4 ops/s | 54.2 | 2.40x | 13134.6 KiB / 442,701 |
| `BenchmarkStorageSealAndRetentionUnderLoad/WithCompaction` | 117.99 | 116.87–155.07 | 12.91% | 120.50 | 120.50 | 8.5 ops/s | 56.7 | 2.48x | 14038.9 KiB / 473,292 |
| `BenchmarkStorageLargePayloads/IngestLargeEventsAndTransactions` | 15.14 | 14.72–15.99 | 3.08% | 9.14 | 10.41 | 264.3 env/s (52.13 MB/s) | 69.8 | 1.16x | 4549.7 KiB / 70,488 |
| `BenchmarkStorageLargePayloads/IngestLargeAttachments` | 8.65 | 8.34–8.98 | 2.79% | 7.35 | 9.76 | 462.6 env/s (121.40 MB/s) | 45.9 | 1.72x | 75.4 KiB / 1,624 |
| `BenchmarkStorageLargePayloads/ReadLargeEventsAndAttachments` | 0.17 | 0.16–0.17 | 3.68% | 0.31 | 0.48 | 5,826.0 ops/s (1908.21 MB/s) | 48.6 | 1.16x | 358.6 KiB / 277 |

Smoke maintenance concurrency metrics: `Standard` observed `ingest-p99-ms=0.02 ms`, `query-p99-ms=15.47 ms`; `WithCompaction` observed `ingest-p99-ms=0.02 ms`, `query-p99-ms=16.60 ms`.

### Full Baseline (`count=3`, `benchtime=1s`, `warmup=3`, total duration `283.72 s`)

| Benchmark | Median ms/op | Min–Max ms/op | CV% | p95 ms | p99 ms | Throughput | Peak Heap MB | Disk Amp | B/op / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `BenchmarkQueryMetricsGroupedQuantiles` | 13.15 | 12.87–13.31 | 1.73% | - | - | - | - | - | 3011.9 KiB / 105,047 |
| `BenchmarkQueryMetricsUngroupedQuantiles` | 10.83 | 10.63–14.82 | 19.54% | - | - | - | - | - | 1959.9 KiB / 100,884 |
| `BenchmarkStorageSustainedIngest/LowRate` | 959.69 | 957.25–1339.65 | 20.27% | 8.69 | 40.73 | 2,084.0 rec/s (0.77 MB/s) | 41.5 | 4.76x | 6141.4 KiB / 123,896 |
| `BenchmarkStorageSustainedIngest/HighRate` | 1001.14 | 1001.06–1011.66 | 0.61% | 23.06 | 26.64 | 9,989.0 rec/s (3.70 MB/s) | 61.8 | 3.26x | 27261.8 KiB / 529,609 |
| `BenchmarkStorageSustainedIngest/UnpacedMax` | 219.72 | 216.02–225.76 | 2.23% | 34.18 | 44.48 | 45,513.0 rec/s (16.88 MB/s) | 64.2 | 1.15x | 22628.2 KiB / 435,909 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadOnly` | 524.27 | 513.16–580.62 | 6.71% | 65.93 | 76.43 | 244.1 q/s | 56.6 | 0.33x | 274399.9 KiB / 8,823,988 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadUnderIngest` | 721.40 | 674.87–1725.83 | 57.06% | 89.45 | 121.10 | 177.4 q/s | 59.9 | 0.33x | 310010.5 KiB / 9,655,613 |
| `BenchmarkStorageLogSearch/FTS_1d` | 117.91 | 115.22–142.15 | 11.86% | 150.90 | 150.90 | 8.5 q/s | 30.7 | 1.68x | 38.6 KiB / 320 |
| `BenchmarkStorageLogSearch/Structured_1d` | 1.14 | 1.08–1.33 | 10.97% | 1.29 | 1.99 | 878.4 q/s | 35.5 | 1.68x | 229.2 KiB / 5,866 |
| `BenchmarkStorageLogSearch/FTS_7d` | 98.68 | 98.54–99.46 | 0.50% | 103.30 | 103.30 | 10.1 q/s | 30.9 | 1.68x | 100.3 KiB / 1,740 |
| `BenchmarkStorageLogSearch/Structured_7d` | 3.60 | 3.46–3.74 | 3.86% | 4.19 | 4.85 | 277.7 q/s | 44.7 | 1.68x | 652.6 KiB / 17,802 |
| `BenchmarkStorageLogSearch/FTS_30d` | 115.29 | 112.51–115.69 | 1.51% | 122.60 | 122.60 | 8.7 q/s | 36.4 | 1.68x | 794.5 KiB / 22,456 |
| `BenchmarkStorageLogSearch/Structured_30d` | 3.38 | 3.36–3.57 | 3.39% | 4.01 | 4.73 | 295.6 q/s | 40.5 | 1.68x | 652.6 KiB / 17,802 |
| `BenchmarkStorageHighCardinalityMetrics/Ingest` | 4278.39 | 4262.54–4494.42 | 2.98% | 183.90 | 574.00 | 224,384.0 samples/s (71.47 MB/s) | 1102.0 | 0.18x | 1604360.1 KiB / 28,787,073 |
| `BenchmarkStorageHighCardinalityMetrics/QueryGroupedQuantiles` | 380.41 | 373.25–396.80 | 3.15% | 394.50 | 394.50 | 2.6 q/s | 90.2 | 0.18x | 60102.4 KiB / 3,408,328 |
| `BenchmarkStorageHighCardinalityMetrics/QueryFilteredSeries` | 81.35 | 81.28–81.54 | 0.17% | 84.67 | 84.67 | 12.3 q/s | 60.8 | 0.18x | 14904.3 KiB / 871,664 |
| `BenchmarkStorageHighCardinalityMetrics/ListMetricNames` | 2.76 | 2.76–2.76 | 0.05% | 3.50 | 4.20 | 362.7 q/s | 55.1 | 0.18x | 1055.8 KiB / 119 |
| `BenchmarkStorageSealAndRetentionUnderLoad/Standard` | 557.30 | 528.36–2116.30 | 85.13% | 583.60 | 583.60 | 1.8 ops/s | 151.0 | 0.55x | 194353.1 KiB / 9,811,285 |
| `BenchmarkStorageSealAndRetentionUnderLoad/WithCompaction` | 669.48 | 659.13–671.34 | 0.99% | 676.40 | 676.40 | 1.5 ops/s | 199.2 | 0.62x | 211161.7 KiB / 10,784,181 |
| `BenchmarkStorageLargePayloads/IngestLargeEventsAndTransactions` | 75.56 | 75.41–76.46 | 0.75% | 12.91 | 14.18 | 132.4 env/s (104.19 MB/s) | 589.4 | 0.27x | 45001.8 KiB / 686,776 |
| `BenchmarkStorageLargePayloads/IngestLargeAttachments` | 28.94 | 28.72–29.26 | 0.94% | 8.35 | 9.35 | 345.6 env/s (724.87 MB/s) | 330.8 | 1.05x | 157.2 KiB / 3,187 |
| `BenchmarkStorageLargePayloads/ReadLargeEventsAndAttachments` | 0.70 | 0.69–0.70 | 1.23% | 1.10 | 1.31 | 1,429.0 ops/s (3372.02 MB/s) | 591.1 | 0.82x | 2388.5 KiB / 277 |

Full maintenance concurrency metrics: `Standard` observed `ingest-p99-ms=0.02 ms`, `query-p99-ms=27.73 ms`, `disk-reclaimed-pct=1.67%`; `WithCompaction` observed `ingest-p99-ms=0.03 ms`, `query-p99-ms=28.26 ms`, `disk-reclaimed-pct=-10.54%`.

---

## Key Baseline Observations and Repeatability Notes

- **Steady-state repeatability**: Across dedicated runs, steady-state workloads (`HighRate`, `UnpacedMax`, `FTS_7d`/`FTS_30d`, `HighCardinalityMetrics/*`, `LargePayloads/*`, `SealAndRetentionUnderLoad/WithCompaction`) show `0.05%–3.5%` CV on `ns/op` and near-zero variance on `B/op`, `allocs/op`, and `disk-amp`. Occasional single-run outliers on shared developer hosts (e.g., `ReadUnderIngest` or `SealAndRetentionUnderLoad/Standard` during concurrent host build activity) show why CI comparisons should track median and report variance before enforcing hard timing gates.
- **Unsealed vs. sealed FTS5 search cost**: In `BenchmarkStorageLogSearch`, `FTS_1d` queries the unsealed active partition (whose FTS5 index has not been merged into one segment by `optimizeLogSearchIndex`), accounting for most of the latency in `FTS_7d` as well. Extending from `7d` to `30d` crosses `defaultMaxOpenReadParts = 16`, increasing allocations (`1,740 -> 22,456` allocs/op) as read partition handles rotate through the LRU cache.
- **Newest-first `Limit` short-circuiting**: `Structured_30d` scans all 30 days in `smoke` (`0.18 ms -> 1.19 ms -> 15.80 ms`), whereas at `full` density (`2,000` logs/day) the 100-row limit is satisfied within ~6 partitions (`3.60 ms` for 7d vs `3.38 ms` for 30d).
- **Seal read-handle contention**: `sealPartition` switches past partitions from `WAL` to `DELETE` journal mode (`PRAGMA journal_mode = DELETE`), so concurrent readers targeting an unsealed past partition at the exact moment it seals can receive `SQLITE_BUSY`. `BenchmarkStorageSealAndRetentionUnderLoad` therefore directs concurrent live reads and writes to today's active partition while `RunMaintenance` seals and prunes past partitions, confirming live ingest enqueue p99 stays under `0.05 ms`.
- **Disk amplification vs. rollup/compression**: Fixed `meta.db` and WAL header overhead dominates tiny smoke batches (`12.66x` in smoke `LowRate`), dropping to `1.15x` under sustained unpaced ingest (`full`), `0.27x` for zstd-compressed large JSON payloads, and `0.18x` for 8,000-series high-cardinality metric buckets aggregated into DDSketches.
