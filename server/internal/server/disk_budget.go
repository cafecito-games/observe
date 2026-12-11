// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultDiskSampleInterval    = 30 * time.Second
	diskBackpressureRetrySeconds = 30
)

// WithDiskSampleInterval overrides how often the server measures disk usage
// against storage.max_disk_bytes. Non-positive values keep the default (30s).
func WithDiskSampleInterval(interval time.Duration) Option {
	return func(s *Server) {
		if interval > 0 {
			s.diskSampleInterval = interval
		}
	}
}

// diskBudget tracks sampled data-directory usage against the configured high-
// and low-water marks using hysteresis so ingest shedding does not flap around
// the ceiling. Before the first sample arrives it fails open and accepts ingest.
type diskBudget struct {
	maxBytes    int64
	resumeBytes int64

	mu        sync.Mutex
	lastBytes atomic.Int64
	sampled   atomic.Bool
	shedding  atomic.Bool
}

func newDiskBudget(maxBytes, resumeBytes int64) *diskBudget {
	if maxBytes <= 0 {
		return &diskBudget{}
	}
	if resumeBytes < 0 {
		resumeBytes = 0
	}
	if resumeBytes > maxBytes {
		resumeBytes = maxBytes
	}
	return &diskBudget{
		maxBytes:    maxBytes,
		resumeBytes: resumeBytes,
	}
}

func (d *diskBudget) enabled() bool {
	return d != nil && d.maxBytes > 0
}

// isShedding reports whether ingest should currently be shed. It performs a
// single atomic load with no locks or I/O so the ingest hot path pays nothing.
func (d *diskBudget) isShedding() bool {
	if !d.enabled() {
		return false
	}
	return d.shedding.Load()
}

// snapshot returns the configured disk budget state without performing disk I/O.
func (d *diskBudget) snapshot() (enabled bool, lastBytes int64, maxBytes int64, shedding bool) {
	if !d.enabled() {
		return false, 0, 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return true, d.lastBytes.Load(), d.maxBytes, d.shedding.Load()
}

// observe records a disk usage measurement and updates the hysteresis state.
// It returns the resulting shedding state and whether the state transitioned.
func (d *diskBudget) observe(usedBytes int64) (shedding bool, changed bool) {
	if !d.enabled() {
		return false, false
	}
	if usedBytes < 0 {
		usedBytes = 0
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.lastBytes.Store(usedBytes)
	d.sampled.Store(true)

	wasShedding := d.shedding.Load()
	nextShedding := wasShedding
	switch {
	case !wasShedding && usedBytes >= d.maxBytes:
		nextShedding = true
	case wasShedding && (usedBytes < d.resumeBytes || usedBytes == 0):
		nextShedding = false
	}
	d.shedding.Store(nextShedding)
	return nextShedding, nextShedding != wasShedding
}

func (s *Server) diskBudgetExceeded() bool {
	if s == nil || s.diskBudget == nil {
		return false
	}
	return s.diskBudget.isShedding()
}

func (s *Server) diskBudgetNow() time.Time {
	if s.diskClock != nil {
		return s.diskClock().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) diskBudgetLoop(ctx context.Context) {
	defer s.bgWG.Done()
	interval := s.diskSampleInterval
	if interval <= 0 {
		interval = defaultDiskSampleInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sampleDiskBudget(ctx)
		}
	}
}

// sampleDiskBudget measures disk usage, updates the shedding state, and when
// under pressure runs the early-pruning relief valve followed by an immediate
// state update so recovery does not wait for the next ticker interval.
func (s *Server) sampleDiskBudget(ctx context.Context) {
	if !s.diskBudget.enabled() {
		return
	}
	usedBytes, err := s.store.DiskUsageBytes()
	if err != nil {
		s.logger.Warn("failed to measure disk usage for disk budget", "error", err)
		return
	}
	shedding := s.applyDiskUsageSample(usedBytes)
	if !shedding {
		return
	}

	pruned, updatedBytes, pruneErr := s.store.PruneForDiskPressure(ctx, s.diskBudgetNow(), s.archiver, s.diskBudget.resumeBytes)
	if pruneErr != nil && !errors.Is(pruneErr, context.Canceled) {
		s.logger.Warn("disk pressure early pruning encountered errors", "pruned_days", pruned, "error", pruneErr)
	}
	if pruned > 0 {
		s.logger.Info("pruned oldest daily partitions under disk budget pressure",
			"pruned_days", pruned,
			"disk_bytes", updatedBytes,
			"resume_disk_bytes", s.diskBudget.resumeBytes,
		)
	}
	if updatedBytes > 0 || pruned > 0 {
		s.applyDiskUsageSample(updatedBytes)
	}
}

// refreshDiskBudget updates the disk budget state from current disk usage
// without triggering pruning (used after scheduled maintenance completes).
func (s *Server) refreshDiskBudget() {
	if !s.diskBudget.enabled() {
		return
	}
	usedBytes, err := s.store.DiskUsageBytes()
	if err != nil {
		s.logger.Warn("failed to refresh disk usage after maintenance", "error", err)
		return
	}
	s.applyDiskUsageSample(usedBytes)
}

func (s *Server) applyDiskUsageSample(usedBytes int64) bool {
	shedding, changed := s.diskBudget.observe(usedBytes)
	if changed {
		if shedding {
			s.logger.Warn("disk budget exhausted; shedding ingest",
				"disk_bytes", usedBytes,
				"max_disk_bytes", s.diskBudget.maxBytes,
				"resume_disk_bytes", s.diskBudget.resumeBytes,
			)
		} else {
			s.logger.Info("disk usage below resume threshold; resuming ingest",
				"disk_bytes", usedBytes,
				"max_disk_bytes", s.diskBudget.maxBytes,
				"resume_disk_bytes", s.diskBudget.resumeBytes,
			)
		}
	}
	return shedding
}
