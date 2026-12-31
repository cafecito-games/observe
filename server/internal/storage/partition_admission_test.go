// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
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
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

func findLabeledSampleValue(samples []selfmetrics.Sample, want map[string]string) (float64, bool) {
	for _, sample := range samples {
		if len(sample.Attributes) != len(want) {
			continue
		}
		matched := true
		for key, wantVal := range want {
			if sample.Attributes[key] != wantVal {
				matched = false
				break
			}
		}
		if matched {
			return sample.Value, true
		}
	}
	return 0, false
}

func sumPartitionMetricResolutions(t *testing.T, store *Store, day string) (sum10s, sum1m float64) {
	t.Helper()
	err := store.withReadPartition(day, func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COALESCE(SUM(sum), 0) FROM metric_buckets_10s`).Scan(&sum10s); err != nil {
			return err
		}
		return db.QueryRow(`SELECT COALESCE(SUM(sum), 0) FROM metric_buckets_1m`).Scan(&sum1m)
	})
	require.NoError(t, err)
	return sum10s, sum1m
}

func TestPartitionAdmission_PrimaryRepro_RollupDivergencePrevented(t *testing.T) {
	t.Parallel()

	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 20 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return today }
	ctx := context.Background()

	// Ingest +10 into yesterday and seal.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "orders.total",
			Type:      model.MetricTypeCounter,
			Value:     10,
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, today, nil))

	// Attempt to ingest +90 into already-sealed yesterday, flush, and run maintenance again.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday.Add(5 * time.Minute),
		Metrics: []model.MetricSample{{
			Timestamp: yesterday.Add(5 * time.Minute),
			ProjectID: "1",
			Name:      "orders.total",
			Type:      model.MetricTypeCounter,
			Value:     90,
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, today, nil))

	sum10s, sum1m := sumPartitionMetricResolutions(t, store, yesterday.Format(dayLayout))
	assert.InDelta(t, 10.0, sum10s, 1e-9, "sealed partition 10s sum must not accept post-seal writes")
	assert.InDelta(t, 10.0, sum1m, 1e-9, "sealed partition 1m rollup sum must stay equal to 10s sum")

	envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDaySealed,
	})
	require.True(t, ok)
	assert.InDelta(t, 1.0, envCount, 1e-9)

	itemCount, ok := findLabeledSampleValue(store.StorageItemsRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDaySealed,
		"kind":       admissionItemKindMetric,
	})
	require.True(t, ok)
	assert.InDelta(t, 1.0, itemCount, 1e-9)
}

func TestPartitionAdmission_PrimaryRepro_PrunedDayNeverRecreatedAcrossRestart(t *testing.T) {
	t.Parallel()

	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 50000,
		FlushInterval:       20 * time.Millisecond,
	}

	store, err := Open(cfg, testProjects(), WithClock(func() time.Time { return today }))
	require.NoError(t, err)
	ctx := context.Background()

	yesterdayEnv := &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "pressure.counter",
			Type:      model.MetricTypeCounter,
			Value:     42,
		}},
	}
	require.NoError(t, store.Ingest(ctx, yesterdayEnv))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    today,
		Metrics: []model.MetricSample{{
			Timestamp: today,
			ProjectID: "1",
			Name:      "pressure.counter",
			Type:      model.MetricTypeCounter,
			Value:     1,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Disk-pressure prune with archiver == nil and RequireBeforeDelete == false:
	// deletes unsealed, in-retention yesterday and persists a durable prune tombstone.
	pruned, _, err := store.PruneForDiskPressure(ctx, today, nil, 1)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	_, statErr := os.Stat(store.partitionPath(yesterday.Format(dayLayout)))
	require.True(t, os.IsNotExist(statErr), "yesterday partition must be unlinked")
	assert.False(t, store.loadArchiveManifest(ctx)[yesterday.Format(dayLayout)].sealed,
		"archiver == nil disk pressure prune does not write an archive_manifest seal row")

	require.NoError(t, store.Close())

	// Reopen and replay yesterday's envelope: partition must NOT be recreated.
	reopened, err := Open(cfg, testProjects(), WithClock(func() time.Time { return today }))
	require.NoError(t, err)
	defer func() { require.NoError(t, reopened.Close()) }()

	require.NoError(t, reopened.Ingest(ctx, yesterdayEnv))
	require.NoError(t, reopened.Flush(ctx))

	_, statErr = os.Stat(reopened.partitionPath(yesterday.Format(dayLayout)))
	assert.True(t, os.IsNotExist(statErr), "replaying a pruned day must never recreate its partition file")
	assert.Zero(t, reopened.EnvelopesAccepted())

	envCount, ok := findLabeledSampleValue(reopened.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDayPruned,
	})
	require.True(t, ok)
	assert.InDelta(t, 1.0, envCount, 1e-9)
}

func TestPartitionAdmission_RetentionCutoffExactBoundaryAndServerClockAuthority(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 15, 30, 0, 0, time.UTC)
	cutoff := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC) // 2026-12-10 00:00Z - 14d

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 20 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return now }
	ctx := context.Background()

	// Strictly before cutoff (even with producer SentAt claiming today) must be rejected
	// without creating a partition file or metric_series row.
	beforeCutoff := cutoff.Add(-time.Nanosecond)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{{
			Timestamp: beforeCutoff,
			ProjectID: "1",
			Name:      "stale.series",
			Type:      model.MetricTypeCounter,
			Value:     5,
		}},
	}))
	// Zero item timestamp falling back to stale SentAt must also be evaluated against server now.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    beforeCutoff,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Level:     "info",
			Body:      "stale fallback log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	_, statErr := os.Stat(store.partitionPath(beforeCutoff.Format(dayLayout)))
	assert.True(t, os.IsNotExist(statErr), "rejected before-retention write must not create partition file")
	assert.Zero(t, store.SeriesCount(), "rejected metric must not create metric_series row")
	assert.Zero(t, store.EnvelopesAccepted())

	// Exactly at cutoff (oldest retained UTC day start) must succeed.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    cutoff,
		Metrics: []model.MetricSample{{
			Timestamp: cutoff,
			ProjectID: "1",
			Name:      "boundary.series",
			Type:      model.MetricTypeCounter,
			Value:     7,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	_, statErr = os.Stat(store.partitionPath(cutoff.Format(dayLayout)))
	require.NoError(t, statErr, "timestamp at exact retention cutoff must be admitted")
	assert.Equal(t, 1, store.SeriesCount())
	assert.Equal(t, int64(1), store.EnvelopesAccepted())

	envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonBeforeRetention,
	})
	require.True(t, ok)
	assert.InDelta(t, 2.0, envCount, 1e-9)
}

func TestPartitionAdmission_FutureBoundaryAndUTCMidnightCap(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("same day exact timestamp before rounding and far future", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 10, 12, 0, 5, 0, time.UTC)
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 14
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return now }

		// Exact future bound (now + 5m = 12:05:05Z) is admitted.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics: []model.MetricSample{{
				Timestamp: now.Add(DefaultFutureTimestampTolerance),
				ProjectID: "1",
				Name:      "clock.skew.ok",
				Type:      model.MetricTypeGauge,
				Value:     1,
			}},
		}))
		// 12:05:06Z rounds down to 10s bucket 12:05:00Z <= 12:05:05Z, so checking
		// the exact timestamp before rounding MUST reject it.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics: []model.MetricSample{{
				Timestamp: now.Add(DefaultFutureTimestampTolerance + time.Second),
				ProjectID: "1",
				Name:      "clock.skew.pre_round",
				Type:      model.MetricTypeGauge,
				Value:     2,
			}},
		}))
		// Far future day must be rejected and never create a partition.
		farFuture := now.Add(48 * time.Hour)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{{
				Timestamp: farFuture,
				ProjectID: "1",
				Level:     "info",
				Body:      "future log",
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		_, statErr := os.Stat(store.partitionPath(farFuture.Format(dayLayout)))
		assert.True(t, os.IsNotExist(statErr), "far-future timestamp must not create partition file")
		assert.Equal(t, int64(1), store.EnvelopesAccepted())
		assert.Equal(t, 1, store.SeriesCount(), "rejected metric must not mint series")

		envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonFutureTimestamp,
		})
		require.True(t, ok)
		assert.InDelta(t, 2.0, envCount, 1e-9)
	})

	t.Run("23:59:59 plus 2s within tolerance is capped at UTC midnight", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 10, 23, 59, 59, 0, time.UTC)
		tomorrow := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 14
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return now }

		// Last nanosecond of today is admitted on today's partition.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{{
				Timestamp: tomorrow.Add(-time.Nanosecond),
				ProjectID: "1",
				Level:     "info",
				Body:      "today final ns",
			}},
		}))
		// Exact UTC midnight (00:00:00Z tomorrow, +1s) is rejected.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{{
				Timestamp: tomorrow,
				ProjectID: "1",
				Level:     "info",
				Body:      "tomorrow exact midnight",
			}},
		}))
		// 23:59:59 + 2s (= 00:00:01Z tomorrow, well within 5m tolerance) is rejected
		// and must NOT create tomorrow's partition.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics: []model.MetricSample{{
				Timestamp: now.Add(2 * time.Second),
				ProjectID: "1",
				Name:      "midnight.crossing",
				Type:      model.MetricTypeCounter,
				Value:     1,
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		_, todayErr := os.Stat(store.partitionPath("2026-12-10"))
		require.NoError(t, todayErr)
		_, tomorrowErr := os.Stat(store.partitionPath("2026-12-11"))
		assert.True(t, os.IsNotExist(tomorrowErr), "23:59:59 + 2s must never create tomorrow's partition")
		assert.Equal(t, int64(1), store.EnvelopesAccepted())
		assert.Zero(t, store.SeriesCount())

		envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonFutureTimestamp,
		})
		require.True(t, ok)
		assert.InDelta(t, 2.0, envCount, 1e-9)
	})
}

func TestPartitionAdmission_OrdinaryLateArrivalIntoUnsealedPartitionSucceeds(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	yesterday := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	threeDaysAgo := time.Date(2026, 12, 7, 8, 30, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 20 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return now }
	ctx := context.Background()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "late.unsealed.metric",
			Type:      model.MetricTypeCounter,
			Value:     12,
		}},
		Logs: []model.LogRecord{{
			Timestamp: threeDaysAgo,
			ProjectID: "1",
			Level:     "info",
			Body:      "late arrival into unsealed partition",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	assert.Equal(t, int64(1), store.EnvelopesAccepted())
	assert.Empty(t, store.StorageEnvelopesRejectedSamples())

	logs, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    threeDaysAgo.Add(-time.Minute),
		To:      threeDaysAgo.Add(time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, logs.Logs, 1)
	assert.Equal(t, "late arrival into unsealed partition", logs.Logs[0].Body)

	metrics, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "late.unsealed.metric",
		From:         yesterday.Add(-time.Minute),
		To:           yesterday.Add(time.Minute),
		Step:         10 * time.Second,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	require.Len(t, metrics.Series, 1)
	require.Len(t, metrics.Series[0].Points, 1)
	assert.InDelta(t, 12.0, metrics.Series[0].Points[0].Values["sum"], 1e-9)
}

func TestPartitionAdmission_ManifestLoadFailureFailsClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("archive_manifest table unreadable refuses write", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 14
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return now }

		store.metaWriteMu.Lock()
		_, err := store.metaWriteDB.ExecContext(ctx, `DROP TABLE archive_manifest;`)
		store.metaWriteMu.Unlock()
		require.NoError(t, err)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Metrics: []model.MetricSample{{
				Timestamp: now,
				ProjectID: "1",
				Name:      "manifest.fail.metric",
				Type:      model.MetricTypeCounter,
				Value:     1,
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		_, statErr := os.Stat(store.partitionPath(now.Format(dayLayout)))
		assert.True(t, os.IsNotExist(statErr), "manifest load failure must refuse write without creating partition")
		assert.Zero(t, store.SeriesCount())
		assert.Zero(t, store.EnvelopesAccepted())

		envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonManifestUnavailable,
		})
		require.True(t, ok)
		assert.InDelta(t, 1.0, envCount, 1e-9)
	})

	t.Run("pruned_partition_days table unreadable refuses write", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 14
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return now }

		store.metaWriteMu.Lock()
		_, err := store.metaWriteDB.ExecContext(ctx, `DROP TABLE pruned_partition_days;`)
		store.metaWriteMu.Unlock()
		require.NoError(t, err)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Logs: []model.LogRecord{{
				Timestamp: now,
				ProjectID: "1",
				Level:     "info",
				Body:      "must fail closed",
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		_, statErr := os.Stat(store.partitionPath(now.Format(dayLayout)))
		assert.True(t, os.IsNotExist(statErr))
		assert.Zero(t, store.EnvelopesAccepted())

		itemCount, ok := findLabeledSampleValue(store.StorageItemsRejectedSamples(), map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonManifestUnavailable,
			"kind":       admissionItemKindLog,
		})
		require.True(t, ok)
		assert.InDelta(t, 1.0, itemCount, 1e-9)
	})
}

func TestPartitionAdmission_WholeEnvelopeRejectionZeroEffectsAndReplayInvariance(t *testing.T) {
	t.Parallel()

	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 20 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return today }
	ctx := context.Background()

	// Seed and seal yesterday.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Logs: []model.LogRecord{{
			Timestamp: yesterday,
			ProjectID: "1",
			Level:     "info",
			Body:      "yesterday seed",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, today, nil))

	baselineAccepted := store.EnvelopesAccepted()
	require.Equal(t, int64(1), baselineAccepted)

	liveCh, unsubscribe := store.SubscribeLogs()
	defer unsubscribe()

	mixedRejected := &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "evt-mixed-1",
		SentAt:    today,
		Metrics: []model.MetricSample{
			{
				Timestamp: yesterday.Add(time.Minute), // violating item (sealed day)
				ProjectID: "1",
				Name:      "violating.metric",
				Type:      model.MetricTypeCounter,
				Value:     10,
			},
			{
				Timestamp: today, // valid item, sacrificed
				ProjectID: "1",
				Name:      "sacrificed.metric",
				Type:      model.MetricTypeCounter,
				Value:     20,
			},
		},
		Logs: []model.LogRecord{
			{Timestamp: today, ProjectID: "1", Level: "info", Body: "sacrificed log 1"},
			{Timestamp: today, ProjectID: "1", Level: "warn", Body: "sacrificed log 2"},
		},
		Events: []model.EventRecord{{
			EventID:    "evt-mixed-1",
			GroupID:    "grp-mixed-1",
			Timestamp:  today,
			ProjectID:  "1",
			Level:      "error",
			Title:      "sacrificed crash",
			RawPayload: []byte(`{"event_id":"evt-mixed-1"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:   "evt-mixed-1",
			ProjectID: "1",
			Timestamp: today,
			Filename:  "crash.bin",
			Data:      []byte("attachment-bytes"),
		}},
		Feedback: []model.FeedbackRecord{{
			ID:        "fb-mixed-1",
			ProjectID: "1",
			Timestamp: today,
			Name:      "player",
			Message:   "sacrificed feedback",
			Payload:   []byte(`{}`),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:    "tx-mixed-1",
			TraceID:    "0123456789abcdef0123456789abcdef",
			SpanID:     "0123456789abcdef",
			Timestamp:  today,
			ProjectID:  "1",
			Name:       "GET /checkout",
			Op:         "http.server",
			Status:     "ok",
			DurationMs: 12.5,
			RawPayload: []byte(`{"event_id":"tx-mixed-1"}`),
		}},
		Sessions: []model.SessionUpdate{{
			ProjectID: "1",
			Timestamp: today,
			Status:    "ok",
			Release:   "1.0.0",
		}},
		ClientReports: []model.ClientReportDiscard{{
			ProjectID: "1",
			Reason:    "queue_overflow",
			Category:  "error",
			Quantity:  5,
		}},
		UnknownItems: 2,
	}

	const replays = 3
	for range replays {
		require.NoError(t, store.Ingest(ctx, mixedRejected))
		require.NoError(t, store.Flush(ctx))
	}

	// Zero SSE live log publications across all replays.
	select {
	case rec := <-liveCh:
		t.Fatalf("unexpected live log broadcast from rejected envelope: %+v", rec)
	default:
	}

	// Zero persisted telemetry, zero partition creation, zero series rows,
	// zero issue groups, zero attachments, zero counter drift.
	_, todayPartErr := os.Stat(store.partitionPath(today.Format(dayLayout)))
	assert.True(t, os.IsNotExist(todayPartErr), "today partition must not be created by rejected envelopes")
	_, attErr := os.Stat(store.attachmentsDirForDay(today.Format(dayLayout)))
	assert.True(t, os.IsNotExist(attErr), "today attachments dir must not be created by rejected envelopes")
	assert.Zero(t, store.SeriesCount(), "neither violating nor valid metric may mint a series row")

	issues, err := store.ListIssues(ctx, model.IssueQuery{Project: "1"})
	require.NoError(t, err)
	assert.Empty(t, issues, "rejected envelope must not upsert issue_groups")

	assert.Equal(t, baselineAccepted, store.EnvelopesAccepted(), "rejected envelopes must not increment EnvelopesAccepted")
	assert.Zero(t, store.UnknownItems())
	assert.Empty(t, store.SDKDiscardsSnapshot())

	envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDaySealed,
	})
	require.True(t, ok)
	assert.InDelta(t, float64(replays), envCount, 1e-9)

	itemSamples := store.StorageItemsRejectedSamples()
	// Violating metric counted under day_sealed.
	violatingVal, ok := findLabeledSampleValue(itemSamples, map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDaySealed,
		"kind":       admissionItemKindMetric,
	})
	require.True(t, ok)
	assert.InDelta(t, float64(replays), violatingVal, 1e-9)

	// Valid items sacrificed counted under distinct envelope_rejected reason.
	expectedSacrificed := map[string]float64{
		admissionItemKindMetric:       1 * replays,
		admissionItemKindLog:          2 * replays,
		admissionItemKindEvent:        1 * replays,
		admissionItemKindAttachment:   1 * replays,
		admissionItemKindFeedback:     1 * replays,
		admissionItemKindTransaction:  1 * replays,
		admissionItemKindSession:      1 * replays,
		admissionItemKindClientReport: 1 * replays,
	}
	for kind, want := range expectedSacrificed {
		got, found := findLabeledSampleValue(itemSamples, map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonEnvelopeRejected,
			"kind":       kind,
		})
		require.True(t, found, "expected sacrificed item counter for kind=%s", kind)
		assert.InDelta(t, want, got, 1e-9, "unexpected sacrificed item count for kind=%s", kind)
	}
}

func TestPartitionAdmission_PruneTombstoneFailureAbortsUnlinkAndInterruptedUnlinkRetries(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	yesterdayKey := yesterday.Format(dayLayout)

	t.Run("tombstone persistence failure aborts unlink", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 30
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return today }

		ingestDayData(t, store, yesterday, 16<<10)
		ingestDayData(t, store, today, 16<<10)

		store.metaWriteMu.Lock()
		_, err := store.metaWriteDB.ExecContext(ctx, `
			CREATE TRIGGER fail_prune_tombstone
			BEFORE INSERT ON pruned_partition_days
			BEGIN
				SELECT RAISE(ABORT, 'simulated tombstone failure');
			END;
		`)
		store.metaWriteMu.Unlock()
		require.NoError(t, err)

		pruned, _, err := store.PruneForDiskPressure(ctx, today, nil, 1)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "simulated tombstone failure")
		assert.Zero(t, pruned)

		// Partition file MUST still exist because unlink was aborted.
		_, statErr := os.Stat(store.partitionPath(yesterdayKey))
		require.NoError(t, statErr, "failed tombstone persistence must abort unlink")

		// Because tombstone commit failed, closing state was rolled back and yesterday
		// is not stuck wedged in closingDays.
		store.partWriteMu.Lock()
		_, stillClosing := store.closingDays[yesterdayKey]
		store.partWriteMu.Unlock()
		assert.False(t, stillClosing)

		// Clear trigger and retry: prune now succeeds cleanly.
		store.metaWriteMu.Lock()
		_, err = store.metaWriteDB.ExecContext(ctx, `DROP TRIGGER fail_prune_tombstone;`)
		store.metaWriteMu.Unlock()
		require.NoError(t, err)

		pruned, _, err = store.PruneForDiskPressure(ctx, today, nil, 1)
		require.NoError(t, err)
		assert.Equal(t, 1, pruned)
		_, statErr = os.Stat(store.partitionPath(yesterdayKey))
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("interrupted unlink stays closed and retries cleanup", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("chmod 0500 does not block unlink as root")
		}

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 30
			cfg.FlushInterval = 20 * time.Millisecond
		})
		store.nowFunc = func() time.Time { return today }

		ingestDayData(t, store, yesterday, 16<<10)
		ingestDayData(t, store, today, 16<<10)

		// Make yesterday's attachment directory unremovable so unlink fails AFTER
		// the durable tombstone is persisted. Because attachments are removed
		// before day.db, yesterday.db remains discoverable on disk while blocked.
		attDayDir := store.attachmentsDirForDay(yesterdayKey)
		entries, err := os.ReadDir(attDayDir)
		require.NoError(t, err)
		require.NotEmpty(t, entries)
		attSubDir := filepath.Join(attDayDir, entries[0].Name())
		require.NoError(t, os.Chmod(attSubDir, 0o500))
		require.NoError(t, os.Chmod(attDayDir, 0o500))
		t.Cleanup(func() {
			_ = os.Chmod(attDayDir, 0o700)
			_ = os.Chmod(attSubDir, 0o700)
		})

		usageBeforeRetry, err := store.ProjectRetainedBytes("1")
		require.NoError(t, err)
		require.Positive(t, usageBeforeRetry)

		_, _, err = store.PruneForDiskPressure(ctx, today, nil, 1)
		require.Error(t, err, "blocked attachment directory must cause unlink error")

		// Because attachments unlink before day.db, yesterday.db is preserved
		// until attachment removal succeeds.
		_, dbStillExistsErr := os.Stat(store.partitionPath(yesterdayKey))
		require.NoError(t, dbStillExistsErr, "day.db must remain until attachment removal succeeds")

		// Tombstone is already durable, so yesterday stays closed and rejects writes.
		prunedDays, err := store.loadPrunedPartitionDaysStrict(ctx)
		require.NoError(t, err)
		assert.True(t, prunedDays[yesterdayKey], "tombstone must remain durable after interrupted unlink")

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    yesterday,
			Logs: []model.LogRecord{{
				Timestamp: yesterday,
				ProjectID: "1",
				Level:     "info",
				Body:      "must be rejected after interrupted unlink",
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		envCount, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
			"project_id": "1",
			"reason":     PartitionAdmissionReasonDayPruned,
		})
		require.True(t, ok)
		assert.InDelta(t, 1.0, envCount, 1e-9)

		// Restore permissions and exercise retry discovery through RunMaintenance.
		require.NoError(t, os.Chmod(attDayDir, 0o700))
		require.NoError(t, os.Chmod(attSubDir, 0o700))
		require.NoError(t, store.RunMaintenance(ctx, today, nil))

		_, dbAfterErr := os.Stat(store.partitionPath(yesterdayKey))
		assert.True(t, os.IsNotExist(dbAfterErr), "RunMaintenance retry must remove yesterday.db")
		_, attErr := os.Stat(attDayDir)
		assert.True(t, os.IsNotExist(attErr), "RunMaintenance retry must remove remaining attachment directory")

		usageAfterRetry, err := store.ProjectRetainedBytes("1")
		require.NoError(t, err)
		assert.Less(t, usageAfterRetry, usageBeforeRetry, "RunMaintenance retry must drop pruned day's retained usage")
	})

	t.Run("interrupted unlink after db removal still discovered by RunMaintenance and PruneForDiskPressure", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("chmod 0500 does not block unlink as root")
		}

		for _, retryVia := range []string{"RunMaintenance", "PruneForDiskPressure"} {
			t.Run(retryVia, func(t *testing.T) {
				t.Parallel()
				store := openTestStore(t, func(cfg *config.StorageConfig) {
					cfg.RetentionDays = 30
					cfg.FlushInterval = 20 * time.Millisecond
				})
				store.nowFunc = func() time.Time { return today }

				ingestDayData(t, store, yesterday, 16<<10)
				ingestDayData(t, store, today, 16<<10)

				attDayDir := store.attachmentsDirForDay(yesterdayKey)
				entries, err := os.ReadDir(attDayDir)
				require.NoError(t, err)
				require.NotEmpty(t, entries)
				attSubDir := filepath.Join(attDayDir, entries[0].Name())
				require.NoError(t, os.Chmod(attSubDir, 0o500))
				require.NoError(t, os.Chmod(attDayDir, 0o500))
				t.Cleanup(func() {
					_ = os.Chmod(attDayDir, 0o700)
					_ = os.Chmod(attSubDir, 0o700)
				})

				usageBefore, err := store.ProjectRetainedBytes("1")
				require.NoError(t, err)

				_, _, err = store.PruneForDiskPressure(ctx, today, nil, 1)
				require.Error(t, err)

				// Simulate an interrupted unlink where day.db was already
				// removed while tombstoned attachments remained on disk.
				require.NoError(t, os.Remove(store.partitionPath(yesterdayKey)))
				_, dbErr := os.Stat(store.partitionPath(yesterdayKey))
				require.True(t, os.IsNotExist(dbErr))
				_, attExistsErr := os.Stat(attDayDir)
				require.NoError(t, attExistsErr)

				require.NoError(t, os.Chmod(attDayDir, 0o700))
				require.NoError(t, os.Chmod(attSubDir, 0o700))

				if retryVia == "RunMaintenance" {
					require.NoError(t, store.RunMaintenance(ctx, today, nil))
				} else {
					pruned, _, pruneErr := store.PruneForDiskPressure(ctx, today, nil, 1)
					require.NoError(t, pruneErr)
					assert.Equal(t, 1, pruned)
				}

				_, attAfterErr := os.Stat(attDayDir)
				assert.True(t, os.IsNotExist(attAfterErr), "%s must discover and remove orphaned tombstoned attachments even without day.db", retryVia)

				usageAfter, err := store.ProjectRetainedBytes("1")
				require.NoError(t, err)
				assert.Less(t, usageAfter, usageBefore, "%s retry must remove orphaned day's retained usage", retryVia)
			})
		}
	})
}

func TestPartitionAdmission_SealClosingRaceLinearizability(t *testing.T) {
	t.Parallel()

	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	yesterdayKey := yesterday.Format(dayLayout)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 5 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return today }
	ctx := context.Background()

	// Seed initial sample on yesterday so the partition exists before racing.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "race.counter",
			Type:      model.MetricTypeCounter,
			Value:     10,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	var (
		wg               sync.WaitGroup
		stopWriters      atomic.Bool
		yesterdaySent    atomic.Int64
		todaySent        atomic.Int64
		sealErr          error
		sealFinishedOnce sync.WaitGroup
	)

	// Hammer yesterday and today concurrently while maintenance seals yesterday.
	for worker := range 4 {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for !stopWriters.Load() {
				if err := store.Ingest(ctx, &model.DecodedEnvelope{
					ProjectID: "1",
					SentAt:    yesterday.Add(time.Duration(workerID) * time.Second),
					Metrics: []model.MetricSample{{
						Timestamp: yesterday.Add(time.Duration(workerID) * time.Second),
						ProjectID: "1",
						Name:      "race.counter",
						Type:      model.MetricTypeCounter,
						Value:     1,
					}},
				}); err == nil {
					yesterdaySent.Add(1)
				}
				if err := store.Ingest(ctx, &model.DecodedEnvelope{
					ProjectID: "1",
					SentAt:    today,
					Metrics: []model.MetricSample{{
						Timestamp: today,
						ProjectID: "1",
						Name:      "today.counter",
						Type:      model.MetricTypeCounter,
						Value:     1,
					}},
				}); err == nil {
					todaySent.Add(1)
				}
			}
		}(worker)
	}

	// Let writers race briefly before and during maintenance seal.
	time.Sleep(15 * time.Millisecond)
	sealFinishedOnce.Go(func() {
		sealErr = store.RunMaintenance(ctx, today, nil)
	})
	sealFinishedOnce.Wait()
	// Keep hammering briefly post-seal to verify sealed rejections too.
	time.Sleep(15 * time.Millisecond)
	stopWriters.Store(true)
	wg.Wait()

	require.NoError(t, sealErr)
	require.NoError(t, store.Flush(ctx))

	sum10s, sum1m := sumPartitionMetricResolutions(t, store, yesterdayKey)
	assert.GreaterOrEqual(t, sum10s, 10.0)
	assert.InDelta(t, sum10s, sum1m, 1e-9,
		"every racing write must either land before closing (present in both 10s and 1m) or be rejected")

	// Today's writes must have proceeded without deadlock or rejection.
	assert.Positive(t, todaySent.Load())
	var closingRejected, sealedRejected float64
	if val, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDayClosing,
	}); ok {
		closingRejected = val
	}
	if val, ok := findLabeledSampleValue(store.StorageEnvelopesRejectedSamples(), map[string]string{
		"project_id": "1",
		"reason":     PartitionAdmissionReasonDaySealed,
	}); ok {
		sealedRejected = val
	}
	assert.InDelta(t, float64(yesterdaySent.Load()), (sum10s-10.0)+closingRejected+sealedRejected, 1e-9,
		"every yesterday envelope must be either committed into both resolutions or counted as rejected")
}

func TestPartitionAdmission_ClosingGuardCancellationAndPostCommitSafety(t *testing.T) {
	t.Parallel()

	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	day := yesterday.Format(dayLayout)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.FlushInterval = 20 * time.Millisecond
	})
	store.nowFunc = func() time.Time { return today }

	// Cancelled context before/during beginDayClose must never leave closingDays wedged.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	guard, err := store.beginDayClose(cancelledCtx, day)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, guard)

	store.partWriteMu.Lock()
	_, wedged := store.closingDays[day]
	store.partWriteMu.Unlock()
	assert.False(t, wedged)

	// Guard committed after durable seal stays cleared and abortIfUncommitted is a no-op.
	guard, err = store.beginDayClose(context.Background(), day)
	require.NoError(t, err)
	store.partWriteMu.Lock()
	_, marked := store.closingDays[day]
	store.partWriteMu.Unlock()
	assert.True(t, marked)

	guard.commit(store, day)
	store.partWriteMu.Lock()
	_, stillMarked := store.closingDays[day]
	store.partWriteMu.Unlock()
	assert.False(t, stillMarked)

	// Subsequent abortIfUncommitted after commit (simulating post-seal failure) is safe.
	guard.abortIfUncommitted(store, day)
	store.partWriteMu.Lock()
	_, afterAbort := store.closingDays[day]
	store.partWriteMu.Unlock()
	assert.False(t, afterAbort)
}
