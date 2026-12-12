# Storage and Ingestion Performance Benchmarks

This document describes Observe's repeatable storage and ingestion benchmark suite (`server/internal/storage/`), the machine-readable runner (`go run ./internal/tools storage-bench`), fixture definitions, and baseline repeatability measurements.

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
go run ./internal/tools storage-bench \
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

### Runner Flags (`go run ./internal/tools storage-bench`)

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
- **Disk Amplification (`disk-amp`, `disk-MB`)**: Ratio of total on-disk bytes across the entire store directory (`meta.db`, daily `.db` partitions, `-wal`/`-shm` sidecars, and attachment files) divided by deterministic uncompressed logical input bytes (`json.Marshal` of telemetry slices plus raw attachment bytes). Values below `1.0x` indicate net compression/rollup reduction (e.g., DDSketch aggregation and zstd payload compression); values above `1.0x` reflect SQLite b-tree/FTS5 index overhead and active WAL files. In `BenchmarkStorageSealAndRetentionUnderLoad`, post-maintenance `disk-amp` divides remaining on-disk bytes by the logical input bytes of retained partitions plus concurrent live envelopes ingested during maintenance.
- **Maintenance Load Metrics (`ingest-p99-ms`, `query-p99-ms`, `disk-reclaimed-pct`)**: In `BenchmarkStorageSealAndRetentionUnderLoad`, measures live ingest enqueue p99 latency and concurrent query p99 latency during `RunMaintenance`, plus net directory byte change after flushing concurrent live ingest (negative values occur when concurrent WAL growth on today's active partition exceeds the size of small pruned partitions; `cv_percent` normalizes standard deviation by `|mean|` when `mean != 0`).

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
- **Base Revision**: `d2125ffe30b4e1fd3e0304abce0d4691cec531eb` (rebased on `origin/main` `96b4e2b2ab61`)

### Smoke Baseline (`count=5`, `benchtime=300ms`, `warmup=2`, total duration `109.17 s`)

| Benchmark | Median ms/op | Min–Max ms/op | CV% | p95 ms | p99 ms | Throughput | Peak Heap MB | Disk Amp | B/op / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `BenchmarkQueryMetricsGroupedQuantiles` | 14.74 | 14.62–18.55 | 10.80% | - | - | - | - | - | 3011.8 KiB / 105,062 |
| `BenchmarkQueryMetricsUngroupedQuantiles` | 44.74 | 13.44–48.88 | 37.50% | - | - | - | - | - | 1960.5 KiB / 100,915 |
| `BenchmarkStorageSustainedIngest/LowRate` | 250.65 | 250.43–252.07 | 0.32% | 16.35 | 16.35 | 997.4 rec/s (0.36 MB/s) | 29.7 | 12.66x | 853.3 KiB / 17,464 |
| `BenchmarkStorageSustainedIngest/HighRate` | 258.87 | 253.51–259.99 | 1.21% | 27.19 | 27.19 | 4,829.0 rec/s (1.74 MB/s) | 36.4 | 5.58x | 3859.2 KiB / 77,780 |
| `BenchmarkStorageSustainedIngest/UnpacedMax` | 161.88 | 115.29–174.33 | 14.87% | 45.61 | 45.61 | 12,355.0 rec/s (4.45 MB/s) | 39.8 | 3.12x | 5190.0 KiB / 102,418 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadOnly` | 176.13 | 162.06–187.86 | 6.71% | 60.97 | 71.55 | 181.7 q/s | 48.5 | 0.97x | 9656.2 KiB / 213,454 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadUnderIngest` | 222.50 | 152.57–231.32 | 15.90% | 78.62 | 91.48 | 143.8 q/s | 44.1 | 0.97x | 13470.7 KiB / 288,077 |
| `BenchmarkStorageLogSearch/FTS_1d` | 33.23 | 30.77–45.83 | 17.99% | 47.53 | 47.53 | 30.1 q/s | 29.2 | 3.60x | 37.5 KiB / 319 |
| `BenchmarkStorageLogSearch/Structured_1d` | 0.59 | 0.39–0.66 | 18.07% | 0.91 | 3.78 | 1,704.0 q/s | 53.3 | 3.60x | 54.8 KiB / 836 |
| `BenchmarkStorageLogSearch/FTS_7d` | 27.45 | 15.88–27.78 | 23.27% | 30.77 | 30.77 | 36.4 q/s | 30.0 | 3.60x | 100.9 KiB / 1,734 |
| `BenchmarkStorageLogSearch/Structured_7d` | 1.61 | 1.27–1.79 | 12.64% | 2.05 | 2.73 | 622.3 q/s | 52.8 | 3.60x | 221.1 KiB / 5,068 |
| `BenchmarkStorageLogSearch/FTS_30d` | 33.40 | 26.13–35.00 | 13.51% | 34.68 | 34.68 | 29.9 q/s | 35.6 | 3.60x | 793.3 KiB / 22,427 |
| `BenchmarkStorageLogSearch/Structured_30d` | 15.42 | 14.93–17.42 | 6.21% | 16.66 | 17.42 | 64.9 q/s | 49.0 | 3.60x | 1238.7 KiB / 34,905 |
| `BenchmarkStorageHighCardinalityMetrics/Ingest` | 159.67 | 155.30–175.72 | 4.92% | 65.97 | 67.12 | 150,312.0 samples/s (47.89 MB/s) | 79.8 | 2.05x | 58739.6 KiB / 1,159,064 |
| `BenchmarkStorageHighCardinalityMetrics/QueryGroupedQuantiles` | 18.58 | 17.86–38.32 | 37.48% | 20.52 | 20.52 | 53.8 q/s | 41.8 | 2.05x | 4807.4 KiB / 174,953 |
| `BenchmarkStorageHighCardinalityMetrics/QueryFilteredSeries` | 5.42 | 4.68–6.50 | 12.03% | 7.21 | 8.50 | 184.6 q/s | 50.1 | 2.05x | 950.4 KiB / 44,177 |
| `BenchmarkStorageHighCardinalityMetrics/ListMetricNames` | 0.31 | 0.31–0.32 | 1.56% | 0.35 | 0.73 | 3,232.0 q/s | 55.4 | 2.05x | 140.7 KiB / 57 |
| `BenchmarkStorageSealAndRetentionUnderLoad/Standard` | 103.01 | 100.52–107.69 | 2.86% | 105.10 | 105.10 | 9.7 ops/s | 55.7 | 3.47x | 13077.8 KiB / 431,077 |
| `BenchmarkStorageSealAndRetentionUnderLoad/WithCompaction` | 117.14 | 114.69–123.06 | 2.63% | 122.20 | 122.20 | 8.5 ops/s | 58.0 | 3.51x | 14459.5 KiB / 473,960 |
| `BenchmarkStorageLargePayloads/IngestLargeEventsAndTransactions` | 14.68 | 14.34–14.99 | 2.00% | 8.53 | 9.88 | 272.6 env/s (53.78 MB/s) | 70.0 | 1.16x | 4549.7 KiB / 70,488 |
| `BenchmarkStorageLargePayloads/IngestLargeAttachments` | 8.48 | 8.10–8.70 | 2.82% | 6.91 | 8.94 | 471.7 env/s (123.79 MB/s) | 47.1 | 1.72x | 75.4 KiB / 1,624 |
| `BenchmarkStorageLargePayloads/ReadLargeEventsAndAttachments` | 0.16 | 0.16–0.17 | 1.66% | 0.28 | 0.54 | 6,143.0 ops/s (2012.20 MB/s) | 60.4 | 1.16x | 358.6 KiB / 277 |

Smoke maintenance concurrency metrics: `Standard` observed `ingest-p99-ms=0.02 ms`, `query-p99-ms=15.87 ms`, `disk-reclaimed-pct=-42.13%` (CV `6.02%`); `WithCompaction` observed `ingest-p99-ms=0.01 ms`, `query-p99-ms=15.94 ms`, `disk-reclaimed-pct=-45.89%` (CV `4.34%`).

### Full Baseline (`count=3`, `benchtime=1s`, `warmup=3`, total duration `358.57 s`)

| Benchmark | Median ms/op | Min–Max ms/op | CV% | p95 ms | p99 ms | Throughput | Peak Heap MB | Disk Amp | B/op / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `BenchmarkQueryMetricsGroupedQuantiles` | 12.81 | 12.73–13.05 | 1.27% | - | - | - | - | - | 3012.1 KiB / 105,048 |
| `BenchmarkQueryMetricsUngroupedQuantiles` | 10.79 | 10.62–10.82 | 1.02% | - | - | - | - | - | 1960.5 KiB / 100,885 |
| `BenchmarkStorageSustainedIngest/LowRate` | 1000.86 | 1000.80–1001.38 | 0.03% | 5.41 | 5.41 | 1,998.0 rec/s (0.74 MB/s) | 35.3 | 5.14x | 6096.2 KiB / 123,295 |
| `BenchmarkStorageSustainedIngest/HighRate` | 1753.94 | 1698.60–1815.48 | 3.33% | 10.67 | 926.10 | 5,701.0 rec/s (2.11 MB/s) | 62.1 | 3.27x | 27245.9 KiB / 529,452 |
| `BenchmarkStorageSustainedIngest/UnpacedMax` | 1896.50 | 308.36–2049.03 | 67.98% | 1299.00 | 2760.00 | 5,273.0 rec/s (1.96 MB/s) | 64.2 | 1.06x | 22632.1 KiB / 436,002 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadOnly` | 496.47 | 464.37–856.23 | 35.92% | 60.84 | 71.81 | 257.8 q/s | 58.4 | 0.33x | 275205.7 KiB / 8,796,474 |
| `BenchmarkStorageConcurrentHistoricalReads/ReadUnderIngest` | 547.75 | 419.12–1195.41 | 57.72% | 68.17 | 75.30 | 233.7 q/s | 63.3 | 0.33x | 304460.4 KiB / 9,442,042 |
| `BenchmarkStorageLogSearch/FTS_1d` | 131.60 | 96.35–275.98 | 56.66% | 144.40 | 144.40 | 7.6 q/s | 30.7 | 1.68x | 38.0 KiB / 320 |
| `BenchmarkStorageLogSearch/Structured_1d` | 1.15 | 1.10–1.17 | 2.96% | 1.38 | 1.88 | 873.3 q/s | 55.5 | 1.68x | 229.2 KiB / 5,866 |
| `BenchmarkStorageLogSearch/FTS_7d` | 100.32 | 99.34–105.85 | 3.45% | 106.20 | 106.20 | 10.0 q/s | 31.0 | 1.68x | 101.0 KiB / 1,740 |
| `BenchmarkStorageLogSearch/Structured_7d` | 11.20 | 11.08–12.74 | 7.94% | 19.14 | 21.12 | 89.3 q/s | 56.2 | 1.68x | 653.4 KiB / 17,807 |
| `BenchmarkStorageLogSearch/FTS_30d` | 312.71 | 125.96–416.54 | 51.65% | 352.70 | 352.70 | 3.2 q/s | 32.6 | 1.68x | 797.0 KiB / 22,456 |
| `BenchmarkStorageLogSearch/Structured_30d` | 3.93 | 3.79–4.14 | 4.55% | 4.92 | 5.49 | 254.7 q/s | 55.8 | 1.68x | 653.0 KiB / 17,807 |
| `BenchmarkStorageHighCardinalityMetrics/Ingest` | 4470.94 | 4470.57–4620.73 | 1.92% | 194.90 | 617.80 | 214,720.0 samples/s (68.40 MB/s) | 1094.0 | 0.18x | 1604359.3 KiB / 28,787,063 |
| `BenchmarkStorageHighCardinalityMetrics/QueryGroupedQuantiles` | 377.59 | 371.66–391.42 | 2.67% | 381.10 | 381.10 | 2.6 q/s | 89.9 | 0.18x | 60102.4 KiB / 3,408,328 |
| `BenchmarkStorageHighCardinalityMetrics/QueryFilteredSeries` | 84.46 | 83.82–85.96 | 1.30% | 89.61 | 89.61 | 11.8 q/s | 78.7 | 0.18x | 14904.9 KiB / 871,665 |
| `BenchmarkStorageHighCardinalityMetrics/ListMetricNames` | 4.02 | 3.96–4.09 | 1.58% | 4.95 | 5.70 | 248.8 q/s | 73.5 | 0.18x | 1055.8 KiB / 119 |
| `BenchmarkStorageSealAndRetentionUnderLoad/Standard` | 819.37 | 767.38–824.14 | 3.92% | 947.60 | 947.60 | 1.2 ops/s | 232.8 | 1.14x | 191841.8 KiB / 9,339,749 |
| `BenchmarkStorageSealAndRetentionUnderLoad/WithCompaction` | 721.92 | 673.00–942.84 | 18.45% | 764.80 | 764.80 | 1.4 ops/s | 184.0 | 1.06x | 216016.6 KiB / 10,921,381 |
| `BenchmarkStorageLargePayloads/IngestLargeEventsAndTransactions` | 77.32 | 77.29–78.50 | 0.89% | 13.41 | 15.81 | 129.3 env/s (101.82 MB/s) | 589.3 | 0.27x | 45001.7 KiB / 686,775 |
| `BenchmarkStorageLargePayloads/IngestLargeAttachments` | 29.41 | 29.10–29.58 | 0.84% | 8.43 | 9.16 | 340.0 env/s (713.16 MB/s) | 330.5 | 1.05x | 157.2 KiB / 3,187 |
| `BenchmarkStorageLargePayloads/ReadLargeEventsAndAttachments` | 0.74 | 0.73–0.74 | 0.60% | 1.20 | 1.38 | 1,357.0 ops/s (3202.30 MB/s) | 628.3 | 0.82x | 2388.5 KiB / 277 |

Full maintenance concurrency metrics: `Standard` observed `ingest-p99-ms=0.03 ms`, `query-p99-ms=55.18 ms`, `disk-reclaimed-pct=-20.14%` (CV `41.39%`); `WithCompaction` observed `ingest-p99-ms=0.03 ms`, `query-p99-ms=28.99 ms`, `disk-reclaimed-pct=-11.21%` (CV `43.43%`).

---

## Key Baseline Observations and Repeatability Notes

- **Steady-state repeatability and shared-host sensitivity**: On quiet runs, CPU- and memory-bound workloads (`LowRate`, `HighCardinalityMetrics/*`, `LargePayloads/*`, `QueryMetrics*`) show `0.03%–2.9%` CV on `ns/op` and near-zero variance on `B/op`, `allocs/op`, and `disk-amp`. Disk-fsync-sensitive workloads (`UnpacedMax`, `ReadUnderIngest`, `FTS_30d`) show higher variance when competing with concurrent builds/tests on a shared developer host (e.g., `UnpacedMax` ranged from `308 ms` / `32k+ rec/s` on a quiet run to `2,049 ms` during concurrent host disk I/O), reinforcing why CI comparisons should run on dedicated comparable runners and report variance before enforcing hard timing gates.
- **Unsealed vs. sealed FTS5 search cost**: In `BenchmarkStorageLogSearch`, `FTS_1d` queries the unsealed active partition (whose FTS5 index has not been merged into one segment by `optimizeLogSearchIndex`), accounting for most of the latency in `FTS_7d` as well. Extending from `7d` to `30d` crosses `defaultMaxOpenReadParts = 16`, increasing allocations (`1,740 -> 22,456` allocs/op) as read partition handles rotate through the LRU cache.
- **Newest-first `Limit` short-circuiting**: `Structured_30d` scans all 30 days in `smoke` (`0.59 ms -> 1.61 ms -> 15.42 ms`), whereas at `full` density (`2,000` logs/day) the 100-row limit is satisfied within ~6 partitions (`11.20 ms` for 7d vs `3.93 ms` for 30d, identical `17,807` allocs/op).
- **Seal read-handle contention and compaction trade-off**: `sealPartition` switches past partitions from `WAL` to `DELETE` journal mode (`PRAGMA journal_mode = DELETE`), so concurrent readers targeting an unsealed past partition at the exact moment it seals can receive `SQLITE_BUSY`. `BenchmarkStorageSealAndRetentionUnderLoad` therefore directs concurrent live reads and writes to today's active partition while `RunMaintenance` seals and prunes past partitions, confirming live ingest enqueue p99 stays under `0.05 ms` and `CompactOnSeal` lowers retained disk amplification (`1.14x -> 1.06x` in `full`).
- **Disk amplification vs. rollup/compression**: Fixed `meta.db` and WAL header overhead dominates tiny smoke batches (`12.66x` in smoke `LowRate`), dropping to `1.06x` under sustained unpaced ingest (`full`), `0.27x` for zstd-compressed large JSON payloads, and `0.18x` for 8,000-series high-cardinality metric buckets aggregated into DDSketches.

---

## Baseline Comparison and Scheduled CI Tracking

Compare any JSON report produced by `storage-bench` against a committed baseline or previous CI artifact using the `storage-bench compare` subcommand:

```bash
# Run a candidate smoke benchmark and compare against the committed smoke baseline (warn-only)
task server:bench:storage:smoke -- --out /tmp/storage-smoke.json
task server:bench:storage:compare -- \
  --baseline ../docs/benchmarks/storage-baseline-smoke.json \
  --candidate /tmp/storage-smoke.json \
  --out /tmp/storage-smoke-compare.json \
  --summary-out /tmp/storage-smoke-compare.md
```

The comparator reports `ns/op` deltas alongside baseline/candidate CV%, a combined variance noise floor (`max(10%, 2 * sqrt(base_cv^2 + cand_cv^2))`), environment/fixture comparability notices, and hardware-independent allocation/disk deltas (`B/op`, `allocs/op`, `disk-amp`). It defaults to warn-only (`--enforce=false`) so variance is tracked before enforcing hard timing gates.

Scheduled and manual runs execute on pinned `ubuntu-24.04` runners via [`.github/workflows/performance-benchmarks.yml`](../.github/workflows/performance-benchmarks.yml) and retain machine-readable artifacts for 90 days. See [CI Performance Tracking and Cross-Module Contract Checks](ci-performance-and-contracts.md) for triggers, artifact download commands, and variance policy details.
