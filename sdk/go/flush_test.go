// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlushWithResultEmptyAndInvalidRanges(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	assert.Zero(t, client.Sequence())

	// Empty flush before any record has been accepted.
	result, err := client.FlushWithResult(context.Background(), FlushOptions{})
	require.NoError(t, err)
	assert.Equal(t, FlushResult{AfterSequence: 0, Watermark: 0}, result)
	assert.Zero(t, result.Total())

	// Invalid range when no records have been accepted yet.
	_, err = client.FlushWithResult(context.Background(), FlushOptions{AfterSequence: 1})
	require.ErrorIs(t, err, ErrInvalidFlushRange)

	_, err = client.FlushWithResult(context.Background(), FlushOptions{Watermark: 1})
	require.ErrorIs(t, err, ErrInvalidFlushRange)

	// Nil context is normalized safely.
	var nilCtx context.Context
	result, err = client.FlushWithResult(nilCtx, FlushOptions{})
	require.NoError(t, err)
	assert.Equal(t, FlushResult{}, result)

	// Enqueue 3 records and verify range bounds validation.
	for index := range 3 {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("record-%d", index),
		}))
	}
	assert.Equal(t, uint64(3), client.Sequence())

	_, err = client.FlushWithResult(context.Background(), FlushOptions{AfterSequence: 4})
	require.ErrorIs(t, err, ErrInvalidFlushRange)

	_, err = client.FlushWithResult(context.Background(), FlushOptions{Watermark: 4})
	require.ErrorIs(t, err, ErrInvalidFlushRange)

	_, err = client.FlushWithResult(context.Background(), FlushOptions{AfterSequence: 3, Watermark: 2})
	require.ErrorIs(t, err, ErrInvalidFlushRange)

	// Explicit empty range (2, 2] succeeds immediately without waking or failing.
	result, err = client.FlushWithResult(context.Background(), FlushOptions{AfterSequence: 2, Watermark: 2})
	require.NoError(t, err)
	assert.Equal(t, FlushResult{AfterSequence: 2, Watermark: 2}, result)
	assert.Zero(t, result.Total())

	// Full flush delivers all 3 records.
	result, err = client.FlushWithResult(context.Background(), FlushOptions{})
	require.NoError(t, err)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     3,
		Delivered:     3,
		Failed:        0,
		Pending:       0,
	}, result)
	assert.Equal(t, uint64(3), result.Total())

	// Subsequent flush with AfterSequence == Watermark is empty and keeps cursor.
	result, err = client.FlushWithResult(context.Background(), FlushOptions{AfterSequence: result.Watermark})
	require.NoError(t, err)
	assert.Equal(t, FlushResult{AfterSequence: 3, Watermark: 3}, result)
}

func TestFlushWithResultDistinguishesHTTPTimeoutFromCallerTimeoutAndRecovers(t *testing.T) {
	t.Parallel()

	// Reproduces the issue #385 scenario: the first HTTP attempt exceeds
	// RequestTimeout while the caller's flush context remains healthy, and
	// subsequent requests succeed on the same Client.
	var delayFirst atomic.Bool
	delayFirst.Store(true)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, r *http.Request, _ int) {
		if delayFirst.Swap(false) {
			select {
			case <-time.After(120 * time.Millisecond):
			case <-r.Context().Done():
			case <-done:
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 1
		config.MaxAttempts = 1
		config.RequestTimeout = 25 * time.Millisecond
		config.FlushInterval = time.Hour
	})

	cursor := client.Sequence()
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "attempt-1"}))

	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	firstResult, firstErr := client.FlushWithResult(flushCtx, FlushOptions{AfterSequence: cursor})
	require.Error(t, firstErr)
	assert.ErrorIs(t, firstErr, ErrDeliveryFailed)
	assert.NotErrorIs(t, firstErr, ErrFlushIncomplete)
	assert.NotErrorIs(t, firstErr, ErrFailureHistoryTruncated)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     1,
		Delivered:     0,
		Failed:        1,
		Pending:       0,
	}, firstResult)

	// Empty flush after the failed watermark does not get poisoned.
	emptyResult, emptyErr := client.FlushWithResult(flushCtx, FlushOptions{AfterSequence: firstResult.Watermark})
	require.NoError(t, emptyErr)
	assert.Equal(t, FlushResult{AfterSequence: 1, Watermark: 1}, emptyResult)

	// Re-enqueue on the same Client and verify recovery with AfterSequence.
	cursor = firstResult.Watermark
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "attempt-2"}))
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "attempt-3"}))

	secondResult, secondErr := client.FlushWithResult(flushCtx, FlushOptions{AfterSequence: cursor})
	require.NoError(t, secondErr)
	assert.Equal(t, FlushResult{
		AfterSequence: 1,
		Watermark:     3,
		Delivered:     2,
		Failed:        0,
		Pending:       0,
	}, secondResult)

	// Legacy Flush preserves historical failure reporting for backward compatibility.
	legacyErr := client.Flush(flushCtx)
	require.Error(t, legacyErr)
}

func TestFlushWithResultRedactsProjectKey(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		http.Error(w, "rejected key "+testProjectKey, http.StatusBadRequest)
	}

	client := newTestClient(t, rec, nil)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogError, Body: "secret"}))

	result, err := client.FlushWithResult(context.Background(), FlushOptions{})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDeliveryFailed)
	assert.NotContains(t, err.Error(), testProjectKey)
	assert.Equal(t, uint64(1), result.Failed)
	assert.Zero(t, result.Delivered)
	assert.Zero(t, result.Pending)
}

func TestFlushWithResultCancellationFollowedBySuccess(t *testing.T) {
	t.Parallel()

	arrived := make(chan int, 8)
	release := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		arrived <- attempt
		select {
		case <-release:
		case <-done:
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 2
		config.FlushInterval = time.Hour
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "rec-1"}))
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "rec-2"}))
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first batch to reach server")
	}

	// Cancel while the batch is in flight; no records are discarded.
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()

	interruptedResult, interruptedErr := client.FlushWithResult(cancelCtx, FlushOptions{})
	require.Error(t, interruptedErr)
	assert.ErrorIs(t, interruptedErr, ErrFlushIncomplete)
	assert.ErrorIs(t, interruptedErr, context.Canceled)
	assert.NotErrorIs(t, interruptedErr, ErrDeliveryFailed)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     2,
		Delivered:     0,
		Failed:        0,
		Pending:       2,
	}, interruptedResult)

	// Already-canceled context also returns immediately with Pending > 0.
	immediateResult, immediateErr := client.FlushWithResult(cancelCtx, FlushOptions{
		AfterSequence: interruptedResult.AfterSequence,
		Watermark:     interruptedResult.Watermark,
	})
	require.Error(t, immediateErr)
	assert.ErrorIs(t, immediateErr, ErrFlushIncomplete)
	assert.ErrorIs(t, immediateErr, context.Canceled)
	assert.Equal(t, uint64(2), immediateResult.Pending)

	// Enqueue another record while resuming the original watermark so we verify
	// fixing Watermark scopes strictly to (0, 2].
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "rec-3"}))

	close(release)

	resumedCtx, resumedCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer resumedCancel()
	resumedResult, resumedErr := client.FlushWithResult(resumedCtx, FlushOptions{
		AfterSequence: interruptedResult.AfterSequence,
		Watermark:     interruptedResult.Watermark,
	})
	require.NoError(t, resumedErr)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     2,
		Delivered:     2,
		Failed:        0,
		Pending:       0,
	}, resumedResult)

	// Even with an already-canceled context, a range that is already terminal
	// returns its completed outcome without ErrFlushIncomplete.
	alreadyDoneResult, alreadyDoneErr := client.FlushWithResult(cancelCtx, FlushOptions{
		AfterSequence: 0,
		Watermark:     2,
	})
	require.NoError(t, alreadyDoneErr)
	assert.Equal(t, resumedResult, alreadyDoneResult)

	// Flush the remaining third record cleanly.
	tailResult, tailErr := client.FlushWithResult(resumedCtx, FlushOptions{AfterSequence: 2})
	require.NoError(t, tailErr)
	assert.Equal(t, FlushResult{
		AfterSequence: 2,
		Watermark:     3,
		Delivered:     1,
		Failed:        0,
		Pending:       0,
	}, tailResult)
}

func TestFlushWithResultPartialFailureBeforeCancellation(t *testing.T) {
	t.Parallel()

	secondArrived := make(chan struct{}, 1)
	releaseSecond := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			http.Error(w, "permanent bad request", http.StatusBadRequest)
			return
		}
		select {
		case secondArrived <- struct{}{}:
		default:
		}
		select {
		case <-releaseSecond:
		case <-done:
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 2
		config.FlushInterval = time.Hour
	})

	// Enqueue 4 records -> two batches of 2. Batch 1 fails permanently, batch 2 blocks.
	for index := range 4 {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("rec-%d", index),
		}))
	}

	select {
	case <-secondArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for second batch to reach server")
	}

	timeoutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	partialResult, partialErr := client.FlushWithResult(timeoutCtx, FlushOptions{})
	require.Error(t, partialErr)
	assert.ErrorIs(t, partialErr, ErrFlushIncomplete)
	assert.ErrorIs(t, partialErr, context.DeadlineExceeded)
	assert.ErrorIs(t, partialErr, ErrDeliveryFailed)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     4,
		Delivered:     0,
		Failed:        2,
		Pending:       2,
	}, partialResult)

	close(releaseSecond)

	// Wait for the second half only: (2, 4] succeeds cleanly despite batch 1's failure.
	finalCtx, finalCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finalCancel()
	secondHalfResult, secondHalfErr := client.FlushWithResult(finalCtx, FlushOptions{AfterSequence: 2})
	require.NoError(t, secondHalfErr)
	assert.Equal(t, FlushResult{
		AfterSequence: 2,
		Watermark:     4,
		Delivered:     2,
		Failed:        0,
		Pending:       0,
	}, secondHalfResult)

	// Re-checking the full range (0, 4] shows 2 delivered, 2 failed, 0 pending.
	fullResult, fullErr := client.FlushWithResult(finalCtx, FlushOptions{Watermark: 4})
	require.Error(t, fullErr)
	assert.ErrorIs(t, fullErr, ErrDeliveryFailed)
	assert.NotErrorIs(t, fullErr, ErrFlushIncomplete)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     4,
		Delivered:     2,
		Failed:        2,
		Pending:       0,
	}, fullResult)
}

func TestFlushWithResultPartialDeliveryBeforeCancellation(t *testing.T) {
	t.Parallel()

	secondArrived := make(chan struct{}, 1)
	releaseSecond := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			w.WriteHeader(http.StatusOK)
			return
		}
		select {
		case secondArrived <- struct{}{}:
		default:
		}
		select {
		case <-releaseSecond:
		case <-done:
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 2
		config.FlushInterval = time.Hour
	})

	for index := range 4 {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("ok-%d", index),
		}))
	}

	select {
	case <-secondArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for second batch")
	}

	timeoutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	partialResult, partialErr := client.FlushWithResult(timeoutCtx, FlushOptions{})
	require.Error(t, partialErr)
	assert.ErrorIs(t, partialErr, ErrFlushIncomplete)
	assert.ErrorIs(t, partialErr, context.DeadlineExceeded)
	assert.NotErrorIs(t, partialErr, ErrDeliveryFailed)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     4,
		Delivered:     2,
		Failed:        0,
		Pending:       2,
	}, partialResult)

	close(releaseSecond)

	finalCtx, finalCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finalCancel()
	finalResult, finalErr := client.FlushWithResult(finalCtx, FlushOptions{
		AfterSequence: partialResult.AfterSequence,
		Watermark:     partialResult.Watermark,
	})
	require.NoError(t, finalErr)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     4,
		Delivered:     4,
		Failed:        0,
		Pending:       0,
	}, finalResult)
}

func TestFlushWithResultTruncatedHistoryWhilePending(t *testing.T) {
	t.Parallel()

	const failedCount = retainedFailures + 5

	holdNext := atomic.Bool{}
	blocked := make(chan struct{}, 1)
	release := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		if holdNext.Load() {
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-done:
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "rejected", http.StatusBadRequest)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 1
		config.QueueSize = 1024
		config.FlushInterval = time.Hour
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for index := range failedCount {
		require.NoError(t, client.Log(ctx, LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("fail-%d", index),
		}))
	}
	_, err := client.FlushWithResult(ctx, FlushOptions{})
	require.ErrorIs(t, err, ErrFailureHistoryTruncated)

	// Block the next record so a full-range flush sees both evicted history and
	// a pending tail when ctx expires.
	holdNext.Store(true)
	require.NoError(t, client.Log(ctx, LogRecord{Level: LogInfo, Body: "pending-tail"}))
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pending tail batch")
	}

	shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer shortCancel()
	result, waitErr := client.FlushWithResult(shortCtx, FlushOptions{})
	require.Error(t, waitErr)
	assert.ErrorIs(t, waitErr, ErrFlushIncomplete)
	assert.ErrorIs(t, waitErr, context.DeadlineExceeded)
	assert.ErrorIs(t, waitErr, ErrDeliveryFailed)
	assert.ErrorIs(t, waitErr, ErrFailureHistoryTruncated)
	assert.True(t, result.HistoryTruncated)
	assert.Equal(t, uint64(0), result.Delivered)
	assert.Equal(t, uint64(failedCount), result.Failed)
	assert.Equal(t, uint64(1), result.Pending)

	close(release)
	finalResult, finalErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: failedCount})
	require.NoError(t, finalErr)
	assert.Equal(t, FlushResult{
		AfterSequence: failedCount,
		Watermark:     failedCount + 1,
		Delivered:     1,
		Failed:        0,
		Pending:       0,
	}, finalResult)

	// Dense evicted window sliced by a non-zero AfterSequence still reports
	// exact counts because every sequence in [evictedLow, evictedHigh] failed.
	slicedResult, slicedErr := client.FlushWithResult(ctx, FlushOptions{
		AfterSequence: 3,
		Watermark:     failedCount,
	})
	require.Error(t, slicedErr)
	assert.ErrorIs(t, slicedErr, ErrDeliveryFailed)
	assert.ErrorIs(t, slicedErr, ErrFailureHistoryTruncated)
	assert.True(t, slicedResult.HistoryTruncated)
	assert.Equal(t, FlushResult{
		AfterSequence:    3,
		Watermark:        failedCount,
		Delivered:        0,
		Failed:           failedCount - 3,
		Pending:          0,
		HistoryTruncated: true,
	}, slicedResult)
}

func TestFlushWithResultNonZeroAfterSequenceEnclosingEvictedWindow(t *testing.T) {
	t.Parallel()

	const (
		leadingDelivered = 3
		failedAfterLead  = retainedFailures + 1
	)

	holdNext := atomic.Bool{}
	blocked := make(chan struct{}, 1)
	release := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if holdNext.Load() {
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-done:
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		if attempt <= leadingDelivered {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "rejected", http.StatusBadRequest)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 1
		config.QueueSize = 1024
		config.FlushInterval = time.Hour
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Deliver sequences 1..leadingDelivered, then permanently fail
	// retainedFailures+1 single-record batches so sequence leadingDelivered+1
	// is evicted (evictedFailureLowest == leadingDelivered+1).
	for index := range leadingDelivered + failedAfterLead {
		require.NoError(t, client.Log(ctx, LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("seq-%d", index+1),
		}))
	}
	_, err := client.FlushWithResult(ctx, FlushOptions{})
	require.ErrorIs(t, err, ErrFailureHistoryTruncated)

	// Block the next record so a non-zero AfterSequence flush covering
	// (leadingDelivered, leadingDelivered+failedAfterLead+1] encloses the
	// evicted window while the final record remains pending.
	holdNext.Store(true)
	require.NoError(t, client.Log(ctx, LogRecord{Level: LogInfo, Body: "pending-tail"}))
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pending tail batch")
	}

	shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer shortCancel()
	result, waitErr := client.FlushWithResult(shortCtx, FlushOptions{
		AfterSequence: leadingDelivered,
	})
	require.Error(t, waitErr)
	assert.ErrorIs(t, waitErr, ErrFlushIncomplete)
	assert.ErrorIs(t, waitErr, context.DeadlineExceeded)
	assert.ErrorIs(t, waitErr, ErrDeliveryFailed)
	assert.ErrorIs(t, waitErr, ErrFailureHistoryTruncated)
	assert.Equal(t, FlushResult{
		AfterSequence:    leadingDelivered,
		Watermark:        leadingDelivered + failedAfterLead + 1,
		Delivered:        0,
		Failed:           failedAfterLead,
		Pending:          1,
		HistoryTruncated: true,
	}, result)
	assert.Equal(t, result.Total(), result.Delivered+result.Failed+result.Pending)

	// A prefix strictly before evictedFailureLowest is unaffected by eviction.
	prefixResult, prefixErr := client.FlushWithResult(ctx, FlushOptions{
		AfterSequence: 0,
		Watermark:     leadingDelivered,
	})
	require.NoError(t, prefixErr)
	assert.Equal(t, FlushResult{
		AfterSequence:    0,
		Watermark:        leadingDelivered,
		Delivered:        leadingDelivered,
		Failed:           0,
		Pending:          0,
		HistoryTruncated: false,
	}, prefixResult)

	close(release)
	_, err = client.FlushWithResult(ctx, FlushOptions{AfterSequence: leadingDelivered + failedAfterLead})
	require.NoError(t, err)
}

func TestFlushWithResultOverlappingFlushes(t *testing.T) {
	t.Parallel()

	firstArrived := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			select {
			case firstArrived <- struct{}{}:
			default:
			}
			select {
			case <-releaseFirst:
			case <-done:
			}
			http.Error(w, "batch 1 rejected", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 2
		config.FlushInterval = time.Hour
	})

	// Batch 1 (seqs 1..2) starts delivering and blocks at the server.
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "1"}))
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "2"}))
	select {
	case <-firstArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for batch 1")
	}

	// Batch 2 (seqs 3..4) is queued behind batch 1.
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "3"}))
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "4"}))

	type outcome struct {
		result FlushResult
		err    error
	}

	// Start three overlapping flushes concurrently:
	//   A: (0, 2]  -> batch 1 only (fails)
	//   B: (2, 4]  -> batch 2 only (succeeds)
	//   C: (0, 4]  -> both batches (2 delivered, 2 failed)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	chA := make(chan outcome, 1)
	chB := make(chan outcome, 1)
	chC := make(chan outcome, 1)

	go func() {
		res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 0, Watermark: 2})
		chA <- outcome{res, err}
	}()
	go func() {
		res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 2, Watermark: 4})
		chB <- outcome{res, err}
	}()
	go func() {
		res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 0, Watermark: 4})
		chC <- outcome{res, err}
	}()

	// Give the goroutines a moment to park on progress before releasing batch 1.
	time.Sleep(15 * time.Millisecond)
	close(releaseFirst)

	outA := <-chA
	outB := <-chB
	outC := <-chC

	require.Error(t, outA.err)
	assert.ErrorIs(t, outA.err, ErrDeliveryFailed)
	assert.NotErrorIs(t, outA.err, ErrFlushIncomplete)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     2,
		Delivered:     0,
		Failed:        2,
		Pending:       0,
	}, outA.result)

	require.NoError(t, outB.err)
	assert.Equal(t, FlushResult{
		AfterSequence: 2,
		Watermark:     4,
		Delivered:     2,
		Failed:        0,
		Pending:       0,
	}, outB.result)

	require.Error(t, outC.err)
	assert.ErrorIs(t, outC.err, ErrDeliveryFailed)
	assert.NotErrorIs(t, outC.err, ErrFlushIncomplete)
	assert.Equal(t, FlushResult{
		AfterSequence: 0,
		Watermark:     4,
		Delivered:     2,
		Failed:        2,
		Pending:       0,
	}, outC.result)
}

func TestFlushWithResultBatchesSpanningWatermarks(t *testing.T) {
	t.Parallel()

	for _, failSpanningBatch := range []bool{true, false} {
		name := "spanning_batch_delivered"
		if failSpanningBatch {
			name = "spanning_batch_failed"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			firstArrived := make(chan struct{}, 1)
			releaseFirst := make(chan struct{})
			done := make(chan struct{})
			var closeDone sync.Once
			t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

			rec := newRecorder(t)
			rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
				if attempt == 1 {
					select {
					case firstArrived <- struct{}{}:
					default:
					}
					select {
					case <-releaseFirst:
					case <-done:
					}
					w.WriteHeader(http.StatusOK)
					return
				}
				if failSpanningBatch {
					http.Error(w, "spanning batch rejected", http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusOK)
			}

			client := newTestClient(t, rec, func(config *Config) {
				config.BatchSize = 4
				config.FlushInterval = time.Hour
			})

			// Record 1 is forced out alone by a flush so the worker blocks on [1, 1].
			require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "1"}))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			flush1Done := make(chan error, 1)
			go func() {
				_, err := client.FlushWithResult(ctx, FlushOptions{})
				flush1Done <- err
			}()

			select {
			case <-firstArrived:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for first batch")
			}

			// While worker is blocked on [1, 1], enqueue records 2 and 3, take
			// watermark 3 for flush A, then enqueue records 4 and 5, take
			// watermark 5 for flush B. Once [1, 1] completes, the worker drains
			// [2, 3, 4, 5] as ONE single batch spanning watermark 3.
			require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "2"}))
			require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "3"}))

			type outcome struct {
				result FlushResult
				err    error
			}
			chA := make(chan outcome, 1)
			chB := make(chan outcome, 1)
			startedA := make(chan struct{})
			startedB := make(chan struct{})

			watermarkA := client.Sequence()
			require.Equal(t, uint64(3), watermarkA)
			go func() {
				close(startedA)
				res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 1, Watermark: watermarkA})
				chA <- outcome{res, err}
			}()
			<-startedA

			require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "4"}))
			require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "5"}))
			watermarkB := client.Sequence()
			require.Equal(t, uint64(5), watermarkB)
			go func() {
				close(startedB)
				res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 3, Watermark: watermarkB})
				chB <- outcome{res, err}
			}()
			<-startedB

			close(releaseFirst)
			require.NoError(t, <-flush1Done)

			outA := <-chA
			outB := <-chB

			// Confirm the server actually received exactly 2 envelopes: [1] and [2..5].
			envelopes := rec.envelopes()
			require.Len(t, envelopes, 2)
			assert.Len(t, parseEnvelope(t, envelopes[0]).itemsOfType(t, "log"), 1)
			assert.Len(t, parseEnvelope(t, envelopes[1]).itemsOfType(t, "log"), 4)

			if failSpanningBatch {
				require.ErrorIs(t, outA.err, ErrDeliveryFailed)
				assert.Equal(t, FlushResult{
					AfterSequence: 1,
					Watermark:     3,
					Delivered:     0,
					Failed:        2,
					Pending:       0,
				}, outA.result)

				require.ErrorIs(t, outB.err, ErrDeliveryFailed)
				assert.Equal(t, FlushResult{
					AfterSequence: 3,
					Watermark:     5,
					Delivered:     0,
					Failed:        2,
					Pending:       0,
				}, outB.result)

				// Range (2, 4] is strictly inside the single failed batch [2, 5].
				innerResult, innerErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 2, Watermark: 4})
				require.ErrorIs(t, innerErr, ErrDeliveryFailed)
				assert.Equal(t, FlushResult{
					AfterSequence: 2,
					Watermark:     4,
					Delivered:     0,
					Failed:        2,
					Pending:       0,
				}, innerResult)
			} else {
				require.NoError(t, outA.err)
				assert.Equal(t, FlushResult{
					AfterSequence: 1,
					Watermark:     3,
					Delivered:     2,
					Failed:        0,
					Pending:       0,
				}, outA.result)

				require.NoError(t, outB.err)
				assert.Equal(t, FlushResult{
					AfterSequence: 3,
					Watermark:     5,
					Delivered:     2,
					Failed:        0,
					Pending:       0,
				}, outB.result)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestFlushWithResultBoundedFailureHistoryAndRecovery(t *testing.T) {
	t.Parallel()

	const (
		totalFailedBatches = retainedFailures + 10
		totalMixedRecords  = totalFailedBatches * 2 // alternating fail / succeed
	)

	// Keep delivery in process. A lost HTTP response would turn a scripted
	// success into an extra failure and shift the eviction boundary.
	var attempts atomic.Int64
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_ = req.Body.Close()
		attempt := attempts.Add(1)
		status := http.StatusOK
		if attempt <= totalMixedRecords && attempt%2 == 1 {
			status = http.StatusBadRequest
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})

	client := newTestClientAt(t, "https://ingest.invalid", func(config *Config) {
		config.HTTPClient = &http.Client{Transport: transport}
		config.BatchSize = 1
		config.QueueSize = 1024
		config.FlushInterval = time.Hour
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for index := range totalMixedRecords {
		require.NoError(t, client.Log(ctx, LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("mixed-%d", index+1),
		}))
	}

	// Full range (0, totalMixedRecords] covers all evicted and retained failures.
	fullResult, fullErr := client.FlushWithResult(ctx, FlushOptions{})
	require.Error(t, fullErr)
	require.Equal(t, int64(totalMixedRecords), attempts.Load())
	assert.ErrorIs(t, fullErr, ErrDeliveryFailed)
	assert.ErrorIs(t, fullErr, ErrFailureHistoryTruncated)
	assert.NotErrorIs(t, fullErr, ErrFlushIncomplete)
	assert.True(t, fullResult.HistoryTruncated)
	assert.Equal(t, uint64(0), fullResult.AfterSequence)
	assert.Equal(t, uint64(totalMixedRecords), fullResult.Watermark)
	assert.Equal(t, uint64(totalFailedBatches), fullResult.Failed)
	assert.Equal(t, uint64(totalFailedBatches), fullResult.Delivered)
	assert.Zero(t, fullResult.Pending)
	assert.Equal(t, fullResult.Total(), fullResult.Delivered+fullResult.Failed+fullResult.Pending)

	// Verify memory bound on client.failures.
	client.mu.Lock()
	retainedLen := len(client.failures)
	retainedCap := cap(client.failures)
	evictedHighest := client.evictedFailureHighest
	droppedFails := client.droppedFails
	client.mu.Unlock()

	assert.Equal(t, retainedFailures, retainedLen, "failures slice length must remain bounded")
	assert.LessOrEqual(t, retainedCap, retainedFailures*2, "failures slice capacity must stay bounded")
	assert.Equal(t, uint64(10), droppedFails)
	// The 10th failed batch is sequence 19 (1, 3, 5, ..., 19).
	assert.Equal(t, uint64(19), evictedHighest)

	// Range starting inside the evicted window: (4, totalMixedRecords] has
	// start=5 <= evictedHighest=19. Records in [5, 19] are excluded from
	// Delivered (never overcounted), while [20, totalMixedRecords] has exact counts.
	insideResult, insideErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 4})
	require.Error(t, insideErr)
	assert.ErrorIs(t, insideErr, ErrDeliveryFailed)
	assert.ErrorIs(t, insideErr, ErrFailureHistoryTruncated)
	assert.True(t, insideResult.HistoryTruncated)
	assert.Equal(t, uint64(retainedFailures), insideResult.Failed)
	// In [20, totalMixedRecords]: even numbers 20..532 = 257 delivered, odd 21..531 = 256 failed.
	wantKnownDelivered := uint64(totalMixedRecords-evictedHighest) - uint64(retainedFailures)
	assert.Equal(t, wantKnownDelivered, insideResult.Delivered)
	assert.Zero(t, insideResult.Pending)

	// Range ending completely inside the evicted window: (0, 10] has
	// terminalEnd=10 < evictedHighest=19 -> Delivered must be 0, fail-closed.
	earlyResult, earlyErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: 0, Watermark: 10})
	require.Error(t, earlyErr)
	assert.ErrorIs(t, earlyErr, ErrDeliveryFailed)
	assert.ErrorIs(t, earlyErr, ErrFailureHistoryTruncated)
	assert.True(t, earlyResult.HistoryTruncated)
	assert.Zero(t, earlyResult.Delivered)
	assert.Zero(t, earlyResult.Failed)
	assert.Zero(t, earlyResult.Pending)

	// Range starting strictly AFTER evictedHighest: (19, totalMixedRecords] has
	// exact counts and HistoryTruncated == false.
	afterEvictedResult, afterEvictedErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: evictedHighest})
	require.Error(t, afterEvictedErr)
	assert.ErrorIs(t, afterEvictedErr, ErrDeliveryFailed)
	assert.NotErrorIs(t, afterEvictedErr, ErrFailureHistoryTruncated)
	assert.False(t, afterEvictedResult.HistoryTruncated)
	assert.Equal(t, uint64(retainedFailures), afterEvictedResult.Failed)
	assert.Equal(t, wantKnownDelivered, afterEvictedResult.Delivered)
	assert.Zero(t, afterEvictedResult.Pending)
	assert.Equal(t, afterEvictedResult.Total(), afterEvictedResult.Delivered+afterEvictedResult.Failed)

	// Now recover: allow all requests to succeed, enqueue new records, and
	// confirm clean recovery using AfterSequence == fullResult.Watermark.
	recoveryCursor := fullResult.Watermark
	for index := range 5 {
		require.NoError(t, client.Log(ctx, LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("recovered-%d", index),
		}))
	}

	recoveryResult, recoveryErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: recoveryCursor})
	require.NoError(t, recoveryErr)
	assert.False(t, recoveryResult.HistoryTruncated)
	assert.Equal(t, FlushResult{
		AfterSequence: recoveryCursor,
		Watermark:     recoveryCursor + 5,
		Delivered:     5,
		Failed:        0,
		Pending:       0,
	}, recoveryResult)
}

func TestFlushWithResultAndShutdown(t *testing.T) {
	t.Parallel()

	t.Run("concurrent_flush_and_shutdown", func(t *testing.T) {
		t.Parallel()

		arrived := make(chan struct{}, 1)
		release := make(chan struct{})
		done := make(chan struct{})
		var closeDone sync.Once
		t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

		rec := newRecorder(t)
		rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-done:
			}
			w.WriteHeader(http.StatusOK)
		}

		client := newTestClient(t, rec, func(config *Config) {
			config.BatchSize = 2
			config.FlushInterval = time.Hour
		})

		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "a"}))
		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "b"}))
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for batch")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		type outcome struct {
			result FlushResult
			err    error
		}
		flushCh := make(chan outcome, 1)
		shutdownCh := make(chan error, 1)

		go func() {
			res, err := client.FlushWithResult(ctx, FlushOptions{})
			flushCh <- outcome{res, err}
		}()
		go func() {
			shutdownCh <- client.Shutdown(ctx)
		}()

		time.Sleep(15 * time.Millisecond)
		close(release)

		out := <-flushCh
		require.NoError(t, out.err)
		assert.Equal(t, FlushResult{
			AfterSequence: 0,
			Watermark:     2,
			Delivered:     2,
			Failed:        0,
			Pending:       0,
		}, out.result)
		require.NoError(t, <-shutdownCh)

		// FlushWithResult after Shutdown returns immediately without blocking.
		postResult, postErr := client.FlushWithResult(ctx, FlushOptions{})
		require.NoError(t, postErr)
		assert.Equal(t, out.result, postResult)

		postEmpty, postEmptyErr := client.FlushWithResult(ctx, FlushOptions{AfterSequence: postResult.Watermark})
		require.NoError(t, postEmptyErr)
		assert.Equal(t, FlushResult{AfterSequence: 2, Watermark: 2}, postEmpty)
	})

	t.Run("after_timed_out_shutdown_and_failed_delivery", func(t *testing.T) {
		t.Parallel()

		arrived := make(chan struct{}, 1)
		release := make(chan struct{})
		done := make(chan struct{})
		var closeDone sync.Once
		t.Cleanup(func() { closeDone.Do(func() { close(done) }) })

		rec := newRecorder(t)
		rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-done:
			}
			http.Error(w, "rejected", http.StatusBadRequest)
		}

		client := newTestClient(t, rec, func(config *Config) {
			config.BatchSize = 1
			config.FlushInterval = time.Hour
		})

		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "will-fail"}))
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for batch")
		}

		shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer shortCancel()
		require.ErrorIs(t, client.Shutdown(shortCtx), context.DeadlineExceeded)

		close(release)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result, err := client.FlushWithResult(ctx, FlushOptions{})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrDeliveryFailed)
		assert.NotErrorIs(t, err, ErrFlushIncomplete)
		assert.Equal(t, FlushResult{
			AfterSequence: 0,
			Watermark:     1,
			Delivered:     0,
			Failed:        1,
			Pending:       0,
		}, result)

		// Completing Shutdown still reports the delivery failure (backward compatible).
		shutdownErr := client.Shutdown(ctx)
		require.Error(t, shutdownErr)

		// Querying after completed Shutdown returns the same failed range immediately.
		afterResult, afterErr := client.FlushWithResult(ctx, FlushOptions{})
		require.ErrorIs(t, afterErr, ErrDeliveryFailed)
		assert.Equal(t, result, afterResult)
	})
}

func TestFlushWithResultConcurrentRaceSafety(t *testing.T) {
	t.Parallel()

	var attemptCounter atomic.Int64
	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		if attemptCounter.Add(1)%5 == 0 {
			http.Error(w, "intermittent 400", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = 4096
		config.BatchSize = 8
		config.FlushInterval = 2 * time.Millisecond
	})

	var accepted atomic.Uint64
	var waitGroup sync.WaitGroup

	// Concurrent producers.
	for worker := range 6 {
		waitGroup.Add(1)
		go func(worker int) {
			defer waitGroup.Done()
			for index := range 40 {
				err := client.Log(context.Background(), LogRecord{
					Level: LogInfo,
					Body:  fmt.Sprintf("worker-%d-%d", worker, index),
				})
				switch {
				case err == nil:
					accepted.Add(1)
				case errors.Is(err, ErrQueueFull), errors.Is(err, ErrClosed):
				default:
					assert.NoError(t, err)
				}
			}
		}(worker)
	}

	// Concurrent FlushWithResult callers with advancing cursors and occasional short deadlines.
	for flusher := range 4 {
		waitGroup.Add(1)
		go func(flusher int) {
			defer waitGroup.Done()
			var cursor uint64
			for step := range 15 {
				timeout := 5 * time.Second
				if (flusher+step)%4 == 0 {
					timeout = time.Millisecond
				}
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				res, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: cursor})
				cancel()

				assert.LessOrEqual(t, res.AfterSequence, res.Watermark)
				if !res.HistoryTruncated {
					assert.Equal(t, res.Total(), res.Delivered+res.Failed+res.Pending)
				}
				if err == nil {
					assert.Zero(t, res.Pending)
					assert.Zero(t, res.Failed)
					assert.False(t, res.HistoryTruncated)
					assert.Equal(t, res.Total(), res.Delivered)
					cursor = res.Watermark
				} else {
					if res.Pending > 0 {
						assert.ErrorIs(t, err, ErrFlushIncomplete)
					} else {
						assert.NotErrorIs(t, err, ErrFlushIncomplete)
					}
					if res.Failed > 0 || res.HistoryTruncated {
						assert.ErrorIs(t, err, ErrDeliveryFailed)
					}
					if res.Pending == 0 {
						cursor = res.Watermark
					}
				}
			}
		}(flusher)
	}

	// Concurrent legacy Flush caller.
	waitGroup.Go(func() {
		for range 5 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = client.Flush(ctx)
			cancel()
		}
	})

	waitGroup.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Final full flush accounts for every accepted record exactly.
	finalResult, finalErr := client.FlushWithResult(ctx, FlushOptions{})
	stats := client.Stats()
	assert.Equal(t, accepted.Load(), finalResult.Watermark)
	assert.Equal(t, accepted.Load(), stats.Sent+stats.Failed)
	if !finalResult.HistoryTruncated {
		assert.Equal(t, stats.Sent, finalResult.Delivered)
		assert.Equal(t, stats.Failed, finalResult.Failed)
	}
	assert.Zero(t, finalResult.Pending)
	if stats.Failed > 0 {
		require.ErrorIs(t, finalErr, ErrDeliveryFailed)
	} else {
		require.NoError(t, finalErr)
	}

	_ = client.Shutdown(ctx)
}
