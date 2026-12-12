// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeSyntheticReport(profile string, env envMetadata, benchmarks []benchmarkEntry) benchmarkReport {
	return benchmarkReport{
		SchemaVersion: schemaVersion,
		GeneratedAt:   "2026-12-12T10:00:00Z",
		Profile:       profile,
		Git: gitMetadata{
			Commit: "abcdef1234567890",
			Dirty:  false,
		},
		Environment: env,
		RunConfig: runConfigMetadata{
			Package:          storagePackage,
			BenchPattern:     defaultBenchPattern,
			Count:            5,
			Benchtime:        "300ms",
			WarmupIterations: 2,
		},
		Fixtures:   json.RawMessage(`{"profile":"` + profile + `","seed":20260390}`),
		Benchmarks: benchmarks,
	}
}

func makeBenchEntry(name string, nsMedian, nsCV, bytesMedian, allocsMedian, diskAmp float64) benchmarkEntry {
	bStats := metricStats{Count: 5, Median: bytesMedian, Mean: bytesMedian, CVPercent: 0.1}
	aStats := metricStats{Count: 5, Median: allocsMedian, Mean: allocsMedian, CVPercent: 0.1}
	return benchmarkEntry{
		Name:  name,
		Procs: 4,
		Summary: benchmarkSummary{
			NsPerOp: metricStats{
				Count:     5,
				Median:    nsMedian,
				Mean:      nsMedian,
				CVPercent: nsCV,
			},
			BytesPerOp:  &bStats,
			AllocsPerOp: &aStats,
			Metrics: map[string]metricStats{
				"disk-amp": {Count: 5, Median: diskAmp, Mean: diskAmp, CVPercent: 0.2},
			},
		},
	}
}

func defaultCompareOpts(basePath, candPath string) compareOptions {
	return compareOptions{
		baselinePath:      basePath,
		candidatePath:     candPath,
		warnThresholdPct:  defaultWarnThresholdPct,
		noiseMultiplier:   defaultNoiseMultiplier,
		minNoiseFloorPct:  defaultMinNoiseFloorPct,
		highVarianceCVPct: defaultHighVarianceCVPct,
	}
}

func TestCompareReportsClassificationsAndVariance(t *testing.T) {
	t.Parallel()

	env := envMetadata{
		GoVersion:  "go1.26.12",
		GOOS:       "linux",
		GOARCH:     "amd64",
		GOMAXPROCS: 4,
		NumCPU:     4,
		CPUModel:   "AMD EPYC 7763",
	}

	baseline := makeSyntheticReport("smoke", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkStable", 10_000_000, 2.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkTimingRegression", 10_000_000, 2.5, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkHighVariance", 10_000_000, 18.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkAllocRegression", 10_000_000, 2.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkImproved", 10_000_000, 1.5, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkRemoved", 10_000_000, 1.0, 100_000, 1_000, 1.50),
	})

	candidate := makeSyntheticReport("smoke", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkStable", 10_500_000, 2.2, 100_500, 1_002, 1.51),
		makeBenchEntry("BenchmarkTimingRegression", 13_500_000, 3.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkHighVariance", 14_500_000, 22.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkAllocRegression", 10_200_000, 2.0, 130_000, 1_400, 1.50),
		makeBenchEntry("BenchmarkImproved", 7_000_000, 1.8, 95_000, 950, 1.48),
		makeBenchEntry("BenchmarkAdded", 5_000_000, 1.0, 50_000, 500, 1.20),
	})

	report := compareReports(baseline, candidate, defaultCompareOpts("base.json", "cand.json"))

	assert.Equal(t, comparisonSchemaVersion, report.SchemaVersion)
	assert.Equal(t, "warn-only", report.Mode)
	assert.True(t, report.Comparability.Comparable)
	assert.True(t, report.Comparability.EnvironmentMatch)
	assert.Empty(t, report.Comparability.ComparabilityWarnings)

	assert.Equal(t, 7, report.Summary.Total)
	assert.Equal(t, 1, report.Summary.OK)
	assert.Equal(t, 1, report.Summary.Improved)
	assert.Equal(t, 1, report.Summary.Noisy)
	assert.Equal(t, 2, report.Summary.RegressionWarn)
	assert.Equal(t, 1, report.Summary.MissingInCandidate)
	assert.Equal(t, 1, report.Summary.NewInCandidate)
	assert.Equal(t, 1, report.Variance.HighVarianceCount)

	byName := make(map[string]benchmarkComparison, len(report.Benchmarks))
	for _, comp := range report.Benchmarks {
		byName[comp.Name] = comp
	}

	assert.Equal(t, statusOK, byName["BenchmarkStable"].Status)
	assert.True(t, byName["BenchmarkStable"].NsPerOp.WithinNoise)

	assert.Equal(t, statusRegressionWarn, byName["BenchmarkTimingRegression"].Status)
	assert.InDelta(t, 35.0, byName["BenchmarkTimingRegression"].NsPerOp.DeltaPct, 0.01)
	assert.False(t, byName["BenchmarkTimingRegression"].NsPerOp.HighVariance)

	assert.Equal(t, statusNoisy, byName["BenchmarkHighVariance"].Status)
	assert.True(t, byName["BenchmarkHighVariance"].NsPerOp.HighVariance)

	assert.Equal(t, statusRegressionWarn, byName["BenchmarkAllocRegression"].Status)
	assert.InDelta(t, 40.0, byName["BenchmarkAllocRegression"].AllocsPerOp.DeltaPct, 0.01)

	assert.Equal(t, statusImproved, byName["BenchmarkImproved"].Status)
	assert.InDelta(t, -30.0, byName["BenchmarkImproved"].NsPerOp.DeltaPct, 0.01)

	assert.Equal(t, statusMissingInCandidate, byName["BenchmarkRemoved"].Status)
	assert.Equal(t, statusNewInCandidate, byName["BenchmarkAdded"].Status)
}

func TestCompareReportsDifferentHardwareSuppressesTimingEnforcement(t *testing.T) {
	t.Parallel()

	workstationEnv := envMetadata{
		GoVersion:  "go1.26.12",
		GOOS:       "linux",
		GOARCH:     "amd64",
		GOMAXPROCS: 16,
		NumCPU:     16,
		CPUModel:   "AMD Ryzen 9 8945HS",
	}
	ciRunnerEnv := envMetadata{
		GoVersion:   "go1.26.12",
		GOOS:        "linux",
		GOARCH:      "amd64",
		GOMAXPROCS:  4,
		NumCPU:      4,
		CPUModel:    "AMD EPYC 7763",
		RunnerImage: "ubuntu24 (20261201.1)",
	}

	baseline := makeSyntheticReport("smoke", workstationEnv, []benchmarkEntry{
		makeBenchEntry("BenchmarkSlowerOnCIRunner", 10_000_000, 2.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkRealAllocRegression", 10_000_000, 2.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkRealDiskAmpRegression", 10_000_000, 2.0, 100_000, 1_000, 1.50),
	})
	candidate := makeSyntheticReport("smoke", ciRunnerEnv, []benchmarkEntry{
		makeBenchEntry("BenchmarkSlowerOnCIRunner", 25_000_000, 2.0, 100_000, 1_000, 1.50),
		makeBenchEntry("BenchmarkRealAllocRegression", 25_000_000, 2.0, 140_000, 1_350, 1.50),
		makeBenchEntry("BenchmarkRealDiskAmpRegression", 10_000_000, 2.0, 100_000, 1_000, 3.00),
	})

	report := compareReports(baseline, candidate, defaultCompareOpts("workstation.json", "runner.json"))
	assert.False(t, report.Comparability.Comparable)
	assert.False(t, report.Comparability.EnvironmentMatch)
	assert.NotEmpty(t, report.Comparability.EnvironmentDiffs)
	assert.NotEmpty(t, report.Comparability.ComparabilityWarnings)

	// Pure timing difference on a slower runner is informational (statusOK),
	// whereas deterministic allocation and disk-amp regressions are still caught.
	assert.Equal(t, statusOK, report.Benchmarks[0].Status)
	assert.Equal(t, statusRegressionWarn, report.Benchmarks[1].Status)
	assert.Equal(t, statusRegressionWarn, report.Benchmarks[2].Status)
	assert.InDelta(t, 100.0, report.Benchmarks[2].DiskAmp.DeltaPct, 0.01)
	assert.Equal(t, 2, report.Summary.RegressionWarn)

	var markdown bytes.Buffer
	writeComparisonMarkdown(&markdown, report)
	assert.Contains(t, markdown.String(), "Runner Image")
	assert.Contains(t, markdown.String(), "ubuntu24 (20261201.1)")
	assert.Contains(t, markdown.String(), "runner environment differs")
	assert.Contains(t, markdown.String(), "BenchmarkRealAllocRegression")
	assert.Contains(t, markdown.String(), "BenchmarkRealDiskAmpRegression")
	assert.Contains(t, markdown.String(), "task server:bench:storage:compare")
}

func TestExecuteCompareWarnOnlyVsEnforceAndCommittedBaseline(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	smokeBaselinePath := filepath.Join(repoRoot, "docs", "benchmarks", "storage-baseline-smoke.json")

	// Comparing the committed smoke baseline against itself should succeed cleanly
	// and write valid JSON and Markdown outputs.
	tempDir := t.TempDir()
	outJSON := filepath.Join(tempDir, "compare.json")
	outMD := filepath.Join(tempDir, "compare.md")

	var stdout, stderr bytes.Buffer
	exitCode := runToolsCLI(context.Background(), []string{
		"storage-bench", "compare",
		"--baseline", smokeBaselinePath,
		"--candidate", smokeBaselinePath,
		"--out", outJSON,
		"--summary-out", outMD,
	}, &stdout, &stderr)
	require.Equal(t, 0, exitCode, "stderr: %s", stderr.String())
	assert.Contains(t, stdout.String(), "Storage Benchmark Comparison")
	assert.Contains(t, stdout.String(), "regression_warn=0")

	rawJSON, err := os.ReadFile(outJSON)
	require.NoError(t, err)
	var parsed comparisonReport
	require.NoError(t, json.Unmarshal(rawJSON, &parsed))
	assert.True(t, parsed.Comparability.Comparable)
	assert.Equal(t, 0, parsed.Summary.RegressionWarn)
	assert.Positive(t, parsed.Summary.Total)

	rawMD, err := os.ReadFile(outMD)
	require.NoError(t, err)
	assert.Contains(t, string(rawMD), "## Storage Benchmark Comparison")
	assert.Contains(t, string(rawMD), "BenchmarkStorageSustainedIngest/LowRate")

	// Verify warn-only exits 0 on a regression while --enforce exits non-zero.
	env := envMetadata{GoVersion: "go1.26.12", GOOS: "linux", GOARCH: "amd64", NumCPU: 4, CPUModel: "EPYC"}
	baseFile := filepath.Join(tempDir, "base.json")
	candFile := filepath.Join(tempDir, "cand.json")
	baseBytes, err := json.Marshal(makeSyntheticReport("smoke", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 10_000_000, 1.0, 100_000, 1_000, 1.0),
	}))
	require.NoError(t, err)
	candBytes, err := json.Marshal(makeSyntheticReport("smoke", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 15_000_000, 1.0, 100_000, 1_000, 1.0),
	}))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(baseFile, baseBytes, 0o644))
	require.NoError(t, os.WriteFile(candFile, candBytes, 0o644))

	assert.Equal(t, 0, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", candFile,
	}, &bytes.Buffer{}, &bytes.Buffer{}))

	var enforceStderr bytes.Buffer
	assert.Equal(t, 1, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", candFile, "--enforce",
	}, &bytes.Buffer{}, &enforceStderr))
	assert.Contains(t, enforceStderr.String(), "detected 1 benchmark regression")

	// Hardware differences alone with zero regressions must not fail --enforce.
	otherEnv := envMetadata{GoVersion: "go1.26.12", GOOS: "linux", GOARCH: "amd64", NumCPU: 16, CPUModel: "Ryzen"}
	otherHardwareFile := filepath.Join(tempDir, "other-hw.json")
	otherHardwareBytes, err := json.Marshal(makeSyntheticReport("smoke", otherEnv, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 15_000_000, 1.0, 100_000, 1_000, 1.0),
	}))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(otherHardwareFile, otherHardwareBytes, 0o644))

	assert.Equal(t, 0, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", otherHardwareFile, "--enforce",
	}, &bytes.Buffer{}, &bytes.Buffer{}))

	// A deterministic disk-amp regression still fails --enforce even across different hardware.
	diskRegressFile := filepath.Join(tempDir, "disk-regress.json")
	diskRegressBytes, err := json.Marshal(makeSyntheticReport("smoke", otherEnv, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 10_000_000, 1.0, 100_000, 1_000, 2.0),
	}))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(diskRegressFile, diskRegressBytes, 0o644))

	var diskStderr bytes.Buffer
	assert.Equal(t, 1, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", diskRegressFile, "--enforce",
	}, &bytes.Buffer{}, &diskStderr))
	assert.Contains(t, diskStderr.String(), "detected 1 benchmark regression")

	// Mismatched profiles still fail --enforce.
	fullFile := filepath.Join(tempDir, "full.json")
	fullBytes, err := json.Marshal(makeSyntheticReport("full", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 10_000_000, 1.0, 100_000, 1_000, 1.0),
	}))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(fullFile, fullBytes, 0o644))

	var mismatchStderr bytes.Buffer
	assert.Equal(t, 1, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", fullFile, "--enforce",
	}, &bytes.Buffer{}, &mismatchStderr))
	assert.Contains(t, mismatchStderr.String(), "mismatched workloads")

	// Resource regressions above warn_threshold_pct must not be suppressed by
	// the timing noise multiplier even when candidate B/op CV is elevated.
	noisyBytesCand := makeSyntheticReport("smoke", env, []benchmarkEntry{
		makeBenchEntry("BenchmarkRegress", 10_000_000, 1.0, 125_000, 1_000, 1.0),
	})
	noisyBytesCand.Benchmarks[0].Summary.BytesPerOp.CVPercent = 15.0
	noisyBytesFile := filepath.Join(tempDir, "noisy-bytes.json")
	noisyBytesRaw, err := json.Marshal(noisyBytesCand)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(noisyBytesFile, noisyBytesRaw, 0o644))

	var noisyBytesStderr bytes.Buffer
	assert.Equal(t, 1, runToolsCLI(context.Background(), []string{
		"storage-bench", "compare", "--baseline", baseFile, "--candidate", noisyBytesFile, "--enforce",
	}, &bytes.Buffer{}, &noisyBytesStderr))
	assert.Contains(t, noisyBytesStderr.String(), "detected 1 benchmark regression")
}
