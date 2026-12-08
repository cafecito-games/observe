// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect_test

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
)

// fixturePath resolves a path inside scout/collect/testdata and requires that
// the directory exists. Reused by both gauge and counter collector tests.
func fixturePath(t *testing.T, elements ...string) string {
	t.Helper()
	parts := append([]string{"testdata"}, elements...)
	dir := filepath.Join(parts...)
	require.DirExists(t, dir)
	return dir
}

// withHostProc configures HOST_PROC in both the process environment (scoped to
// the test via t.Setenv) and a gopsutil common.EnvKey context value.
func withHostProc(t *testing.T, procDir string) context.Context {
	t.Helper()
	t.Setenv(string(common.HostProcEnvKey), procDir)
	return context.WithValue(context.Background(), common.EnvKey, common.EnvMap{
		common.HostProcEnvKey: procDir,
	})
}

// copyFixtureToTemp copies a fixture tree from testdata/<name> into t.TempDir()
// so failure tests can remove, truncate, or chmod files safely.
func copyFixtureToTemp(t *testing.T, name string) string {
	t.Helper()
	srcRoot := fixturePath(t, name)
	dstRoot := t.TempDir()

	err := filepath.WalkDir(srcRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstRoot, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	require.NoError(t, err)
	return dstRoot
}

func assertAllSamplesFiniteAndClean(t *testing.T, sink *collect.RecordingSink) {
	t.Helper()
	require.NoError(t, sink.ValidateNoReservedAttributes())
	for _, sample := range sink.Samples() {
		if sample.Kind == collect.SampleKindGauge {
			assert.False(t, math.IsNaN(sample.Value), "metric %s emitted NaN", sample.Name)
			assert.False(t, math.IsInf(sample.Value, 0), "metric %s emitted Inf", sample.Name)
		}
	}
}

func TestDefaultRegistryRegistersGaugeHostCollectors(t *testing.T) {
	registry := collect.DefaultRegistry()

	built, err := registry.Build([]string{"cpu", "memory", "load", "host"})
	require.NoError(t, err)
	require.Len(t, built, 4)

	names := make([]string, len(built))
	for i, c := range built {
		names[i] = c.Name()
	}
	assert.Equal(t, []string{"cpu", "memory", "load", "host"}, names)

	// Misspelled collector name must be rejected fail-closed.
	_, err = registry.Build([]string{"cpu", "memroy"})
	require.Error(t, err)
	assert.ErrorIs(t, err, collect.ErrUnknownCollector)
}

func TestCPUCollectorGoldenFixtures(t *testing.T) {
	cases := []struct {
		name     string
		first    string
		second   string
		expected map[string]float64
	}{
		{
			name:   "typical_idle_host",
			first:  "idle_t1",
			second: "idle_t2",
			expected: map[string]float64{
				"user":   3.0,
				"system": 1.5,
				"iowait": 0.5,
				"steal":  0.0,
				"idle":   95.0,
			},
		},
		{
			name:   "saturated_host",
			first:  "saturated_t1",
			second: "saturated_t2",
			expected: map[string]float64{
				"user":   75.0,
				"system": 20.0,
				"iowait": 5.0,
				"steal":  0.0,
				"idle":   0.0,
			},
		},
		{
			name:   "high_steal_shared_vm",
			first:  "high_steal_t1",
			second: "high_steal_t2",
			expected: map[string]float64{
				"user":   20.0,
				"system": 10.0,
				"iowait": 5.0,
				"steal":  40.0,
				"idle":   25.0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			collector := collect.NewCPUCollector()
			sink := collect.NewRecordingSink()

			// First tick stores baseline and publishes nothing.
			ctx1 := withHostProc(t, fixturePath(t, tc.first))
			require.NoError(t, collector.Collect(ctx1, sink))
			assert.Equal(t, 0, sink.Len(), "first tick must publish nothing")

			// Second tick publishes utilization across all 5 modes summing to ~100%.
			ctx2 := withHostProc(t, fixturePath(t, tc.second))
			require.NoError(t, collector.Collect(ctx2, sink))
			assert.Equal(t, 5, sink.Len())
			assertAllSamplesFiniteAndClean(t, sink)

			var sum float64
			for mode, want := range tc.expected {
				sample, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": mode})
				require.True(t, ok, "missing host.cpu.utilization{mode=%s}", mode)
				assert.Equal(t, collect.SampleKindGauge, sample.Kind)
				assert.Equal(t, collect.UnitPercent, sample.Unit)
				assert.InDelta(t, want, sample.Value, 0.01, "mode=%s", mode)
				sum += sample.Value
			}
			assert.InDelta(t, 100.0, sum, 0.1, "CPU mode percentages must sum to ~100")
		})
	}
}

func TestCPUCollectorIdenticalFixturesNoDivideByZero(t *testing.T) {
	collector := collect.NewCPUCollector()
	sink := collect.NewRecordingSink()

	ctx := withHostProc(t, fixturePath(t, "idle_t1"))
	require.NoError(t, collector.Collect(ctx, sink))
	assert.Equal(t, 0, sink.Len())

	// Identical consecutive snapshot has zero total jiffy increase.
	require.NoError(t, collector.Collect(ctx, sink))
	assert.Equal(t, 0, sink.Len(), "zero jiffy delta must publish nothing")
}

func TestMemoryCollectorGoldenFixtures(t *testing.T) {
	t.Run("typical_idle_host", func(t *testing.T) {
		collector := collect.NewMemoryCollector()
		sink := collect.NewRecordingSink()

		ctx := withHostProc(t, fixturePath(t, "idle_t1"))
		require.NoError(t, collector.Collect(ctx, sink))
		assert.Equal(t, 5, sink.Len())
		assertAllSamplesFiniteAndClean(t, sink)

		used, ok := sink.Find("host.memory.used_bytes", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitByte, used.Unit)
		assert.InDelta(t, float64(2147483648), used.Value, 1)

		avail, ok := sink.Find("host.memory.available_bytes", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitByte, avail.Unit)
		assert.InDelta(t, float64(6442450944), avail.Value, 1)

		util, ok := sink.Find("host.memory.utilization", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitPercent, util.Unit)
		assert.InDelta(t, 25.0, util.Value, 0.01)

		swapUsed, ok := sink.Find("host.swap.used_bytes", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitByte, swapUsed.Unit)
		assert.InDelta(t, float64(536870912), swapUsed.Value, 1)

		swapUtil, ok := sink.Find("host.swap.utilization", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitPercent, swapUtil.Unit)
		assert.InDelta(t, 25.0, swapUtil.Value, 0.01)
	})

	t.Run("heavy_cache_excludes_buffers_and_page_cache", func(t *testing.T) {
		collector := collect.NewMemoryCollector()
		sink := collect.NewRecordingSink()

		ctx := withHostProc(t, fixturePath(t, "heavy_cache"))
		require.NoError(t, collector.Collect(ctx, sink))
		assert.Equal(t, 5, sink.Len())
		assertAllSamplesFiniteAndClean(t, sink)

		// Naive (Total-Free)/Total would be 96.875%; gopsutil UsedPercent excludes
		// buffers and page cache and reports 15.625%.
		util, ok := sink.Find("host.memory.utilization", nil)
		require.True(t, ok)
		assert.Equal(t, collect.UnitPercent, util.Unit)
		assert.InDelta(t, 15.625, util.Value, 0.01)

		avail, ok := sink.Find("host.memory.available_bytes", nil)
		require.True(t, ok)
		assert.InDelta(t, float64(56623104*1024), avail.Value, 1)

		swapUsed, ok := sink.Find("host.swap.used_bytes", nil)
		require.True(t, ok)
		assert.Equal(t, 0.0, swapUsed.Value)

		swapUtil, ok := sink.Find("host.swap.utilization", nil)
		require.True(t, ok)
		assert.Equal(t, 0.0, swapUtil.Value)
	})

	t.Run("saturated_host", func(t *testing.T) {
		collector := collect.NewMemoryCollector()
		sink := collect.NewRecordingSink()

		ctx := withHostProc(t, fixturePath(t, "saturated_t1"))
		require.NoError(t, collector.Collect(ctx, sink))
		assert.Equal(t, 5, sink.Len())
		assertAllSamplesFiniteAndClean(t, sink)

		util, ok := sink.Find("host.memory.utilization", nil)
		require.True(t, ok)
		assert.InDelta(t, 90.0, util.Value, 0.1)

		swapUtil, ok := sink.Find("host.swap.utilization", nil)
		require.True(t, ok)
		assert.InDelta(t, 80.0, swapUtil.Value, 0.1)
	})
}

func TestLoadCollectorGoldenFixture(t *testing.T) {
	collector := collect.NewLoadCollector()
	sink := collect.NewRecordingSink()

	ctx := withHostProc(t, fixturePath(t, "idle_t1"))
	require.NoError(t, collector.Collect(ctx, sink))
	assert.Equal(t, 4, sink.Len())
	assertAllSamplesFiniteAndClean(t, sink)

	l1, ok := sink.Find("host.load.1m", nil)
	require.True(t, ok)
	assert.Equal(t, collect.UnitNone, l1.Unit)
	assert.InDelta(t, 0.24, l1.Value, 0.0001)

	l5, ok := sink.Find("host.load.5m", nil)
	require.True(t, ok)
	assert.InDelta(t, 0.18, l5.Value, 0.0001)

	l15, ok := sink.Find("host.load.15m", nil)
	require.True(t, ok)
	assert.InDelta(t, 0.12, l15.Value, 0.0001)

	perCore, ok := sink.Find("host.load.1m_per_core", nil)
	require.True(t, ok)
	assert.InDelta(t, 0.24/float64(runtime.NumCPU()), perCore.Value, 0.0001)
}

func TestHostCollectorGoldenFixture(t *testing.T) {
	collector := collect.NewHostCollector()
	sink := collect.NewRecordingSink()

	ctx := withHostProc(t, fixturePath(t, "idle_t1"))
	require.NoError(t, collector.Collect(ctx, sink))
	assert.Equal(t, 3, sink.Len())
	assertAllSamplesFiniteAndClean(t, sink)

	uptime, ok := sink.Find("host.uptime_seconds", nil)
	require.True(t, ok)
	assert.Equal(t, collect.UnitSecond, uptime.Unit)
	assert.InDelta(t, 86400.50, uptime.Value, 0.001)

	fdUsed, ok := sink.Find("host.fd.used", nil)
	require.True(t, ok)
	assert.Equal(t, collect.UnitNone, fdUsed.Unit)
	assert.Equal(t, 1408.0, fdUsed.Value)

	procs, ok := sink.Find("host.process.count", nil)
	require.True(t, ok)
	assert.Equal(t, collect.UnitNone, procs.Unit)
	assert.Equal(t, 3.0, procs.Value)
}

func TestProcStatFailureModesAndSiblingIsolation(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, procDir string)
	}{
		{
			name: "stat_absent",
			setup: func(t *testing.T, procDir string) {
				require.NoError(t, os.Remove(filepath.Join(procDir, "stat")))
			},
		},
		{
			name: "stat_unreadable",
			setup: func(t *testing.T, procDir string) {
				if os.Geteuid() == 0 {
					t.Skip("chmod 000 does not block root reads")
				}
				statPath := filepath.Join(procDir, "stat")
				require.NoError(t, os.Chmod(statPath, 0o000))
				t.Cleanup(func() {
					_ = os.Chmod(statPath, 0o600)
				})
			},
		},
		{
			name: "stat_truncated_mid_line",
			setup: func(t *testing.T, procDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(procDir, "stat"), []byte("cpu  1000 100"), 0o600))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			procDir := copyFixtureToTemp(t, "idle_t1")
			tc.setup(t, procDir)

			ctx := withHostProc(t, procDir)
			sink := collect.NewRecordingSink()

			var reportedErrors []string
			runner, err := collect.NewRunner(collect.RunnerConfig{
				Interval: time.Second,
				Collectors: []collect.Collector{
					collect.NewCPUCollector(),
					collect.NewMemoryCollector(),
					collect.NewLoadCollector(),
					collect.NewHostCollector(),
				},
				Sink: sink,
				OnError: func(collectorName string, collectErr error) {
					reportedErrors = append(reportedErrors, collectorName+": "+collectErr.Error())
				},
			})
			require.NoError(t, err)

			runner.RunOnce(ctx)

			assert.Equal(t, int64(1), runner.CollectorErrors("cpu"))
			assert.Equal(t, int64(0), runner.CollectorErrors("memory"))
			assert.Equal(t, int64(0), runner.CollectorErrors("load"))
			assert.Equal(t, int64(0), runner.CollectorErrors("host"))

			require.Len(t, reportedErrors, 1)
			assert.Contains(t, reportedErrors[0], "stat")

			// CPU emitted nothing (no fabricated zeros), while sibling collectors published all their series.
			assert.Empty(t, sink.ByName("host.cpu.utilization"))
			assert.NotEmpty(t, sink.ByName("host.memory.utilization"))
			assert.NotEmpty(t, sink.ByName("host.load.1m"))
			assert.NotEmpty(t, sink.ByName("host.uptime_seconds"))
			assertAllSamplesFiniteAndClean(t, sink)
		})
	}
}

func TestHostCollectorMissingFileNRPublishesSiblingSeries(t *testing.T) {
	procDir := copyFixtureToTemp(t, "idle_t1")
	require.NoError(t, os.Remove(filepath.Join(procDir, "sys", "fs", "file-nr")))

	collector := collect.NewHostCollector()
	sink := collect.NewRecordingSink()

	err := collector.Collect(withHostProc(t, procDir), sink)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "file-nr")

	// Missing file-nr must not publish a fabricated zero, while sibling series still publish.
	assert.Empty(t, sink.ByName("host.fd.used"))

	uptime, ok := sink.Find("host.uptime_seconds", nil)
	require.True(t, ok)
	assert.InDelta(t, 86400.50, uptime.Value, 0.001)

	procs, ok := sink.Find("host.process.count", nil)
	require.True(t, ok)
	assert.Equal(t, 3.0, procs.Value)
	assertAllSamplesFiniteAndClean(t, sink)
}

func TestHostCollectorUnreadableUptimePublishesSiblingSeries(t *testing.T) {
	procDir := copyFixtureToTemp(t, "idle_t1")
	require.NoError(t, os.Remove(filepath.Join(procDir, "uptime")))

	collector := collect.NewHostCollector()
	sink := collect.NewRecordingSink()

	err := collector.Collect(withHostProc(t, procDir), sink)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uptime")

	assert.Empty(t, sink.ByName("host.uptime_seconds"))
	assert.NotEmpty(t, sink.ByName("host.fd.used"))
	assert.NotEmpty(t, sink.ByName("host.process.count"))
	assertAllSamplesFiniteAndClean(t, sink)
}

func TestNonexistentHostProcTreeFailsPerCollectorAndRunnerSurvives(t *testing.T) {
	nonexistent := filepath.Join(t.TempDir(), "does-not-exist-proc")
	ctx := withHostProc(t, nonexistent)
	sink := collect.NewRecordingSink()

	collectors, err := collect.DefaultRegistry().Build([]string{"cpu", "memory", "load", "host"})
	require.NoError(t, err)

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:   time.Second,
		Collectors: collectors,
		Sink:       sink,
	})
	require.NoError(t, err)

	// Two ticks prove the run loop survives repeated failures on nonexistent HOST_PROC.
	runner.RunOnce(ctx)
	runner.RunOnce(ctx)

	assert.Equal(t, int64(2), runner.CollectorErrors("cpu"))
	assert.Equal(t, int64(2), runner.CollectorErrors("memory"))
	assert.Equal(t, int64(2), runner.CollectorErrors("load"))
	assert.Equal(t, int64(2), runner.CollectorErrors("host"))
	assert.Equal(t, 0, sink.Len(), "nonexistent HOST_PROC must never publish fabricated zeros")
}

func TestSeriesBudgetRegressionOn64CoreHost(t *testing.T) {
	cpuCollector := collect.NewCPUCollector()
	memCollector := collect.NewMemoryCollector()
	loadCollector := collect.NewLoadCollector()
	hostCollector := collect.NewHostCollector()

	ctx1 := withHostProc(t, fixturePath(t, "host_64core_t1"))
	ctx2 := withHostProc(t, fixturePath(t, "host_64core_t2"))

	// Prime CPU baseline on tick 1.
	primeSink := collect.NewRecordingSink()
	require.NoError(t, cpuCollector.Collect(ctx1, primeSink))
	assert.Equal(t, 0, primeSink.Len())

	// Measure per-collector series counts on tick 2 against the 64-core fixture.
	expectedPerCollector := []struct {
		collector collect.Collector
		wantCount int
	}{
		{collector: cpuCollector, wantCount: 5},
		{collector: memCollector, wantCount: 5},
		{collector: loadCollector, wantCount: 4},
		{collector: hostCollector, wantCount: 3},
	}

	combinedSink := collect.NewRecordingSink()
	for _, entry := range expectedPerCollector {
		perSink := collect.NewRecordingSink()
		require.NoError(t, entry.collector.Collect(ctx2, perSink))
		assert.Equal(t, entry.wantCount, perSink.Len(), "collector %s series count regression", entry.collector.Name())
		assertAllSamplesFiniteAndClean(t, perSink)

		for _, s := range perSink.Samples() {
			combinedSink.Gauge(s.Name, s.Value, s.Unit, s.Attributes)
		}
	}

	assert.LessOrEqual(t, combinedSink.Len(), 20, "all four gauge collectors must publish <= 20 series on a 64-core host")
	assert.Equal(t, 17, combinedSink.Len())
	assertAllSamplesFiniteAndClean(t, combinedSink)
}

func TestLiveLinuxSmokeCollectors(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("live /proc smoke test runs on Linux hosts only")
	}
	if _, err := os.Stat("/proc/stat"); errors.Is(err, os.ErrNotExist) {
		t.Skip("/proc/stat not available")
	}

	t.Setenv(string(common.HostProcEnvKey), "")
	ctx := context.Background()
	sink := collect.NewRecordingSink()

	collectors, err := collect.DefaultRegistry().Build([]string{"cpu", "memory", "load", "host"})
	require.NoError(t, err)

	for _, c := range collectors {
		require.NoError(t, c.Collect(ctx, sink), "collector %s failed on live /proc", c.Name())
	}

	// Sleep briefly so live CPU jiffies advance, then collect CPU a second time.
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, collectors[0].Collect(ctx, sink))

	assertAllSamplesFiniteAndClean(t, sink)
	assert.NotEmpty(t, sink.ByName("host.memory.utilization"))
	assert.NotEmpty(t, sink.ByName("host.load.1m"))
	assert.NotEmpty(t, sink.ByName("host.uptime_seconds"))
	assert.NotEmpty(t, sink.ByName("host.process.count"))
}
