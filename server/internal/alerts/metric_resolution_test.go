// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type resolutionRecordingBackend struct {
	model.QueryBackend
	observedResolutions []time.Duration
}

func (b *resolutionRecordingBackend) QueryMetrics(ctx context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	res, err := b.QueryMetricsResult(ctx, query)
	return res, err
}

func (b *resolutionRecordingBackend) QueryMetricsResult(ctx context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	res, err := b.QueryBackend.QueryMetrics(ctx, query)
	if err == nil && res != nil {
		b.observedResolutions = append(b.observedResolutions, res.Resolution)
	}
	return res, err
}

func TestAlertMetricQueryAlwaysServedAtRawResolution(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)

	for _, tc := range []struct {
		name    string
		rollups config.MetricRollupsConfig
	}{
		{
			name: "default coarse tiers enabled",
			rollups: config.MetricRollupsConfig{
				Enabled: new(true),
			},
		},
		{
			name: "aggressive coarse tiers enabled",
			rollups: config.MetricRollupsConfig{
				Enabled: new(true),
				Tiers: []config.MetricRollupTier{
					{Resolution: time.Hour, RetentionDays: 14},
					{Resolution: 24 * time.Hour, RetentionDays: 365},
				},
			},
		},
		{
			name: "rollups disabled",
			rollups: config.MetricRollupsConfig{
				Enabled: new(false),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store, err := storage.Open(config.StorageConfig{
				DataDir:             t.TempDir(),
				RetentionDays:       14,
				MaxSeriesPerProject: 1000,
				FlushInterval:       50 * time.Millisecond,
				MetricRollups:       tc.rollups,
			}, []config.ProjectConfig{{ID: "1", Slug: "game-server"}})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })

			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: "1",
				SentAt:    now,
				Metrics: []model.MetricSample{
					{
						Timestamp: now.Add(-2 * time.Minute),
						ProjectID: "1",
						Name:      "api.latency_ms",
						Type:      model.MetricTypeDistribution,
						Value:     250.0,
					},
				},
			}))
			require.NoError(t, store.Flush(ctx))

			spy := &resolutionRecordingBackend{QueryBackend: store}
			reg, err := NewStaticNotifierRegistry("default", map[string]Notifier{
				"default": &noopNotifier{},
			})
			require.NoError(t, err)

			eval := NewEvaluator(config.AlertsConfig{
				Rules: []config.AlertRuleEntry{
					{
						ID:             "high-latency-10m",
						Type:           "metric_threshold",
						Severity:       "warning",
						Project:        "1",
						Metric:         "api.latency_ms",
						Agg:            "p95",
						Op:             ">",
						Threshold:      100.0,
						Window:         10 * time.Minute,
						RepeatInterval: time.Hour,
					},
					{
						ID:             "high-latency-1h",
						Type:           "metric_threshold",
						Severity:       "warning",
						Project:        "1",
						Metric:         "api.latency_ms",
						Agg:            "avg",
						Op:             ">",
						Threshold:      100.0,
						Window:         time.Hour,
						RepeatInterval: time.Hour,
					},
				},
			}, spy, store, reg, WithClock(func() time.Time { return now }))

			require.NoError(t, eval.EvaluateOnce(ctx))
			require.Len(t, spy.observedResolutions, 2)
			for _, res := range spy.observedResolutions {
				assert.LessOrEqual(t, res, time.Minute, "alert metric query must always be served at a raw resolution (<= 1m), got %s", res)
				assert.GreaterOrEqual(t, res, 10*time.Second)
			}
		})
	}
}

type noopNotifier struct{}

func (*noopNotifier) Notify(context.Context, Notification) error { return nil }

func TestLongAbsenceAlertWindowReadsUnsealedTodayRawSamples(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)

	store, err := storage.Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       1,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: new(true),
			Tiers: []config.MetricRollupTier{
				{Resolution: time.Hour, RetentionDays: 30},
				{Resolution: 24 * time.Hour, RetentionDays: 365},
			},
		},
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server"}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Ingest a live unsealed sample today only (no sealed coarse rollup exists for today).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{
			{
				Timestamp: now.Add(-5 * time.Minute),
				ProjectID: "1",
				Name:      "game.heartbeat",
				Type:      model.MetricTypeCounter,
				Value:     1,
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	spy := &resolutionRecordingBackend{QueryBackend: store}
	reg, err := NewStaticNotifierRegistry("default", map[string]Notifier{
		"default": &noopNotifier{},
	})
	require.NoError(t, err)

	eval := NewEvaluator(config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "heartbeat-absent-48h",
				Type:           "absence",
				Severity:       "critical",
				Project:        "1",
				Metric:         "game.heartbeat",
				Window:         48 * time.Hour,
				RepeatInterval: time.Hour,
			},
		},
	}, spy, store, reg, WithClock(func() time.Time { return now }))

	require.NoError(t, eval.EvaluateOnce(ctx))
	require.Len(t, spy.observedResolutions, 1)
	assert.LessOrEqual(t, spy.observedResolutions[0], time.Minute, "48h absence rule must read raw partitions, not coarse rollups")

	snap, err := store.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, snap.States, 1)
	assert.Equal(t, model.AlertStatusOK, snap.States[0].State, "live unsealed sample today must prevent false absence alert")
}
