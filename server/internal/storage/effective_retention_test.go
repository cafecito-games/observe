// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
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
