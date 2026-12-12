// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package publish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/tail"
	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

// Default log delivery batching, flush, and backoff bounds. These are
// re-exported by scout/config as the single source of truth.
const (
	// DefaultLogBatchSize is the default maximum number of log records buffered
	// in a batch before calling sdk.Flush and advancing the checkpoint.
	// Smaller batches issue more HTTP requests with a narrower crash-replay
	// duplicate window; larger batches reduce request overhead with a wider
	// duplicate window.
	DefaultLogBatchSize = 100

	// DefaultLogFlushInterval is the default maximum time a partial log batch
	// waits before calling sdk.Flush and advancing the checkpoint.
	DefaultLogFlushInterval = 5 * time.Second

	// DefaultLogFlushTimeout is the default per-attempt timeout for sdk.Flush.
	DefaultLogFlushTimeout = 30 * time.Second

	// DefaultLogBackoffInitial is the default initial retry delay when
	// sdk.Client.Log returns ErrQueueFull or sdk.Client.Flush fails.
	DefaultLogBackoffInitial = 250 * time.Millisecond

	// DefaultLogBackoffMax is the default upper bound on exponential backoff
	// during sustained queue saturation or server outages.
	DefaultLogBackoffMax = 30 * time.Second
)

// LogPublisherState represents the lifecycle and durability state of a
// LogPublisher.
//
// All transitions are serialized by opSem and executed through centralized
// transition helpers:
//
//	queued ──(enqueue backpressure)──► retrying ──(enqueued)──► queued
//	  │                                   ▲  │                     │
//	  │ (batch full / flush / shutdown)   │  │ (recovered &        │ (ctx canceled
//	  ▼                                   │  │  ready to flush)    │  with clean batch)
//	flushing ──(wait timeout or terminal ─┘  ▼                     │
//	  │         delivery failure)         flushing                 │
//	  │ (client.Flush == nil: commit offsets, clear batch)         │
//	  ├──(store == nil or Save == nil)──► queued                   │
//	  └──(Save failed)──► delivered_save_pending ──(Save == nil)───┘
//	                             │       ▲
//	                             │       └──(Save failed: save-only retry,
//	                             │           never re-enqueues delivered batch)
//	                             │ (new record queued)
//	                             ▼
//	                           queued (dirtySave retained until next Save)
//
//	any non-closed state ──(Shutdown finishes)──► closed
//
// Durability invariants:
//   - Offsets are recorded in checkpoint.Store only after LogClient.Flush
//     returns nil, never while queued, flushing, or retrying.
//   - Delivered batches are cleared before checkpoint.Store.Save runs, so a
//     delivered_save_pending retry calls Save without re-enqueuing or
//     re-flushing delivered records.
//   - Ambiguous flush wait errors (caller or flush wait context canceled or
//     deadline exceeded) keep the batch enqueued in the active client without
//     resetting the client or duplicating records.
//   - Terminal delivery failures (non-wait errors returned while the wait
//     context is healthy) mark the client for reset when ResetClient is
//     configured and rewind the re-enqueue cursor to 0 for at-least-once replay.
//   - Partial re-enqueue advances the re-enqueue cursor per accepted record and
//     removes dropped invalid records so retries resume at the first remaining
//     un-enqueued record without duplicating accepted items.
//   - closed is terminal: Handle and Flush return observe.ErrClosed, periodic
//     flushes are no-ops, and Shutdown is idempotent.
type LogPublisherState int32

const (
	// LogPublisherStateQueued indicates the publisher is open with zero or more
	// records enqueued in the active client and no delivery retry pending.
	LogPublisherStateQueued LogPublisherState = iota

	// LogPublisherStateFlushing indicates a LogClient.Flush call is in flight
	// for the buffered batch.
	LogPublisherStateFlushing

	// LogPublisherStateRetrying indicates the publisher is backing off or
	// recovering from enqueue backpressure, a flush timeout, or a terminal
	// delivery failure (client reset and/or batch re-enqueue pending).
	LogPublisherStateRetrying

	// LogPublisherStateDeliveredSavePending indicates the last batch was
	// durably flushed and cleared, its offsets were recorded in memory, and
	// checkpoint.Store.Save must be retried without re-enqueuing records.
	LogPublisherStateDeliveredSavePending

	// LogPublisherStateClosed indicates Shutdown has completed and the
	// publisher no longer accepts records or flushes.
	LogPublisherStateClosed
)

// String returns the canonical snake_case name of s.
func (s LogPublisherState) String() string {
	switch s {
	case LogPublisherStateQueued:
		return "queued"
	case LogPublisherStateFlushing:
		return "flushing"
	case LogPublisherStateRetrying:
		return "retrying"
	case LogPublisherStateDeliveredSavePending:
		return "delivered_save_pending"
	case LogPublisherStateClosed:
		return "closed"
	default:
		return fmt.Sprintf("unknown(%d)", int(s))
	}
}

func isValidLogPublisherTransition(from, to LogPublisherState) bool {
	if from == to {
		return true
	}
	switch from {
	case LogPublisherStateQueued:
		return to == LogPublisherStateFlushing ||
			to == LogPublisherStateRetrying ||
			to == LogPublisherStateClosed
	case LogPublisherStateFlushing:
		return to == LogPublisherStateQueued ||
			to == LogPublisherStateRetrying ||
			to == LogPublisherStateDeliveredSavePending ||
			to == LogPublisherStateClosed
	case LogPublisherStateRetrying:
		return to == LogPublisherStateQueued ||
			to == LogPublisherStateFlushing ||
			to == LogPublisherStateDeliveredSavePending ||
			to == LogPublisherStateClosed
	case LogPublisherStateDeliveredSavePending:
		return to == LogPublisherStateQueued ||
			to == LogPublisherStateRetrying ||
			to == LogPublisherStateClosed
	case LogPublisherStateClosed:
		return false
	default:
		return false
	}
}

type flushFailureKind int

const (
	// flushFailureWait indicates Flush returned because the caller or flush wait
	// context expired while delivery remained ambiguous.
	flushFailureWait flushFailureKind = iota

	// flushFailureTerminal indicates Flush returned a terminal delivery failure
	// while the wait context was healthy (or a non-wait error racing with
	// cancellation).
	flushFailureTerminal
)

// LogClient is the subset of *observe.Client used by LogPublisher to enqueue
// and durably flush log records. *observe.Client satisfies this interface
// directly.
type LogClient interface {
	Log(ctx context.Context, record observe.LogRecord) error
	Flush(ctx context.Context) error
}

// LogDeliveryStats is a point-in-time snapshot of LogPublisher delivery,
// backpressure, and durability counters, exposed for self-observability
// (host.scout.*) and tests.
type LogDeliveryStats struct {
	LogsShipped          int64
	LinesDropped         int64
	FlushFailures        int64
	PauseEvents          int64
	CheckpointSaveErrors int64
	RotatedWhilePaused   int64
	UnflushedOnShutdown  int64
}

// LogPublisherConfig configures a LogPublisher.
type LogPublisherConfig struct {
	// Client is the Observe SDK client used to enqueue and flush logs. Required.
	Client LogClient

	// Store persists file offsets after sdk.Flush succeeds. When nil, records
	// are delivered without persisting checkpoints.
	Store checkpoint.Store

	// BatchSize is the maximum number of records per durability batch.
	// Defaults to DefaultLogBatchSize when zero.
	BatchSize int

	// FlushInterval is the maximum age of a partial batch before Run triggers a
	// flush. Defaults to DefaultLogFlushInterval when zero.
	FlushInterval time.Duration

	// FlushTimeout bounds a single sdk.Flush attempt during normal delivery so
	// an ambiguous network hang triggers retry instead of blocking forever.
	// Defaults to DefaultLogFlushTimeout when zero.
	FlushTimeout time.Duration

	// BackoffInitial is the initial pause duration on ErrQueueFull or flush
	// failure. Defaults to DefaultLogBackoffInitial when zero.
	BackoffInitial time.Duration

	// BackoffMax caps exponential backoff growth. Defaults to
	// DefaultLogBackoffMax when zero.
	BackoffMax time.Duration

	// FingerprintBytes is the prefix size used to detect source file rotation
	// while delivery is paused. Defaults to tail.DefaultFingerprintBytes when
	// zero.
	FingerprintBytes int

	// WarnFunc receives non-fatal operational warnings (dropped invalid records,
	// flush failures, checkpoint save errors, rotation while paused, and
	// unflushed records on shutdown). Defaults to writing to os.Stderr.
	WarnFunc func(string)

	// ResetClient is an optional callback invoked after a terminal Flush
	// delivery failure (while neither the caller context nor the flush wait
	// context has expired) so callers backed by a real *observe.Client can
	// replace a client instance whose retained failure list would otherwise
	// cause all future Flush calls to return the historical error.
	ResetClient func(ctx context.Context) (LogClient, error)

	// Sleep is an optional backoff sleep hook for deterministic tests.
	// Defaults to a context-aware timer sleep when nil.
	Sleep func(ctx context.Context, d time.Duration) error
}

type pendingLogRecord struct {
	tailRecord tail.Record
	sdkRecord  observe.LogRecord
}

// LogPublisher delivers tailed log records through sdk/go with
// checkpoint-after-flush durability and ErrQueueFull backpressure.
//
// An offset is recorded in checkpoint.Store and saved only after LogClient.Flush
// returns nil. On ErrQueueFull, Handle pauses the producing file reader with
// bounded exponential backoff without dropping the record or advancing its
// offset.
type LogPublisher struct {
	client           LogClient
	store            checkpoint.Store
	batchSize        int
	flushInterval    time.Duration
	flushTimeout     time.Duration
	backoffInitial   time.Duration
	backoffMax       time.Duration
	fingerprintBytes int
	warn             func(string)
	resetClient      func(ctx context.Context) (LogClient, error)
	sleep            func(ctx context.Context, d time.Duration) error

	// opSem is a 1-buffered semaphore serializing Handle, Flush, periodic
	// flushes, and Shutdown while allowing waiters to unblock immediately on
	// context cancellation.
	opSem chan struct{}

	// state stores the current LogPublisherState atomically so callers can
	// inspect it without contending for opSem. Only transitionLocked writes it.
	state atomic.Int32

	// Delivery and durability state owned exclusively while holding opSem.
	// Invariants:
	//   - 0 <= reenqueueFrom <= len(batch)
	//   - batch[:reenqueueFrom] are already enqueued in client
	//   - batch[reenqueueFrom:] still need to be enqueued before Flush
	batch            []pendingLogRecord
	reenqueueFrom    int
	clientNeedsReset bool
	flushRetryNeeded bool
	dirtySave        bool
	closed           bool

	logsShipped          atomic.Int64
	linesDropped         atomic.Int64
	flushFailures        atomic.Int64
	pauseEvents          atomic.Int64
	checkpointSaveErrors atomic.Int64
	rotatedWhilePaused   atomic.Int64
	unflushedOnShutdown  atomic.Int64
}

// NewLogPublisher validates cfg fail-closed and constructs a LogPublisher.
func NewLogPublisher(cfg LogPublisherConfig) (*LogPublisher, error) {
	if cfg.Client == nil {
		return nil, errors.New("publish: log client must not be nil")
	}
	if cfg.BatchSize < 0 {
		return nil, fmt.Errorf("publish: batch_size must not be negative, got %d", cfg.BatchSize)
	}
	if cfg.FlushInterval < 0 {
		return nil, fmt.Errorf("publish: flush_interval must not be negative, got %s", cfg.FlushInterval)
	}
	if cfg.FlushTimeout < 0 {
		return nil, fmt.Errorf("publish: flush_timeout must not be negative, got %s", cfg.FlushTimeout)
	}
	if cfg.BackoffInitial < 0 {
		return nil, fmt.Errorf("publish: backoff_initial must not be negative, got %s", cfg.BackoffInitial)
	}
	if cfg.BackoffMax < 0 {
		return nil, fmt.Errorf("publish: backoff_max must not be negative, got %s", cfg.BackoffMax)
	}
	if cfg.FingerprintBytes < 0 {
		return nil, fmt.Errorf("publish: fingerprint_bytes must not be negative, got %d", cfg.FingerprintBytes)
	}

	batchSize := cfg.BatchSize
	if batchSize == 0 {
		batchSize = DefaultLogBatchSize
	}
	flushInterval := cfg.FlushInterval
	if flushInterval == 0 {
		flushInterval = DefaultLogFlushInterval
	}
	flushTimeout := cfg.FlushTimeout
	if flushTimeout == 0 {
		flushTimeout = DefaultLogFlushTimeout
	}
	backoffInitial := cfg.BackoffInitial
	if backoffInitial == 0 {
		backoffInitial = DefaultLogBackoffInitial
	}
	backoffMax := cfg.BackoffMax
	if backoffMax == 0 {
		backoffMax = DefaultLogBackoffMax
	}
	if backoffMax < backoffInitial {
		return nil, fmt.Errorf("publish: backoff_max (%s) must be greater than or equal to backoff_initial (%s)", backoffMax, backoffInitial)
	}
	fingerprintBytes := cfg.FingerprintBytes
	if fingerprintBytes == 0 {
		fingerprintBytes = tail.DefaultFingerprintBytes
	}

	warnFn := cfg.WarnFunc
	if warnFn == nil {
		warnFn = func(message string) {
			_, _ = fmt.Fprintf(os.Stderr, "warning: publish: %s\n", message)
		}
	}
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}

	return &LogPublisher{
		client:           cfg.Client,
		store:            cfg.Store,
		batchSize:        batchSize,
		flushInterval:    flushInterval,
		flushTimeout:     flushTimeout,
		backoffInitial:   backoffInitial,
		backoffMax:       backoffMax,
		fingerprintBytes: fingerprintBytes,
		warn:             warnFn,
		resetClient:      cfg.ResetClient,
		sleep:            sleepFn,
		opSem:            make(chan struct{}, 1),
		batch:            make([]pendingLogRecord, 0, batchSize),
	}, nil
}

// State returns the current lifecycle and durability state of the publisher.
func (p *LogPublisher) State() LogPublisherState {
	return LogPublisherState(p.state.Load())
}

// Handle implements tail.Handler. It enqueues record into the Observe SDK
// client, pausing with bounded exponential backoff on ErrQueueFull, and flushes
// and checkpoints once the configured BatchSize is reached.
func (p *LogPublisher) Handle(ctx context.Context, record tail.Record) error {
	if err := p.acquire(ctx); err != nil {
		return err
	}
	defer p.release()

	if p.closed {
		return observe.ErrClosed
	}

	if err := p.prepareBatchLocked(ctx); err != nil {
		return err
	}

	sdkRecord := toSDKLogRecord(record)
	accepted, err := p.enqueueWithBackoffLocked(ctx, record, sdkRecord)
	if err != nil {
		return err
	}
	if !accepted {
		// Record failed SDK validation and was dropped and counted.
		return nil
	}

	p.appendEnqueuedRecordLocked(record, sdkRecord)

	if len(p.batch) >= p.batchSize {
		return p.flushBatchWithRetryLocked(ctx)
	}
	return nil
}

// Run periodically flushes partial batches every FlushInterval and retries any
// pending checkpoint saves until ctx is canceled.
func (p *LogPublisher) Run(ctx context.Context) {
	ticker := time.NewTicker(p.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.flushPeriodic(ctx)
		}
	}
}

func (p *LogPublisher) flushPeriodic(ctx context.Context) {
	if err := p.acquire(ctx); err != nil {
		return
	}
	defer p.release()

	if p.closed {
		return
	}
	if len(p.batch) > 0 {
		_ = p.flushBatchWithRetryLocked(ctx)
		return
	}
	if p.dirtySave {
		p.retryCheckpointSaveLocked()
	}
}

// Flush performs a single flush attempt for any buffered records and
// checkpoints them only if LogClient.Flush returns nil. When no records are
// buffered and a prior checkpoint save failed, Flush performs a save-only retry
// without re-enqueuing delivered records.
func (p *LogPublisher) Flush(ctx context.Context) error {
	if err := p.acquire(ctx); err != nil {
		return err
	}
	defer p.release()

	if p.closed {
		return observe.ErrClosed
	}

	if len(p.batch) == 0 {
		if p.dirtySave {
			p.retryCheckpointSaveLocked()
		}
		return nil
	}

	if err := p.prepareBatchLocked(ctx); err != nil {
		return err
	}
	if len(p.batch) == 0 {
		return nil
	}

	waitCtxErr, err := p.attemptFlushLocked(ctx)
	if err != nil {
		p.flushFailures.Add(1)
		kind := classifyFlushFailure(ctx.Err(), waitCtxErr, err)
		p.recordFlushFailureLocked(kind)
		if kind == flushFailureTerminal && ctx.Err() == nil {
			_ = p.tryResetClientLocked(ctx)
		}
		return err
	}

	p.commitFlushedBatchLocked()
	return nil
}

// Shutdown stops accepting new records, flushes any buffered batch within ctx's
// deadline, checkpoints only what flushed, and logs an explicit count of any
// records left unflushed. Shutdown is idempotent and will not double-flush.
func (p *LogPublisher) Shutdown(ctx context.Context) error {
	if err := p.acquire(ctx); err != nil {
		return err
	}
	defer p.release()

	if p.closed {
		return nil
	}
	defer p.finishShutdownLocked()

	if len(p.batch) == 0 {
		if p.dirtySave {
			p.trySaveCheckpointsLocked()
		}
		return nil
	}

	if err := p.prepareBatchLocked(ctx); err != nil {
		p.recordShutdownUnflushedLocked(err)
		return err
	}
	if len(p.batch) == 0 {
		return nil
	}

	if _, err := p.attemptFlushLocked(ctx); err != nil {
		p.flushFailures.Add(1)
		p.recordShutdownUnflushedLocked(err)
		return err
	}

	p.commitFlushedBatchLocked()
	return nil
}

// Stats returns a point-in-time snapshot of all LogPublisher delivery counters.
func (p *LogPublisher) Stats() LogDeliveryStats {
	return LogDeliveryStats{
		LogsShipped:          p.logsShipped.Load(),
		LinesDropped:         p.linesDropped.Load(),
		FlushFailures:        p.flushFailures.Load(),
		PauseEvents:          p.pauseEvents.Load(),
		CheckpointSaveErrors: p.checkpointSaveErrors.Load(),
		RotatedWhilePaused:   p.rotatedWhilePaused.Load(),
		UnflushedOnShutdown:  p.unflushedOnShutdown.Load(),
	}
}

func (p *LogPublisher) acquire(ctx context.Context) error {
	select {
	case p.opSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *LogPublisher) release() {
	<-p.opSem
}

func (p *LogPublisher) stateLocked() LogPublisherState {
	return LogPublisherState(p.state.Load())
}

func (p *LogPublisher) needsReenqueueLocked() bool {
	return len(p.batch) > 0 && p.reenqueueFrom < len(p.batch)
}

func (p *LogPublisher) hasPendingRetryLocked() bool {
	return p.clientNeedsReset || p.needsReenqueueLocked() || p.flushRetryNeeded
}

func (p *LogPublisher) restingStateLocked() LogPublisherState {
	if p.closed {
		return LogPublisherStateClosed
	}
	if p.hasPendingRetryLocked() {
		return LogPublisherStateRetrying
	}
	if len(p.batch) == 0 && p.dirtySave {
		return LogPublisherStateDeliveredSavePending
	}
	return LogPublisherStateQueued
}

func (p *LogPublisher) transitionLocked(next LogPublisherState) {
	current := p.stateLocked()
	if current == next {
		return
	}
	if !isValidLogPublisherTransition(current, next) {
		panic(fmt.Sprintf("publish: invalid log publisher state transition: %s -> %s", current, next))
	}
	p.state.Store(int32(next))
}

func (p *LogPublisher) clearRetryFlagsLocked() {
	p.reenqueueFrom = len(p.batch)
	p.clientNeedsReset = false
	p.flushRetryNeeded = false
}

func (p *LogPublisher) appendEnqueuedRecordLocked(record tail.Record, sdkRecord observe.LogRecord) {
	p.batch = append(p.batch, pendingLogRecord{
		tailRecord: record,
		sdkRecord:  sdkRecord,
	})
	p.reenqueueFrom = len(p.batch)
	p.transitionLocked(p.restingStateLocked())
}

func (p *LogPublisher) attemptFlushLocked(waitCtx context.Context) (waitCtxErr, err error) {
	p.transitionLocked(LogPublisherStateFlushing)
	err = p.client.Flush(waitCtx)
	waitCtxErr = waitCtx.Err()
	return waitCtxErr, err
}

func (p *LogPublisher) recordFlushFailureLocked(kind flushFailureKind) {
	p.flushRetryNeeded = true
	if kind == flushFailureTerminal {
		p.reenqueueFrom = 0
		if p.resetClient != nil {
			p.clientNeedsReset = true
		}
	}
	p.transitionLocked(LogPublisherStateRetrying)
}

func (p *LogPublisher) prepareBatchLocked(ctx context.Context) error {
	if p.clientNeedsReset {
		if err := p.tryResetClientLocked(ctx); err != nil {
			return err
		}
	}
	if p.needsReenqueueLocked() {
		if err := p.reenqueueBatchLocked(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (p *LogPublisher) retryCheckpointSaveLocked() {
	p.trySaveCheckpointsLocked()
	p.transitionLocked(p.restingStateLocked())
}

func (p *LogPublisher) recordShutdownUnflushedLocked(err error) {
	unflushed := len(p.batch)
	p.unflushedOnShutdown.Add(int64(unflushed))
	p.warn(fmt.Sprintf("shutdown: %d log record(s) left unflushed and uncheckpointed (will replay on next start): %v", unflushed, err))
	if p.dirtySave {
		p.trySaveCheckpointsLocked()
	}
}

func (p *LogPublisher) finishShutdownLocked() {
	p.closed = true
	p.transitionLocked(LogPublisherStateClosed)
}

func (p *LogPublisher) enqueueWithBackoffLocked(
	ctx context.Context,
	record tail.Record,
	sdkRecord observe.LogRecord,
) (accepted bool, err error) {
	backoff := p.backoffInitial
	var monitor *pauseRotationMonitor

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			p.transitionLocked(p.restingStateLocked())
			return false, ctxErr
		}

		err := p.client.Log(ctx, sdkRecord)
		if err == nil {
			return true, nil
		}

		if errors.Is(err, observe.ErrInvalidTelemetry) {
			p.linesDropped.Add(1)
			p.warn(fmt.Sprintf("source %q dropped invalid log record at offset %d: %v", record.Source, record.Offset, err))
			p.transitionLocked(p.restingStateLocked())
			return false, nil
		}

		if errors.Is(err, observe.ErrClosed) {
			p.transitionLocked(p.restingStateLocked())
			return false, observe.ErrClosed
		}

		p.transitionLocked(LogPublisherStateRetrying)
		if monitor == nil {
			monitor = p.newPauseRotationMonitor(&record)
		}
		p.pauseEvents.Add(1)
		if !errors.Is(err, observe.ErrQueueFull) {
			p.warn(fmt.Sprintf("source %q enqueue failed (retrying in %s): %v", record.Source, backoff, err))
		}

		if sleepErr := p.sleep(ctx, backoff); sleepErr != nil {
			p.transitionLocked(p.restingStateLocked())
			return false, sleepErr
		}

		monitor.check(p)

		backoff = nextBackoff(backoff, p.backoffMax)
	}
}

func (p *LogPublisher) reenqueueBatchLocked(ctx context.Context) error {
	for p.reenqueueFrom < len(p.batch) {
		item := p.batch[p.reenqueueFrom]
		accepted, err := p.enqueueWithBackoffLocked(ctx, item.tailRecord, item.sdkRecord)
		if err != nil {
			// Leave p.reenqueueFrom at the first record not yet enqueued into
			// the active client so later retries resume from here without
			// re-enqueuing already accepted records or losing unflushed items.
			return err
		}
		if accepted {
			p.reenqueueFrom++
			continue
		}
		// Record failed SDK validation and was dropped; compact it out of the
		// pending batch so retries do not double-drop it and Shutdown counts
		// only valid unflushed records.
		copy(p.batch[p.reenqueueFrom:], p.batch[p.reenqueueFrom+1:])
		p.batch[len(p.batch)-1] = pendingLogRecord{}
		p.batch = p.batch[:len(p.batch)-1]
	}

	if len(p.batch) == 0 {
		p.clearRetryFlagsLocked()
		if p.dirtySave {
			p.trySaveCheckpointsLocked()
		}
		p.transitionLocked(p.restingStateLocked())
	}
	return nil
}

func (p *LogPublisher) flushBatchWithRetryLocked(ctx context.Context) error {
	if len(p.batch) == 0 {
		if p.dirtySave {
			p.retryCheckpointSaveLocked()
		}
		return nil
	}

	backoff := p.backoffInitial
	var monitor *pauseRotationMonitor

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if p.clientNeedsReset {
			if resetErr := p.tryResetClientLocked(ctx); resetErr != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				if monitor == nil {
					monitor = p.newPauseRotationMonitor(nil)
				}
				if sleepErr := p.sleep(ctx, backoff); sleepErr != nil {
					return sleepErr
				}
				monitor.check(p)
				backoff = nextBackoff(backoff, p.backoffMax)
				continue
			}
		}

		if p.needsReenqueueLocked() {
			if err := p.reenqueueBatchLocked(ctx); err != nil {
				return err
			}
			if len(p.batch) == 0 {
				return nil
			}
		}

		flushCtx, cancel := context.WithTimeout(ctx, p.flushTimeout)
		flushCtxErr, err := p.attemptFlushLocked(flushCtx)
		cancel()

		if err == nil {
			p.commitFlushedBatchLocked()
			return nil
		}

		callerErr := ctx.Err()
		kind := classifyFlushFailure(callerErr, flushCtxErr, err)
		p.recordFlushFailureLocked(kind)

		// If the caller's context was canceled (e.g. SIGTERM), exit immediately
		// without advancing any checkpoint so Shutdown can handle the remaining
		// batch within the shutdown budget.
		if callerErr != nil {
			return callerErr
		}

		p.flushFailures.Add(1)
		if kind == flushFailureWait {
			p.warn(fmt.Sprintf("log flush timed out for batch of %d record(s) (checkpoint not advanced; retrying in %s): %v", len(p.batch), backoff, err))
		} else {
			p.warn(fmt.Sprintf("log flush failed for batch of %d record(s) (checkpoint not advanced; retrying in %s): %v", len(p.batch), backoff, err))
			if resetErr := p.tryResetClientLocked(ctx); resetErr != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if monitor == nil {
			monitor = p.newPauseRotationMonitor(nil)
		}

		if sleepErr := p.sleep(ctx, backoff); sleepErr != nil {
			return sleepErr
		}

		monitor.check(p)

		backoff = nextBackoff(backoff, p.backoffMax)
	}
}

func (p *LogPublisher) tryResetClientLocked(ctx context.Context) error {
	if !p.clientNeedsReset || p.resetClient == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	newClient, resetErr := p.resetClient(ctx)
	if resetErr != nil {
		p.warn(fmt.Sprintf("failed to reset log client after flush failure: %v", resetErr))
		return resetErr
	}
	if newClient != nil {
		p.client = newClient
	}
	p.clientNeedsReset = false
	p.reenqueueFrom = 0
	return nil
}

func classifyFlushFailure(callerErr, waitCtxErr, err error) flushFailureKind {
	if isContextWaitError(callerErr, err) || isContextWaitError(waitCtxErr, err) {
		return flushFailureWait
	}
	return flushFailureTerminal
}

// isContextWaitError reports whether err reflects waitCtx cancellation or
// deadline expiry rather than a terminal delivery failure returned while
// waitCtx was still healthy. waitCtxErr must be read before calling cancel.
func isContextWaitError(waitCtxErr, err error) bool {
	return waitCtxErr != nil && errors.Is(err, waitCtxErr)
}

func (p *LogPublisher) commitFlushedBatchLocked() {
	count := int64(len(p.batch))
	p.logsShipped.Add(count)

	if p.store != nil {
		verifiedStore, hasVerified := p.store.(interface {
			RecordWithAnchor(id checkpoint.Identity, offset int64, anchorHash string)
		})
		for _, item := range p.batch {
			if hasVerified && item.tailRecord.AnchorHash != "" {
				verifiedStore.RecordWithAnchor(item.tailRecord.Identity, item.tailRecord.Offset, item.tailRecord.AnchorHash)
			} else {
				p.store.Record(item.tailRecord.Identity, item.tailRecord.Offset)
			}
		}
	}

	clear(p.batch)
	p.batch = p.batch[:0]
	p.clearRetryFlagsLocked()

	if p.store != nil {
		p.trySaveCheckpointsLocked()
	}
	p.transitionLocked(p.restingStateLocked())
}

func (p *LogPublisher) trySaveCheckpointsLocked() {
	if p.store == nil {
		return
	}
	if err := p.store.Save(); err != nil {
		p.checkpointSaveErrors.Add(1)
		p.dirtySave = true
		p.warn(fmt.Sprintf("checkpoint save failed after successful flush (delivery continues; will retry): %v", err))
		return
	}
	p.dirtySave = false
}

type pauseFileKey struct {
	path        string
	fingerprint string
}

type pauseCandidate struct {
	record tail.Record
	warned bool
}

// pauseRotationMonitor tracks every distinct file represented by the paused
// batch (plus any record currently awaiting enqueue) so rotation or truncation
// of any paused file sharing the publisher is counted and warned.
type pauseRotationMonitor struct {
	candidates []pauseCandidate
}

func (p *LogPublisher) newPauseRotationMonitor(extra *tail.Record) *pauseRotationMonitor {
	byKey := make(map[pauseFileKey]int, len(p.batch)+1)
	candidates := make([]pauseCandidate, 0, len(p.batch)+1)

	addRecord := func(rec tail.Record) {
		trimmedPath := strings.TrimSpace(rec.Path)
		if trimmedPath == "" || rec.Identity.Fingerprint == "" {
			return
		}
		key := pauseFileKey{path: trimmedPath, fingerprint: rec.Identity.Fingerprint}
		if idx, exists := byKey[key]; exists {
			if rec.Offset > candidates[idx].record.Offset {
				candidates[idx].record = rec
			}
			return
		}
		if !p.sourceMatchesOnDisk(rec) {
			return
		}
		byKey[key] = len(candidates)
		candidates = append(candidates, pauseCandidate{record: rec})
	}

	for _, item := range p.batch {
		addRecord(item.tailRecord)
	}
	if extra != nil {
		addRecord(*extra)
	}

	return &pauseRotationMonitor{candidates: candidates}
}

func (m *pauseRotationMonitor) check(p *LogPublisher) {
	for i := range m.candidates {
		if m.candidates[i].warned {
			continue
		}
		rec := m.candidates[i].record
		if p.sourceRotatedAway(rec) {
			m.candidates[i].warned = true
			p.rotatedWhilePaused.Add(1)
			p.warn(fmt.Sprintf("source %q file %q rotated or truncated while delivery was paused; rotated-away remainder may be lost", rec.Source, rec.Path))
		}
	}
}

func (p *LogPublisher) sourceMatchesOnDisk(record tail.Record) bool {
	if strings.TrimSpace(record.Path) == "" || record.Identity.Fingerprint == "" || p.fingerprintBytes <= 0 {
		return false
	}
	id, ok, err := checkpoint.Identify(record.Path, p.fingerprintBytes)
	return err == nil && ok && id.Fingerprint == record.Identity.Fingerprint
}

func (p *LogPublisher) sourceRotatedAway(record tail.Record) bool {
	if strings.TrimSpace(record.Path) == "" || record.Identity.Fingerprint == "" || p.fingerprintBytes <= 0 {
		return false
	}
	id, ok, err := checkpoint.Identify(record.Path, p.fingerprintBytes)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if !ok {
		return true
	}
	return id.Fingerprint != record.Identity.Fingerprint || id.Truncated(record.Offset)
}

func toSDKLogRecord(record tail.Record) observe.LogRecord {
	var attrs observe.Attributes
	source := strings.TrimSpace(record.Source)
	service := strings.TrimSpace(record.Service)
	if source != "" || service != "" {
		attrs = make(observe.Attributes, 2)
		if source != "" {
			attrs["source"] = source
		}
		if service != "" {
			attrs["service"] = service
		}
	}

	return observe.LogRecord{
		Timestamp:  record.Timestamp,
		Level:      mapLogSeverity(record.Severity),
		Body:       record.Body,
		Attributes: attrs,
	}
}

func mapLogSeverity(severity string) observe.LogLevel {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "trace":
		return observe.LogTrace
	case "debug":
		return observe.LogDebug
	case "info":
		return observe.LogInfo
	case "warn":
		return observe.LogWarn
	case "error":
		return observe.LogError
	case "fatal":
		return observe.LogFatal
	default:
		return observe.LogLevel(strings.TrimSpace(severity))
	}
}

func nextBackoff(current, limit time.Duration) time.Duration {
	if current >= limit {
		return limit
	}
	doubled := current * 2
	if doubled <= 0 || doubled > limit {
		return limit
	}
	return doubled
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
