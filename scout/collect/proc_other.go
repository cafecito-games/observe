// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !linux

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
	if _, overridden := hostProcRoot(ctx); overridden {
		return readLinuxProcStat(hostProcPath(ctx, "stat"))
	}
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil {
		return cpu.TimesStat{}, fmt.Errorf("cpu: read times: %w", err)
	}
	if len(times) == 0 {
		return cpu.TimesStat{}, fmt.Errorf("cpu: read times: empty cpu times result")
	}
	return times[0], nil
}

func readVirtualMemory(ctx context.Context) (*mem.VirtualMemoryStat, error) {
	if _, overridden := hostProcRoot(ctx); overridden {
		return readLinuxProcMeminfo(hostProcPath(ctx, "meminfo"))
	}
	stat, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("memory: read virtual memory: %w", err)
	}
	if stat == nil {
		return nil, fmt.Errorf("memory: empty virtual memory stat")
	}
	return stat, nil
}

func readLoadAverage(ctx context.Context) (*load.AvgStat, error) {
	if _, overridden := hostProcRoot(ctx); overridden {
		return readLinuxProcLoadavg(hostProcPath(ctx, "loadavg"))
	}
	avg, err := load.AvgWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("load: read load average: %w", err)
	}
	if avg == nil {
		return nil, fmt.Errorf("load: empty load average stat")
	}
	return avg, nil
}

func readLinuxProcStat(statPath string) (cpu.TimesStat, error) {
	raw, err := os.ReadFile(statPath)
	if err != nil {
		return cpu.TimesStat{}, fmt.Errorf("cpu: read %s: %w", statPath, err)
	}
	firstLine, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 8 || fields[0] != "cpu" {
		return cpu.TimesStat{}, fmt.Errorf("cpu: parse %s: missing or truncated aggregate cpu line", statPath)
	}

	const clocksPerSec = 100.0
	var values [10]float64
	for i := range values {
		if i+1 >= len(fields) {
			break
		}
		parsed, parseErr := strconv.ParseUint(fields[i+1], 10, 64)
		if parseErr != nil {
			return cpu.TimesStat{}, fmt.Errorf("cpu: parse %s field %d: %w", statPath, i+1, parseErr)
		}
		values[i] = float64(parsed) / clocksPerSec
	}

	return cpu.TimesStat{
		CPU:       "cpu-total",
		User:      values[0],
		Nice:      values[1],
		System:    values[2],
		Idle:      values[3],
		Iowait:    values[4],
		Irq:       values[5],
		Softirq:   values[6],
		Steal:     values[7],
		Guest:     values[8],
		GuestNice: values[9],
	}, nil
}

func readLinuxProcMeminfo(meminfoPath string) (*mem.VirtualMemoryStat, error) {
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return nil, fmt.Errorf("memory: read %s: %w", meminfoPath, err)
	}

	stat := &mem.VirtualMemoryStat{}
	hasAvailable := false
	for line := range strings.SplitSeq(string(raw), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		valueText := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB"))
		if valueText == "" {
			continue
		}
		parsed, parseErr := strconv.ParseUint(valueText, 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("memory: parse %s key %q: %w", meminfoPath, key, parseErr)
		}
		bytesVal := parsed * 1024
		switch key {
		case "MemTotal":
			stat.Total = bytesVal
		case "MemFree":
			stat.Free = bytesVal
		case "MemAvailable":
			stat.Available = bytesVal
			hasAvailable = true
		case "Buffers":
			stat.Buffers = bytesVal
		case "Cached":
			stat.Cached = bytesVal
		case "SReclaimable":
			stat.Sreclaimable = bytesVal
		case "SwapTotal":
			stat.SwapTotal = bytesVal
		case "SwapFree":
			stat.SwapFree = bytesVal
		}
	}

	stat.Cached += stat.Sreclaimable
	if !hasAvailable {
		stat.Available = stat.Cached + stat.Free
	}
	if stat.Total >= stat.Available {
		stat.Used = stat.Total - stat.Available
	}
	stat.UsedPercent = float64(stat.Used) / float64(stat.Total) * 100.0
	return stat, nil
}

func readLinuxProcLoadavg(loadavgPath string) (*load.AvgStat, error) {
	raw, err := os.ReadFile(loadavgPath)
	if err != nil {
		return nil, fmt.Errorf("load: read %s: %w", loadavgPath, err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return nil, fmt.Errorf("load: parse %s: expected at least 3 fields, got %d", loadavgPath, len(fields))
	}
	var values [3]float64
	for i := range 3 {
		parsed, parseErr := strconv.ParseFloat(fields[i], 64)
		if parseErr != nil {
			return nil, fmt.Errorf("load: parse %s field %d: %w", loadavgPath, i+1, parseErr)
		}
		values[i] = parsed
	}
	return &load.AvgStat{
		Load1:  values[0],
		Load5:  values[1],
		Load15: values[2],
	}, nil
}
