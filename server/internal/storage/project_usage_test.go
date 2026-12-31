// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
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

func openTestUsageStore(t *testing.T, dataDir string, retentionDays int) *Store {
	t.Helper()
	store := openTestUsageStoreWithoutWarmupWait(t, dataDir, retentionDays)
	// Open rebuilds per-project usage in the background; these tests assert on
	// the rebuilt totals, so wait for it. A rebuild that fails leaves
	// accounting unavailable, which some tests assert on directly.
	_ = store.WaitForProjectUsageWarmup(t.Context())
	return store
}

func openTestUsageStoreWithoutWarmupWait(t *testing.T, dataDir string, retentionDays int) *Store {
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
	store, err := Open(cfg, projects)
	require.NoError(t, err)
	return store
}

func TestProjectUsageAllItemTypesAndRestartParity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestUsageStore(t, dataDir, 14)

	dayOne := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	dayTwo := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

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
	store := openTestUsageStore(t, dataDir, 5)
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

	today := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	midDay := today.AddDate(0, 0, -2) // past day -> sealed, kept
	oldDay := today.AddDate(0, 0, -8) // older than 5-day retention -> pruned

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
	store := openTestUsageStore(t, dataDir, 14)
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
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
	})
	require.NoError(t, err)
	_ = store.WaitForProjectUsageWarmup(t.Context())
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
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
	store := openTestUsageStore(t, dataDir, 14)

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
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
	store := openTestUsageStore(t, dataDir, 14)

	// Block partition creation for 2026-12-16 by creating a directory at the .db path.
	retryDay := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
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
	store := openTestUsageStore(t, dataDir, 14)

	olderDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	newerDay := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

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
	store := openTestUsageStore(t, dataDir, 14)

	day := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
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
