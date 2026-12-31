// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type stubArchiveUploader struct {
	failPartition bool
}

func (s *stubArchiveUploader) UploadPartition(_ context.Context, _, _ string) error {
	if s.failPartition {
		return errors.New("simulated s3 auth failure")
	}
	return nil
}

func (s *stubArchiveUploader) UploadAttachments(_ context.Context, _, _ string) error {
	return nil
}

func (s *stubArchiveUploader) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}

func (s *stubArchiveUploader) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (s *stubArchiveUploader) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (s *stubArchiveUploader) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func TestStore_SelfTelemetryExemptionAndQueryability(t *testing.T) {
	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}},
		config.SystemSelfTelemetryProject(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().UTC().Truncate(10 * time.Second)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:     config.SelfTelemetryProjectID,
		SentAt:        now,
		SelfTelemetry: true,
		Metrics: []model.MetricSample{{
			Timestamp: now,
			ProjectID: config.SelfTelemetryProjectID,
			Name:      "observe.ingest.queue_depth",
			Type:      model.MetricTypeGauge,
			Value:     7,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Decision 3: self-telemetry does not increment external ingest counters.
	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Zero(t, stats.EnvelopesAccepted)
	assert.Zero(t, stats.MetricsIngested)
	assert.Zero(t, store.EnvelopesAccepted())
	assert.Zero(t, store.IngestItemCounts().Metrics)

	// Series lands under project "0" and is queryable by both "0" and slug "observe".
	for _, projFilter := range []string{"0", "observe"} {
		result, queryErr := store.QueryMetrics(ctx, model.MetricQuery{
			Project:      projFilter,
			Name:         "observe.ingest.queue_depth",
			From:         now.Add(-time.Minute),
			To:           now.Add(time.Minute),
			Step:         time.Minute,
			Aggregations: []string{"max"},
		})
		require.NoError(t, queryErr)
		require.Len(t, result.Series, 1)
		assert.InDelta(t, 7.0, result.Series[0].Summary["max"], 1e-9)
	}

	// ListProjects marks the reserved project with System: true.
	projects, err := store.ListProjects(ctx)
	require.NoError(t, err)
	require.Len(t, projects, 2)
	assert.False(t, projects[0].System)
	assert.Equal(t, "observe", projects[1].Slug)
	assert.Equal(t, "0", projects[1].ID)
	assert.True(t, projects[1].System)
}

func TestStore_MaintenanceRecordsArchiveAndRetentionMetrics(t *testing.T) {
	ctx := context.Background()
	// Seed two past days: one 5 days ago (eligible for prune) and one 1 day ago (seal + archive only).
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	oldDay := now.AddDate(0, 0, -5)
	yesterday := now.AddDate(0, 0, -1)
	clock := newMutableTestClock(oldDay.Add(time.Hour))

	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: 2,
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}},
	}, WithClock(clock.Now))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	for _, ts := range []time.Time{oldDay, yesterday} {
		clock.Set(ts.Add(time.Hour))
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{{
				Timestamp: ts,
				ProjectID: "1",
				Name:      "game.players",
				Type:      model.MetricTypeGauge,
				Value:     10,
			}},
		}))
		require.NoError(t, store.Flush(ctx))
	}
	clock.Set(now)

	// First run with failing archiver records sync failures and seals both days.
	err = store.RunMaintenance(ctx, now, &stubArchiveUploader{failPartition: true})
	require.Error(t, err)

	okCount, failedCount := store.ArchiveSyncCounts()
	assert.Zero(t, okCount)
	assert.Equal(t, int64(2), failedCount)

	sealHist := store.SealDurationSnapshot()
	require.NotNil(t, sealHist)
	assert.Equal(t, uint64(2), sealHist.Count)

	// Old day was pruned (RequireBeforeDelete is false).
	prunedSamples := store.RetentionPrunedSamples()
	require.Len(t, prunedSamples, 1)
	assert.Equal(t, "partition", prunedSamples[0].Attributes["kind"])
	assert.InDelta(t, 1.0, prunedSamples[0].Value, 1e-9)

	// Second run with working archiver succeeds for yesterday's sealed partition.
	require.NoError(t, store.RunMaintenance(ctx, now, &stubArchiveUploader{failPartition: false}))
	okCount, failedCount = store.ArchiveSyncCounts()
	assert.Equal(t, int64(1), okCount)
	assert.Equal(t, int64(2), failedCount)
}

func TestStore_SpanMetricsSelfTelemetrySamples(t *testing.T) {
	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().UTC().Truncate(10 * time.Second)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Transactions: []model.TransactionRecord{
			{
				EventID:    "sm-tx-1",
				TraceID:    "sm-trace-1",
				SpanID:     "sm-span-1",
				Timestamp:  now,
				Name:       "GET /health",
				Route:      "/health",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 25,
				RawPayload: []byte(`{"type":"transaction"}`),
			},
			{
				EventID:    "sm-tx-2",
				TraceID:    "sm-trace-2",
				SpanID:     "sm-span-2",
				Timestamp:  now,
				Name:       "GET /nodur",
				Route:      "/nodur",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 0,
				RawPayload: []byte(`{"type":"transaction"}`),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	derived := sampleCountMap(store.SpanMetricsDerivedSamples(), "metric")
	assert.Equal(t, int64(2), derived[config.SpanCallsMetricName])
	assert.Equal(t, int64(1), derived[config.SpanDurationMetricName])

	dropped := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
	assert.Equal(t, int64(1), dropped[SpanMetricDropReasonNoDuration])

	routes := sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")
	assert.Equal(t, int64(2), routes["1"])
}
