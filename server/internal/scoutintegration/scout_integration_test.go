// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package scoutintegration

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestScoutEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task scout:integration`) to run the observe-scout round trip", integrationEnvVar)
	}

	binaryPath := buildScoutBinary(t)

	t.Run("default_collectors_and_budget", func(t *testing.T) {
		testDefaultCollectorsAndBudget(t, binaryPath)
	})

	t.Run("counter_deltas_and_negative_control", func(t *testing.T) {
		testCounterDeltasAndNegativeControl(t, binaryPath)
	})

	t.Run("counter_reset", func(t *testing.T) {
		testCounterReset(t, binaryPath)
	})

	t.Run("logs_append_rotate_truncate_multiline", func(t *testing.T) {
		testLogsAppendRotateTruncateMultiline(t, binaryPath)
	})

	t.Run("restart_sigterm", func(t *testing.T) {
		testRestartSIGTERM(t, binaryPath)
	})

	t.Run("restart_sigkill", func(t *testing.T) {
		testRestartSIGKILL(t, binaryPath)
	})

	t.Run("scrape_allowlist_and_restart", func(t *testing.T) {
		testScrapeAllowlistAndRestart(t, binaryPath)
	})

	t.Run("self_observability_silence_and_unreadable", func(t *testing.T) {
		testSelfObservabilitySilenceAndUnreadable(t, binaryPath)
	})

	t.Run("outage_recovery", func(t *testing.T) {
		testOutageRecovery(t, binaryPath)
	})

	t.Run("ambiguous_recovery_and_restart", func(t *testing.T) {
		testAmbiguousRecoveryAndRestart(t, binaryPath)
	})
}

func testDefaultCollectorsAndBudget(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)

	const (
		serviceName = "host"
		serverID    = "scout-e2e-node-01"
		environment = "staging"
		release     = "v1.2.3"
	)

	cfgPath := writeConfig(t, t.TempDir(), "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: %q
  server_id: %q
  environment: %q
  release: %q

metrics:
  interval: 200ms
  collectors: [cpu, memory, load, disk, network, host]
  disk:
    ignore_fs_types: [tmpfs, devtmpfs, overlay, squashfs]
  network:
    ignore_interfaces: [lo, "veth*", "docker*"]
`, ts.ingestURL(), testProjectID, testKeyEnvName, serviceName, serverID, environment, release))

	started := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return started, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Wait for tick 1 gauges so CPU and counter baselines are recorded.
	requireEventually(t, ctx, 20*time.Second, "host.uptime_seconds baseline tick", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.uptime_seconds",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"last"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("no host.uptime_seconds series yet")
		}
		return nil
	})

	// Advance CPU, diskstats, and net/dev so tick 2 publishes CPU utilization
	// and disk/network counter deltas.
	proc.setCPU(t, cpuStatValues{
		user: 1300, nice: 0, system: 650, idle: 8500, iowait: 250, irq: 0, softirq: 0, steal: 300,
	})
	proc.setDiskStats(t, []diskIOValues{
		{device: "sda", readSectors: 10020, writeSectors: 20040},
	})
	proc.setNetDev(t, []netDevValues{
		{iface: "lo", rxBytes: 60000, txBytes: 60000},
		{iface: "veth0", rxBytes: 20000, txBytes: 20000},
		{iface: "docker0", rxBytes: 30000, txBytes: 30000},
		{iface: "eth0", rxBytes: 1005000, rxErrs: 12, rxDrops: 6, txBytes: 2008000, txErrs: 3, txDrops: 2},
	})

	type metricExpectation struct {
		name           string
		kind           client.MetricType
		unit           string
		groupByAttr    string
		expectedValues []string
	}

	expectations := []metricExpectation{
		{name: "host.cpu.utilization", kind: client.MetricTypeGauge, unit: "percent", groupByAttr: "mode", expectedValues: []string{"user", "system", "iowait", "steal", "idle"}},
		{name: "host.memory.used_bytes", kind: client.MetricTypeGauge, unit: "byte"},
		{name: "host.memory.available_bytes", kind: client.MetricTypeGauge, unit: "byte"},
		{name: "host.memory.utilization", kind: client.MetricTypeGauge, unit: "percent"},
		{name: "host.swap.used_bytes", kind: client.MetricTypeGauge, unit: "byte"},
		{name: "host.swap.utilization", kind: client.MetricTypeGauge, unit: "percent"},
		{name: "host.load.1m", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.load.5m", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.load.15m", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.load.1m_per_core", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.disk.used_bytes", kind: client.MetricTypeGauge, unit: "byte", groupByAttr: "mountpoint", expectedValues: []string{proc.mountDir}},
		{name: "host.disk.utilization", kind: client.MetricTypeGauge, unit: "percent", groupByAttr: "mountpoint", expectedValues: []string{proc.mountDir}},
		{name: "host.disk.io.read_bytes", kind: client.MetricTypeCounter, unit: "", groupByAttr: "device", expectedValues: []string{"sda"}},
		{name: "host.disk.io.write_bytes", kind: client.MetricTypeCounter, unit: "", groupByAttr: "device", expectedValues: []string{"sda"}},
		{name: "host.network.rx_bytes", kind: client.MetricTypeCounter, unit: "", groupByAttr: "interface", expectedValues: []string{"eth0"}},
		{name: "host.network.tx_bytes", kind: client.MetricTypeCounter, unit: "", groupByAttr: "interface", expectedValues: []string{"eth0"}},
		{name: "host.network.errors", kind: client.MetricTypeCounter, unit: "", groupByAttr: "interface", expectedValues: []string{"eth0"}},
		{name: "host.network.drops", kind: client.MetricTypeCounter, unit: "", groupByAttr: "interface", expectedValues: []string{"eth0"}},
		{name: "host.uptime_seconds", kind: client.MetricTypeGauge, unit: "second"},
		{name: "host.fd.used", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.process.count", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.scout.uptime_seconds", kind: client.MetricTypeGauge, unit: "second"},
		{name: "host.scout.queue_depth", kind: client.MetricTypeGauge, unit: ""},
		{name: "host.scout.counter_resets", kind: client.MetricTypeCounter, unit: ""},
		{name: "host.scout.logs_shipped", kind: client.MetricTypeCounter, unit: ""},
		{name: "host.scout.flush_failures", kind: client.MetricTypeCounter, unit: ""},
		{name: "host.scout.lines_dropped", kind: client.MetricTypeCounter, unit: "", groupByAttr: "reason", expectedValues: []string{"over_length", "validation", "rotated_while_paused"}},
	}

	for _, exp := range expectations {
		groupBy := []string{"service", "server_id", "environment", "release"}
		if exp.groupByAttr != "" {
			groupBy = append(groupBy, exp.groupByAttr)
		}

		var result *client.MetricQueryResult
		requireEventually(t, ctx, 20*time.Second, fmt.Sprintf("metric %s", exp.name), func() error {
			from, to := window()
			res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
				Project:      testProjectSlug,
				Name:         exp.name,
				From:         from,
				To:           to,
				Step:         10 * time.Second,
				Aggregations: []string{"last", "sum", "count"},
				GroupBy:      groupBy,
			})
			if err != nil {
				return err
			}
			if len(res.Series) == 0 {
				return fmt.Errorf("metric %s has no series yet", exp.name)
			}
			if len(exp.expectedValues) > 0 && len(res.Series) < len(exp.expectedValues) {
				return fmt.Errorf("metric %s has %d series, want at least %d", exp.name, len(res.Series), len(exp.expectedValues))
			}
			result = res
			return nil
		})

		seenAttrValues := make(map[string]bool)
		for _, s := range result.Series {
			assert.Equal(t, exp.kind, s.Type, "metric %s type", exp.name)
			assert.Equal(t, exp.unit, s.Unit, "metric %s unit", exp.name)
			assert.Equal(t, serviceName, s.Labels["service"], "metric %s service", exp.name)
			assert.Equal(t, serverID, s.Labels["server_id"], "metric %s server_id", exp.name)
			assert.Equal(t, environment, s.Labels["environment"], "metric %s environment", exp.name)
			assert.Equal(t, release, s.Labels["release"], "metric %s release", exp.name)
			if exp.groupByAttr != "" {
				seenAttrValues[s.Labels[exp.groupByAttr]] = true
			}
		}

		if exp.groupByAttr != "" {
			for _, wantVal := range exp.expectedValues {
				assert.True(t, seenAttrValues[wantVal], "metric %s missing %s=%q (got %v)", exp.name, exp.groupByAttr, wantVal, seenAttrValues)
			}
		}
	}

	// Verify ignored mountpoints and interfaces were excluded, and total series <= 40.
	names, err := ts.client.ListMetricNames(ctx, testProjectSlug)
	require.NoError(t, err)

	totalSeries := 0
	for _, info := range names {
		totalSeries += info.Series
		if info.Name == "host.disk.used_bytes" {
			assert.NotContains(t, info.Attributes["mountpoint"], "/run")
			assert.NotContains(t, info.Attributes["mountpoint"], "/dev")
		}
		if info.Name == "host.network.rx_bytes" {
			assert.NotContains(t, info.Attributes["interface"], "lo")
			assert.NotContains(t, info.Attributes["interface"], "veth0")
			assert.NotContains(t, info.Attributes["interface"], "docker0")
		}
	}
	assert.Positive(t, totalSeries)
	assert.LessOrEqual(t, totalSeries, 40, "default config series count must stay within the 40-series budget")

	scout.stopSIGTERM(t)
}

// checkCounterDeltaExpectation validates that a queried counter series matches
// the exact expected sum of deltas and per-second rate over windowSeconds.
func checkCounterDeltaExpectation(sum, rate, expectedDeltaSum, windowSeconds float64) error {
	if math.Abs(sum-expectedDeltaSum) > 0.01 {
		return fmt.Errorf("counter sum mismatch: got %.2f, want delta sum %.2f", sum, expectedDeltaSum)
	}
	expectedRate := expectedDeltaSum / windowSeconds
	if math.Abs(rate-expectedRate) > 0.01 {
		return fmt.Errorf("counter rate mismatch: got %.4f/s, want %.4f/s", rate, expectedRate)
	}
	return nil
}

func testCounterDeltasAndNegativeControl(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)

	cfgPath := writeConfig(t, t.TempDir(), "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "counter-node"
  environment: "test"

metrics:
  interval: 200ms
  collectors: [network, disk]
  disk:
    ignore_fs_types: [tmpfs, devtmpfs, overlay, squashfs]
  network:
    ignore_interfaces: [lo, "veth*", "docker*"]
`, ts.ingestURL(), testProjectID, testKeyEnvName))

	const (
		baseRxBytes     = uint64(1_000_000)
		deltaRxStep1    = uint64(1_200)
		deltaRxStep2    = uint64(2_400)
		baseReadSectors = uint64(10_000)
		deltaSecStep1   = uint64(10)
		deltaSecStep2   = uint64(30)
		sectorBytes     = uint64(512)
	)

	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: baseRxBytes, txBytes: 2_000_000},
	})
	proc.setDiskStats(t, []diskIOValues{
		{device: "sda", readSectors: baseReadSectors, writeSectors: 20_000},
	})

	windowStart := time.Now().UTC().Truncate(time.Second).Add(-5 * time.Second)
	windowEnd := windowStart.Add(60 * time.Second)

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Wait for tick 1 baseline before advancing counters.
	requireEventually(t, ctx, 20*time.Second, "baseline tick", func() error {
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.scout.uptime_seconds",
			From:         windowStart,
			To:           windowEnd,
			Step:         10 * time.Second,
			Aggregations: []string{"last"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("waiting for baseline tick")
		}
		return nil
	})

	// Step 1 increment.
	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: baseRxBytes + deltaRxStep1, txBytes: 2_000_000},
	})
	proc.setDiskStats(t, []diskIOValues{
		{device: "sda", readSectors: baseReadSectors + deltaSecStep1, writeSectors: 20_000},
	})

	requireEventually(t, ctx, 20*time.Second, "step 1 counter deltas", func() error {
		rxRes, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.network.rx_bytes",
			From:         windowStart,
			To:           windowEnd,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"interface": "eth0"},
		})
		if err != nil {
			return err
		}
		if len(rxRes.Series) == 0 || rxRes.Series[0].Summary["sum"] != float64(deltaRxStep1) {
			return fmt.Errorf("rx_bytes step 1 not observed yet: %+v", rxRes.Series)
		}

		diskRes, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.disk.io.read_bytes",
			From:         windowStart,
			To:           windowEnd,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"device": "sda"},
		})
		if err != nil {
			return err
		}
		wantDisk := float64(deltaSecStep1 * sectorBytes)
		if len(diskRes.Series) == 0 || diskRes.Series[0].Summary["sum"] != wantDisk {
			return fmt.Errorf("disk read_bytes step 1 not observed yet: %+v", diskRes.Series)
		}
		return nil
	})

	// Step 2 increment.
	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: baseRxBytes + deltaRxStep1 + deltaRxStep2, txBytes: 2_000_000},
	})
	proc.setDiskStats(t, []diskIOValues{
		{device: "sda", readSectors: baseReadSectors + deltaSecStep1 + deltaSecStep2, writeSectors: 20_000},
	})

	expectedRxDeltaSum := float64(deltaRxStep1 + deltaRxStep2)
	expectedDiskDeltaSum := float64((deltaSecStep1 + deltaSecStep2) * sectorBytes)

	requireEventually(t, ctx, 20*time.Second, "step 2 counter deltas", func() error {
		rxRes, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.network.rx_bytes",
			From:         windowStart,
			To:           windowEnd,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"interface": "eth0"},
		})
		if err != nil {
			return err
		}
		if len(rxRes.Series) == 0 || rxRes.Series[0].Summary["sum"] != expectedRxDeltaSum {
			return fmt.Errorf("rx_bytes step 2 not observed yet: %+v", rxRes.Series)
		}

		diskRes, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.disk.io.read_bytes",
			From:         windowStart,
			To:           windowEnd,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"device": "sda"},
		})
		if err != nil {
			return err
		}
		if len(diskRes.Series) == 0 || diskRes.Series[0].Summary["sum"] != expectedDiskDeltaSum {
			return fmt.Errorf("disk read_bytes step 2 not observed yet: %+v", diskRes.Series)
		}
		return nil
	})

	scout.stopSIGTERM(t)

	// Query with an explicit 60-second window and verify exact sum and rate.
	rxResult, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
		Project:      testProjectSlug,
		Name:         "host.network.rx_bytes",
		From:         windowStart,
		To:           windowEnd,
		Step:         10 * time.Second,
		Aggregations: []string{"sum", "rate", "count"},
		GroupBy:      []string{"interface"},
	})
	require.NoError(t, err)
	require.Len(t, rxResult.Series, 1)
	require.NoError(t, checkCounterDeltaExpectation(
		rxResult.Series[0].Summary["sum"],
		rxResult.Series[0].Summary["rate"],
		expectedRxDeltaSum,
		60.0,
	))

	diskResult, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
		Project:      testProjectSlug,
		Name:         "host.disk.io.read_bytes",
		From:         windowStart,
		To:           windowEnd,
		Step:         10 * time.Second,
		Aggregations: []string{"sum", "rate", "count"},
		GroupBy:      []string{"device"},
	})
	require.NoError(t, err)
	require.Len(t, diskResult.Series, 1)
	require.NoError(t, checkCounterDeltaExpectation(
		diskResult.Series[0].Summary["sum"],
		diskResult.Series[0].Summary["rate"],
		expectedDiskDeltaSum,
		60.0,
	))

	// Negative control: ingesting absolute cumulative values instead of deltas
	// MUST fail checkCounterDeltaExpectation when read back via the Query API.
	const brokenMetric = "test.broken.absolute_rx_bytes"
	require.NoError(t, ts.store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: testProjectID,
		Metrics: []model.MetricSample{
			{
				Timestamp:  windowStart.Add(15 * time.Second),
				ProjectID:  testProjectID,
				Name:       brokenMetric,
				Type:       model.MetricTypeCounter,
				Value:      float64(baseRxBytes + deltaRxStep1),
				Service:    "host",
				ServerID:   "counter-node",
				Attributes: map[string]any{"interface": "eth0"},
			},
			{
				Timestamp:  windowStart.Add(25 * time.Second),
				ProjectID:  testProjectID,
				Name:       brokenMetric,
				Type:       model.MetricTypeCounter,
				Value:      float64(baseRxBytes + deltaRxStep1 + deltaRxStep2),
				Service:    "host",
				ServerID:   "counter-node",
				Attributes: map[string]any{"interface": "eth0"},
			},
		},
	}))
	require.NoError(t, ts.store.Flush(ctx))

	brokenResult, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
		Project:      testProjectSlug,
		Name:         brokenMetric,
		From:         windowStart,
		To:           windowEnd,
		Step:         10 * time.Second,
		Aggregations: []string{"sum", "rate", "count"},
		GroupBy:      []string{"interface"},
	})
	require.NoError(t, err)
	require.Len(t, brokenResult.Series, 1)
	require.Error(t, checkCounterDeltaExpectation(
		brokenResult.Series[0].Summary["sum"],
		brokenResult.Series[0].Summary["rate"],
		expectedRxDeltaSum,
		60.0,
	), "absolute-publishing regression must be rejected by the counter-delta assertion")
}

func testCounterReset(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)

	cfgPath := writeConfig(t, t.TempDir(), "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "reset-node"
  environment: "test"

metrics:
  interval: 200ms
  collectors: [network]
  network:
    ignore_interfaces: [lo]
`, ts.ingestURL(), testProjectID, testKeyEnvName))

	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: 500_000, txBytes: 100_000},
	})

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Wait for baseline tick.
	requireEventually(t, ctx, 20*time.Second, "baseline tick", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.scout.uptime_seconds",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"last"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("waiting for baseline tick")
		}
		return nil
	})

	// Step 1: normal +1000 increment.
	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: 501_000, txBytes: 100_000},
	})
	requireEventually(t, ctx, 20*time.Second, "pre-reset delta", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.network.rx_bytes",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"interface": "eth0"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] != 1000 {
			return fmt.Errorf("pre-reset sum not 1000 yet: %+v", res.Series)
		}
		return nil
	})

	// Step 2: counter shrinks (reboot / NIC replug).
	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: 250, txBytes: 100_000},
	})
	requireEventually(t, ctx, 20*time.Second, "counter_resets increment", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.scout.counter_resets",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] < 1 {
			return fmt.Errorf("counter_resets not incremented yet: %+v", res.Series)
		}
		return nil
	})

	// Confirm the reset tick published NO sample for host.network.rx_bytes (sum stays 1000).
	from, to := window()
	afterReset, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
		Project:      testProjectSlug,
		Name:         "host.network.rx_bytes",
		From:         from,
		To:           to,
		Step:         10 * time.Second,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"interface": "eth0"},
	})
	require.NoError(t, err)
	require.Len(t, afterReset.Series, 1)
	assert.InDelta(t, 1000.0, afterReset.Series[0].Summary["sum"], 0.001, "reset tick must not publish a sample")

	// Step 3: post-reset +400 increment resumes from the new 250 baseline.
	proc.setNetDev(t, []netDevValues{
		{iface: "eth0", rxBytes: 650, txBytes: 100_000},
	})
	requireEventually(t, ctx, 20*time.Second, "post-reset delta", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.network.rx_bytes",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"interface": "eth0"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] != 1400 {
			return fmt.Errorf("post-reset sum not 1400 yet: %+v", res.Series)
		}
		return nil
	})

	scout.stopSIGTERM(t)
}

func testLogsAppendRotateTruncateMultiline(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)
	workDir := t.TempDir()

	appLogPath := filepath.Join(workDir, "app.log")
	multilineLogPath := filepath.Join(workDir, "multiline.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")

	// Pre-create files so Watcher attaches immediately on its initial scan.
	require.NoError(t, os.WriteFile(appLogPath, nil, 0o600))
	require.NoError(t, os.WriteFile(multilineLogPath, nil, 0o600))

	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "logs-node"
  environment: "staging"
  release: "v2.0.0"

metrics:
  interval: 500ms
  collectors: [host]

logs:
  checkpoint_path: %q
  fingerprint_bytes: 64
  batch_size: 10
  flush_interval: 150ms
  sources:
    - name: app
      paths: [%q]
      service: app-svc
      format: json
      default_severity: info
    - name: multiline
      paths: [%q]
      service: multiline-svc
      format: plain
      default_severity: error
      multiline_start_pattern: '^20\d{2}-\d{2}-\d{2} '
`, ts.ingestURL(), testProjectID, testKeyEnvName, checkpointPath, appLogPath, multilineLogPath))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Append structured JSON lines with distinct severities.
	line1 := `{"level":"info","msg":"alpha-initial-record-padding-to-make-fingerprint-distinct-0001"}`
	line2 := `{"level":"warn","msg":"beta-warning-record-0002"}`
	line3 := `{"level":"error","msg":"gamma-error-record-0003"}`
	appendFile(t, appLogPath, line1+"\n"+line2+"\n"+line3+"\n")

	requireEventually(t, ctx, 20*time.Second, "initial JSON logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "app-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < 3 {
			return fmt.Errorf("got %d app logs, want 3", len(records))
		}
		return nil
	})

	// 2. Rotate: append a final line to old file, rename it, create new file
	// with distinct opening bytes.
	beforeRotate := `{"level":"info","msg":"before-rotate-final-line-0004"}`
	appendFile(t, appLogPath, beforeRotate+"\n")
	require.NoError(t, os.Rename(appLogPath, appLogPath+".1"))

	afterRotate1 := `{"level":"warn","msg":"NEW-FILE-AFTER-ROTATE-DISTINCT-PREFIX-0005-padding-for-hash"}`
	afterRotate2 := `{"level":"error","msg":"after-rotate-second-line-0006"}`
	require.NoError(t, os.WriteFile(appLogPath, []byte(afterRotate1+"\n"+afterRotate2+"\n"), 0o600))

	wantRotated := []string{line1, line2, line3, beforeRotate, afterRotate1, afterRotate2}
	requireEventually(t, ctx, 20*time.Second, "rotated logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "app-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < len(wantRotated) {
			return fmt.Errorf("got %d app logs after rotation, want %d", len(records), len(wantRotated))
		}
		return nil
	})

	// 3. Truncate: shrink file below its stored offset (~134 bytes) while still
	// reaching fingerprint_bytes (64 bytes) so the truncated file is identifiable.
	require.NoError(t, os.Truncate(appLogPath, 0))
	afterTruncate := `{"level":"error","msg":"after-truncate-line-07-padding-past-64-bytes"}`
	appendFile(t, appLogPath, afterTruncate+"\n")

	wantAllApp := append(wantRotated, afterTruncate)
	var finalAppLogs []model.LogRecord
	requireEventually(t, ctx, 20*time.Second, "truncated log", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "app-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < len(wantAllApp) {
			return fmt.Errorf("got %d app logs after truncate, want %d", len(records), len(wantAllApp))
		}
		finalAppLogs = records
		return nil
	})

	// Verify exact continuity: every expected line present once, with right severity and metadata.
	bodyCounts := make(map[string]int, len(finalAppLogs))
	bodyLevels := make(map[string]string, len(finalAppLogs))
	for _, rec := range finalAppLogs {
		bodyCounts[rec.Body]++
		bodyLevels[rec.Body] = rec.Level
		assert.Equal(t, "app-svc", rec.Service)
		assert.Equal(t, "logs-node", rec.ServerID)
		assert.Equal(t, "staging", rec.Environment)
		assert.Equal(t, "v2.0.0", rec.Release)
	}
	assert.Len(t, finalAppLogs, len(wantAllApp), "rotation and truncation must neither lose nor duplicate lines")
	for _, expectedBody := range wantAllApp {
		assert.Equal(t, 1, bodyCounts[expectedBody], "expected line %q exactly once", expectedBody)
	}
	assert.Equal(t, "info", bodyLevels[line1])
	assert.Equal(t, "warn", bodyLevels[line2])
	assert.Equal(t, "error", bodyLevels[line3])
	assert.Equal(t, "error", bodyLevels[afterTruncate])

	// 4. Multiline joining.
	appendFile(t, multilineLogPath, strings.Join([]string{
		"2026-12-08 panic: nil pointer dereference",
		"  goroutine 1 [running]:",
		"  main.handle()",
		"2026-12-08 recovered cleanly",
		"",
	}, "\n"))

	var mlLogs []model.LogRecord
	requireEventually(t, ctx, 20*time.Second, "multiline logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "multiline-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < 2 {
			return fmt.Errorf("got %d multiline records, want 2", len(records))
		}
		mlLogs = records
		return nil
	})

	var foundStack, foundRecovered bool
	for _, rec := range mlLogs {
		assert.Equal(t, "error", rec.Level)
		if strings.Contains(rec.Body, "panic: nil pointer dereference") &&
			strings.Contains(rec.Body, "goroutine 1 [running]:") &&
			strings.Contains(rec.Body, "main.handle()") {
			foundStack = true
		}
		if rec.Body == "2026-12-08 recovered cleanly" {
			foundRecovered = true
		}
	}
	assert.True(t, foundStack, "expected 3-line stack trace joined into one record; got %+v", mlLogs)
	assert.True(t, foundRecovered, "expected follow-up line as separate record; got %+v", mlLogs)

	scout.stopSIGTERM(t)
}

func testRestartSIGTERM(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)
	workDir := t.TempDir()

	logPath := filepath.Join(workDir, "sigterm.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")
	require.NoError(t, os.WriteFile(logPath, nil, 0o600))

	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "sigterm-node"
  environment: "test"

metrics:
  interval: 500ms
  collectors: [host]

logs:
  checkpoint_path: %q
  fingerprint_bytes: 64
  batch_size: 5
  flush_interval: 150ms
  sources:
    - name: sigterm
      paths: [%q]
      service: sigterm-svc
      format: plain
      default_severity: info
`, ts.ingestURL(), testProjectID, testKeyEnvName, checkpointPath, logPath))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Run 1: ship 8 lines and stop cleanly with SIGTERM.
	scout1 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)
	var phase1Lines []string
	for i := 1; i <= 8; i++ {
		line := fmt.Sprintf("sigterm-record-%02d-payload-for-checkpoint-durability", i)
		phase1Lines = append(phase1Lines, line)
	}
	appendFile(t, logPath, strings.Join(phase1Lines, "\n")+"\n")

	requireEventually(t, ctx, 20*time.Second, "sigterm phase 1 logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "sigterm-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < len(phase1Lines) {
			return fmt.Errorf("got %d logs, want %d", len(records), len(phase1Lines))
		}
		return nil
	})

	scout1.stopSIGTERM(t)

	// Append 6 more lines while scout is stopped.
	var phase2Lines []string
	for i := 9; i <= 14; i++ {
		line := fmt.Sprintf("sigterm-record-%02d-written-while-stopped", i)
		phase2Lines = append(phase2Lines, line)
	}
	appendFile(t, logPath, strings.Join(phase2Lines, "\n")+"\n")

	// Run 2: restart scout against the same checkpoint file.
	scout2 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)
	allExpected := append(phase1Lines, phase2Lines...)

	var finalRecords []model.LogRecord
	requireEventually(t, ctx, 20*time.Second, "sigterm phase 2 logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "sigterm-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(records))
		for _, rec := range records {
			seen[rec.Body] = true
		}
		for _, want := range allExpected {
			if !seen[want] {
				return fmt.Errorf("missing line %q after SIGTERM restart (got %d total)", want, len(records))
			}
		}
		finalRecords = records
		return nil
	})

	scout2.stopSIGTERM(t)

	// Re-query after clean shutdown to ensure no extra duplicates arrived.
	from, to := window()
	finalRecords, err := queryAllLogs(ctx, ts, model.LogQuery{
		Project: testProjectSlug,
		Service: "sigterm-svc",
		From:    from,
		To:      to,
	})
	require.NoError(t, err)

	counts := make(map[string]int, len(finalRecords))
	for _, rec := range finalRecords {
		counts[rec.Body]++
	}
	assert.Len(t, finalRecords, len(allExpected), "SIGTERM restart must produce zero duplicates and zero drops")
	for _, line := range allExpected {
		assert.Equal(t, 1, counts[line], "line %q should appear exactly once", line)
	}
}

func testRestartSIGKILL(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)
	workDir := t.TempDir()

	logPath := filepath.Join(workDir, "sigkill.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")
	require.NoError(t, os.WriteFile(logPath, nil, 0o600))

	const batchSize = 4
	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "sigkill-node"
  environment: "test"

metrics:
  interval: 500ms
  collectors: [host]

logs:
  checkpoint_path: %q
  fingerprint_bytes: 64
  batch_size: %d
  flush_interval: 150ms
  sources:
    - name: sigkill
      paths: [%q]
      service: sigkill-svc
      format: plain
      default_severity: info
`, ts.ingestURL(), testProjectID, testKeyEnvName, checkpointPath, batchSize, logPath))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Run 1: ship 6 lines and wait until both Query API and checkpoint file reflect them.
	scout1 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)
	var allExpected []string
	var phase1 []string
	for i := 1; i <= 6; i++ {
		line := fmt.Sprintf("sigkill-record-%02d-before-crash-padding-for-fingerprint", i)
		phase1 = append(phase1, line)
		allExpected = append(allExpected, line)
	}
	appendFile(t, logPath, strings.Join(phase1, "\n")+"\n")

	requireEventually(t, ctx, 20*time.Second, "sigkill phase 1 checkpointed", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "sigkill-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		if len(records) < len(phase1) {
			return fmt.Errorf("got %d logs, want %d", len(records), len(phase1))
		}
		if _, statErr := os.Stat(checkpointPath); statErr != nil {
			return fmt.Errorf("checkpoint file not persisted yet: %w", statErr)
		}
		return nil
	})

	// Append 3 lines right before SIGKILL (inside a single batch window).
	var midCrash []string
	for i := 7; i <= 9; i++ {
		line := fmt.Sprintf("sigkill-record-%02d-at-crash-boundary", i)
		midCrash = append(midCrash, line)
		allExpected = append(allExpected, line)
	}
	appendFile(t, logPath, strings.Join(midCrash, "\n")+"\n")
	scout1.killSIGKILL(t)

	// Append 3 more lines while dead.
	var whileDead []string
	for i := 10; i <= 12; i++ {
		line := fmt.Sprintf("sigkill-record-%02d-written-while-dead", i)
		whileDead = append(whileDead, line)
		allExpected = append(allExpected, line)
	}
	appendFile(t, logPath, strings.Join(whileDead, "\n")+"\n")

	// Run 2: restart scout and verify every line arrives with duplicates
	// bounded to the configured batch window.
	scout2 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)
	requireEventually(t, ctx, 20*time.Second, "sigkill recovery logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "sigkill-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(records))
		for _, rec := range records {
			seen[rec.Body] = true
		}
		for _, want := range allExpected {
			if !seen[want] {
				return fmt.Errorf("missing line %q after SIGKILL restart", want)
			}
		}
		return nil
	})

	scout2.stopSIGTERM(t)

	from, to := window()
	finalRecords, err := queryAllLogs(ctx, ts, model.LogQuery{
		Project: testProjectSlug,
		Service: "sigkill-svc",
		From:    from,
		To:      to,
	})
	require.NoError(t, err)

	counts := make(map[string]int, len(finalRecords))
	for _, rec := range finalRecords {
		counts[rec.Body]++
	}
	for _, line := range allExpected {
		assert.GreaterOrEqual(t, counts[line], 1, "SIGKILL restart must not skip line %q", line)
	}
	duplicates := len(finalRecords) - len(allExpected)
	assert.LessOrEqual(t, duplicates, batchSize, "SIGKILL replay duplicates (%d) must be bounded by batch_size (%d)", duplicates, batchSize)
}

func testScrapeAllowlistAndRestart(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)

	var xactCommits atomic.Int64
	xactCommits.Store(100)

	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		commits := xactCommits.Load()
		_, _ = fmt.Fprintf(w, ""+
			"# HELP pg_up Whether Postgres is up.\n"+
			"# TYPE pg_up gauge\n"+
			"pg_up{datname=\"app\",instance=\"secret-host\",extra=\"drop-me\"} 1\n"+
			"# HELP pg_stat_database_xact_commit Total transactions committed.\n"+
			"# TYPE pg_stat_database_xact_commit counter\n"+
			"pg_stat_database_xact_commit{datname=\"app\",pid=\"999\"} %d\n"+
			"# HELP pg_secret_internal_metric Should be filtered out.\n"+
			"# TYPE pg_secret_internal_metric gauge\n"+
			"pg_secret_internal_metric{datname=\"app\"} 42\n",
			commits,
		)
	}))
	t.Cleanup(exporter.Close)

	cfgPath := writeConfig(t, t.TempDir(), "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "scrape-node"
  environment: "prod"

metrics:
  interval: 200ms
  collectors: [host]
  scrape:
    - name: postgres
      url: %q
      service: postgres
      interval: 200ms
      allow:
        - pg_up
        - pg_stat_database_xact_commit
      keep_labels: [datname]
`, ts.ingestURL(), testProjectID, testKeyEnvName, exporter.URL+"/metrics"))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Wait for pg_up gauge to arrive (confirms first scrape ran and baselined the counter).
	var pgUpSeries client.MetricSeriesResult
	requireEventually(t, ctx, 20*time.Second, "scraped pg_up gauge", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "pg_up",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"last"},
			GroupBy:      []string{"service", "datname"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("pg_up not scraped yet")
		}
		pgUpSeries = res.Series[0]
		return nil
	})

	assert.Equal(t, client.MetricTypeGauge, pgUpSeries.Type)
	assert.InDelta(t, 1.0, pgUpSeries.Summary["last"], 0.001)
	assert.Equal(t, "postgres", pgUpSeries.Labels["service"])
	assert.Equal(t, "app", pgUpSeries.Labels["datname"])

	// Step 1: advance scraped counter by +40 (100 -> 140).
	xactCommits.Store(140)
	requireEventually(t, ctx, 20*time.Second, "scraped counter delta +40", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "pg_stat_database_xact_commit",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"datname": "app"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] != 40 {
			return fmt.Errorf("xact_commit sum not 40 yet: %+v", res.Series)
		}
		return nil
	})

	// Step 2: simulate exporter restart mid-run (counter drops 140 -> 5).
	xactCommits.Store(5)
	requireEventually(t, ctx, 20*time.Second, "scrape exporter restart counter reset", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.scout.counter_resets",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] < 1 {
			return fmt.Errorf("counter_resets not incremented after exporter restart: %+v", res.Series)
		}
		return nil
	})

	// Step 3: post-restart increment +15 (5 -> 20), total delta sum = 40 + 15 = 55.
	xactCommits.Store(20)
	requireEventually(t, ctx, 20*time.Second, "scraped counter post-restart delta +15", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "pg_stat_database_xact_commit",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"datname": "app"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 || res.Series[0].Summary["sum"] != 55 {
			return fmt.Errorf("xact_commit sum not 55 yet: %+v", res.Series)
		}
		return nil
	})

	// Verify non-allowlisted metric is absent and dropped labels are absent.
	names, err := ts.client.ListMetricNames(ctx, testProjectSlug)
	require.NoError(t, err)
	for _, info := range names {
		assert.NotEqual(t, "pg_secret_internal_metric", info.Name, "non-allowlisted metric must not be published")
		if info.Name == "pg_up" || info.Name == "pg_stat_database_xact_commit" {
			assert.Contains(t, info.Attributes, "datname")
			assert.NotContains(t, info.Attributes, "instance", "dropped label instance must be absent on %s", info.Name)
			assert.NotContains(t, info.Attributes, "extra", "dropped label extra must be absent on %s", info.Name)
			assert.NotContains(t, info.Attributes, "pid", "dropped label pid must be absent on %s", info.Name)
		}
	}

	scout.stopSIGTERM(t)
}

func testSelfObservabilitySilenceAndUnreadable(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)
	workDir := t.TempDir()

	missingPattern := filepath.Join(workDir, "never-matches-*.log")
	unreadablePath := filepath.Join(workDir, "unreadable.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")

	require.NoError(t, os.WriteFile(unreadablePath, []byte("secret line\n"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(unreadablePath, 0o600) })

	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "silence-node"
  environment: "test"

metrics:
  interval: 200ms
  collectors: [host]

logs:
  checkpoint_path: %q
  sources:
    - name: missing-glob
      paths: [%q]
      service: missing-svc
      format: plain
      default_severity: info
    - name: locked-source
      paths: [%q]
      service: locked-svc
      format: plain
      default_severity: info
`, ts.ingestURL(), testProjectID, testKeyEnvName, checkpointPath, missingPattern, unreadablePath))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// host.scout.sources_matched{source="missing-glob"} must be present with value 0.
	requireEventually(t, ctx, 20*time.Second, "host.scout.sources_matched=0", func() error {
		from, to := window()
		res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         "host.scout.sources_matched",
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"last"},
			Where:        map[string]string{"source": "missing-glob"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("host.scout.sources_matched for missing-glob not published yet")
		}
		if res.Series[0].Summary["last"] != 0 {
			return fmt.Errorf("expected sources_matched=0, got %v", res.Series[0].Summary["last"])
		}
		return nil
	})

	// When not running as root, chmod 0000 must surface on host.scout.unreadable_files.
	if os.Geteuid() != 0 {
		requireEventually(t, ctx, 20*time.Second, "host.scout.unreadable_files=1", func() error {
			from, to := window()
			res, err := ts.client.QueryMetrics(ctx, client.MetricQuery{
				Project:      testProjectSlug,
				Name:         "host.scout.unreadable_files",
				From:         from,
				To:           to,
				Step:         10 * time.Second,
				Aggregations: []string{"last"},
				Where:        map[string]string{"source": "locked-source"},
			})
			if err != nil {
				return err
			}
			if len(res.Series) == 0 {
				return errors.New("host.scout.unreadable_files for locked-source not published yet")
			}
			if res.Series[0].Summary["last"] != 1 {
				return fmt.Errorf("expected unreadable_files=1, got %v", res.Series[0].Summary["last"])
			}
			return nil
		})
	}

	scout.stopSIGTERM(t)
	assert.Contains(t, scout.stderr.String(), "matched zero files", "zero-match glob should emit a stderr warning")
}

func testOutageRecovery(t *testing.T, binaryPath string) {
	proc := newProcFixture(t)
	workDir := t.TempDir()

	// Reserve a local address that is NOT listening yet so scout starts during an outage.
	ingestAddr := reserveLocalAddr(t)
	ingestURL := "http://" + ingestAddr

	logPath := filepath.Join(workDir, "outage.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")

	initialLines := []string{
		"outage-line-01-present-at-startup-padding-for-fingerprint-hash",
		"outage-line-02-present-at-startup",
		"outage-line-03-present-at-startup",
		"outage-line-04-present-at-startup",
	}
	require.NoError(t, os.WriteFile(logPath, []byte(strings.Join(initialLines, "\n")+"\n"), 0o600))

	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "outage-node"
  environment: "test"

metrics:
  interval: 500ms
  collectors: [host]

logs:
  checkpoint_path: %q
  fingerprint_bytes: 64
  batch_size: 4
  flush_interval: 150ms
  backoff_initial: 50ms
  backoff_max: 200ms
  sources:
    - name: outage
      paths: [%q]
      service: outage-svc
      format: plain
      default_severity: info
`, ingestURL, testProjectID, testKeyEnvName, checkpointPath, logPath))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	scout := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	// Let scout attempt delivery while the server is down, and append more lines during the outage.
	time.Sleep(600 * time.Millisecond)
	duringOutage := []string{
		"outage-line-05-written-during-outage",
		"outage-line-06-written-during-outage",
	}
	appendFile(t, logPath, strings.Join(duringOutage, "\n")+"\n")
	time.Sleep(300 * time.Millisecond)

	// Bring the Observe server online at the reserved ingest address.
	ts := startTestServerAt(t, ingestAddr)

	allExpected := append(initialLines, duringOutage...)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	requireEventually(t, ctx, 25*time.Second, "outage recovery logs", func() error {
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: "outage-svc",
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(records))
		for _, rec := range records {
			seen[rec.Body] = true
		}
		for _, want := range allExpected {
			if !seen[want] {
				return fmt.Errorf("missing outage log %q (received %d total)", want, len(records))
			}
		}
		return nil
	})

	scout.stopSIGTERM(t)
}

func appendFile(t *testing.T, path, content string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, writeErr := file.WriteString(content)
	closeErr := file.Close()
	require.NoError(t, errors.Join(writeErr, closeErr))
}
