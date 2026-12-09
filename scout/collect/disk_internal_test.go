// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect/delta"
)

// barrierDiskReader reports when a Usage call starts and blocks it until the
// test releases it, so the in-flight bookkeeping around that call can be
// observed without relying on goroutine scheduling.
type barrierDiskReader struct {
	entered chan struct{}
	release chan struct{}
}

func (r *barrierDiskReader) Partitions(context.Context, bool) ([]disk.PartitionStat, error) {
	return nil, nil
}

func (r *barrierDiskReader) Usage(_ context.Context, path string) (*disk.UsageStat, error) {
	close(r.entered)
	<-r.release
	return &disk.UsageStat{Path: path, Total: 4000, Used: 1000, UsedPercent: 25.0}, nil
}

func (r *barrierDiskReader) IOCounters(context.Context) (map[string]disk.IOCountersStat, error) {
	return nil, nil
}

func TestDiskCollectorReleasesMountpointBeforeResultIsVisible(t *testing.T) {
	const mountpoint = "/mnt/fast"

	reader := &barrierDiskReader{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	collector, err := NewDiskCollector(DiskConfig{
		Tracker:      delta.New(),
		MountTimeout: time.Minute,
		Reader:       reader,
	})
	require.NoError(t, err)

	returned := make(chan error, 1)
	go func() {
		_, usageErr := collector.readUsageWithTimeout(context.Background(), mountpoint)
		returned <- usageErr
	}()

	<-reader.entered

	// Holding the in-flight lock pins the bookkeeping: the mountpoint cannot be
	// released while the lock is held, so a caller that returns during this
	// window has returned a result while still owning its slot, which is what
	// makes the next collection fail with "previous call still in flight".
	collector.inFlightMu.Lock()
	close(reader.release)

	var (
		usageErr        error
		returnedEarly   bool
		stillRegistered bool
	)
	select {
	case usageErr = <-returned:
		returnedEarly = true
		_, stillRegistered = collector.inFlight[mountpoint]
	case <-time.After(200 * time.Millisecond):
	}
	collector.inFlightMu.Unlock()

	require.Falsef(t, stillRegistered,
		"successful usage call for %s returned while the mountpoint was still registered in flight", mountpoint)

	if !returnedEarly {
		usageErr = <-returned
	}
	require.NoError(t, usageErr)

	collector.inFlightMu.Lock()
	_, leaked := collector.inFlight[mountpoint]
	collector.inFlightMu.Unlock()
	require.False(t, leaked, "mountpoint must not stay registered after a successful usage call")
}

func TestDiskCollectorKeepsMountpointRegisteredUntilHungUsageReturns(t *testing.T) {
	const mountpoint = "/mnt/stuck"

	reader := &barrierDiskReader{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	collector, err := NewDiskCollector(DiskConfig{
		Tracker:      delta.New(),
		MountTimeout: 20 * time.Millisecond,
		Reader:       reader,
	})
	require.NoError(t, err)

	_, err = collector.readUsageWithTimeout(context.Background(), mountpoint)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	<-reader.entered

	// The abandoned Usage call is still running, so the slot must stay held and
	// a retry must be rejected rather than launching a second call into a mount
	// that is not responding.
	collector.inFlightMu.Lock()
	_, held := collector.inFlight[mountpoint]
	collector.inFlightMu.Unlock()
	require.True(t, held, "mountpoint must stay registered while the abandoned usage call runs")

	_, err = collector.readUsageWithTimeout(context.Background(), mountpoint)
	require.ErrorContains(t, err, "previous call still in flight")

	close(reader.release)

	require.Eventually(t, func() bool {
		collector.inFlightMu.Lock()
		defer collector.inFlightMu.Unlock()
		_, stillHeld := collector.inFlight[mountpoint]
		return !stillHeld
	}, time.Second, 5*time.Millisecond, "mountpoint must be released once the usage call returns")
}
