// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	if err != nil {
		t.Fatalf("go list failed: %v\n%s", err, output)
	}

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
			if pkg == forbidden || strings.HasPrefix(pkg, forbidden+"/") {
				t.Errorf("scout/collect must not import %q (found %q in import graph)", forbidden, pkg)
			}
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

	if err := cpuCollector.Collect(context.Background(), sink); err != nil {
		t.Fatalf("cpu Collect failed: %v", err)
	}
	if err := netCollector.Collect(context.Background(), sink); err != nil {
		t.Fatalf("network Collect failed: %v", err)
	}

	if err := sink.ValidateNoReservedAttributes(); err != nil {
		t.Fatalf("unexpected reserved attribute error: %v", err)
	}

	if sink.Len() != 4 {
		t.Fatalf("sink.Len() = %d, want 4", sink.Len())
	}

	samples := sink.Samples()
	if samples[0].Kind != collect.SampleKindGauge || samples[0].Name != "host.cpu.utilization" || samples[0].Value != 42.5 || samples[0].Unit != "percent" || samples[0].Attributes["mode"] != "user" {
		t.Errorf("unexpected sample[0]: %+v", samples[0])
	}
	if samples[1].Kind != collect.SampleKindGauge || samples[1].Name != "host.cpu.utilization" || samples[1].Value != 3.25 || samples[1].Unit != "percent" || samples[1].Attributes["mode"] != "steal" {
		t.Errorf("unexpected sample[1]: %+v", samples[1])
	}
	if samples[2].Kind != collect.SampleKindCounter || samples[2].Name != "host.network.rx_bytes" || samples[2].Delta != 1024 || samples[2].Attributes["interface"] != "eth0" {
		t.Errorf("unexpected sample[2]: %+v", samples[2])
	}
	if samples[3].Kind != collect.SampleKindCounter || samples[3].Name != "host.network.tx_bytes" || samples[3].Delta != 2048 || samples[3].Attributes["interface"] != "eth0" {
		t.Errorf("unexpected sample[3]: %+v", samples[3])
	}

	// Mutating returned slice must not affect stored samples.
	samples[0].Attributes["mode"] = "corrupted"
	cpuSamples := sink.ByName("host.cpu.utilization")
	if len(cpuSamples) != 2 || cpuSamples[0].Attributes["mode"] != "user" {
		t.Errorf("ByName returned unexpected samples: %+v", cpuSamples)
	}

	found, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": "steal"})
	if !ok || found.Value != 3.25 {
		t.Errorf("Find steal sample = (%+v, %v), want value 3.25", found, ok)
	}

	filtered := sink.Filter("host.network.rx_bytes", map[string]string{"interface": "eth0"})
	if len(filtered) != 1 || filtered[0].Delta != 1024 {
		t.Errorf("Filter rx_bytes = %+v, want 1 sample with delta 1024", filtered)
	}

	sink.Reset()
	if sink.Len() != 0 {
		t.Errorf("after Reset, Len() = %d, want 0", sink.Len())
	}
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
			if !errors.Is(err, collect.ErrReservedAttribute) {
				t.Fatalf("expected ErrReservedAttribute for gauge key %q, got %v", reservedKey, err)
			}
			if !strings.Contains(err.Error(), reservedKey) {
				t.Errorf("error %q should name reserved key %q", err.Error(), reservedKey)
			}
		})

		t.Run("counter_"+reservedKey, func(t *testing.T) {
			sink := collect.NewRecordingSink()
			sink.Counter("host.network.rx_bytes", 50, map[string]string{
				reservedKey: "override-attempt",
			})
			err := sink.ValidateNoReservedAttributes()
			if !errors.Is(err, collect.ErrReservedAttribute) {
				t.Fatalf("expected ErrReservedAttribute for counter key %q, got %v", reservedKey, err)
			}
		})
	}
}

func TestRegistrySingleDefinitionAndValidation(t *testing.T) {
	if !slices.Equal(collect.ValidCollectorNames(), config.ValidCollectors()) {
		t.Fatalf("config.ValidCollectors() = %v, want collect.ValidCollectorNames() = %v", config.ValidCollectors(), collect.ValidCollectorNames())
	}

	registry := collect.NewRegistry()

	// Valid canonical names without implementations yet build to an empty slice.
	built, err := registry.Build(collect.ValidCollectorNames())
	if err != nil {
		t.Fatalf("Build with canonical names failed: %v", err)
	}
	if len(built) != 0 {
		t.Errorf("expected empty collector slice when none registered, got %d", len(built))
	}

	// Unknown name fails closed.
	if _, err := registry.Build([]string{"cpu", "gpu"}); !errors.Is(err, collect.ErrUnknownCollector) {
		t.Fatalf("expected ErrUnknownCollector for gpu, got %v", err)
	}

	// Duplicate name fails closed.
	if _, err := registry.Build([]string{"cpu", "cpu"}); !errors.Is(err, collect.ErrDuplicateCollector) {
		t.Fatalf("expected ErrDuplicateCollector for duplicate cpu, got %v", err)
	}

	// Register validation.
	if err := registry.Register(nil); err == nil {
		t.Error("expected error registering nil collector")
	}
	if err := registry.Register(funcCollector{name: "   "}); err == nil {
		t.Error("expected error registering blank collector name")
	}

	cpu := funcCollector{name: "cpu", fn: func(context.Context, collect.Sink) error { return nil }}
	mem := funcCollector{name: "memory", fn: func(context.Context, collect.Sink) error { return nil }}
	if err := registry.Register(cpu); err != nil {
		t.Fatalf("register cpu: %v", err)
	}
	if err := registry.Register(mem); err != nil {
		t.Fatalf("register memory: %v", err)
	}
	if err := registry.Register(cpu); !errors.Is(err, collect.ErrDuplicateCollector) {
		t.Fatalf("expected ErrDuplicateCollector on duplicate Register, got %v", err)
	}

	built, err = registry.Build([]string{"memory", "cpu"})
	if err != nil {
		t.Fatalf("Build registered collectors failed: %v", err)
	}
	if len(built) != 2 || built[0].Name() != "memory" || built[1].Name() != "cpu" {
		t.Fatalf("Build order mismatch: got %v", built)
	}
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
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	runner.RunOnce(context.Background())

	if runner.CollectorErrors("disk") != 1 {
		t.Errorf("CollectorErrors(disk) = %d, want 1", runner.CollectorErrors("disk"))
	}
	if runner.CollectorErrors("cpu") != 0 {
		t.Errorf("CollectorErrors(cpu) = %d, want 0", runner.CollectorErrors("cpu"))
	}
	allErrors := runner.AllCollectorErrors()
	if allErrors["disk"] != 1 || len(allErrors) != 1 {
		t.Errorf("AllCollectorErrors() = %v, want map[disk:1]", allErrors)
	}
	if !slices.Equal(reportedBy, []string{"disk"}) {
		t.Errorf("OnError reported %v, want [disk]", reportedBy)
	}
	if _, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": "user"}); !ok {
		t.Fatal("expected sibling cpu collector to emit sample despite disk error")
	}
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
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	// Run two ticks to prove the loop survives panics repeatedly.
	runner.RunOnce(context.Background())
	runner.RunOnce(context.Background())

	if runner.CollectorErrors("network") != 2 {
		t.Errorf("CollectorErrors(network) = %d, want 2", runner.CollectorErrors("network"))
	}
	if runner.CollectorErrors("memory") != 0 {
		t.Errorf("CollectorErrors(memory) = %d, want 0", runner.CollectorErrors("memory"))
	}
	if got := len(sink.ByName("host.memory.used_bytes")); got != 2 {
		t.Errorf("expected 2 memory samples across 2 ticks, got %d", got)
	}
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
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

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
		t.Fatal("Runner.Run did not stop promptly after cancellation")
	}

	if fastRuns.Load() < 2 {
		t.Fatalf("expected at least 2 ticks of fast collector, got %d", fastRuns.Load())
	}
	if runner.CollectorErrors("slow_disk") < 1 {
		t.Errorf("expected slow_disk timeout errors >= 1, got %d", runner.CollectorErrors("slow_disk"))
	}
	if runner.CollectorErrors("cpu") != 0 {
		t.Errorf("expected 0 cpu errors, got %d", runner.CollectorErrors("cpu"))
	}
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
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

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
		t.Fatal("Runner.Run did not exit after context cancellation")
	}

	if ticks.Load() < 3 {
		t.Fatalf("expected at least 3 ticks, got %d", ticks.Load())
	}
	if err := sink.ValidateNoReservedAttributes(); err != nil {
		t.Errorf("unexpected reserved attribute error: %v", err)
	}

	// Allow runtime scheduler to settle and verify no goroutines leaked.
	settleDeadline := time.Now().Add(500 * time.Millisecond)
	for runtime.NumGoroutine() > baseline && time.Now().Before(settleDeadline) {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseline {
		t.Errorf("goroutine leak detected: baseline=%d, after=%d", baseline, after)
	}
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
			if _, err := collect.NewRunner(tc.cfg); err == nil {
				t.Fatalf("expected NewRunner to fail for %s", tc.name)
			}
		})
	}
}
