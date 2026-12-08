// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	gopsutilnet "github.com/shirou/gopsutil/v4/net"

	"github.com/cafecito-games/observe/scout/collect/delta"
)

// Network metric names published by NetworkCollector.
const (
	MetricNetworkRxBytes = "host.network.rx_bytes"
	MetricNetworkTxBytes = "host.network.tx_bytes"
	MetricNetworkErrors  = "host.network.errors"
	MetricNetworkDrops   = "host.network.drops"
)

// NetworkReader reads per-interface network I/O counters. The default
// implementation delegates to github.com/shirou/gopsutil/v4/net.
type NetworkReader interface {
	IOCounters(ctx context.Context, pernic bool) ([]gopsutilnet.IOCountersStat, error)
}

type gopsutilNetworkReader struct{}

func (gopsutilNetworkReader) IOCounters(ctx context.Context, pernic bool) ([]gopsutilnet.IOCountersStat, error) {
	return gopsutilnet.IOCountersWithContext(ctx, pernic)
}

// NetworkConfig configures a NetworkCollector.
type NetworkConfig struct {
	// Tracker converts monotonic interface byte/error/drop totals into per-tick
	// deltas. Must not be nil.
	Tracker *delta.Tracker

	// IgnoreInterfaces lists glob patterns (matched with path.Match) for
	// interfaces excluded before tracking or publishing (such as lo, veth*,
	// docker*).
	IgnoreInterfaces []string

	// Reader overrides the default gopsutil-backed NetworkReader. Intended for
	// testing boundary conditions.
	Reader NetworkReader
}

// NetworkCollector collects per-interface network throughput, error, and drop
// counter deltas. It holds no previous-sample state of its own; all monotonic
// counter state belongs exclusively to its delta.Tracker.
type NetworkCollector struct {
	tracker        *delta.Tracker
	ignorePatterns []string
	reader         NetworkReader
}

// NewNetworkCollector validates cfg and constructs a NetworkCollector.
func NewNetworkCollector(cfg NetworkConfig) (*NetworkCollector, error) {
	if cfg.Tracker == nil {
		return nil, errors.New("collect: network collector tracker must not be nil")
	}

	patterns := make([]string, 0, len(cfg.IgnoreInterfaces))
	for i, rawPattern := range cfg.IgnoreInterfaces {
		pattern := strings.TrimSpace(rawPattern)
		if pattern == "" {
			return nil, fmt.Errorf("collect: network ignore_interfaces[%d] must not be empty", i)
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("collect: network ignore_interfaces[%d] invalid glob %q: %w", i, pattern, err)
		}
		patterns = append(patterns, pattern)
	}

	reader := cfg.Reader
	if reader == nil {
		reader = gopsutilNetworkReader{}
	}

	return &NetworkCollector{
		tracker:        cfg.Tracker,
		ignorePatterns: patterns,
		reader:         reader,
	}, nil
}

// Name returns the canonical collector name "network".
func (c *NetworkCollector) Name() string {
	return "network"
}

// Collect reads per-interface counters from /proc/net/dev and publishes counter
// deltas to sink for every non-ignored interface.
func (c *NetworkCollector) Collect(ctx context.Context, sink Sink) error {
	stats, err := c.reader.IOCounters(ctx, true)
	if err != nil {
		return fmt.Errorf("network: read /proc/net/dev: %w", err)
	}

	var errs []error
	for _, stat := range stats {
		name := strings.TrimSpace(stat.Name)
		if name == "" || c.isIgnored(name) {
			continue
		}

		attrs := map[string]string{"interface": name}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricNetworkRxBytes+"\x00"+name,
			MetricNetworkRxBytes,
			float64(stat.BytesRecv),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("network interface %q: %w", name, err))
		}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricNetworkTxBytes+"\x00"+name,
			MetricNetworkTxBytes,
			float64(stat.BytesSent),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("network interface %q: %w", name, err))
		}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricNetworkErrors+"\x00"+name,
			MetricNetworkErrors,
			float64(stat.Errin)+float64(stat.Errout),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("network interface %q: %w", name, err))
		}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricNetworkDrops+"\x00"+name,
			MetricNetworkDrops,
			float64(stat.Dropin)+float64(stat.Dropout),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("network interface %q: %w", name, err))
		}
	}

	return errors.Join(errs...)
}

func (c *NetworkCollector) isIgnored(interfaceName string) bool {
	for _, pattern := range c.ignorePatterns {
		matched, err := path.Match(pattern, interfaceName)
		if err == nil && matched {
			return true
		}
	}
	return false
}
