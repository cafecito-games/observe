// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"fmt"
)

// FlushOptions configures the sequence range covered by FlushWithResult.
//
// Each record accepted into the delivery queue receives a monotonically
// increasing 1-based sequence number. FlushWithResult evaluates the half-open
// sequence interval (AfterSequence, Watermark], where Watermark defaults to
// the client's current accepted sequence watermark when FlushWithResult starts.
//
// The zero value covers every record accepted before the call, from sequence 1
// through the captured watermark.
type FlushOptions struct {
	// AfterSequence excludes records with sequence numbers less than or equal
	// to AfterSequence.
	//
	// Pass 0 on the first flush and the previous FlushResult.Watermark (or a
	// Client.Sequence snapshot captured before enqueuing a batch) on subsequent
	// flushes so older historical failures outside the current range do not
	// mask delivery recovery.
	AfterSequence uint64

	// Watermark optionally fixes the inclusive upper sequence bound to wait
	// for. Zero captures the client's current accepted sequence watermark when
	// FlushWithResult starts.
	//
	// Passing a prior FlushResult.Watermark (together with its AfterSequence)
	// lets a caller resume waiting on the exact same range after
	// ErrFlushIncomplete without expanding the range to records enqueued later
	// by concurrent producers.
	//
	// Watermark must not exceed the client's current accepted sequence
	// watermark, and when non-zero must not be less than AfterSequence.
	Watermark uint64
}

// FlushResult summarizes the delivery outcome of accepted records in the
// half-open sequence range (AfterSequence, Watermark].
type FlushResult struct {
	// AfterSequence is the exclusive lower sequence bound evaluated by the
	// flush. Zero covers from sequence 1.
	AfterSequence uint64

	// Watermark is the inclusive upper sequence bound evaluated by the flush.
	// When Watermark == AfterSequence, the covered range is empty (zero
	// records). Passing Watermark back as the next FlushOptions.AfterSequence
	// advances cleanly past this range without losing the cursor on empty
	// flushes.
	Watermark uint64

	// Delivered is the number of records in (AfterSequence, Watermark]
	// confirmed delivered to the ingest server.
	Delivered uint64

	// Failed is the number of records in (AfterSequence, Watermark] confirmed
	// permanently failed after exhausting retries or hitting a non-retryable
	// error.
	Failed uint64

	// Pending is the number of records in (AfterSequence, Watermark] still
	// queued or in flight when FlushWithResult returned. Pending is non-zero if
	// and only if the returned error wraps ErrFlushIncomplete.
	Pending uint64

	// HistoryTruncated reports whether bounded failure history eviction
	// overlapped the covered range, meaning evicted batch error details are no
	// longer retained.
	//
	// Delivered, Failed, and Pending sum to Total() whenever HistoryTruncated
	// is false, whenever the range encloses the entire evicted failure window,
	// or whenever every sequence in the evicted window failed. If the range
	// splits an evicted window that contained both delivered and failed
	// batches, records inside that split evicted slice are excluded from both
	// Delivered and Failed (so Delivered is never overcounted), Pending remains
	// exact, and FlushWithResult returns an error wrapping both
	// ErrDeliveryFailed and ErrFailureHistoryTruncated.
	HistoryTruncated bool
}

// Total returns the total number of accepted records in the covered range
// (AfterSequence, Watermark].
func (r FlushResult) Total() uint64 {
	if r.Watermark <= r.AfterSequence {
		return 0
	}
	return r.Watermark - r.AfterSequence
}

// Sequence returns the highest record sequence number accepted by the client so
// far, or 0 if no records have been accepted or the client is nil or a no-op
// client.
//
// Callers can capture Sequence before enqueuing a batch and pass it as
// FlushOptions.AfterSequence to scope FlushWithResult to records accepted after
// that point.
func (c *Client) Sequence() uint64 {
	if c.isNoop() {
		return 0
	}
	c.mu.Lock()
	sequence := c.queue.sequence()
	c.mu.Unlock()
	return sequence
}

// FlushWithResult waits until every accepted record in the covered sequence
// range (AfterSequence, Watermark] has been delivered or permanently failed,
// and returns the outcome breakdown for that range.
//
// Range boundaries:
//   - When options.Watermark is 0, Watermark is captured as the client's
//     current accepted sequence when FlushWithResult starts.
//   - If options.AfterSequence or options.Watermark exceeds the client's
//     current accepted sequence, or if options.Watermark is non-zero and less
//     than options.AfterSequence, FlushWithResult returns ErrInvalidFlushRange.
//   - When AfterSequence == Watermark, the covered range is empty and
//     FlushWithResult returns immediately with zero counts and a nil error.
//   - Concurrent callers do not mutate shared cursor state: each call observes
//     the objective delivery outcomes of its own (AfterSequence, Watermark]
//     range independently, including when a delivered or failed batch spans
//     AfterSequence or Watermark.
//
// Error classification and retry semantics:
//   - A nil error guarantees Pending == 0, Failed == 0, and
//     !HistoryTruncated: every record in (AfterSequence, Watermark] was
//     confirmed delivered.
//   - ErrFlushIncomplete (wrapping ctx.Err()) is returned if and only if the
//     caller's context expired or was canceled while Pending > 0. Pending
//     records are not discarded; callers should not re-enqueue them and may
//     continue waiting with the same AfterSequence and Watermark.
//   - ErrDeliveryFailed is returned when Failed > 0 or HistoryTruncated is
//     true (the latter also wraps ErrFailureHistoryTruncated). Unlike bare
//     errors.Is(err, context.DeadlineExceeded), checking ErrFlushIncomplete vs
//     ErrDeliveryFailed unambiguously distinguishes caller wait expiry from an
//     exhausted HTTP attempt under RequestTimeout.
//   - If some records in the range permanently failed before ctx expired while
//     later records in the range remained pending, the returned error wraps
//     both ErrFlushIncomplete and ErrDeliveryFailed, and FlushResult reports
//     the Delivered, Failed, and Pending counts at return time (see
//     FlushResult.HistoryTruncated for ranges that split a mixed evicted
//     failure window). Callers should keep waiting on the same range until
//     Pending reaches 0 before re-enqueuing.
//   - To confirm recovery after a historical failure on the same Client, pass
//     the failed flush's Watermark as FlushOptions.AfterSequence for the retry
//     batch; failures at or before AfterSequence do not affect the new range.
//
// On a nil or no-op Client, FlushWithResult returns a zero FlushResult and a
// nil error immediately.
func (c *Client) FlushWithResult(ctx context.Context, options FlushOptions) (FlushResult, error) {
	if c.isNoop() {
		return FlushResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.Lock()
	current := c.queue.sequence()
	after := options.AfterSequence
	watermark := options.Watermark
	if watermark == 0 {
		watermark = current
	}
	if watermark > current {
		c.mu.Unlock()
		return FlushResult{}, fmt.Errorf("%w: Watermark %d exceeds current watermark %d", ErrInvalidFlushRange, watermark, current)
	}
	if after > watermark {
		c.mu.Unlock()
		return FlushResult{}, fmt.Errorf("%w: AfterSequence %d exceeds watermark %d", ErrInvalidFlushRange, after, watermark)
	}
	if after == watermark {
		c.mu.Unlock()
		return FlushResult{AfterSequence: after, Watermark: watermark}, nil
	}
	if c.completed >= watermark {
		result, err := c.flushOutcomeLocked(after, watermark, nil)
		c.mu.Unlock()
		return result, err
	}
	if waitErr := ctx.Err(); waitErr != nil {
		result, err := c.flushOutcomeLocked(after, watermark, waitErr)
		c.mu.Unlock()
		return result, err
	}
	c.queue.requestFlush()
	c.mu.Unlock()

	c.signalWake()

	for {
		c.mu.Lock()
		if c.completed >= watermark {
			result, err := c.flushOutcomeLocked(after, watermark, nil)
			c.mu.Unlock()
			return result, err
		}
		if waitErr := ctx.Err(); waitErr != nil {
			result, err := c.flushOutcomeLocked(after, watermark, waitErr)
			c.mu.Unlock()
			return result, err
		}
		progress := c.progress
		c.mu.Unlock()

		select {
		case <-progress:
		case <-ctx.Done():
			c.mu.Lock()
			if c.completed >= watermark {
				result, err := c.flushOutcomeLocked(after, watermark, nil)
				c.mu.Unlock()
				return result, err
			}
			result, err := c.flushOutcomeLocked(after, watermark, ctx.Err())
			c.mu.Unlock()
			return result, err
		}
	}
}

// flushOutcomeLocked builds a consistent FlushResult and classified error for
// the non-empty range (after, watermark] under c.mu.
func (c *Client) flushOutcomeLocked(after, watermark uint64, waitErr error) (FlushResult, error) {
	result := FlushResult{
		AfterSequence: after,
		Watermark:     watermark,
	}

	start := after + 1
	end := watermark

	var terminalEnd uint64
	switch {
	case c.completed >= end:
		terminalEnd = end
	case c.completed < start:
		result.Pending = end - start + 1
	default:
		terminalEnd = c.completed
		result.Pending = end - c.completed
	}

	var deliveryErrors []error
	if terminalEnd >= start {
		evictedHigh := c.evictedFailureHighest
		evictedLow := max(c.evictedFailureLowest, 1)
		historyTruncated := evictedHigh > 0 && evictedHigh >= start && evictedLow <= terminalEnd
		result.HistoryTruncated = historyTruncated

		terminalCount := terminalEnd - start + 1
		switch {
		case !historyTruncated:
			retainedFailed, retainedErrors := c.retainedFailuresInRangeLocked(start, terminalEnd)
			retainedFailed = min(retainedFailed, terminalCount)
			result.Failed = retainedFailed
			result.Delivered = terminalCount - retainedFailed
			deliveryErrors = retainedErrors

		case start <= evictedLow && terminalEnd >= evictedHigh:
			// Every evicted failed batch lies completely inside [start, terminalEnd],
			// and every retained failed batch has lowest > evictedHigh. Both
			// Delivered and Failed counts remain exact even though evicted
			// batch error details were dropped.
			retainedFailed, retainedErrors := c.retainedFailuresInRangeLocked(evictedHigh+1, terminalEnd)
			totalFailed := min(c.evictedFailedRecords+retainedFailed, terminalCount)
			result.Failed = totalFailed
			result.Delivered = terminalCount - totalFailed
			deliveryErrors = append(deliveryErrors, retainedErrors...)
			deliveryErrors = append(deliveryErrors, c.truncatedHistoryErrorLocked())

		case c.evictedFailedRecords >= evictedHigh-evictedLow+1:
			// Every sequence in [evictedLow, evictedHigh] failed permanently,
			// so the evicted overlap count is exact even when [start, terminalEnd]
			// splits the evicted window.
			overlapLow := max(start, evictedLow)
			overlapHigh := min(terminalEnd, evictedHigh)
			evictedOverlapFailed := overlapHigh - overlapLow + 1
			retainedFailed, retainedErrors := c.retainedFailuresInRangeLocked(evictedHigh+1, terminalEnd)
			totalFailed := min(evictedOverlapFailed+retainedFailed, terminalCount)
			result.Failed = totalFailed
			result.Delivered = terminalCount - totalFailed
			deliveryErrors = append(deliveryErrors, retainedErrors...)
			deliveryErrors = append(deliveryErrors, c.truncatedHistoryErrorLocked())

		default:
			// [start, terminalEnd] splits an evicted failure window that
			// contained both delivered and failed batches, so per-batch
			// sequence boundaries inside the split evicted slice are no longer
			// retained. Count only confirmed outcomes outside the evicted
			// window and never count unknown records as Delivered.
			var delivered uint64
			var failed uint64
			if start < evictedLow {
				delivered += evictedLow - start
			}
			if terminalEnd > evictedHigh {
				knownStart := evictedHigh + 1
				knownCount := terminalEnd - evictedHigh
				retainedFailed, retainedErrors := c.retainedFailuresInRangeLocked(knownStart, terminalEnd)
				retainedFailed = min(retainedFailed, knownCount)
				failed += retainedFailed
				delivered += knownCount - retainedFailed
				deliveryErrors = append(deliveryErrors, retainedErrors...)
			}
			result.Delivered = delivered
			result.Failed = failed
			deliveryErrors = append(deliveryErrors, c.truncatedHistoryErrorLocked())
		}
	}

	var combined []error
	if waitErr != nil && result.Pending > 0 {
		combined = append(combined, fmt.Errorf("%w: %w", ErrFlushIncomplete, waitErr))
	}
	if len(deliveryErrors) > 0 {
		combined = append(combined, fmt.Errorf("%w: %w", ErrDeliveryFailed, errors.Join(deliveryErrors...)))
	}
	return result, errors.Join(combined...)
}

func (c *Client) retainedFailuresInRangeLocked(low, high uint64) (uint64, []error) {
	if low > high {
		return 0, nil
	}
	var failed uint64
	var errs []error
	for _, failure := range c.failures {
		if failure.highest < low || failure.lowest > high {
			continue
		}
		overlapLow := max(failure.lowest, low)
		overlapHigh := min(failure.highest, high)
		if overlapHigh >= overlapLow {
			failed += overlapHigh - overlapLow + 1
			errs = append(errs, failure.err)
		}
	}
	return failed, errs
}

func (c *Client) truncatedHistoryErrorLocked() error {
	return fmt.Errorf(
		"%w: %d earlier delivery failure(s) were dropped from the retained failure list",
		ErrFailureHistoryTruncated,
		c.droppedFails,
	)
}
