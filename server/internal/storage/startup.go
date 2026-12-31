// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

// Option configures a Store at Open.
type Option func(*Store)

// WithLogger routes storage startup and background reconciliation diagnostics
// to logger. Without it, storage logs nothing.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Store) {
		if logger != nil {
			s.log = logger
		}
	}
}

// WithClock overrides the UTC clock used by Store for partition admission,
// queries, enrollment, and debug file timestamps. Intended for tests.
func WithClock(clock func() time.Time) Option {
	return func(s *Store) {
		if clock != nil {
			s.nowFunc = clock
		}
	}
}

// WithoutProjectUsageWarmup skips the background per-project retained usage
// rebuild. Short-lived commands that never enforce per-project storage quotas
// use it so they neither pay for a full partition scan nor wait for one at
// Close. Accounting stays unavailable for the life of such a store.
func WithoutProjectUsageWarmup() Option {
	return func(s *Store) {
		s.skipUsageWarmup = true
	}
}

// logger returns the configured logger, or one that discards everything so
// call sites never need a nil check.
func (s *Store) logger() *slog.Logger {
	if s == nil || s.log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.log
}

// projectUsageWarmupState tracks the progress of the background per-project
// retained usage rebuild so readiness probes can report whether quota
// accounting is still warming, and how far along it is.
type projectUsageWarmupState struct {
	mu                 sync.Mutex
	state              model.ProjectUsageWarmupState
	partitionsTotal    int
	partitionsComplete int
	startedAt          time.Time
	duration           time.Duration
	err                error
}

func newProjectUsageWarmupState() *projectUsageWarmupState {
	return &projectUsageWarmupState{state: model.ProjectUsageWarmupPending}
}

func (w *projectUsageWarmupState) begin(partitionsTotal int) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.state = model.ProjectUsageWarmupReconciling
	w.partitionsTotal = partitionsTotal
	w.partitionsComplete = 0
	w.startedAt = time.Now()
	w.duration = 0
	w.err = nil
	w.mu.Unlock()
}

func (w *projectUsageWarmupState) completePartition() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.partitionsComplete++
	w.mu.Unlock()
}

func (w *projectUsageWarmupState) finish() time.Duration {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state = model.ProjectUsageWarmupReady
	w.duration = w.sinceStartLocked()
	return w.duration
}

func (w *projectUsageWarmupState) fail(err error) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.state = model.ProjectUsageWarmupUnavailable
	w.duration = w.sinceStartLocked()
	w.err = err
	w.mu.Unlock()
}

func (w *projectUsageWarmupState) elapsed() time.Duration {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sinceStartLocked()
}

func (w *projectUsageWarmupState) sinceStartLocked() time.Duration {
	if w.startedAt.IsZero() {
		return 0
	}
	return time.Since(w.startedAt)
}

func (w *projectUsageWarmupState) snapshot() model.ProjectUsageWarmup {
	if w == nil {
		return model.ProjectUsageWarmup{State: model.ProjectUsageWarmupPending}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	elapsed := w.duration
	if w.state == model.ProjectUsageWarmupReconciling {
		elapsed = w.sinceStartLocked()
	}
	snapshot := model.ProjectUsageWarmup{
		State:              w.state,
		PartitionsTotal:    w.partitionsTotal,
		PartitionsComplete: w.partitionsComplete,
		ElapsedSeconds:     int64(elapsed.Seconds()),
	}
	if w.err != nil {
		snapshot.Error = w.err.Error()
	}
	return snapshot
}

// ProjectUsageWarmup reports the progress of the background per-project
// retained storage accounting rebuild started at Open. Queries and ingest are
// unaffected by a rebuild in progress; only per-project storage quota
// enforcement waits for it, failing closed until the state is ready.
func (s *Store) ProjectUsageWarmup() model.ProjectUsageWarmup {
	if s == nil {
		return model.ProjectUsageWarmup{State: model.ProjectUsageWarmupUnavailable}
	}
	return s.usageWarmup.snapshot()
}

// WaitForProjectUsageWarmup blocks until the background per-project retained
// usage rebuild started at Open has finished, the store closes, or ctx is done.
// It reports the resulting accounting state; callers that must read exact
// retained byte totals wait on it first.
func (s *Store) WaitForProjectUsageWarmup(ctx context.Context) error {
	if s == nil {
		return ErrProjectUsageUnavailable
	}
	if s.usageWarmupDone != nil {
		select {
		case <-s.usageWarmupDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.projectUsage == nil || s.projectUsage.isUnavailable() {
		return ErrProjectUsageUnavailable
	}
	return nil
}

// totalSeriesCount returns the number of metric series held in the in-memory
// cache after preload.
func (s *Store) totalSeriesCount() int {
	s.seriesMu.RLock()
	defer s.seriesMu.RUnlock()
	return s.totalSeriesCnt
}
