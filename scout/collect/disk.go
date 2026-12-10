// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/cafecito-games/observe/scout/collect/delta"
)

// Disk metric names published by DiskCollector.
const (
	MetricDiskUsedBytes         = "host.disk.used_bytes"
	MetricDiskUtilization       = "host.disk.utilization"
	MetricDiskInodesUsed        = "host.disk.inodes_used"
	MetricDiskInodesUtilization = "host.disk.inodes_utilization"
	MetricDiskIOReadBytes       = "host.disk.io.read_bytes"
	MetricDiskIOWriteBytes      = "host.disk.io.write_bytes"
)

// DefaultDiskMountTimeout is the default per-mountpoint timeout bounding each
// disk.Usage call so an unreachable network mount cannot consume the
// collector's entire budget.
const DefaultDiskMountTimeout = 2 * time.Second

// DiskReader reads mounted partitions, per-mountpoint filesystem usage, and
// block device I/O counters. The default implementation delegates to
// github.com/shirou/gopsutil/v4/disk.
type DiskReader interface {
	Partitions(ctx context.Context, all bool) ([]disk.PartitionStat, error)
	Usage(ctx context.Context, path string) (*disk.UsageStat, error)
	IOCounters(ctx context.Context) (map[string]disk.IOCountersStat, error)
}

type gopsutilDiskReader struct{}

func (gopsutilDiskReader) Partitions(ctx context.Context, all bool) ([]disk.PartitionStat, error) {
	return disk.PartitionsWithContext(ctx, all)
}

func (gopsutilDiskReader) Usage(ctx context.Context, path string) (*disk.UsageStat, error) {
	return disk.UsageWithContext(ctx, path)
}

func (gopsutilDiskReader) IOCounters(ctx context.Context) (map[string]disk.IOCountersStat, error) {
	return disk.IOCountersWithContext(ctx)
}

// DiskConfig configures a DiskCollector.
type DiskConfig struct {
	// Tracker converts monotonic block device byte totals into per-tick deltas.
	// Must not be nil.
	Tracker *delta.Tracker

	// IgnoreFSTypes lists filesystem types (such as tmpfs, devtmpfs, overlay,
	// squashfs) excluded from partition capacity reporting.
	IgnoreFSTypes []string

	// MountTimeout bounds each individual mountpoint's Usage call. If zero, it
	// defaults to DefaultDiskMountTimeout. Must not be negative.
	MountTimeout time.Duration

	// Reader overrides the default gopsutil-backed DiskReader. Intended for
	// testing hung or failing mountpoints and boundary conditions.
	Reader DiskReader
}

// DiskCollector collects per-mountpoint disk capacity gauges and per-device
// block I/O byte counter deltas. It holds no previous-sample state of its own;
// all monotonic counter state belongs exclusively to its delta.Tracker.
type DiskCollector struct {
	tracker       *delta.Tracker
	ignoreFSTypes map[string]struct{}
	mountTimeout  time.Duration
	reader        DiskReader

	inFlightMu sync.Mutex
	inFlight   map[string]struct{}
}

// NewDiskCollector validates cfg and constructs a DiskCollector.
func NewDiskCollector(cfg DiskConfig) (*DiskCollector, error) {
	if cfg.Tracker == nil {
		return nil, errors.New("collect: disk collector tracker must not be nil")
	}
	if cfg.MountTimeout < 0 {
		return nil, fmt.Errorf("collect: disk collector mount timeout must not be negative, got %s", cfg.MountTimeout)
	}

	mountTimeout := cfg.MountTimeout
	if mountTimeout == 0 {
		mountTimeout = DefaultDiskMountTimeout
	}

	ignoreFSTypes := make(map[string]struct{}, len(cfg.IgnoreFSTypes))
	for _, fsType := range cfg.IgnoreFSTypes {
		trimmed := strings.TrimSpace(fsType)
		if trimmed != "" {
			ignoreFSTypes[trimmed] = struct{}{}
		}
	}

	reader := cfg.Reader
	if reader == nil {
		reader = gopsutilDiskReader{}
	}

	return &DiskCollector{
		tracker:       cfg.Tracker,
		ignoreFSTypes: ignoreFSTypes,
		mountTimeout:  mountTimeout,
		reader:        reader,
		inFlight:      make(map[string]struct{}),
	}, nil
}

// Name returns the canonical collector name "disk".
func (c *DiskCollector) Name() string {
	return "disk"
}

// Collect reads mounted filesystem usage and block device I/O counters and
// publishes gauges and counter deltas to sink.
func (c *DiskCollector) Collect(ctx context.Context, sink Sink) error {
	var errs []error

	if err := c.collectUsage(ctx, sink); err != nil {
		errs = append(errs, err)
	}
	if err := c.collectIOCounters(ctx, sink); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

func (c *DiskCollector) collectUsage(ctx context.Context, sink Sink) error {
	partitions, err := c.reader.Partitions(ctx, false)
	if err != nil {
		return fmt.Errorf("disk: read mount partitions: %w", err)
	}

	var errs []error
	seenMountpoints := make(map[string]struct{}, len(partitions))

	for _, partition := range partitions {
		if _, ignored := c.ignoreFSTypes[partition.Fstype]; ignored {
			continue
		}
		mountpoint := partition.Mountpoint
		if mountpoint == "" {
			continue
		}
		if _, seen := seenMountpoints[mountpoint]; seen {
			continue
		}
		seenMountpoints[mountpoint] = struct{}{}

		usage, err := c.readUsageWithTimeout(ctx, mountpoint)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if usage == nil {
			errs = append(errs, fmt.Errorf("disk: usage for %q returned nil", mountpoint))
			continue
		}

		attrs := map[string]string{"mountpoint": mountpoint}
		sink.Gauge(MetricDiskUsedBytes, float64(usage.Used), UnitByte, attrs)

		if usage.Total > 0 {
			publishUtilization(sink, MetricDiskUtilization, usage.UsedPercent, usage.Used, usage.Total, attrs)
		}

		// Inodes are a capacity dimension of their own, and a filesystem
		// exhausts them independently of its bytes: many small files fill the
		// table while df still reports room, and the kernel then reports
		// ENOSPC ("no space left on device") on a disk that looks half empty.
		// A byte gauge alone cannot distinguish that host from a healthy one.
		//
		// Not every filesystem has a fixed inode table -- btrfs and XFS
		// allocate dynamically and report InodesTotal as 0 -- so a zero total
		// means "not applicable here" and publishes nothing, rather than a
		// utilization of 0% that would read as abundant free capacity.
		if usage.InodesTotal > 0 {
			sink.Gauge(MetricDiskInodesUsed, float64(usage.InodesUsed), UnitNone, attrs)
			publishUtilization(
				sink,
				MetricDiskInodesUtilization,
				usage.InodesUsedPercent,
				usage.InodesUsed,
				usage.InodesTotal,
				attrs,
			)
		}
	}

	return errors.Join(errs...)
}

// publishUtilization records a percentage gauge, deriving it from the used and
// total pair when the reported percentage is absent. gopsutil leaves the
// percentage at zero on some platforms while still reporting both totals, so a
// used-but-zero-percent reading is a gap to fill rather than a real zero.
func publishUtilization(
	sink Sink,
	name string,
	reportedPercent float64,
	used, total uint64,
	attrs map[string]string,
) {
	utilization := reportedPercent
	if utilization == 0 && used > 0 {
		utilization = (float64(used) / float64(total)) * 100.0
	}
	if math.IsNaN(utilization) || math.IsInf(utilization, 0) {
		return
	}
	sink.Gauge(name, utilization, UnitPercent, attrs)
}

func (c *DiskCollector) readUsageWithTimeout(ctx context.Context, mountpoint string) (*disk.UsageStat, error) {
	c.inFlightMu.Lock()
	if _, active := c.inFlight[mountpoint]; active {
		c.inFlightMu.Unlock()
		return nil, fmt.Errorf("disk: usage for %q: previous call still in flight", mountpoint)
	}
	if c.inFlight == nil {
		c.inFlight = make(map[string]struct{})
	}
	c.inFlight[mountpoint] = struct{}{}
	c.inFlightMu.Unlock()

	mountCtx, cancel := context.WithTimeout(ctx, c.mountTimeout)
	defer cancel()

	type usageResult struct {
		stat *disk.UsageStat
		err  error
	}

	resultCh := make(chan usageResult, 1)
	go func() {
		stat, err := c.reader.Usage(mountCtx, mountpoint)

		// Release the mountpoint before the result becomes visible to the
		// caller. Publishing first would let a caller return from a completed
		// call while its own slot was still registered, so the next collection
		// would be rejected as still in flight even though nothing is. On the
		// timeout path this send never runs until Usage returns, so an
		// abandoned call keeps holding the slot and is not re-entered.
		c.inFlightMu.Lock()
		delete(c.inFlight, mountpoint)
		c.inFlightMu.Unlock()

		resultCh <- usageResult{stat: stat, err: err}
	}()

	select {
	case res := <-resultCh:
		if res.err != nil {
			return nil, fmt.Errorf("disk: usage for %q: %w", mountpoint, res.err)
		}
		return res.stat, nil
	case <-mountCtx.Done():
		return nil, fmt.Errorf("disk: usage for %q: %w", mountpoint, mountCtx.Err())
	}
}

func (c *DiskCollector) collectIOCounters(ctx context.Context, sink Sink) error {
	counters, err := c.reader.IOCounters(ctx)
	if err != nil {
		return fmt.Errorf("disk: read /proc/diskstats: %w", err)
	}

	var errs []error
	for _, device := range slices.Sorted(maps.Keys(counters)) {
		if device == "" {
			continue
		}
		stat := counters[device]
		attrs := map[string]string{"device": device}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricDiskIOReadBytes+"\x00"+device,
			MetricDiskIOReadBytes,
			float64(stat.ReadBytes),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("disk device %q: %w", device, err))
		}

		if err := recordCounterDelta(
			c.tracker,
			sink,
			MetricDiskIOWriteBytes+"\x00"+device,
			MetricDiskIOWriteBytes,
			float64(stat.WriteBytes),
			attrs,
		); err != nil {
			errs = append(errs, fmt.Errorf("disk device %q: %w", device, err))
		}
	}

	return errors.Join(errs...)
}
