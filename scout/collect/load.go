// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/shirou/gopsutil/v4/load"
)

// LoadCollector samples 1m, 5m, 15m, and per-core normalized 1m host load
// averages from /proc/loadavg via gopsutil.
type LoadCollector struct {
	readLoad func(context.Context) (*load.AvgStat, error)
	numCPU   func() int
}

// NewLoadCollector returns a new host load average collector.
func NewLoadCollector() *LoadCollector {
	return &LoadCollector{
		readLoad: readLoadAverage,
		numCPU:   runtime.NumCPU,
	}
}

// Name returns the canonical collector name "load".
func (c *LoadCollector) Name() string {
	return "load"
}

// Collect reads host load averages and emits host.load.1m, host.load.5m,
// host.load.15m, and (when core count >= 1) host.load.1m_per_core.
func (c *LoadCollector) Collect(ctx context.Context, sink Sink) error {
	if sink == nil {
		return errors.New("load: sink must not be nil")
	}

	readFn := c.readLoad
	if readFn == nil {
		readFn = readLoadAverage
	}

	avg, err := readFn(ctx)
	if err != nil {
		return err
	}
	if avg == nil {
		return fmt.Errorf("load: read %s: empty load average stat", hostProcPath(ctx, "loadavg"))
	}

	var errs []error
	if emitErr := emitGauge(sink, "host.load.1m", avg.Load1, UnitNone, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}
	if emitErr := emitGauge(sink, "host.load.5m", avg.Load5, UnitNone, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}
	if emitErr := emitGauge(sink, "host.load.15m", avg.Load15, UnitNone, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}

	coreCountFn := c.numCPU
	if coreCountFn == nil {
		coreCountFn = runtime.NumCPU
	}
	if cores := coreCountFn(); cores >= 1 {
		perCore := avg.Load1 / float64(cores)
		if emitErr := emitGauge(sink, "host.load.1m_per_core", perCore, UnitNone, nil); emitErr != nil {
			errs = append(errs, emitErr)
		}
	}

	return errors.Join(errs...)
}
