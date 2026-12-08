// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/shirou/gopsutil/v4/cpu"
)

// CPUCollector samples aggregate host CPU utilization by mode (user, system,
// iowait, steal, idle) from /proc/stat via gopsutil.
//
// Because /proc/stat reports cumulative CPU time, the first Collect call stores
// a baseline snapshot and publishes nothing. Subsequent calls compute the
// percentage share of each mode over the elapsed total.
type CPUCollector struct {
	mu        sync.Mutex
	hasPrev   bool
	prev      cpu.TimesStat
	readTimes func(context.Context) (cpu.TimesStat, error)
}

// NewCPUCollector returns a new aggregate CPU utilization collector.
func NewCPUCollector() *CPUCollector {
	return &CPUCollector{
		readTimes: readAggregateCPUTimes,
	}
}

// Name returns the canonical collector name "cpu".
func (c *CPUCollector) Name() string {
	return "cpu"
}

// Collect reads aggregate CPU times and emits host.cpu.utilization gauges for
// user, system, iowait, steal, and idle modes.
func (c *CPUCollector) Collect(ctx context.Context, sink Sink) error {
	if sink == nil {
		return errors.New("cpu: sink must not be nil")
	}

	readFn := c.readTimes
	if readFn == nil {
		readFn = readAggregateCPUTimes
	}

	current, err := readFn(ctx)
	if err != nil {
		return err
	}
	if err := validateCPUTimes(current); err != nil {
		return err
	}

	c.mu.Lock()
	if !c.hasPrev {
		c.prev = current
		c.hasPrev = true
		c.mu.Unlock()
		return nil
	}
	previous := c.prev
	c.prev = current
	c.mu.Unlock()

	deltaUser := (current.User + current.Nice) - (previous.User + previous.Nice)
	deltaSystem := (current.System + current.Irq + current.Softirq) - (previous.System + previous.Irq + previous.Softirq)
	deltaIowait := current.Iowait - previous.Iowait
	deltaSteal := current.Steal - previous.Steal
	deltaIdle := current.Idle - previous.Idle
	deltaTotal := deltaUser + deltaSystem + deltaIowait + deltaSteal + deltaIdle

	if math.IsNaN(deltaTotal) || math.IsInf(deltaTotal, 0) {
		return fmt.Errorf("cpu: non-finite total delta %v", deltaTotal)
	}
	if deltaTotal <= 0 {
		return nil
	}
	if deltaUser < 0 || deltaSystem < 0 || deltaIowait < 0 || deltaSteal < 0 || deltaIdle < 0 {
		return nil
	}

	modes := []struct {
		mode  string
		delta float64
	}{
		{mode: "user", delta: deltaUser},
		{mode: "system", delta: deltaSystem},
		{mode: "iowait", delta: deltaIowait},
		{mode: "steal", delta: deltaSteal},
		{mode: "idle", delta: deltaIdle},
	}

	var errs []error
	for _, entry := range modes {
		percent := (entry.delta / deltaTotal) * 100.0
		if emitErr := emitGauge(sink, "host.cpu.utilization", percent, UnitPercent, map[string]string{"mode": entry.mode}); emitErr != nil {
			errs = append(errs, emitErr)
		}
	}
	return errors.Join(errs...)
}

func validateCPUTimes(stat cpu.TimesStat) error {
	fields := []struct {
		name  string
		value float64
	}{
		{"user", stat.User},
		{"nice", stat.Nice},
		{"system", stat.System},
		{"irq", stat.Irq},
		{"softirq", stat.Softirq},
		{"iowait", stat.Iowait},
		{"steal", stat.Steal},
		{"idle", stat.Idle},
	}
	for _, field := range fields {
		if math.IsNaN(field.value) || math.IsInf(field.value, 0) {
			return fmt.Errorf("cpu: non-finite %s time %v", field.name, field.value)
		}
	}
	return nil
}
