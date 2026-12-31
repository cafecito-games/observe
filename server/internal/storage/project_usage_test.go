// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openTestUsageStore(t *testing.T, dataDir string, retentionDays int, opts ...Option) *Store {
	t.Helper()
	store := openTestUsageStoreWithoutWarmupWait(t, dataDir, retentionDays, opts...)
	// Open rebuilds per-project usage in the background; these tests assert on
	// the rebuilt totals, so wait for it. A rebuild that fails leaves
	// accounting unavailable, which some tests assert on directly.
	_ = store.WaitForProjectUsageWarmup(t.Context())
	return store
}

func openTestUsageStoreWithoutWarmupWait(t *testing.T, dataDir string, retentionDays int, opts ...Option) *Store {
	t.Helper()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       retentionDays,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}
	projects := []config.ProjectConfig{
		{ID: "1", Slug: "public-a", PublicKeys: []string{"key-a"}},
		{ID: "2", Slug: "trusted-b", PublicKeys: []string{"key-b"}},
	}
	store, err := Open(cfg, projects, opts...)
	require.NoError(t, err)
	return store
}

func TestProjectUsageAllItemTypesAndRestartParity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	dayOne := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	dayTwo := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(dayTwo.Add(time.Hour)))

	// Ingest every supported item type for project "1" across two days and
	// separate data for project "2".
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "evt-1",
		SentAt:    dayOne,
		Logs: []model.LogRecord{{
			ProjectID:  "1",
			Timestamp:  dayOne,
			Level:      "info",
			Service:    "web",
			Body:       "hello world from public project",
			Attributes: map[string]any{"route": "/home", "ok": true},
		}},
		Events: []model.EventRecord{{
			EventID:    "evt-1",
			GroupID:    "grp-1",
			ProjectID:  "1",
			Timestamp:  dayOne,
			Level:      "error",
			Title:      "ReferenceError",
			Tags:       map[string]string{"env": "prod"},
			RawPayload: []byte(`{"event_id":"evt-1","message":"boom"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-1",
			ProjectID:   "1",
			Timestamp:   dayOne,
			Filename:    "dump.bin",
			ContentType: "application/octet-stream",
			Data:        bytes.Repeat([]byte("A"), 4096),
		}},
		Feedback: []model.FeedbackRecord{{
			ID:        "fb-1",
			ProjectID: "1",
			Timestamp: dayOne,
			Name:      "player",
			Message:   "it crashed",
			Payload:   []byte(`{"message":"it crashed"}`),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:    "tx-1",
			TraceID:    "trace-1",
			SpanID:     "span-1",
			ProjectID:  "1",
			Timestamp:  dayOne,
			Name:       "GET /play",
			Op:         "http.server",
			Status:     "ok",
			DurationMs: 12.5,
			Service:    "web",
			Tags:       map[string]string{"region": "us"},
			RawPayload: []byte(`{"type":"transaction","spans":[]}`),
		}},
		Sessions: []model.SessionUpdate{{
			ProjectID:   "1",
			Timestamp:   dayOne,
			Release:     "1.0.0",
			Environment: "prod",
			Status:      "ok",
		}},
		Metrics: []model.MetricSample{
			{
				ProjectID: "1",
				Timestamp: dayOne,
				Name:      "web.requests",
				Type:      model.MetricTypeCounter,
				Value:     1,
			},
			{
				ProjectID: "1",
				Timestamp: dayOne,
				Name:      "web.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     42.5,
			},
		},
	}))

	// Duplicate/upsert pass on dayOne + additional dayTwo data for project "1",
	// plus independent data for project "2".
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "evt-1",
		SentAt:    dayOne,
		Events: []model.EventRecord{{
			EventID:    "evt-1",
			GroupID:    "grp-1",
			ProjectID:  "1",
			Timestamp:  dayOne,
			Level:      "error",
			Title:      "ReferenceError updated",
			Tags:       map[string]string{"env": "prod", "retry": "1"},
			RawPayload: []byte(`{"event_id":"evt-1","message":"boom with more detail for retry"}`),
		}},
		Feedback: []model.FeedbackRecord{{
			ID:        "fb-1",
			ProjectID: "1",
			Timestamp: dayOne,
			Name:      "player",
			Message:   "it crashed again",
			Payload:   []byte(`{"message":"it crashed again"}`),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:    "tx-1",
			TraceID:    "trace-1",
			SpanID:     "span-1",
			ProjectID:  "1",
			Timestamp:  dayOne,
			Name:       "GET /play",
			Op:         "http.server",
			Status:     "ok",
			DurationMs: 15.0,
			Service:    "web",
			Tags:       map[string]string{"region": "us", "retry": "true"},
			RawPayload: []byte(`{"type":"transaction","spans":[{"span_id":"child"}]}`),
		}},
		Sessions: []model.SessionUpdate{{
			ProjectID:   "1",
			Timestamp:   dayOne.Add(5 * time.Minute), // same bucket_hour -> ON CONFLICT DO UPDATE
			Release:     "1.0.0",
			Environment: "prod",
			Status:      "errored",
		}},
		Metrics: []model.MetricSample{
			{
				ProjectID: "1",
				Timestamp: dayOne.Add(2 * time.Second), // same 10s bucket -> ON CONFLICT DO UPDATE
				Name:      "web.requests",
				Type:      model.MetricTypeCounter,
				Value:     3,
			},
			{
				ProjectID: "1",
				Timestamp: dayOne.Add(2 * time.Second), // same 10s bucket -> sketch grows
				Name:      "web.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     180.0,
			},
		},
	}))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayTwo,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: dayTwo,
			Level:     "warn",
			Body:      "second day log for project 1",
		}},
	}))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		SentAt:    dayTwo,
		Logs: []model.LogRecord{{
			ProjectID: "2",
			Timestamp: dayTwo,
			Level:     "info",
			Body:      "trusted backend log",
		}},
		Attachments: []model.AttachmentInput{{
			EventID:   "evt-2",
			ProjectID: "2",
			Timestamp: dayTwo,
			Filename:  "trusted.bin",
			Data:      bytes.Repeat([]byte("B"), 2048),
		}},
	}))

	require.NoError(t, store.Flush(ctx))

	liveProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	liveProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Greater(t, liveProj1, int64(4096))
	assert.Greater(t, liveProj2, int64(2048))

	// Explicit reconciliation must match live incremental accounting byte-for-byte.
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	reconciledProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, liveProj1, reconciledProj1, "live incremental accounting must match reconciled SQLite totals for project 1")
	assert.Equal(t, liveProj2, reconciledProj2, "live incremental accounting must match reconciled SQLite totals for project 2")

	require.NoError(t, store.Close())

	// Restart (reopen) Store and verify rebuilt totals match pre-restart totals exactly.
	reopened := openTestUsageStore(t, dataDir, 14)
	defer func() { _ = reopened.Close() }()

	rebuiltProj1, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	rebuiltProj2, err := reopened.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, liveProj1, rebuiltProj1, "reopened store must rebuild exact retained bytes for project 1")
	assert.Equal(t, liveProj2, rebuiltProj2, "reopened store must rebuild exact retained bytes for project 2")
}

func TestProjectUsageSealingAndRetentionPruningReconcileWithoutDrift(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	today := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	midDay := today.AddDate(0, 0, -2) // past day -> sealed, kept
	oldDay := today.AddDate(0, 0, -8) // older than 5-day retention -> pruned
	clock := newMutableTestClock(oldDay.Add(time.Hour))
	store := openTestUsageStore(t, dataDir, 5, WithClock(clock.Now))
	defer func() { _ = store.Close() }()

	var (
		obsMu       sync.Mutex
		observedMap = make(map[string]int64)
	)
	store.SetProjectUsageObserver(func(projectID string, retainedBytes int64) {
		obsMu.Lock()
		observedMap[projectID] = retainedBytes
		obsMu.Unlock()
	})

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    oldDay,
		Attachments: []model.AttachmentInput{{
			EventID:   "old-evt",
			ProjectID: "1",
			Timestamp: oldDay,
			Filename:  "old.bin",
			Data:      bytes.Repeat([]byte("O"), 8192),
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: oldDay,
			Level:     "info",
			Body:      "old day log to be pruned",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(today)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    midDay,
		Metrics: []model.MetricSample{{
			ProjectID: "1",
			Timestamp: midDay,
			Name:      "web.hits",
			Type:      model.MetricTypeCounter,
			Value:     5,
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: midDay,
			Level:     "info",
			Body:      "mid day log to be sealed",
		}},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		SentAt:    today,
		Logs: []model.LogRecord{{
			ProjectID: "2",
			Timestamp: today,
			Level:     "info",
			Body:      "today trusted log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	beforeProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	beforeProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Greater(t, beforeProj1, int64(8192))

	// Run maintenance: prunes oldDay, seals midDay (adding metric_buckets_1m rollup).
	require.NoError(t, store.RunMaintenance(ctx, today, nil))

	afterProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	afterProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)

	assert.Less(t, afterProj1, beforeProj1-8000, "pruning oldDay must subtract its retained bytes")
	assert.Equal(t, beforeProj2, afterProj2, "project 2 on today must be unaffected")

	obsMu.Lock()
	assert.Equal(t, afterProj1, observedMap["1"], "observer must receive post-maintenance usage for project 1")
	obsMu.Unlock()

	// Fresh reconciliation must match live post-maintenance total byte-for-byte.
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, afterProj1, reconciledProj1)
}

func TestProjectUsageTelemetryDeletionsReconcileWithoutDrift(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(now.Add(time.Hour)))
	defer func() { _ = store.Close() }()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "del-evt-1",
		SentAt:    now,
		Logs: []model.LogRecord{{
			ProjectID:   "1",
			Timestamp:   now,
			Level:       "error",
			Service:     "web",
			Environment: "prod",
			Body:        "delete me log",
		}},
		Events: []model.EventRecord{{
			EventID:     "del-evt-1",
			GroupID:     "del-grp-1",
			ProjectID:   "1",
			Timestamp:   now,
			Level:       "error",
			Service:     "web",
			Environment: "prod",
			Title:       "Delete Me",
			RawPayload:  []byte(`{"event_id":"del-evt-1","message":"delete me"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:   "del-evt-1",
			ProjectID: "1",
			Timestamp: now,
			Filename:  "crash.dmp",
			Data:      bytes.Repeat([]byte("Z"), 4096),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:     "del-tx-1",
			TraceID:     "del-trace-1",
			SpanID:      "del-span-1",
			ProjectID:   "1",
			Timestamp:   now,
			Name:        "GET /delete",
			Service:     "web",
			Environment: "prod",
			DurationMs:  5,
			RawPayload:  []byte(`{"type":"transaction"}`),
		}},
		Metrics: []model.MetricSample{{
			ProjectID:   "1",
			Timestamp:   now,
			Name:        "web.deleteme",
			Type:        model.MetricTypeCounter,
			Environment: "prod",
			Value:       1,
		}},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		SentAt:    now,
		Logs: []model.LogRecord{{
			ProjectID: "2",
			Timestamp: now,
			Level:     "info",
			Body:      "keep project 2 untouched",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	proj2Before, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)

	_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "1", Service: "web"})
	require.NoError(t, err)
	_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "1", Service: "web"})
	require.NoError(t, err)
	_, err = store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "1", Service: "web"})
	require.NoError(t, err)
	_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "1", Name: "web.deleteme"})
	require.NoError(t, err)
	_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "1", Name: config.SpanCallsMetricName})
	require.NoError(t, err)
	_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "1", Name: config.SpanDurationMetricName})
	require.NoError(t, err)

	proj1After, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	proj2After, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)

	assert.Zero(t, proj1After, "deleting all project 1 telemetry must return its retained bytes to 0")
	assert.Equal(t, proj2Before, proj2After, "project 2 retained bytes must remain unchanged")

	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Zero(t, reconciledProj1)
}

func TestProjectUsageFailedWriteDoesNotDriftOrLeakCompletion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	// Disable span metrics here so the synthetic overflow-timestamp transaction
	// below isolates writeDayItems rollback without flushing an independent
	// derived metric bucket in the year-2500 partition.
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(now.Add(time.Hour))
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, []config.ProjectConfig{
		{
			ID:          "1",
			Slug:        "public-a",
			PublicKeys:  []string{"key-a"},
			SpanMetrics: config.SpanMetricsConfig{Enabled: new(false)},
		},
		{ID: "2", Slug: "trusted-b", PublicKeys: []string{"key-b"}},
	}, WithClock(clock.Now))
	require.NoError(t, err)
	_ = store.WaitForProjectUsageWarmup(t.Context())
	defer func() { _ = store.Close() }()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: now,
			Level:     "info",
			Body:      "baseline log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	baseline, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Positive(t, baseline)

	// A transaction timestamp past year 2262 triggers a deterministic error in
	// writeDayItems before tx.Commit(), exercising rollback without committing.
	var completed atomic.Int32
	overflowTime := time.Date(2500, 1, 1, 0, 0, 0, 0, time.UTC)
	clock.Set(overflowTime)
	require.NoError(t, store.IngestWithCallback(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    overflowTime,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: overflowTime,
			Level:     "info",
			Body:      "rolled back with failed transaction in same partition tx",
		}},
		Transactions: []model.TransactionRecord{{
			EventID:   "bad-tx",
			TraceID:   "bad-trace",
			SpanID:    "bad-span",
			ProjectID: "1",
			Timestamp: overflowTime,
			Name:      "overflow",
		}},
	}, func() {
		completed.Add(1)
	}))

	flushErr := store.Flush(ctx)
	require.Error(t, flushErr)
	assert.Equal(t, int32(1), completed.Load(), "onComplete must run exactly once even when write fails")

	afterFail, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, baseline, afterFail, "rolled-back write must not increment retained bytes")

	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciled, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, baseline, reconciled)
}

func TestProjectUsageUnavailableOnCorruptPartitionAndRecoversOnReconcile(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(now.Add(time.Hour)))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: now,
			Level:     "info",
			Body:      "healthy retained log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	expectedBytes, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Positive(t, expectedBytes)
	require.NoError(t, store.Close())

	// Introduce a corrupt daily partition file on disk.
	corruptPath := filepath.Join(dataDir, "partitions", "2026-12-01.db")
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite database"), 0o600))

	reopened := openTestUsageStore(t, dataDir, 14)
	defer func() { _ = reopened.Close() }()

	assert.True(t, reopened.IsProjectUsageUnavailable(), "corrupt partition must mark project usage accounting unavailable")
	_, err = reopened.ProjectRetainedBytes("1")
	require.ErrorIs(t, err, ErrProjectUsageUnavailable)

	// Remove the corrupt partition and reconcile -> accounting must recover cleanly.
	require.NoError(t, os.Remove(corruptPath))
	require.NoError(t, reopened.ReconcileProjectUsage(ctx))
	assert.False(t, reopened.IsProjectUsageUnavailable())

	recoveredBytes, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, expectedBytes, recoveredBytes)
}

func TestProjectUsageFailedMetricFlushKeepsCompletionUntilRetryOrShutdown(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	// Block partition creation for 2026-12-16 by creating a directory at the .db path.
	retryDay := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(retryDay.AddDate(0, 0, 1).Add(time.Hour)))
	blockedPath := filepath.Join(dataDir, "partitions", "2026-12-16.db")
	require.NoError(t, os.MkdirAll(blockedPath, 0o700))

	var retryCompleted atomic.Int32
	require.NoError(t, store.IngestWithCallback(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    retryDay,
		Metrics: []model.MetricSample{{
			ProjectID: "1",
			Timestamp: retryDay,
			Name:      "web.retry_counter",
			Type:      model.MetricTypeCounter,
			Value:     1,
		}},
	}, func() {
		retryCompleted.Add(1)
	}))

	// First flush fails: accumulator stays queued for retry so reservation MUST remain held.
	require.Error(t, store.Flush(ctx))
	assert.Zero(t, retryCompleted.Load(), "failed metric flush must keep reservation held while accumulator remains queued for retry")
	retainedBeforeRetry, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Zero(t, retainedBeforeRetry)

	// Unblock partition creation and flush again -> commit succeeds, usage increments, reservation releases.
	require.NoError(t, os.Remove(blockedPath))
	require.NoError(t, store.Flush(ctx))
	assert.Equal(t, int32(1), retryCompleted.Load(), "reservation must release once retried metric flush commits")

	retainedAfterRetry, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, int64(metricBucketRowFixedBytes), retainedAfterRetry)
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciled, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, retainedAfterRetry, reconciled)

	// Block another day permanently until shutdown -> Close must still release the reservation cleanly.
	shutdownDay := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	blockedShutdownPath := filepath.Join(dataDir, "partitions", "2026-12-17.db")
	require.NoError(t, os.MkdirAll(blockedShutdownPath, 0o700))

	var shutdownCompleted atomic.Int32
	require.NoError(t, store.IngestWithCallback(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    shutdownDay,
		Metrics: []model.MetricSample{{
			ProjectID: "1",
			Timestamp: shutdownDay,
			Name:      "web.shutdown_counter",
			Type:      model.MetricTypeCounter,
			Value:     1,
		}},
	}, func() {
		shutdownCompleted.Add(1)
	}))
	require.Error(t, store.Flush(ctx))
	assert.Zero(t, shutdownCompleted.Load())

	require.NoError(t, store.Close())
	assert.Equal(t, int32(1), shutdownCompleted.Load(), "shutdown drain must release remaining unretriable metric reservations")
}

func TestProjectUsagePartialDeletionReconcilesCommittedPartition(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	olderDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	newerDay := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(newerDay.Add(time.Hour)))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    olderDay,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: olderDay,
			Level:     "info",
			Service:   "web",
			Body:      string(bytes.Repeat([]byte("A"), 1000)),
		}},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    newerDay,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: newerDay,
			Level:     "info",
			Service:   "web",
			Body:      string(bytes.Repeat([]byte("B"), 4000)),
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	// Make olderDay corrupt after seeding newerDay, OR close write handle on
	// olderDay and drop a corrupt third partition so DeleteLogs processes
	// newerDay (newest-first), commits its deletion, and then fails on the older
	// corrupt partition.
	reopened := openTestUsageStore(t, dataDir, 14)
	defer func() { _ = reopened.Close() }()

	beforeBytes, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Greater(t, beforeBytes, int64(5000))

	// Corrupt 2026-12-09.db (older than 2026-12-11 and 2026-12-10) so DeleteLogs
	// deletes 2026-12-11 and 2026-12-10 and then errors on 2026-12-09.
	corruptOlderPath := filepath.Join(dataDir, "partitions", "2026-12-09.db")
	require.NoError(t, os.WriteFile(corruptOlderPath, []byte("not sqlite"), 0o600))

	_, delErr := reopened.DeleteLogs(ctx, model.LogDeleteFilter{Project: "1", Service: "web"})
	require.Error(t, delErr)

	// Committed deletions on 2026-12-11 and 2026-12-10 must ALREADY be reconciled!
	afterPartialBytes, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Zero(t, afterPartialBytes, "committed partition deletions must reconcile immediately even when a later partition fails")
}

func TestProjectUsageUnattributableMetricBucketsFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	day := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 14, fixedClock(day.Add(time.Hour)))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day,
		Metrics: []model.MetricSample{{
			ProjectID: "1",
			Timestamp: day,
			Name:      "web.orphan_metric",
			Type:      model.MetricTypeCounter,
			Value:     7,
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	// Delete metric_series from meta.db while leaving metric_buckets_10s in the
	// partition, simulating missing series metadata on restart.
	metaDB, err := openWriterDB(filepath.Join(dataDir, "meta.db"))
	require.NoError(t, err)
	_, err = metaDB.Exec(`DELETE FROM metric_series`)
	require.NoError(t, err)
	require.NoError(t, metaDB.Close())

	reopened := openTestUsageStore(t, dataDir, 14)
	defer func() { _ = reopened.Close() }()

	assert.True(t, reopened.IsProjectUsageUnavailable(), "unattributable metric buckets must fail closed as unavailable rather than silently reporting 0")
	_, err = reopened.ProjectRetainedBytes("1")
	require.ErrorIs(t, err, ErrProjectUsageUnavailable)
}

func TestProjectUsageCoarseRollupsAddPruneReconcileAndKeyIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	// Ingest a daily metric for project "2" on 2026-01-01 so meta.db holds a
	// series entry we can use to verify the meta.db attribution fallback when
	// the coarse file's metric_series snapshot lacks that series.
	day := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := openTestUsageStore(t, dataDir, 30, fixedClock(day.Add(time.Hour)))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		SentAt:    day,
		Metrics: []model.MetricSample{{
			ProjectID: "2",
			Timestamp: day,
			Name:      "backend.fallback_metric",
			Type:      model.MetricTypeCounter,
			Value:     3,
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: day,
			Level:     "info",
			Body:      "daily log on 2026-01-01",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	dailyProj1Before, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	dailyProj2Before, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)

	// Find the series_id assigned in meta.db for project "2".
	var proj2SeriesID int64
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx,
		`SELECT series_id FROM metric_series WHERE project_id = '2' AND name = 'backend.fallback_metric'`,
	).Scan(&proj2SeriesID))

	// Create 1h/2026-01 coarse rollup partition with:
	// - series_id 9001 attributed solely via the file's own metric_series snapshot (project "1"),
	//   2 buckets with 100-byte and 50-byte sketch blobs -> 2*64 + 150 = 278 bytes.
	// - proj2SeriesID NOT in the file's metric_series snapshot, falling back to meta.db (project "2"),
	//   3 buckets with NULL sketch -> 3*64 = 192 bytes.
	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)
	const (
		snapshotSeriesID = int64(9001)
		sketchBytes1     = 100
		sketchBytes2     = 50
		expectedProj1    = 2*metricBucketRowFixedBytes + sketchBytes1 + sketchBytes2
		expectedProj2    = 3 * metricBucketRowFixedBytes
	)

	require.NoError(t, store.withWriteRollupPartitionUsage(res1h, "2026-01", func(db *sql.DB) (map[string]int64, error) {
		tx, txErr := db.BeginTx(ctx, nil)
		if txErr != nil {
			return nil, txErr
		}
		defer func() { _ = tx.Rollback() }()

		if _, execErr := tx.ExecContext(ctx, `
			INSERT INTO metric_series (
				series_id, project_id, name, metric_type, unit, service, server_id,
				environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
			) VALUES (?, ?, ?, ?, '', '', '', '', '', '{}', ?, ?, ?)`,
			snapshotSeriesID, "1", "web.coarse_latency", "distribution",
			bytes.Repeat([]byte{1}, 16), int64(1767225600), int64(1767229200),
		); execErr != nil {
			return nil, execErr
		}
		if _, execErr := tx.ExecContext(ctx, `
			INSERT INTO metric_buckets (series_id, bucket_ts, count, sum, min, max, last, sketch)
			VALUES
				(?, 1767225600, 10, 100.0, 5.0, 20.0, 12.0, ?),
				(?, 1767229200, 5, 50.0, 4.0, 15.0, 9.0, ?),
				(?, 1767225600, 1, 1.0, 1.0, 1.0, 1.0, NULL),
				(?, 1767229200, 2, 2.0, 1.0, 1.0, 1.0, NULL),
				(?, 1767232800, 3, 3.0, 1.0, 1.0, 1.0, NULL)`,
			snapshotSeriesID, bytes.Repeat([]byte("S"), sketchBytes1),
			snapshotSeriesID, bytes.Repeat([]byte("T"), sketchBytes2),
			proj2SeriesID,
			proj2SeriesID,
			proj2SeriesID,
		); execErr != nil {
			return nil, execErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return nil, commitErr
		}
		return map[string]int64{
			"1": expectedProj1,
			"2": expectedProj2,
		}, nil
	}))

	computed, err := store.computeRollupPeriodUsage(ctx, "1h", "2026-01")
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{
		"1": expectedProj1,
		"2": expectedProj2,
	}, computed)

	// Verify key namespace isolation: rollup key never collides with day key.
	rollupKey := rollupHandleKey("1h", "2026-01")
	assert.Equal(t, "rollup:1h:2026-01", rollupKey)
	assert.NotEqual(t, "2026-01-01", rollupKey)

	// Live serialized write+delta accounting must match ReconcileProjectUsage byte-for-byte.
	withRollupProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	withRollupProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, dailyProj1Before+expectedProj1, withRollupProj1)
	assert.Equal(t, dailyProj2Before+expectedProj2, withRollupProj2)

	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledProj1, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	reconciledProj2, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, withRollupProj1, reconciledProj1)
	assert.Equal(t, withRollupProj2, reconciledProj2)

	// Restart store and verify warmProjectUsage rebuilds daily + coarse totals exactly.
	require.NoError(t, store.Close())
	reopened := openTestUsageStore(t, dataDir, 30)
	defer func() { _ = reopened.Close() }()

	warmedProj1, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	warmedProj2, err := reopened.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, withRollupProj1, warmedProj1)
	assert.Equal(t, withRollupProj2, warmedProj2)

	// Pruning the daily partition leaves the coarse rollup contribution intact.
	require.NoError(t, reopened.pruneDay("2026-01-01"))
	afterDayPruneProj1, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	afterDayPruneProj2, err := reopened.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, int64(expectedProj1), afterDayPruneProj1)
	assert.Equal(t, int64(expectedProj2), afterDayPruneProj2)

	// Reopening with 0 daily partitions and 1 coarse partition still warms accurately.
	require.NoError(t, reopened.Close())
	coarseOnly := openTestUsageStore(t, dataDir, 30)
	defer func() { _ = coarseOnly.Close() }()

	coarseOnlyProj1, err := coarseOnly.ProjectRetainedBytes("1")
	require.NoError(t, err)
	coarseOnlyProj2, err := coarseOnly.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Equal(t, int64(expectedProj1), coarseOnlyProj1)
	assert.Equal(t, int64(expectedProj2), coarseOnlyProj2)

	// Pruning the coarse period drops its usage contribution to zero, matching ReconcileProjectUsage.
	require.NoError(t, coarseOnly.pruneRollupPeriod("1h", "2026-01"))
	afterRollupPruneProj1, err := coarseOnly.ProjectRetainedBytes("1")
	require.NoError(t, err)
	afterRollupPruneProj2, err := coarseOnly.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Zero(t, afterRollupPruneProj1)
	assert.Zero(t, afterRollupPruneProj2)

	require.NoError(t, coarseOnly.ReconcileProjectUsage(ctx))
	finalProj1, err := coarseOnly.ProjectRetainedBytes("1")
	require.NoError(t, err)
	finalProj2, err := coarseOnly.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.Zero(t, finalProj1)
	assert.Zero(t, finalProj2)
}

func TestProjectUsageConcurrentWarmupAndRollupWritesNeverDoubleCount(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestUsageStore(t, dataDir, 30)
	defer func() { _ = store.Close() }()

	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)

	// Seed the series snapshot row once before concurrent bucket writes.
	const seriesID = int64(8101)
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-02", func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO metric_series (
				series_id, project_id, name, metric_type, unit, service, server_id,
				environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
			) VALUES (?, '1', 'web.concurrent_rollup', 'distribution', '', '', '', '', '', '{}', ?, 1769904000, 1769904000)`,
			seriesID, bytes.Repeat([]byte{2}, 16),
		)
		return err
	}))

	const (
		numWriters    = 4
		writesPerWork = 15
		sketchLen     = 48
		bytesPerRow   = metricBucketRowFixedBytes + sketchLen
	)

	stopWarmup := make(chan struct{})
	errCh := make(chan error, 32)
	var warmupWG sync.WaitGroup
	for range 2 {
		warmupWG.Go(func() {
			for {
				select {
				case <-stopWarmup:
					return
				default:
				}
				if err := store.warmProjectUsageRollupPeriod(ctx, "1h", "2026-02"); err != nil {
					errCh <- err
					return
				}
			}
		})
	}

	var writerWG sync.WaitGroup
	for worker := range numWriters {
		writerWG.Go(func() {
			for iter := range writesPerWork {
				bucketTS := int64(1769904000 + (worker*writesPerWork+iter)*3600)
				if err := store.withWriteRollupPartitionUsage(res1h, "2026-02", func(db *sql.DB) (map[string]int64, error) {
					tx, txErr := db.BeginTx(ctx, nil)
					if txErr != nil {
						return nil, txErr
					}
					defer func() { _ = tx.Rollback() }()
					if _, execErr := tx.ExecContext(ctx, `
						INSERT INTO metric_buckets (series_id, bucket_ts, count, sum, min, max, last, sketch)
						VALUES (?, ?, 1, 1.0, 1.0, 1.0, 1.0, ?)`,
						seriesID, bucketTS, bytes.Repeat([]byte("K"), sketchLen),
					); execErr != nil {
						return nil, execErr
					}
					if commitErr := tx.Commit(); commitErr != nil {
						return nil, commitErr
					}
					return map[string]int64{"1": bytesPerRow}, nil
				}); err != nil {
					errCh <- err
					return
				}
			}
		})
	}

	writerWG.Wait()
	close(stopWarmup)
	warmupWG.Wait()
	close(errCh)

	for runErr := range errCh {
		require.NoError(t, runErr)
	}

	expectedTotal := int64(numWriters * writesPerWork * bytesPerRow)
	liveTotal, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, expectedTotal, liveTotal, "concurrent warmup + serialized rollup writes must never double-count")

	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledTotal, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, expectedTotal, reconciledTotal)
}
