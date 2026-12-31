// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDeleteMetricsByEnvironmentAndName(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "host.load.1m", Type: model.MetricTypeGauge, Value: 1.5, Environment: "prod", Release: "v1.0.0"},
			{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "host.load.1m", Type: model.MetricTypeGauge, Value: 1.7, Environment: "production", Release: "v1.0.0"},
			{Timestamp: day1, ProjectID: "game-server", Name: "f1.probe.count", Type: model.MetricTypeCounter, Value: 1, Environment: "f1-probe", Release: "v1.0.0"},
			{Timestamp: day2, ProjectID: "game-server", Name: "host.load.1m", Type: model.MetricTypeGauge, Value: 2.0, Environment: "prod", Release: "v1.0.0"},
		},
	}))
	// Same mistagged environment in project 2 must remain completely untouched.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-client",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-client", Name: "host.load.1m", Type: model.MetricTypeGauge, Value: 9.9, Environment: "prod", Release: "v1.0.0"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Seal day1 so we verify sealed partitions (1m rollups + partition metric_series snapshot) are handled.
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	// 1. Dry-run partial window deletion on day1 for prod: series still has data on day2, so SeriesPruned == 0.
	dryPartial, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1.Add(-time.Minute),
		To:          day1.Add(time.Minute),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.True(t, dryPartial.DryRun)
	assert.Equal(t, "1", dryPartial.ProjectID)
	assert.Equal(t, 1, dryPartial.SeriesMatched)
	assert.Equal(t, 0, dryPartial.SeriesPruned)
	assert.Equal(t, int64(1), dryPartial.Buckets10sDeleted)
	assert.Equal(t, int64(1), dryPartial.Buckets1mDeleted)
	assert.Equal(t, 1, dryPartial.PartitionsAffected)

	// 2. Actual partial window deletion on day1: removes day1 points but preserves series metadata because day2 remains.
	actualPartial, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1.Add(-time.Minute),
		To:          day1.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.False(t, actualPartial.DryRun)
	assert.Equal(t, 0, actualPartial.SeriesPruned)
	assert.Equal(t, int64(1), actualPartial.Buckets10sDeleted)
	assert.Equal(t, int64(1), actualPartial.Buckets1mDeleted)

	// day1 query for prod is now empty, day2 query for prod still returns data.
	resDay1, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "game-server",
		Name:    "host.load.1m",
		From:    day1.Add(-time.Minute),
		To:      day1.Add(time.Minute),
		Where:   map[string]string{"environment": "prod"},
	})
	require.NoError(t, err)
	assert.Empty(t, resDay1.Series)

	resDay2, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "game-server",
		Name:    "host.load.1m",
		From:    day2.Add(-time.Minute),
		To:      day2.Add(time.Minute),
		Where:   map[string]string{"environment": "prod"},
	})
	require.NoError(t, err)
	require.Len(t, resDay2.Series, 1)

	// 3. Delete remaining prod points on day2 -> series now has 0 points across all partitions and is pruned.
	actualRest, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day2.Add(-time.Minute),
		To:          day2.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, actualRest.SeriesMatched)
	assert.Equal(t, 1, actualRest.SeriesPruned)
	assert.Equal(t, int64(1), actualRest.Buckets10sDeleted)

	// 4. Delete stray metric by name without environment or time range.
	byName, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "f1.probe.count",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, byName.SeriesMatched)
	assert.Equal(t, 1, byName.SeriesPruned)
	assert.Equal(t, int64(1), byName.Buckets10sDeleted)
	assert.Equal(t, int64(1), byName.Buckets1mDeleted)

	// Verify ListMetricNames for project 1 only has host.load.1m with environment=["production"].
	namesProj1, err := store.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	require.Len(t, namesProj1, 1)
	assert.Equal(t, "host.load.1m", namesProj1[0].Name)
	assert.Equal(t, []string{"production"}, namesProj1[0].Attributes["environment"])

	// Verify project 2's prod series is untouched.
	namesProj2, err := store.ListMetricNames(ctx, "game-client")
	require.NoError(t, err)
	require.Len(t, namesProj2, 1)
	assert.Equal(t, []string{"prod"}, namesProj2[0].Attributes["environment"])

	// Verify re-ingesting a pruned series works cleanly (caches stay consistent).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day2,
		Metrics: []model.MetricSample{
			{Timestamp: day2.Add(time.Minute), ProjectID: "game-server", Name: "f1.probe.count", Type: model.MetricTypeCounter, Value: 5, Environment: "f1-probe", Release: "v1.0.0"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	reingested, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "game-server",
		Name:    "f1.probe.count",
		From:    day2,
		To:      day2.Add(2 * time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, reingested.Series, 1)
}

func TestDeleteLogsUpdatesFTSAndFacets(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Logs: []model.LogRecord{
			{Timestamp: base, ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "f1-probe", Release: "v1.0.0", Body: "uniqueprobealpha started"},
			{Timestamp: base.Add(time.Minute), ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "production", Release: "v1.0.0", Body: "uniqueprobealpha prod"},
		},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-client",
		SentAt:    base,
		Logs: []model.LogRecord{
			{Timestamp: base, ProjectID: "game-client", Level: "info", Severity: 9, Service: "client", Environment: "f1-probe", Release: "v1.0.0", Body: "uniqueprobealpha client"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	dryRes, err := store.DeleteLogs(ctx, model.LogDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(2 * time.Minute),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.True(t, dryRes.DryRun)
	assert.Equal(t, int64(1), dryRes.LogsDeleted)
	assert.Equal(t, 1, dryRes.PartitionsAffected)

	res, err := store.DeleteLogs(ctx, model.LogDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(2 * time.Minute),
	})
	require.NoError(t, err)
	assert.False(t, res.DryRun)
	assert.Equal(t, int64(1), res.LogsDeleted)
	assert.Equal(t, 1, res.PartitionsAffected)

	// FTS5 search must only return the production log for project 1.
	page, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "game-server",
		From:    base.Add(-time.Minute),
		To:      base.Add(5 * time.Minute),
		Search:  "uniqueprobealpha",
	})
	require.NoError(t, err)
	require.Len(t, page.Logs, 1)
	assert.Equal(t, "production", page.Logs[0].Environment)

	// Project 2's f1-probe log is untouched.
	page2, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "game-client",
		From:    base.Add(-time.Minute),
		To:      base.Add(5 * time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, page2.Logs, 1)
	assert.Equal(t, "f1-probe", page2.Logs[0].Environment)
}

func TestDeleteEventsReconcilesIssueGroupsAndAttachments(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Events: []model.EventRecord{
			// Group only in f1-probe -> should be deleted completely.
			{EventID: "ev-probe-only", GroupID: "grp-probe-only", Timestamp: base, ProjectID: "game-server", Level: "error", Environment: "f1-probe", Release: "v1.0.0", Title: "Probe failure"},
			// Group with both production and f1-probe -> should be updated, not deleted.
			{EventID: "ev-mixed-prod", GroupID: "grp-mixed", Timestamp: base, ProjectID: "game-server", Level: "error", Environment: "production", Release: "v1.0.0", Title: "Mixed failure"},
			{EventID: "ev-mixed-probe", GroupID: "grp-mixed", Timestamp: base.Add(time.Minute), ProjectID: "game-server", Level: "error", Environment: "f1-probe", Release: "v1.0.1", Title: "Mixed failure"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "ev-probe-only", ProjectID: "game-server", Timestamp: base, Filename: "probe.txt", ContentType: "text/plain", Data: []byte("probe-bytes")},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Confirm attachment exists on disk before deletion.
	attMeta, _, err := store.GetAttachment(ctx, "ev-probe-only", "probe.txt")
	require.NoError(t, err)
	attDiskPath := filepath.Join(store.cfg.DataDir, filepath.FromSlash(attMeta.RelPath))
	_, statErr := os.Stat(attDiskPath)
	require.NoError(t, statErr)

	// Dry-run check.
	dryRes, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(5 * time.Minute),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), dryRes.EventsDeleted)
	assert.Equal(t, int64(1), dryRes.AttachmentsDeleted)
	assert.Equal(t, 1, dryRes.IssueGroupsDeleted)
	assert.Equal(t, 1, dryRes.IssueGroupsUpdated)

	// Actual delete.
	res, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(5 * time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.EventsDeleted)
	assert.Equal(t, int64(1), res.AttachmentsDeleted)
	assert.Equal(t, 1, res.IssueGroupsDeleted)
	assert.Equal(t, 1, res.IssueGroupsUpdated)

	// Attachment file removed from disk.
	_, statErr = os.Stat(attDiskPath)
	assert.True(t, os.IsNotExist(statErr))

	// grp-probe-only is gone.
	_, err = store.GetIssue(ctx, "grp-probe-only", 10)
	require.ErrorIs(t, err, ErrNotFound)

	// grp-mixed is recomputed from remaining production event.
	detail, err := store.GetIssue(ctx, "grp-mixed", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), detail.Issue.EventCount)
	assert.Equal(t, "ev-mixed-prod", detail.Issue.LastEventID)
	assert.Equal(t, "production", detail.Issue.LastEnv)
	assert.Equal(t, "v1.0.0", detail.Issue.LastRelease)
	require.Len(t, detail.Events, 1)
}

func TestDeleteTracesByEnvironment(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Transactions: []model.TransactionRecord{
			{EventID: "tx-probe", TraceID: "trace-1", SpanID: "span-1", Timestamp: base, ProjectID: "game-server", Name: "GET /probe", Op: "http.server", DurationMs: 5, Environment: "f1-probe"},
			{EventID: "tx-prod", TraceID: "trace-2", SpanID: "span-2", Timestamp: base.Add(time.Minute), ProjectID: "game-server", Name: "GET /ok", Op: "http.server", DurationMs: 12, Environment: "production"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	dryRes, err := store.DeleteTraces(ctx, model.TraceDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(5 * time.Minute),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryRes.TransactionsDeleted)

	res, err := store.DeleteTraces(ctx, model.TraceDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        base.Add(-time.Minute),
		To:          base.Add(5 * time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.TransactionsDeleted)
	assert.Equal(t, 1, res.PartitionsAffected)

	txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project: "game-server",
		From:    base.Add(-time.Minute),
		To:      base.Add(5 * time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "tx-prod", txs[0].EventID)
}

func TestDeleteIssueGroup(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Events: []model.EventRecord{
			{EventID: "ev-1", GroupID: "grp-del", Timestamp: base, ProjectID: "game-server", Level: "error", Environment: "f1-probe", Title: "Probe 1"},
			{EventID: "ev-2", GroupID: "grp-del", Timestamp: base.Add(time.Minute), ProjectID: "game-server", Level: "error", Environment: "f1-probe", Title: "Probe 1"},
			{EventID: "ev-keep", GroupID: "grp-keep", Timestamp: base, ProjectID: "game-server", Level: "error", Environment: "production", Title: "Keep"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "ev-1", ProjectID: "game-server", Timestamp: base, Filename: "dump.bin", Data: []byte("1234")},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Wrong project guard returns ErrNotFound and deletes nothing.
	_, err := store.DeleteIssue(ctx, "grp-del", model.IssueDeleteOptions{Project: "game-client"})
	require.ErrorIs(t, err, ErrNotFound)

	// Dry-run returns accurate counts without deleting.
	dryRes, err := store.DeleteIssue(ctx, "grp-del", model.IssueDeleteOptions{Project: "game-server", DryRun: true})
	require.NoError(t, err)
	assert.True(t, dryRes.DryRun)
	assert.False(t, dryRes.Deleted)
	assert.Equal(t, "1", dryRes.ProjectID)
	assert.Equal(t, int64(2), dryRes.EventsDeleted)
	assert.Equal(t, int64(1), dryRes.AttachmentsDeleted)
	assert.Equal(t, 1, dryRes.PartitionsAffected)

	// Actual delete removes group, events, and attachment.
	res, err := store.DeleteIssue(ctx, "grp-del", model.IssueDeleteOptions{})
	require.NoError(t, err)
	assert.False(t, res.DryRun)
	assert.True(t, res.Deleted)
	assert.Equal(t, int64(2), res.EventsDeleted)
	assert.Equal(t, int64(1), res.AttachmentsDeleted)

	_, err = store.GetIssue(ctx, "grp-del", 10)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = store.GetEvent(ctx, "ev-1")
	require.ErrorIs(t, err, ErrNotFound)

	// Unrelated group remains intact.
	kept, err := store.GetIssue(ctx, "grp-keep", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), kept.Issue.EventCount)
}

func TestDeleteMetricsSubMinuteRebuilds1mRollup(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	// Two 10s buckets in the same sealed minute (12:00:00 and 12:00:30).
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "submin.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "submin.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	// Dry-run sub-minute delete of [12:00:20, 12:00:50]: deletes 10s bucket at 12:00:30,
	// 1m bucket survives (rebuilt from 12:00:00), series survives.
	dryRes, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1.Add(20 * time.Second),
		To:          day1.Add(50 * time.Second),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryRes.Buckets10sDeleted)
	assert.Equal(t, int64(0), dryRes.Buckets1mDeleted)
	assert.Equal(t, 0, dryRes.SeriesPruned)
	assert.Equal(t, 1, dryRes.PartitionsAffected)

	// Actual sub-minute delete rebuilds the 1m rollup so >6h queries see sum=10, not 100.
	res, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1.Add(20 * time.Second),
		To:          day1.Add(50 * time.Second),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.Buckets10sDeleted)
	assert.Equal(t, int64(0), res.Buckets1mDeleted)
	assert.Equal(t, 0, res.SeriesPruned)

	// Query spanning >6h forces metric_buckets_1m selection.
	longRange, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "game-server",
		Name:         "submin.metric",
		From:         day1.Add(-4 * time.Hour),
		To:           day1.Add(4 * time.Hour),
		Step:         time.Minute,
		Aggregations: []string{"sum", "count"},
	})
	require.NoError(t, err)
	require.Len(t, longRange.Series, 1)
	require.Len(t, longRange.Series[0].Points, 1)
	assert.InDelta(t, 10.0, longRange.Series[0].Points[0].Values["sum"], 1e-9)
	assert.InDelta(t, 1.0, longRange.Series[0].Points[0].Values["count"], 1e-9)

	// Now delete the remaining 10s bucket at [12:00:00, 12:00:10] -> 1m bucket is deleted and series is pruned.
	dryRest, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1,
		To:          day1.Add(10 * time.Second),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryRest.Buckets10sDeleted)
	assert.Equal(t, int64(1), dryRest.Buckets1mDeleted)
	assert.Equal(t, 1, dryRest.SeriesPruned)

	actualRest, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1,
		To:          day1.Add(10 * time.Second),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), actualRest.Buckets10sDeleted)
	assert.Equal(t, int64(1), actualRest.Buckets1mDeleted)
	assert.Equal(t, 1, actualRest.SeriesPruned)

	names, err := store.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestDeleteEventsAndIssueCrossPartitionAttachments(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	day1 := time.Date(2026, 12, 8, 23, 59, 55, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 0, 0, 5, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day2,
		Events: []model.EventRecord{
			{EventID: "ev-midnight-1", GroupID: "grp-midnight-1", Timestamp: day1, ProjectID: "game-server", Level: "error", Environment: "f1-probe", Title: "Midnight 1"},
			{EventID: "ev-midnight-2", GroupID: "grp-midnight-2", Timestamp: day1, ProjectID: "game-server", Level: "error", Environment: "production", Title: "Midnight 2"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "ev-midnight-1", ProjectID: "game-server", Timestamp: day2, Filename: "a1.bin", Data: []byte("att1")},
			{EventID: "ev-midnight-2", ProjectID: "game-server", Timestamp: day2, Filename: "a2.bin", Data: []byte("att2")},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	att1, _, err := store.GetAttachment(ctx, "ev-midnight-1", "a1.bin")
	require.NoError(t, err)
	att1Path := filepath.Join(store.cfg.DataDir, filepath.FromSlash(att1.RelPath))

	att2, _, err := store.GetAttachment(ctx, "ev-midnight-2", "a2.bin")
	require.NoError(t, err)
	att2Path := filepath.Join(store.cfg.DataDir, filepath.FromSlash(att2.RelPath))

	// 1. DeleteEvents bounded strictly to day1 still finds and deletes attachment in day2.
	dryEv, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        day1.Add(-time.Minute),
		To:          day1.Add(time.Second),
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryEv.EventsDeleted)
	assert.Equal(t, int64(1), dryEv.AttachmentsDeleted)
	assert.Equal(t, 2, dryEv.PartitionsAffected)

	delEv, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
		From:        day1.Add(-time.Minute),
		To:          day1.Add(time.Second),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delEv.EventsDeleted)
	assert.Equal(t, int64(1), delEv.AttachmentsDeleted)
	assert.Equal(t, 2, delEv.PartitionsAffected)
	_, statErr := os.Stat(att1Path)
	assert.True(t, os.IsNotExist(statErr))
	_, _, err = store.GetAttachment(ctx, "ev-midnight-1", "a1.bin")
	require.ErrorIs(t, err, ErrNotFound)

	// 2. DeleteIssue also finds and deletes attachment in day2.
	dryIss, err := store.DeleteIssue(ctx, "grp-midnight-2", model.IssueDeleteOptions{DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryIss.EventsDeleted)
	assert.Equal(t, int64(1), dryIss.AttachmentsDeleted)
	assert.Equal(t, 2, dryIss.PartitionsAffected)

	delIss, err := store.DeleteIssue(ctx, "grp-midnight-2", model.IssueDeleteOptions{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delIss.EventsDeleted)
	assert.Equal(t, int64(1), delIss.AttachmentsDeleted)
	assert.Equal(t, 2, delIss.PartitionsAffected)
	_, statErr = os.Stat(att2Path)
	assert.True(t, os.IsNotExist(statErr))
	_, _, err = store.GetAttachment(ctx, "ev-midnight-2", "a2.bin")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestDeleteEventsReconcilesLatestIssueDisplayMetadata(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Events: []model.EventRecord{
			{EventID: "ev-old", GroupID: "grp-meta", Timestamp: base, ProjectID: "game-server", Level: "warning", Service: "api", Environment: "production", Release: "v1.0.0", Title: "Old title"},
			{EventID: "ev-new", GroupID: "grp-meta", Timestamp: base.Add(time.Minute), ProjectID: "game-server", Level: "fatal", Service: "worker", Environment: "f1-probe", Release: "v1.0.1", Title: "New title"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	_, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "f1-probe",
	})
	require.NoError(t, err)

	detail, err := store.GetIssue(ctx, "grp-meta", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), detail.Issue.EventCount)
	assert.Equal(t, "ev-old", detail.Issue.LastEventID)
	assert.Equal(t, "warning", detail.Issue.Level)
	assert.Equal(t, "Old title", detail.Issue.Title)
	assert.Equal(t, "api", detail.Issue.Service)
	assert.Equal(t, "production", detail.Issue.LastEnv)
	assert.Equal(t, "v1.0.0", detail.Issue.LastRelease)
}

func TestDeleteMetricsConcurrentIngestNeverOrphansBuckets(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := range 40 {
			_ = store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: "game-server",
				SentAt:    base.Add(time.Duration(index) * time.Second),
				Metrics: []model.MetricSample{
					{
						Timestamp:   base.Add(time.Duration(index) * time.Second),
						ProjectID:   "game-server",
						Name:        "race.metric",
						Type:        model.MetricTypeCounter,
						Value:       1,
						Environment: "f1-probe",
					},
				},
			})
		}
	}()

	for range 10 {
		_, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
			Project: "game-server",
			Name:    "race.metric",
		})
		require.NoError(t, err)
	}
	<-done
	require.NoError(t, store.Flush(ctx))

	// Every series_id remaining in metric_buckets_10s must exist in metric_series.
	days, err := store.listPartitionDays()
	require.NoError(t, err)
	for _, day := range days {
		err := store.withReadPartition(day, func(db *sql.DB) error {
			rows, queryErr := db.QueryContext(ctx, `SELECT DISTINCT series_id FROM metric_buckets_10s`)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id int64
				require.NoError(t, rows.Scan(&id))
				var exists int
				require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_series WHERE series_id = ?`, id).Scan(&exists))
				assert.Equal(t, 1, exists, "orphaned bucket series_id=%d missing from metric_series", id)
			}
			return rows.Err()
		})
		require.NoError(t, err)
	}
}
