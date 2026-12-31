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

func TestStore_EffectiveMetricRetention(t *testing.T) {
	t.Parallel()

	t.Run("nil store returns zero", func(t *testing.T) {
		t.Parallel()

		var s *Store
		assert.Equal(t, time.Duration(0), s.EffectiveMetricRetention())
		assert.Equal(t, time.Duration(0), s.EffectiveLogRetention())
	})

	t.Run("default enabled tiers return longest coarse tier horizon while log retention stays hot", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		var wantMaxDays int
		for _, tier := range config.DefaultMetricRollupTiers() {
			if tier.RetentionDays > wantMaxDays {
				wantMaxDays = tier.RetentionDays
			}
		}
		require.Greater(t, wantMaxDays, 14)

		assert.Equal(t, time.Duration(wantMaxDays)*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 14*24*time.Hour, st.EffectiveLogRetention())
	})

	t.Run("custom enabled tiers return longest configured tier horizon", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: new(true),
				Tiers: []config.MetricRollupTier{
					{Resolution: time.Hour, RetentionDays: 180},
				},
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		assert.Equal(t, 180*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 14*24*time.Hour, st.EffectiveLogRetention())
	})

	t.Run("disabled tiers fall back to hot daily retention", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 21,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: new(false),
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		assert.Equal(t, 21*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 21*24*time.Hour, st.EffectiveLogRetention())
	})

	t.Run("explicit empty tiers list falls back to hot daily retention", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 30,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Tiers: []config.MetricRollupTier{},
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		assert.Equal(t, 30*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 30*24*time.Hour, st.EffectiveLogRetention())
	})

	t.Run("hot retention exceeding every configured tier returns hot retention", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 90,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: new(true),
				Tiers: []config.MetricRollupTier{
					{Resolution: time.Hour, RetentionDays: 30},
					{Resolution: 24 * time.Hour, RetentionDays: 60},
				},
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		assert.Equal(t, 90*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 90*24*time.Hour, st.EffectiveLogRetention())
	})

	t.Run("hot retention exceeding default tiers returns hot retention", func(t *testing.T) {
		t.Parallel()

		st, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 1500,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		assert.Equal(t, 1500*24*time.Hour, st.EffectiveMetricRetention())
		assert.Equal(t, 1500*24*time.Hour, st.EffectiveLogRetention())
	})
}

func TestStore_QueryMetricsStrictBucketBounds(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	// Populate one unit sample in every 10s bucket across a 4-minute span crossing UTC midnight.
	start := time.Date(2026, 12, 31, 23, 57, 0, 0, time.UTC)
	st, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: 14,
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}}, fixedClock(start.Add(10*time.Minute)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	var samples []model.MetricSample
	for offset := time.Duration(0); offset < 4*time.Minute; offset += 10 * time.Second {
		samples = append(samples, model.MetricSample{
			Timestamp: start.Add(offset + time.Second),
			ProjectID: "1",
			Name:      "game.ticks",
			Type:      model.MetricTypeCounter,
			Value:     1,
		})
	}
	require.NoError(t, st.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    start.Add(4 * time.Minute),
		Metrics:   samples,
	}))
	require.NoError(t, st.Flush(ctx))

	cases := []struct {
		name string
		to   time.Time
	}{
		{name: "unaligned second", to: time.Date(2026, 12, 31, 23, 59, 49, 0, time.UTC)},
		{name: "exact 10s boundary", to: time.Date(2026, 12, 31, 23, 59, 40, 0, time.UTC)},
		{name: "sub-second unaligned", to: time.Date(2026, 12, 31, 23, 59, 40, 500_000_000, time.UTC)},
		{name: "crossing UTC midnight unaligned", to: time.Date(2027, 1, 1, 0, 0, 25, 0, time.UTC)},
		{name: "exact UTC midnight", to: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts := model.QueryOptions{ExclusiveTo: true, StrictBucketBounds: true}
			cur, err := st.QueryMetricsWithOptions(ctx, model.MetricQuery{
				Project:      "game",
				Name:         "game.ticks",
				From:         tc.to.Add(-time.Minute),
				To:           tc.to,
				Step:         time.Minute,
				Aggregations: []string{"sum"},
			}, opts)
			require.NoError(t, err)
			require.Len(t, cur.Series, 1)
			assert.InDelta(t, 6.0, cur.Series[0].Summary["sum"], 1e-9, "current 1m window must cover exactly 6 10s buckets")

			prev, err := st.QueryMetricsWithOptions(ctx, model.MetricQuery{
				Project:      "game",
				Name:         "game.ticks",
				From:         tc.to.Add(-2 * time.Minute),
				To:           tc.to.Add(-time.Minute),
				Step:         time.Minute,
				Aggregations: []string{"sum"},
			}, opts)
			require.NoError(t, err)
			require.Len(t, prev.Series, 1)
			assert.InDelta(t, 6.0, prev.Series[0].Summary["sum"], 1e-9, "previous 1m window must cover exactly 6 10s buckets")
		})
	}

	t.Run("non-divisible window rejected with ErrResolutionUnavailable even when coarse rollups disabled", func(t *testing.T) {
		t.Parallel()

		noRollups, openErr := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: new(false),
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, openErr)
		t.Cleanup(func() { _ = noRollups.Close() })

		to := time.Date(2026, 12, 31, 12, 1, 5, 0, time.UTC)
		_, queryErr := noRollups.QueryMetricsWithOptions(ctx, model.MetricQuery{
			Project:      "game",
			Name:         "game.ticks",
			From:         to.Add(-15 * time.Second),
			To:           to,
			Step:         15 * time.Second,
			Aggregations: []string{"sum"},
		}, model.QueryOptions{ExclusiveTo: true, StrictBucketBounds: true})
		require.ErrorIs(t, queryErr, model.ErrResolutionUnavailable)
	})
}
