// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"

	"github.com/shirou/gopsutil/v4/mem"
)

// MemoryCollector samples host RAM and swap utilization gauges from
// /proc/meminfo via gopsutil.
type MemoryCollector struct {
	readMemory func(context.Context) (*mem.VirtualMemoryStat, error)
}

// NewMemoryCollector returns a new host memory and swap gauge collector.
func NewMemoryCollector() *MemoryCollector {
	return &MemoryCollector{
		readMemory: readVirtualMemory,
	}
}

// Name returns the canonical collector name "memory".
func (c *MemoryCollector) Name() string {
	return "memory"
}

// Collect reads virtual memory statistics and emits RAM and swap gauges.
// host.memory.utilization uses gopsutil's UsedPercent directly so Linux page
// cache and buffers are excluded from utilization.
func (c *MemoryCollector) Collect(ctx context.Context, sink Sink) error {
	if sink == nil {
		return errors.New("memory: sink must not be nil")
	}

	readFn := c.readMemory
	if readFn == nil {
		readFn = readVirtualMemory
	}

	stat, err := readFn(ctx)
	if err != nil {
		return err
	}
	if stat == nil {
		return fmt.Errorf("memory: read %s: empty virtual memory stat", hostProcPath(ctx, "meminfo"))
	}

	var errs []error

	if stat.Total > 0 {
		if emitErr := emitGauge(sink, "host.memory.used_bytes", float64(stat.Used), UnitByte, nil); emitErr != nil {
			errs = append(errs, emitErr)
		}
		if emitErr := emitGauge(sink, "host.memory.available_bytes", float64(stat.Available), UnitByte, nil); emitErr != nil {
			errs = append(errs, emitErr)
		}
		if emitErr := emitGauge(sink, "host.memory.utilization", stat.UsedPercent, UnitPercent, nil); emitErr != nil {
			errs = append(errs, emitErr)
		}
	} else {
		errs = append(errs, fmt.Errorf("memory: %s missing MemTotal", hostProcPath(ctx, "meminfo")))
	}

	if stat.SwapTotal > 0 {
		if stat.SwapFree > stat.SwapTotal {
			errs = append(errs, fmt.Errorf("memory: %s invalid swap values (SwapFree %d > SwapTotal %d)", hostProcPath(ctx, "meminfo"), stat.SwapFree, stat.SwapTotal))
		} else {
			swapUsed := stat.SwapTotal - stat.SwapFree
			swapPercent := (float64(swapUsed) / float64(stat.SwapTotal)) * 100.0
			if emitErr := emitGauge(sink, "host.swap.used_bytes", float64(swapUsed), UnitByte, nil); emitErr != nil {
				errs = append(errs, emitErr)
			}
			if emitErr := emitGauge(sink, "host.swap.utilization", swapPercent, UnitPercent, nil); emitErr != nil {
				errs = append(errs, emitErr)
			}
		}
	}

	return errors.Join(errs...)
}
