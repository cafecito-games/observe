// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// HostCollector samples aggregate host uptime, allocated file descriptors, and
// process count from /proc (honoring HOST_PROC).
//
// Each source is collected independently: if one /proc source is missing or
// unreadable, the collector returns an error naming that source while still
// publishing its sibling series.
type HostCollector struct{}

// NewHostCollector returns a new host uptime, file descriptor, and process
// count collector.
func NewHostCollector() *HostCollector {
	return &HostCollector{}
}

// Name returns the canonical collector name "host".
func (c *HostCollector) Name() string {
	return "host"
}

// Collect emits host.uptime_seconds, host.fd.used, and host.process.count.
func (c *HostCollector) Collect(ctx context.Context, sink Sink) error {
	if sink == nil {
		return errors.New("host: sink must not be nil")
	}

	var errs []error

	if uptime, err := readProcUptime(ctx); err != nil {
		errs = append(errs, err)
	} else if emitErr := emitGauge(sink, "host.uptime_seconds", uptime, UnitSecond, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}

	if fdUsed, err := readProcFileNR(ctx); err != nil {
		errs = append(errs, err)
	} else if emitErr := emitGauge(sink, "host.fd.used", float64(fdUsed), UnitNone, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}

	if procCount, err := readProcProcessCount(ctx); err != nil {
		errs = append(errs, err)
	} else if emitErr := emitGauge(sink, "host.process.count", float64(procCount), UnitNone, nil); emitErr != nil {
		errs = append(errs, emitErr)
	}

	return errors.Join(errs...)
}

func readProcUptime(ctx context.Context) (float64, error) {
	uptimePath := hostProcPath(ctx, "uptime")
	raw, err := os.ReadFile(uptimePath)
	if err != nil {
		return 0, fmt.Errorf("host: read %s: %w", uptimePath, err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, fmt.Errorf("host: parse %s: empty file", uptimePath)
	}
	uptime, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, fmt.Errorf("host: parse %s: %w", uptimePath, err)
	}
	if math.IsNaN(uptime) || math.IsInf(uptime, 0) || uptime < 0 {
		return 0, fmt.Errorf("host: parse %s: invalid uptime %v", uptimePath, uptime)
	}
	return uptime, nil
}

func readProcFileNR(ctx context.Context) (uint64, error) {
	fileNRPath := hostProcPath(ctx, "sys", "fs", "file-nr")
	raw, err := os.ReadFile(fileNRPath)
	if err != nil {
		return 0, fmt.Errorf("host: read %s: %w", fileNRPath, err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return 0, fmt.Errorf("host: parse %s: expected 3 fields, got %d", fileNRPath, len(fields))
	}
	allocated, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("host: parse %s: %w", fileNRPath, err)
	}
	return allocated, nil
}

func readProcProcessCount(ctx context.Context) (uint64, error) {
	procDir := hostProcPath(ctx)
	file, err := os.Open(procDir)
	if err != nil {
		return 0, fmt.Errorf("host: read %s: %w", procDir, err)
	}
	defer func() {
		_ = file.Close()
	}()

	names, err := file.Readdirnames(-1)
	if err != nil {
		return 0, fmt.Errorf("host: read %s: %w", procDir, err)
	}

	var count uint64
	for _, name := range names {
		if _, parseErr := strconv.ParseUint(name, 10, 64); parseErr == nil {
			count++
		}
	}
	return count, nil
}
