// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/config"
)

type funcCollector struct {
	name string
	fn   func(ctx context.Context, sink collect.Sink) error
}

func (f funcCollector) Name() string { return f.name }

func (f funcCollector) Collect(ctx context.Context, sink collect.Sink) error {
	return f.fn(ctx, sink)
}

func TestCollectPackageImportGraphExcludesSDKAndHTTP(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}\n---\n{{join .Deps \"\\n\"}}", ".")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "go list failed:\n%s", output)

	forbiddenPrefixes := []string{
		"github.com/cafecito-games/observe/sdk/go",
		"net/http",
	}

	for line := range strings.SplitSeq(string(output), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" || pkg == "---" {
			continue
		}
		for _, forbidden := range forbiddenPrefixes {
			assert.False(t, pkg == forbidden || strings.HasPrefix(pkg, forbidden+"/"),
				"scout/collect must not import %q (found %q in import graph)", forbidden, pkg)
		}
	}
}

func TestRecordingSinkCapturesExactSeriesAndOrder(t *testing.T) {
	sink := collect.NewRecordingSink()

	cpuCollector := funcCollector{
		name: "cpu",
		fn: func(_ context.Context, s collect.Sink) error {
			attrs := map[string]string{"mode": "user"}
			s.Gauge("host.cpu.utilization", 42.5, "percent", attrs)
			// Mutate map after publishing to verify defensive copy.
			attrs["mode"] = "mutated"
			s.Gauge("host.cpu.utilization", 3.25, "percent", map[string]string{"mode": "steal"})
			return nil
		},
	}

	netCollector := funcCollector{
		name: "network",
		fn: func(_ context.Context, s collect.Sink) error {
			s.Counter("host.network.rx_bytes", 1024, map[string]string{"interface": "eth0"})
			s.Counter("host.network.tx_bytes", 2048, map[string]string{"interface": "eth0"})
			return nil
		},
	}

	require.NoError(t, cpuCollector.Collect(context.Background(), sink))
	require.NoError(t, netCollector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())
	require.Equal(t, 4, sink.Len())

	samples := sink.Samples()
	require.Len(t, samples, 4)

	assert.Equal(t, collect.SampleKindGauge, samples[0].Kind)
	assert.Equal(t, "host.cpu.utilization", samples[0].Name)
	assert.Equal(t, 42.5, samples[0].Value)
	assert.Equal(t, "percent", samples[0].Unit)
	assert.Equal(t, "user", samples[0].Attributes["mode"])

	assert.Equal(t, collect.SampleKindGauge, samples[1].Kind)
	assert.Equal(t, "host.cpu.utilization", samples[1].Name)
	assert.Equal(t, 3.25, samples[1].Value)
	assert.Equal(t, "percent", samples[1].Unit)
	assert.Equal(t, "steal", samples[1].Attributes["mode"])

	assert.Equal(t, collect.SampleKindCounter, samples[2].Kind)
	assert.Equal(t, "host.network.rx_bytes", samples[2].Name)
	assert.Equal(t, int64(1024), samples[2].Delta)
	assert.Equal(t, "eth0", samples[2].Attributes["interface"])

	assert.Equal(t, collect.SampleKindCounter, samples[3].Kind)
	assert.Equal(t, "host.network.tx_bytes", samples[3].Name)
	assert.Equal(t, int64(2048), samples[3].Delta)
	assert.Equal(t, "eth0", samples[3].Attributes["interface"])

	// Mutating returned slice must not affect stored samples.
	samples[0].Attributes["mode"] = "corrupted"
	cpuSamples := sink.ByName("host.cpu.utilization")
	if assert.Len(t, cpuSamples, 2) {
		assert.Equal(t, "user", cpuSamples[0].Attributes["mode"])
	}

	found, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": "steal"})
	assert.True(t, ok)
	assert.Equal(t, 3.25, found.Value)

	filtered := sink.Filter("host.network.rx_bytes", map[string]string{"interface": "eth0"})
	if assert.Len(t, filtered, 1) {
		assert.Equal(t, int64(1024), filtered[0].Delta)
	}

	sink.Reset()
	assert.Zero(t, sink.Len())
}

func TestRecordingSinkRejectsReservedSemanticAttributes(t *testing.T) {
	for _, reservedKey := range collect.ReservedSemanticAttributes() {
		t.Run("gauge_"+reservedKey, func(t *testing.T) {
			sink := collect.NewRecordingSink()
			sink.Gauge("host.cpu.utilization", 10.0, "percent", map[string]string{
				"mode":      "user",
				reservedKey: "override-attempt",
			})
			err := sink.ValidateNoReservedAttributes()
			require.ErrorIs(t, err, collect.ErrReservedAttribute)
			assert.ErrorContains(t, err, reservedKey)
		})

		t.Run("counter_"+reservedKey, func(t *testing.T) {
			sink := collect.NewRecordingSink()
			sink.Counter("host.network.rx_bytes", 50, map[string]string{
				reservedKey: "override-attempt",
			})
			err := sink.ValidateNoReservedAttributes()
			require.ErrorIs(t, err, collect.ErrReservedAttribute)
		})
	}
}

func TestRegistrySingleDefinitionAndValidation(t *testing.T) {
	require.Equal(t, collect.ValidCollectorNames(), config.ValidCollectors())

	registry := collect.NewRegistry()

	// Valid canonical names without implementations yet build to an empty slice.
	built, err := registry.Build(collect.ValidCollectorNames())
	require.NoError(t, err)
	assert.Empty(t, built)

	// Unknown name fails closed.
	_, err = registry.Build([]string{"cpu", "gpu"})
	require.ErrorIs(t, err, collect.ErrUnknownCollector)

	// Duplicate name fails closed.
	_, err = registry.Build([]string{"cpu", "cpu"})
	require.ErrorIs(t, err, collect.ErrDuplicateCollector)

	// Register validation.
	assert.Error(t, registry.Register(nil))
	assert.Error(t, registry.Register(funcCollector{name: "   "}))

	cpu := funcCollector{name: "cpu", fn: func(context.Context, collect.Sink) error { return nil }}
	mem := funcCollector{name: "memory", fn: func(context.Context, collect.Sink) error { return nil }}
	require.NoError(t, registry.Register(cpu))
	require.NoError(t, registry.Register(mem))
	require.ErrorIs(t, registry.Register(cpu), collect.ErrDuplicateCollector)

	built, err = registry.Build([]string{"memory", "cpu"})
	require.NoError(t, err)
	require.Len(t, built, 2)
	assert.Equal(t, "memory", built[0].Name())
	assert.Equal(t, "cpu", built[1].Name())
}

func TestRunnerErrorIsolation(t *testing.T) {
	sink := collect.NewRecordingSink()
	var (
		errMu      sync.Mutex
		reportedBy []string
	)

	failing := funcCollector{
		name: "disk",
		fn: func(context.Context, collect.Sink) error {
			return errors.New("stale NFS handle")
		},
	}
	healthy := funcCollector{
		name: "cpu",
		fn: func(_ context.Context, s collect.Sink) error {
			s.Gauge("host.cpu.utilization", 12.5, "percent", map[string]string{"mode": "user"})
			return nil
		},
	}

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:   50 * time.Millisecond,
		Collectors: []collect.Collector{failing, healthy},
		Sink:       sink,
		OnError: func(collector string, _ error) {
			errMu.Lock()
			reportedBy = append(reportedBy, collector)
			errMu.Unlock()
		},
	})
	require.NoError(t, err)

	runner.RunOnce(context.Background())

	assert.Equal(t, int64(1), runner.CollectorErrors("disk"))
	assert.Zero(t, runner.CollectorErrors("cpu"))
	assert.Equal(t, map[string]int64{"disk": 1}, runner.AllCollectorErrors())
	assert.Equal(t, []string{"disk"}, reportedBy)
	_, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": "user"})
	require.True(t, ok, "expected sibling cpu collector to emit sample despite disk error")
}

func TestRunnerPanicRecovery(t *testing.T) {
	sink := collect.NewRecordingSink()
	panicker := funcCollector{
		name: "network",
		fn: func(context.Context, collect.Sink) error {
			panic("unexpected nil interface")
		},
	}
	healthy := funcCollector{
		name: "memory",
		fn: func(_ context.Context, s collect.Sink) error {
			s.Gauge("host.memory.used_bytes", 1024, "byte", nil)
			return nil
		},
	}

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:   50 * time.Millisecond,
		Collectors: []collect.Collector{panicker, healthy},
		Sink:       sink,
	})
	require.NoError(t, err)

	// Run two ticks to prove the loop survives panics repeatedly.
	runner.RunOnce(context.Background())
	runner.RunOnce(context.Background())

	assert.Equal(t, int64(2), runner.CollectorErrors("network"))
	assert.Zero(t, runner.CollectorErrors("memory"))
	assert.Len(t, sink.ByName("host.memory.used_bytes"), 2)
}

func TestRunnerPerCollectorTimeoutCancelsAndSurvives(t *testing.T) {
	sink := collect.NewRecordingSink()
	var fastRuns atomic.Int32

	slow := funcCollector{
		name: "slow_disk",
		fn: func(ctx context.Context, _ collect.Sink) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	fast := funcCollector{
		name: "cpu",
		fn: func(_ context.Context, s collect.Sink) error {
			fastRuns.Add(1)
			s.Gauge("host.cpu.utilization", 25.0, "percent", map[string]string{"mode": "user"})
			return nil
		},
	}

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:         40 * time.Millisecond,
		CollectorTimeout: 20 * time.Millisecond,
		Collectors:       []collect.Collector{slow, fast},
		Sink:             sink,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for fastRuns.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "Runner.Run did not stop promptly after cancellation")
	}

	require.GreaterOrEqual(t, fastRuns.Load(), int32(2))
	assert.GreaterOrEqual(t, runner.CollectorErrors("slow_disk"), int64(1))
	assert.Zero(t, runner.CollectorErrors("cpu"))
}

func TestRunnerConcurrencyAndNoGoroutineLeak(t *testing.T) {
	// Stabilize baseline goroutine count before starting the runner.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	sink := collect.NewRecordingSink()
	var ticks atomic.Int32

	collectors := []collect.Collector{
		funcCollector{
			name: "cpu",
			fn: func(_ context.Context, s collect.Sink) error {
				ticks.Add(1)
				s.Gauge("host.cpu.utilization", 50.0, "percent", map[string]string{"mode": "user"})
				return nil
			},
		},
		funcCollector{
			name: "network",
			fn: func(_ context.Context, s collect.Sink) error {
				s.Counter("host.network.rx_bytes", 128, map[string]string{"interface": "eth0"})
				return nil
			},
		},
		funcCollector{
			name: "flaky",
			fn: func(_ context.Context, _ collect.Sink) error {
				return errors.New("transient read failure")
			},
		},
		funcCollector{
			name: "panicky",
			fn: func(_ context.Context, _ collect.Sink) error {
				panic("boom")
			},
		},
	}

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:         15 * time.Millisecond,
		CollectorTimeout: 10 * time.Millisecond,
		Collectors:       collectors,
		Sink:             sink,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "Runner.Run did not exit after context cancellation")
	}

	require.GreaterOrEqual(t, ticks.Load(), int32(3))
	assert.NoError(t, sink.ValidateNoReservedAttributes())

	// Allow runtime scheduler to settle and verify no goroutines leaked.
	settleDeadline := time.Now().Add(500 * time.Millisecond)
	for runtime.NumGoroutine() > baseline && time.Now().Before(settleDeadline) {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	assert.LessOrEqual(t, runtime.NumGoroutine(), baseline, "goroutine leak detected")
}

func TestNewRunnerFailClosedValidation(t *testing.T) {
	sink := collect.NewRecordingSink()
	validCollector := funcCollector{name: "cpu", fn: func(context.Context, collect.Sink) error { return nil }}

	cases := []struct {
		name string
		cfg  collect.RunnerConfig
	}{
		{
			name: "zero interval",
			cfg:  collect.RunnerConfig{Interval: 0, Sink: sink},
		},
		{
			name: "negative interval",
			cfg:  collect.RunnerConfig{Interval: -time.Second, Sink: sink},
		},
		{
			name: "negative timeout",
			cfg:  collect.RunnerConfig{Interval: time.Second, CollectorTimeout: -time.Millisecond, Sink: sink},
		},
		{
			name: "nil sink",
			cfg:  collect.RunnerConfig{Interval: time.Second, Sink: nil},
		},
		{
			name: "nil collector element",
			cfg:  collect.RunnerConfig{Interval: time.Second, Sink: sink, Collectors: []collect.Collector{validCollector, nil}},
		},
		{
			name: "empty collector name",
			cfg:  collect.RunnerConfig{Interval: time.Second, Sink: sink, Collectors: []collect.Collector{funcCollector{name: "  "}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := collect.NewRunner(tc.cfg)
			require.Error(t, err)
		})
	}
}
