// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestQueryingADayWhosePartitionHasNoSchemaYetReadsAsEmpty(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)))
	logTime := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	day := logTime.Format(dayLayout)
	ctx := context.Background()

	// Leave the partition in the state openWriterDB creates it in: the file
	// exists and holds no tables. This is the window a query could previously
	// observe, and it answered with HTTP 500 "no such table: logs".
	emptyDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	require.NoError(t, emptyDB.Close())

	page, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    logTime.Add(-time.Hour),
		To:      logTime.Add(time.Hour),
		Limit:   50,
	})
	require.NoError(t, err)
	require.Empty(t, page.Logs)

	searched, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    logTime.Add(-time.Hour),
		To:      logTime.Add(time.Hour),
		Search:  "degraded",
		Limit:   50,
	})
	require.NoError(t, err)
	require.Empty(t, searched.Logs)

	metrics, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "game.tick.duration_ms",
		From:    logTime.Add(-time.Hour),
		To:      logTime.Add(time.Hour),
		Step:    10 * time.Second,
	})
	require.NoError(t, err)
	require.Empty(t, metrics.Series)
}

func TestQueryingADayWhosePartitionWasPrunedReadsAsEmpty(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)))
	logTime := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	day := logTime.Format(dayLayout)
	ctx := context.Background()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: logTime,
			Level:     "warn",
			Body:      "upstream dependency returned a degraded response",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))

	// listPartitionDays can return a day that is removed before the query
	// opens it, which is retention pruning racing a query in flight.
	require.NoError(t, os.Remove(store.partitionPath(day)))

	page, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    logTime.Add(-time.Hour),
		To:      logTime.Add(time.Hour),
		Limit:   50,
	})
	require.NoError(t, err)
	require.Empty(t, page.Logs)
}

func TestQueriesNeverFailWhileNewDayPartitionsAreBeingCreated(t *testing.T) {
	t.Parallel()

	firstDay := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	const rounds = 20
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
	}, fixedClock(firstDay.AddDate(0, 0, rounds)))

	// Bound the test cleanly below the outer test deadline so a regression or
	// stall reports the query failures it caused instead of panicking on the
	// global go test timeout. Creating a partition's schema under -race with
	// modernc.org/sqlite takes ~150-300ms per round and slows further when
	// parallel SQLite tests share CPU and libc's allocator mutex, so allow
	// ample headroom.
	timeout := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 {
			if reserve := min(10*time.Second, remaining/5); remaining-reserve < timeout {
				timeout = remaining - reserve
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var (
		queryFailures atomic.Int64
		firstFailure  atomic.Value
		queriesRun    atomic.Int64
		waitGroup     sync.WaitGroup
	)

	// Four readers mirror the query pool the load benchmark keeps busy, which
	// is what made this race observable: whichever one is mid-query when the
	// writer creates a partition is the one that used to fail. They span every
	// day the writer will create, so each new partition lands inside a range
	// the readers are already scanning. QueryLogs scans partitions newest-first
	// and stops once Limit+1 rows are collected, so a small limit keeps each
	// reader hitting the brand-new newest partition plus a handful of recent
	// settled ones rather than re-scanning every older day on every iteration.
	for range 4 {
		waitGroup.Go(func() {
			for ctx.Err() == nil {
				_, err := store.QueryLogs(ctx, model.LogQuery{
					Project: "1",
					From:    firstDay.Add(-time.Hour),
					To:      firstDay.AddDate(0, 0, rounds+1),
					Search:  "degraded",
					Limit:   5,
				})
				queriesRun.Add(1)
				if err != nil && ctx.Err() == nil {
					queryFailures.Add(1)
					firstFailure.CompareAndSwap(nil, err.Error())
				}
			}
		})
	}

	// Each round writes to a day that has no partition yet, so the writer
	// creates one while the readers are scanning the range it falls in. This is
	// the production sequence: a new UTC day's partition appearing underneath
	// live queries.
	// Writing stops at the first sign the bounded context has expired rather
	// than asserting, so that a regression is reported as the query failures it
	// caused below instead of as a timeout here.
	writeErr := func() error {
		for round := range rounds {
			envelope := &model.DecodedEnvelope{
				ProjectID: "1",
				Logs: []model.LogRecord{{
					ProjectID: "1",
					Timestamp: firstDay.AddDate(0, 0, round),
					Level:     "warn",
					Body:      "upstream dependency returned a degraded response",
				}},
			}
			if err := store.Ingest(ctx, envelope); err != nil {
				return err
			}
			if err := store.Flush(ctx); err != nil {
				return err
			}
		}
		return nil
	}()

	cancel()
	waitGroup.Wait()

	require.Positive(t, queriesRun.Load(), "the readers must have run")
	if failure := firstFailure.Load(); failure != nil {
		t.Fatalf("%d of %d queries failed while new day partitions were being created; first: %s",
			queryFailures.Load(), queriesRun.Load(), failure)
	}
	require.NoError(t, writeErr, "every day's partition should have been written")
}
