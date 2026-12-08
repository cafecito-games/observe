// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux

package collect

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

func readAggregateCPUTimes(ctx context.Context) (cpu.TimesStat, error) {
	statPath := hostProcPath(ctx, "stat")
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil {
		return cpu.TimesStat{}, fmt.Errorf("cpu: read %s: %w", statPath, err)
	}
	if len(times) == 0 {
		// gopsutil's Linux TimesWithContext swallows read and parse errors and
		// returns an empty slice. Inspect statPath directly so fail-closed
		// callers always receive an error naming the source.
		if _, readErr := os.ReadFile(statPath); readErr != nil {
			return cpu.TimesStat{}, fmt.Errorf("cpu: read %s: %w", statPath, readErr)
		}
		return cpu.TimesStat{}, fmt.Errorf("cpu: parse %s: missing or truncated aggregate cpu line", statPath)
	}
	return times[0], nil
}

func readVirtualMemory(ctx context.Context) (*mem.VirtualMemoryStat, error) {
	meminfoPath := hostProcPath(ctx, "meminfo")
	stat, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("memory: read %s: %w", meminfoPath, err)
	}
	if stat == nil {
		return nil, fmt.Errorf("memory: read %s: empty virtual memory stat", meminfoPath)
	}
	return stat, nil
}

func readLoadAverage(ctx context.Context) (*load.AvgStat, error) {
	loadavgPath := hostProcPath(ctx, "loadavg")
	// gopsutil's Linux load.AvgWithContext silently falls back to syscall.Sysinfo
	// when /proc/loadavg cannot be read or parsed. Validate the file first so
	// missing, unreadable, or truncated sources fail closed instead of leaking
	// host kernel values.
	raw, err := os.ReadFile(loadavgPath)
	if err != nil {
		return nil, fmt.Errorf("load: read %s: %w", loadavgPath, err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return nil, fmt.Errorf("load: parse %s: expected at least 3 fields, got %d", loadavgPath, len(fields))
	}
	for i := range 3 {
		if _, parseErr := strconv.ParseFloat(fields[i], 64); parseErr != nil {
			return nil, fmt.Errorf("load: parse %s field %d: %w", loadavgPath, i+1, parseErr)
		}
	}

	avg, err := load.AvgWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("load: read %s: %w", loadavgPath, err)
	}
	if avg == nil {
		return nil, fmt.Errorf("load: read %s: empty load average stat", loadavgPath)
	}
	return avg, nil
}
