// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
)

const (
	defaultTraceLogLimit         = 500
	maxTraceLogLimit             = 5000
	unboundedTraceLogLimit       = -1
	maxTracePartitionConcurrency = 4

	traceTransactionsSelectSQL = partitiondb.TraceTransactions
	traceLogsSelectSQL         = partitiondb.TraceLogs
)

func traceEventsSelectSQL(hasSymbolicationColumns bool) string {
	if hasSymbolicationColumns {
		return partitiondb.TraceEvents
	}
	return partitiondb.TraceLegacyEvents
}

type tracePartitionResult struct {
	transactions  []model.TransactionRecord
	logs          []model.LogRecord
	events        []model.EventRecord
	logsTruncated bool
	err           error
}

// GetTrace correlates all transactions, logs, and events sharing traceID across partitions
// without applying the HTTP endpoint's default log limit.
func (s *Store) GetTrace(ctx context.Context, traceID string) (*model.TraceBundle, error) {
	return s.getTrace(ctx, model.TraceQuery{
		TraceID: traceID,
	}, unboundedTraceLogLimit)
}

// GetTraceWithOptions correlates transactions, logs, and events sharing query.TraceID
// across retained partitions, optionally scoped by [query.From, query.To] and bounded
// by query.LogLimit.
func (s *Store) GetTraceWithOptions(ctx context.Context, query model.TraceQuery) (*model.TraceBundle, error) {
	if query.LogLimit < 0 {
		return nil, fmt.Errorf("%w: 'log_limit' must be non-negative (got %d)", ErrInvalidQuery, query.LogLimit)
	}

	effectiveLogLimit := query.LogLimit
	if !query.LogLimitSet && effectiveLogLimit == 0 {
		effectiveLogLimit = defaultTraceLogLimit
	}
	if effectiveLogLimit > maxTraceLogLimit {
		effectiveLogLimit = maxTraceLogLimit
	}

	return s.getTrace(ctx, query, effectiveLogLimit)
}

func (s *Store) getTrace(ctx context.Context, query model.TraceQuery, effectiveLogLimit int) (*model.TraceBundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query.TraceID == "" {
		return nil, ErrNotFound
	}
	if !query.From.IsZero() && !query.To.IsZero() && query.To.Before(query.From) {
		return nil, fmt.Errorf(
			"%w: 'from' (%s) must not be after 'to' (%s)",
			ErrInvalidQuery,
			query.From.UTC().Format(time.RFC3339Nano),
			query.To.UTC().Format(time.RFC3339Nano),
		)
	}

	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}
	if s.archiveMode && (!query.From.IsZero() || !query.To.IsZero()) {
		days = filterDatedPartitionDays(days, query.From, query.To)
	}
	if len(days) == 0 {
		return nil, ErrNotFound
	}

	results := make([]tracePartitionResult, len(days))
	var scanErr error
	if len(days) == 1 {
		results[0] = s.scanTracePartition(ctx, days[0], query.TraceID, effectiveLogLimit)
		scanErr = results[0].err
	} else {
		// The scan that cancels its siblings owns the failure. A newer
		// partition may otherwise report context.Canceled first in day order.
		scanCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)

		var nextIndex atomic.Int64
		workerCount := min(len(days), maxTracePartitionConcurrency)

		var waitGroup sync.WaitGroup
		waitGroup.Add(workerCount)
		for range workerCount {
			go func() {
				defer waitGroup.Done()
				for {
					dayIndex := int(nextIndex.Add(1) - 1)
					if dayIndex >= len(days) {
						return
					}
					if scanCtx.Err() != nil {
						return
					}
					res := s.scanTracePartition(scanCtx, days[dayIndex], query.TraceID, effectiveLogLimit)
					results[dayIndex] = res
					if res.err != nil {
						cancel(res.err)
						return
					}
				}
			}()
		}
		waitGroup.Wait()
		scanErr = context.Cause(scanCtx)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if scanErr != nil {
		return nil, scanErr
	}

	bundle := &model.TraceBundle{
		TraceID:      query.TraceID,
		Transactions: []model.TransactionRecord{},
		Logs:         []model.LogRecord{},
		Events:       []model.EventRecord{},
	}
	anyLogsTruncated := false
	for _, res := range results {
		bundle.Transactions = append(bundle.Transactions, res.transactions...)
		bundle.Logs = append(bundle.Logs, res.logs...)
		bundle.Events = append(bundle.Events, res.events...)
		if res.logsTruncated {
			anyLogsTruncated = true
		}
	}

	if len(bundle.Transactions) == 0 && len(bundle.Logs) == 0 && len(bundle.Events) == 0 {
		return nil, ErrNotFound
	}

	slices.SortFunc(bundle.Transactions, func(left, right model.TransactionRecord) int {
		if c := left.Timestamp.Compare(right.Timestamp); c != 0 {
			return c
		}
		return cmp.Compare(left.EventID, right.EventID)
	})
	slices.SortFunc(bundle.Logs, func(left, right model.LogRecord) int {
		if c := left.Timestamp.Compare(right.Timestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(left.ID, right.ID); c != 0 {
			return c
		}
		return cmp.Compare(left.Body, right.Body)
	})
	slices.SortFunc(bundle.Events, func(left, right model.EventRecord) int {
		if c := left.Timestamp.Compare(right.Timestamp); c != 0 {
			return c
		}
		return cmp.Compare(left.EventID, right.EventID)
	})

	if effectiveLogLimit > 0 {
		if len(bundle.Logs) > effectiveLogLimit {
			bundle.Logs = bundle.Logs[:effectiveLogLimit]
			bundle.LogsTruncated = true
		} else if anyLogsTruncated {
			bundle.LogsTruncated = true
		}
	}

	return bundle, nil
}

func (s *Store) scanTracePartition(
	ctx context.Context,
	day string,
	traceID string,
	logLimit int,
) tracePartitionResult {
	var result tracePartitionResult
	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}

	partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		// Transactions.
		txRows, qErr := handle.db.QueryContext(ctx, traceTransactionsSelectSQL, traceID)
		if qErr != nil {
			return qErr
		}
		for txRows.Next() {
			rec, scanErr := scanTransactionRecord(txRows)
			if scanErr != nil {
				_ = txRows.Close()
				return scanErr
			}
			result.transactions = append(result.transactions, rec)
		}
		if rowsErr := txRows.Err(); rowsErr != nil {
			_ = txRows.Close()
			return rowsErr
		}
		_ = txRows.Close()

		// Logs (bounded by logLimit+1 when > 0; unbounded when < 0; skipped when == 0).
		if logLimit != 0 {
			sqlLimit := -1
			if logLimit > 0 {
				sqlLimit = logLimit + 1
			}
			logRows, qErr := handle.db.QueryContext(ctx, traceLogsSelectSQL, traceID, sqlLimit)
			if qErr != nil {
				return qErr
			}
			for logRows.Next() {
				rec, scanErr := scanLogRecord(logRows)
				if scanErr != nil {
					_ = logRows.Close()
					return scanErr
				}
				result.logs = append(result.logs, rec)
			}
			if rowsErr := logRows.Err(); rowsErr != nil {
				_ = logRows.Close()
				return rowsErr
			}
			_ = logRows.Close()

			if logLimit > 0 && len(result.logs) > logLimit {
				result.logs = result.logs[:logLimit]
				result.logsTruncated = true
			}
		}

		// Events.
		evRows, qErr := handle.db.QueryContext(ctx, traceEventsSelectSQL(handle.hasSymbolicationCols), traceID)
		if qErr != nil {
			return qErr
		}
		var dayEvents []model.EventRecord
		for evRows.Next() {
			rec, scanErr := scanEventRecord(evRows)
			if scanErr != nil {
				_ = evRows.Close()
				return scanErr
			}
			dayEvents = append(dayEvents, rec)
		}
		if rowsErr := evRows.Err(); rowsErr != nil {
			_ = evRows.Close()
			return rowsErr
		}
		_ = evRows.Close()

		if len(dayEvents) > 0 {
			eventIDs := make([]string, len(dayEvents))
			for index := range dayEvents {
				eventIDs[index] = dayEvents[index].EventID
			}
			attachmentsByEventID, attErr := loadEventAttachmentsBatch(ctx, handle.db, eventIDs)
			if attErr != nil {
				return attErr
			}
			for index := range dayEvents {
				if atts, ok := attachmentsByEventID[dayEvents[index].EventID]; ok {
					dayEvents[index].Attachments = atts
				}
			}
		}
		result.events = append(result.events, dayEvents...)
		return nil
	})
	if partErr != nil {
		result.err = fmt.Errorf("get trace %q in partition %q: %w", traceID, day, partErr)
	}
	return result
}

func filterDatedPartitionDays(days []string, from, to time.Time) []string {
	var fromDay, toDay string
	if !from.IsZero() {
		fromDay = from.UTC().Format(dayLayout)
	}
	if !to.IsZero() {
		toDay = to.UTC().Format(dayLayout)
	}
	filtered := make([]string, 0, len(days))
	for _, day := range days {
		if _, err := time.Parse(dayLayout, day); err != nil {
			filtered = append(filtered, day)
			continue
		}
		if fromDay != "" && day < fromDay {
			continue
		}
		if toDay != "" && day > toDay {
			continue
		}
		filtered = append(filtered, day)
	}
	return filtered
}
