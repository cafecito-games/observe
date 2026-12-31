// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestListMetricNames_OriginLiveAndArchiveParity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	projects := append(testProjects(), config.ProjectConfig{
		ID:     config.SelfTelemetryProjectID,
		Slug:   config.SelfTelemetryProjectSlug,
		System: true,
		SpanMetrics: config.SpanMetricsConfig{
			Enabled: new(false),
		},
	})

	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 50000,
		FlushInterval:       100 * time.Millisecond,
	}, projects, fixedClock(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})

	fixtureDay := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	// Ingest a root transaction (derives span.calls + span.duration), ordinary
	// SDK metrics, non-reserved span-like names, and a pre-existing span.legacy
	// series to verify name-based provenance without schema storage.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    fixtureDay,
		Transactions: []model.TransactionRecord{
			{
				EventID:     "tx-origin-1",
				TraceID:     "11111111111111111111111111111111",
				SpanID:      "1111111111111111",
				Timestamp:   fixtureDay,
				ProjectID:   "1",
				Name:        "GET /v1/items",
				Op:          "http.server",
				Status:      "ok",
				DurationMs:  42.5,
				Service:     "api",
				Environment: "production",
			},
		},
		Metrics: []model.MetricSample{
			{
				Timestamp: fixtureDay,
				ProjectID: "1",
				Name:      "game.tick.duration_ms",
				Type:      model.MetricTypeDistribution,
				Unit:      "millisecond",
				Value:     16.4,
				Service:   "gameserver",
			},
			{
				Timestamp: fixtureDay,
				ProjectID: "1",
				Name:      "spans.calls",
				Type:      model.MetricTypeCounter,
				Value:     1,
			},
			{
				Timestamp: fixtureDay,
				ProjectID: "1",
				Name:      "span_calls",
				Type:      model.MetricTypeCounter,
				Value:     1,
			},
			{
				Timestamp: fixtureDay,
				ProjectID: "1",
				Name:      "span.legacy",
				Type:      model.MetricTypeCounter,
				Value:     1,
			},
		},
	}))

	// Self-telemetry series under system project "0" (observe.*).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:     config.SelfTelemetryProjectID,
		SentAt:        fixtureDay,
		SelfTelemetry: true,
		Metrics: []model.MetricSample{
			{
				Timestamp: fixtureDay,
				ProjectID: config.SelfTelemetryProjectID,
				Name:      "observe.ingest.envelopes_accepted",
				Type:      model.MetricTypeCounter,
				Value:     5,
			},
			{
				Timestamp: fixtureDay,
				ProjectID: config.SelfTelemetryProjectID,
				Name:      SpanMetricsDerivedMetricName,
				Type:      model.MetricTypeCounter,
				Value:     2,
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	assertOrigins := func(t *testing.T, targetStore *Store) {
		t.Helper()

		projectNames, listErr := targetStore.ListMetricNames(ctx, "1")
		require.NoError(t, listErr)
		byName := make(map[string]model.MetricNameInfo, len(projectNames))
		for _, item := range projectNames {
			byName[item.Name] = item
		}

		require.Contains(t, byName, config.SpanCallsMetricName)
		assert.Equal(t, config.MetricOriginDerived, byName[config.SpanCallsMetricName].Origin)

		require.Contains(t, byName, config.SpanDurationMetricName)
		assert.Equal(t, config.MetricOriginDerived, byName[config.SpanDurationMetricName].Origin)

		require.Contains(t, byName, "span.legacy")
		assert.Equal(t, config.MetricOriginDerived, byName["span.legacy"].Origin)

		require.Contains(t, byName, "game.tick.duration_ms")
		assert.Equal(t, config.MetricOriginIngested, byName["game.tick.duration_ms"].Origin)

		require.Contains(t, byName, "spans.calls")
		assert.Equal(t, config.MetricOriginIngested, byName["spans.calls"].Origin)

		require.Contains(t, byName, "span_calls")
		assert.Equal(t, config.MetricOriginIngested, byName["span_calls"].Origin)

		selfNames, selfErr := targetStore.ListMetricNames(ctx, config.SelfTelemetryProjectID)
		require.NoError(t, selfErr)
		require.Len(t, selfNames, 2)
		for _, item := range selfNames {
			assert.Equal(t, config.MetricOriginIngested, item.Origin, "self-telemetry metric %q must report origin=ingested", item.Name)
		}
	}

	// Verify live store.
	assertOrigins(t, store)

	// Seal the partition and verify an archive store opened read-only reports
	// identical MetricNameInfo entries (including Origin).
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.RunMaintenance(ctx, sealNow, nil))

	archiveStore, err := OpenArchive(store.partitionPath("2026-12-05"))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, archiveStore.Close())
	})

	assertOrigins(t, archiveStore)

	liveAll, err := store.ListMetricNames(ctx, "")
	require.NoError(t, err)
	archiveAll, err := archiveStore.ListMetricNames(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, liveAll, archiveAll)
}
