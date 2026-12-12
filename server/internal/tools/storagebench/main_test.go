// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseBenchmarkOutputAndSummaryStats(t *testing.T) {
	t.Parallel()

	sampleOutput := strings.Join([]string{
		"goos: linux",
		"goarch: amd64",
		"pkg: github.com/cafecito-games/observe/server/internal/storage",
		"cpu: AMD Ryzen 9 8945HS",
		"BenchmarkStorageSustainedIngest/LowRate-16   \t       2\t 200000000 ns/op\t   2.50 MB/s\t     1.80 disk-amp\t     0.50 disk-MB\t     3.00 p50-ms/op\t     5.00 p95-ms/op\t     7.00 p99-ms/op\t    24.0 peak-heap-MB\t  1000.0 records/s\t  500000 B/op\t    5000 allocs/op",
		"BenchmarkStorageSustainedIngest/LowRate-16   \t       2\t 210000000 ns/op\t   2.40 MB/s\t     1.82 disk-amp\t     0.51 disk-MB\t     3.20 p50-ms/op\t     5.50 p95-ms/op\t     7.50 p99-ms/op\t    25.0 peak-heap-MB\t   980.0 records/s\t  510000 B/op\t    5050 allocs/op",
		"BenchmarkStorageSustainedIngest/LowRate-16   \t       2\t 220000000 ns/op\t   2.30 MB/s\t     1.84 disk-amp\t     0.52 disk-MB\t     3.40 p50-ms/op\t     6.00 p95-ms/op\t     8.00 p99-ms/op\t    26.0 peak-heap-MB\t   960.0 records/s\t  520000 B/op\t    5100 allocs/op",
		"BenchmarkQueryMetricsGroupedQuantiles-16     \t      20\t  10000000 ns/op\t 3000000 B/op\t  100000 allocs/op",
		"PASS",
		"ok  \tgithub.com/cafecito-games/observe/server/internal/storage\t1.234s",
	}, "\n")

	entries, err := parseBenchmarkOutput(strings.NewReader(sampleOutput))
	require.NoError(t, err)
	require.Len(t, entries, 2)

	sustained := entries[0]
	assert.Equal(t, "BenchmarkStorageSustainedIngest/LowRate", sustained.Name)
	assert.Equal(t, 16, sustained.Procs)
	require.Len(t, sustained.Runs, 3)

	assert.InDelta(t, 210000000.0, sustained.Summary.NsPerOp.Median, 0.01)
	assert.InDelta(t, 210000000.0, sustained.Summary.NsPerOp.Mean, 0.01)
	assert.InDelta(t, 200000000.0, sustained.Summary.NsPerOp.Min, 0.01)
	assert.InDelta(t, 220000000.0, sustained.Summary.NsPerOp.Max, 0.01)
	assert.InDelta(t, 4.76, sustained.Summary.NsPerOp.CVPercent, 0.02)

	require.NotNil(t, sustained.Summary.MBPerSec)
	assert.InDelta(t, 2.40, sustained.Summary.MBPerSec.Median, 0.001)
	require.NotNil(t, sustained.Summary.BytesPerOp)
	assert.InDelta(t, 510000.0, sustained.Summary.BytesPerOp.Median, 0.01)
	require.NotNil(t, sustained.Summary.AllocsPerOp)
	assert.InDelta(t, 5050.0, sustained.Summary.AllocsPerOp.Median, 0.01)

	assert.InDelta(t, 5.50, sustained.Summary.Metrics["p95-ms/op"].Median, 0.001)
	assert.InDelta(t, 7.50, sustained.Summary.Metrics["p99-ms/op"].Median, 0.001)
	assert.InDelta(t, 980.0, sustained.Summary.Metrics["records/s"].Median, 0.001)
	assert.InDelta(t, 1.82, sustained.Summary.Metrics["disk-amp"].Median, 0.001)

	grouped := entries[1]
	assert.Equal(t, "BenchmarkQueryMetricsGroupedQuantiles", grouped.Name)
	assert.Len(t, grouped.Runs, 1)
	assert.Nil(t, grouped.Summary.MBPerSec)
	assert.InDelta(t, 0.0, grouped.Summary.NsPerOp.CVPercent, 0.001)

	var table bytes.Buffer
	writeSummaryTable(&table, benchmarkReport{
		Profile:         "smoke",
		DurationSeconds: 1.23,
		RunConfig: runConfigMetadata{
			Count:            3,
			Benchtime:        "500ms",
			WarmupIterations: 2,
		},
		Benchmarks: entries,
	})
	assert.Contains(t, table.String(), "BenchmarkStorageSustainedIngest/LowRate")
	assert.Contains(t, table.String(), "980.0 records/s")
	assert.Contains(t, table.String(), "1.82x")
}

func TestExtractFixturesJSON(t *testing.T) {
	t.Parallel()

	output := "=== RUN   TestStorageBenchDescribeFixtures\nOBSERVE_BENCH_FIXTURES={\"profile\":\"smoke\",\"log_search_days\":30}\n--- PASS: TestStorageBenchDescribeFixtures (0.00s)\nPASS\n"
	raw, err := extractFixturesJSON(strings.NewReader(output))
	require.NoError(t, err)
	assert.JSONEq(t, `{"profile":"smoke","log_search_days":30}`, string(raw))
}

func TestSplitBenchmarkProcs(t *testing.T) {
	t.Parallel()

	name, procs := splitBenchmarkProcs("BenchmarkStorageLogSearch/FTS_30d-16")
	assert.Equal(t, "BenchmarkStorageLogSearch/FTS_30d", name)
	assert.Equal(t, 16, procs)

	name, procs = splitBenchmarkProcs("BenchmarkStorageLogSearch/FTS_30d")
	assert.Equal(t, "BenchmarkStorageLogSearch/FTS_30d", name)
	assert.Equal(t, 1, procs)
}

func TestComputeMetricStatsNegativeMean(t *testing.T) {
	t.Parallel()

	stats := computeMetricStats([]float64{-57.12, 1.673, 1.796})
	assert.Equal(t, 3, stats.Count)
	assert.InDelta(t, -17.8837, stats.Mean, 0.001)
	assert.InDelta(t, 33.9797, stats.StdDev, 0.001)
	assert.InDelta(t, 190.0, stats.CVPercent, 0.2)
}
