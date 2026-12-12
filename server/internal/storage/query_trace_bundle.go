// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"slices"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
)

const (
	traceTransactionsSelectSQL = partitiondb.TraceTransactions
	traceLogsSelectSQL         = partitiondb.TraceLogs
)

func traceEventsSelectSQL(hasSymbolicationColumns bool) string {
	if hasSymbolicationColumns {
		return partitiondb.TraceEvents
	}
	return partitiondb.TraceLegacyEvents
}

// GetTrace correlates all transactions, logs, and events sharing traceID across partitions.
func (s *Store) GetTrace(ctx context.Context, traceID string) (*model.TraceBundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if traceID == "" {
		return nil, ErrNotFound
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	bundle := &model.TraceBundle{
		TraceID:      traceID,
		Transactions: []model.TransactionRecord{},
		Logs:         []model.LogRecord{},
		Events:       []model.EventRecord{},
	}

	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return nil, err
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
				bundle.Transactions = append(bundle.Transactions, rec)
			}
			if rowsErr := txRows.Err(); rowsErr != nil {
				_ = txRows.Close()
				return rowsErr
			}
			_ = txRows.Close()

			// Logs.
			logRows, qErr := handle.db.QueryContext(ctx, traceLogsSelectSQL, traceID)
			if qErr != nil {
				return qErr
			}
			for logRows.Next() {
				rec, scanErr := scanLogRecord(logRows)
				if scanErr != nil {
					_ = logRows.Close()
					return scanErr
				}
				bundle.Logs = append(bundle.Logs, rec)
			}
			if rowsErr := logRows.Err(); rowsErr != nil {
				_ = logRows.Close()
				return rowsErr
			}
			_ = logRows.Close()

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

			for index := range dayEvents {
				atts, attErr := loadEventAttachments(ctx, handle.db, dayEvents[index].EventID)
				if attErr != nil {
					return attErr
				}
				dayEvents[index].Attachments = atts
			}
			bundle.Events = append(bundle.Events, dayEvents...)
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("get trace %q in partition %q: %w", traceID, day, partErr)
		}
	}

	if len(bundle.Transactions) == 0 && len(bundle.Logs) == 0 && len(bundle.Events) == 0 {
		return nil, ErrNotFound
	}

	slices.SortFunc(bundle.Transactions, func(left, right model.TransactionRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	slices.SortFunc(bundle.Logs, func(left, right model.LogRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	slices.SortFunc(bundle.Events, func(left, right model.EventRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})

	return bundle, nil
}
