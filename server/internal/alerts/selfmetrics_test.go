// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type funcNotifier struct {
	fn func(context.Context, alerts.Notification) error
}

func (f funcNotifier) Notify(ctx context.Context, event alerts.Notification) error {
	return f.fn(ctx, event)
}

func TestEvaluator_SelfMetricsRecordsEvaluationsAndNotificationOutcomes(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().UTC().Truncate(10 * time.Second)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{{
			Timestamp: now,
			ProjectID: "1",
			Name:      "game.tick.duration_ms",
			Type:      model.MetricTypeGauge,
			Value:     99,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	notifiers, err := alerts.NewStaticNotifierRegistry("ok-dest", map[string]alerts.Notifier{
		"ok-dest":   funcNotifier{fn: func(context.Context, alerts.Notification) error { return nil }},
		"fail-dest": funcNotifier{fn: func(context.Context, alerts.Notification) error { return errors.New("webhook 500") }},
	})
	require.NoError(t, err)

	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:        "rule-ok",
				Type:      "metric_threshold",
				Project:   "game-server",
				Metric:    "game.tick.duration_ms",
				Agg:       "max",
				Window:    time.Minute,
				Op:        ">",
				Threshold: 50,
				Notify:    "ok-dest",
			},
			{
				ID:        "rule-fail",
				Type:      "metric_threshold",
				Project:   "game-server",
				Metric:    "game.tick.duration_ms",
				Agg:       "max",
				Window:    time.Minute,
				Op:        ">",
				Threshold: 50,
				Notify:    "fail-dest",
			},
		},
	}

	eval := alerts.NewEvaluator(cfg, store, store, notifiers, alerts.WithClock(func() time.Time { return now.Add(time.Second) }))
	reg := selfmetrics.NewRegistry()
	eval.RegisterSelfMetrics(reg)

	err = eval.EvaluateOnce(ctx)
	require.Error(t, err, "failing notifier should surface an evaluation error")

	samples := reg.Collect()
	byKey := make(map[string]selfmetrics.Sample, len(samples))
	for _, sample := range samples {
		key := sample.Name
		if rt := sample.Attributes["rule_type"]; rt != "" {
			key += "|" + rt
		}
		if n := sample.Attributes["notifier"]; n != "" {
			key += "|" + n + "|" + sample.Attributes["outcome"]
		}
		byKey[key] = sample
	}

	assert.InDelta(t, 2.0, byKey["observe.alerts.rules_evaluated"].Value, 1e-9)
	require.NotNil(t, byKey["observe.alerts.evaluation_duration_ms|metric_threshold"].Histogram)
	assert.Equal(t, uint64(2), byKey["observe.alerts.evaluation_duration_ms|metric_threshold"].Histogram.Count)

	assert.InDelta(t, 1.0, byKey["observe.alerts.notifications|ok-dest|sent"].Value, 1e-9)
	assert.InDelta(t, 0.0, byKey["observe.alerts.notifications|ok-dest|failed"].Value, 1e-9)
	assert.InDelta(t, 0.0, byKey["observe.alerts.notifications|fail-dest|sent"].Value, 1e-9)
	assert.InDelta(t, 1.0, byKey["observe.alerts.notifications|fail-dest|failed"].Value, 1e-9)
}
