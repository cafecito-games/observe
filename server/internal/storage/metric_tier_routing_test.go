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

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

func defaultResolvedTiersForTest() []config.ResolvedMetricTier {
	var cfg config.StorageConfig
	cfg.RetentionDays = 14
	return cfg.EffectiveMetricRollupTiers()
}

func TestDefaultStepForRange(t *testing.T) {
	t.Parallel()

	cases := []struct {
		dur  time.Duration
		want time.Duration
	}{
		{dur: 5 * time.Minute, want: 10 * time.Second},
		{dur: 15 * time.Minute, want: 10 * time.Second},
		{dur: time.Hour, want: time.Minute},
		{dur: 6 * time.Hour, want: time.Minute},
		{dur: 24 * time.Hour, want: 5 * time.Minute},
		{dur: 7 * 24 * time.Hour, want: time.Hour},
		{dur: 30 * 24 * time.Hour, want: time.Hour},
		{dur: 90 * 24 * time.Hour, want: time.Hour},
		{dur: 91 * 24 * time.Hour, want: 24 * time.Hour},
		{dur: 365 * 24 * time.Hour, want: 24 * time.Hour},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.want, defaultStepForRange(tc.dur), "dur=%s", tc.dur)
	}
}

func TestSelectMetricResolutionUnit(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	defaultTiers := defaultResolvedTiersForTest()

	t.Run("1h range with 10s and 1m steps", func(t *testing.T) {
		t.Parallel()
		from := now.Add(-time.Hour)

		sel10s, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, 10*time.Second, true)
		require.NoError(t, err)
		assert.Equal(t, 10*time.Second, sel10s.Resolution.Duration())
		assert.Equal(t, 10*time.Second, sel10s.PromotedStep)
		assert.True(t, sel10s.CoveredFrom.IsZero())
		assert.False(t, sel10s.Partial)

		sel1m, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, time.Minute, true)
		require.NoError(t, err)
		assert.Equal(t, time.Minute, sel1m.Resolution.Duration())
		assert.Equal(t, time.Minute, sel1m.PromotedStep)
		assert.True(t, sel1m.CoveredFrom.IsZero())
		assert.False(t, sel1m.Partial)
	})

	t.Run("step finer than 10s inside raw retention floors to 10s while untileable 15s refuses", func(t *testing.T) {
		t.Parallel()
		from := now.Add(-time.Hour)

		sel, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, 2*time.Second, true)
		require.NoError(t, err)
		assert.Equal(t, 10*time.Second, sel.Resolution.Duration())
		assert.Equal(t, 10*time.Second, sel.PromotedStep)

		_, err = selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, 15*time.Second, true)
		require.ErrorIs(t, err, ErrResolutionUnavailable)
		var resErr *model.ResolutionUnavailableError
		require.ErrorAs(t, err, &resErr)
		assert.Equal(t, 10*time.Second, resErr.MinStep)
		assert.Equal(t, "10s", resErr.ServingResolution)
		assert.Contains(t, err.Error(), "10s")
	})

	t.Run("on-disk later hourly floor overrides nominal 400d retention so daily wins", func(t *testing.T) {
		t.Parallel()
		fromMay := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1h": {"2026-06"},
				"1d": {"2026"},
			},
		}

		// Implicit step (default 1h for 36d) must promote to 1d rather than clipping on 1h.
		selImplicit, err := selectMetricResolution(defaultTiers, 14, cov, now, fromMay, now, time.Hour, false)
		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, selImplicit.Resolution.Duration())
		assert.Equal(t, 24*time.Hour, selImplicit.PromotedStep)
		assert.True(t, selImplicit.CoveredFrom.IsZero())
		assert.False(t, selImplicit.Partial)

		// Explicit step=1h must refuse naming 24h (1d).
		_, err = selectMetricResolution(defaultTiers, 14, cov, now, fromMay, now, time.Hour, true)
		require.ErrorIs(t, err, ErrResolutionUnavailable)
		var resErr *model.ResolutionUnavailableError
		require.ErrorAs(t, err, &resErr)
		assert.Equal(t, 24*time.Hour, resErr.MinStep)
		assert.Equal(t, "1d", resErr.ServingResolution)
		assert.Contains(t, err.Error(), "24h")
	})

	t.Run("explicit 24h step chooses finest equally-covered tier 1h over 1d", func(t *testing.T) {
		t.Parallel()
		fromNoon := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
		toNoon := time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC)
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1h": {"2026-05", "2026-06"},
				"1d": {"2026"},
			},
		}

		sel, err := selectMetricResolution(defaultTiers, 14, cov, now, fromNoon, toNoon, 24*time.Hour, true)
		require.NoError(t, err)
		assert.Equal(t, time.Hour, sel.Resolution.Duration())
		assert.Equal(t, 24*time.Hour, sel.PromotedStep)
	})

	t.Run("query entirely inside missing interior period reports partial true", func(t *testing.T) {
		t.Parallel()
		fromFeb := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
		toFeb := time.Date(2025, 2, 28, 0, 0, 0, 0, time.UTC)
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1d": {"2024", "2026"},
			},
		}

		sel, err := selectMetricResolution(defaultTiers, 14, cov, now, fromFeb, toFeb, 24*time.Hour, true)
		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, sel.Resolution.Duration())
		assert.True(t, sel.CoveredFrom.IsZero())
		assert.True(t, sel.Partial)
	})

	t.Run("30d range with 1h step routes to 1h coarse tier", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, 0, -30)
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1h": {"2026-05", "2026-06"},
				"1d": {"2026"},
			},
		}

		sel, err := selectMetricResolution(defaultTiers, 14, cov, now, from, now, time.Hour, true)
		require.NoError(t, err)
		assert.Equal(t, time.Hour, sel.Resolution.Duration())
		assert.Equal(t, time.Hour, sel.PromotedStep)
		assert.True(t, sel.CoveredFrom.IsZero())
		assert.False(t, sel.Partial)
	})

	t.Run("30d range with explicit 5m step refuses naming 1h minimum workable step", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, 0, -30)

		_, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, 5*time.Minute, true)
		require.ErrorIs(t, err, ErrResolutionUnavailable)

		var resErr *model.ResolutionUnavailableError
		require.ErrorAs(t, err, &resErr)
		assert.Equal(t, 5*time.Minute, resErr.RequestedStep)
		assert.Equal(t, time.Hour, resErr.MinStep)
		assert.Equal(t, "1h", resErr.ServingResolution)
		assert.Contains(t, err.Error(), "1h")
		assert.Contains(t, err.Error(), "5m")
	})

	t.Run("500d range with explicit 1h step refuses naming 1d minimum workable step", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, 0, -500)

		_, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, time.Hour, true)
		require.ErrorIs(t, err, ErrResolutionUnavailable)

		var resErr *model.ResolutionUnavailableError
		require.ErrorAs(t, err, &resErr)
		assert.Equal(t, 24*time.Hour, resErr.MinStep)
		assert.Equal(t, "1d", resErr.ServingResolution)
		assert.Contains(t, err.Error(), "1d")
	})

	t.Run("explicit step that does not divide coarse resolution refuses", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, 0, -30)

		_, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{}, now, from, now, 90*time.Minute, true)
		require.ErrorIs(t, err, ErrResolutionUnavailable)
	})

	t.Run("omitted step promotes step and resolution together when default step untileable", func(t *testing.T) {
		t.Parallel()
		res1d, ok := config.MetricResolutionByName("1d")
		require.True(t, ok)
		onlyDaily := []config.ResolvedMetricTier{
			{Resolution: res1d, RetentionDays: 365},
		}
		from := now.AddDate(0, 0, -30)
		// defaultStepForRange(30d) is 1h, which 1d cannot tile; explicitStep=false promotes to 24h.
		sel, err := selectMetricResolution(onlyDaily, 7, metricTierCoverage{
			coarsePeriods: map[string][]string{"1d": {"2026"}},
		}, now, from, now, time.Hour, false)
		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, sel.Resolution.Duration())
		assert.Equal(t, 24*time.Hour, sel.PromotedStep)
		assert.True(t, sel.CoveredFrom.IsZero())
		assert.False(t, sel.Partial)
	})

	t.Run("13-month range with default step selects 24h resolution and 24h step", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, -13, 0)
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1h": {"2025-05", "2025-06", "2025-07", "2025-08", "2025-09", "2025-10", "2025-11", "2025-12", "2026-01", "2026-02", "2026-03", "2026-04", "2026-05", "2026-06"},
				"1d": {"2025", "2026"},
			},
		}
		step := defaultStepForRange(now.Sub(from))
		require.Equal(t, 24*time.Hour, step)

		sel, err := selectMetricResolution(defaultTiers, 14, cov, now, from, now, step, false)
		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, sel.Resolution.Duration())
		assert.Equal(t, 24*time.Hour, sel.PromotedStep)
		assert.True(t, sel.CoveredFrom.IsZero())
		assert.False(t, sel.Partial)
	})

	t.Run("5-year range before all horizons clips to on-disk floor beating configured retention", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(-5, 0, 0)
		// Configured 1d retention is 1095d (nominal floor 2023-01-01), but early
		// disk-pressure pruning left only 2025 and 2026 on disk.
		cov := metricTierCoverage{
			coarsePeriods: map[string][]string{
				"1d": {"2025", "2026"},
			},
		}

		sel, err := selectMetricResolution(defaultTiers, 14, cov, now, from, now, 24*time.Hour, false)
		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, sel.Resolution.Duration())
		assert.Equal(t, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), sel.CoveredFrom)
		assert.False(t, sel.Partial)
	})

	t.Run("partial hole vs leading-edge clip distinction (Open Decision #3)", func(t *testing.T) {
		t.Parallel()

		// 1. Interior hole with no leading clip: expected [2024, 2025, 2026], on-disk [2024, 2026].
		fromCovered := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
		selHoleOnly, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{
			coarsePeriods: map[string][]string{"1d": {"2024", "2026"}},
		}, now, fromCovered, now, 24*time.Hour, true)
		require.NoError(t, err)
		assert.True(t, selHoleOnly.CoveredFrom.IsZero(), "leading edge is covered by 2024")
		assert.True(t, selHoleOnly.Partial, "missing 2025 interior period must set partial=true")

		// 2. Leading clip + interior hole: expected [2021..2026], on-disk [2024, 2026].
		fromOld := time.Date(2021, 6, 1, 0, 0, 0, 0, time.UTC)
		selBoth, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{
			coarsePeriods: map[string][]string{"1d": {"2024", "2026"}},
		}, now, fromOld, now, 24*time.Hour, true)
		require.NoError(t, err)
		assert.Equal(t, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), selBoth.CoveredFrom)
		assert.True(t, selBoth.Partial)

		// 3. First day of a new month before current month has any sealed day: not partial.
		monthStartNow := time.Date(2026, 4, 1, 8, 0, 0, 0, time.UTC)
		selNewMonth, err := selectMetricResolution(defaultTiers, 14, metricTierCoverage{
			coarsePeriods: map[string][]string{"1h": {"2026-03"}},
		}, monthStartNow, monthStartNow.AddDate(0, 0, -25), monthStartNow, time.Hour, true)
		require.NoError(t, err)
		assert.True(t, selNewMonth.CoveredFrom.IsZero())
		assert.False(t, selNewMonth.Partial)
	})

	t.Run("rollups disabled preserves existing raw behavior beyond retention_days", func(t *testing.T) {
		t.Parallel()
		from := now.AddDate(0, 0, -60)

		sel, err := selectMetricResolution(nil, 14, metricTierCoverage{}, now, from, now, 5*time.Minute, true)
		require.NoError(t, err)
		assert.Equal(t, time.Minute, sel.Resolution.Duration())
		assert.Equal(t, 5*time.Minute, sel.PromotedStep)
		assert.True(t, sel.CoveredFrom.IsZero())
		assert.False(t, sel.Partial)

		// Short window (<= 6h) with rollups disabled keeps 10s even when step=1m.
		selShort, err := selectMetricResolution(nil, 14, metricTierCoverage{}, now, now.Add(-time.Hour), now, time.Minute, true)
		require.NoError(t, err)
		assert.Equal(t, 10*time.Second, selShort.Resolution.Duration())
		assert.Equal(t, time.Minute, selShort.PromotedStep)
	})

	t.Run("duplicate or unordered tiers fail closed so ties are impossible", func(t *testing.T) {
		t.Parallel()
		res1h, _ := config.MetricResolutionByName("1h")
		res1d, _ := config.MetricResolutionByName("1d")

		_, err := selectMetricResolution([]config.ResolvedMetricTier{
			{Resolution: res1h, RetentionDays: 400},
			{Resolution: res1h, RetentionDays: 400},
		}, 14, metricTierCoverage{}, now, now.Add(-time.Hour), now, time.Hour, true)
		require.Error(t, err)

		_, err = selectMetricResolution([]config.ResolvedMetricTier{
			{Resolution: res1d, RetentionDays: 1095},
			{Resolution: res1h, RetentionDays: 400},
		}, 14, metricTierCoverage{}, now, now.Add(-time.Hour), now, time.Hour, true)
		require.Error(t, err)
	})
}

// seedCoarseBucket writes a single coarse bucket row directly into a coarse
// rollup partition file for deterministic multi-year / multi-month query tests.
func seedCoarseBucket(
	t *testing.T,
	store *Store,
	res config.MetricResolution,
	seriesID int64,
	ts time.Time,
	val float64,
	count int64,
) {
	t.Helper()
	ctx := context.Background()
	periodKey := periodKeyFor(res, ts)
	bucketTS := alignCoarseBucketTS(ts.UTC().Unix(), res.Seconds)

	sk := sketch.New()
	for range count {
		sk.Add(val)
	}
	blob, err := sk.MarshalBinary()
	require.NoError(t, err)

	require.NoError(t, store.withWriteRollupPartition(res, periodKey, func(db *sql.DB) error {
		_, writeErr := rollupdb.New(db).WriteCoarseBucket(ctx, rollupdb.WriteCoarseBucketParams{
			SeriesID: seriesID,
			BucketTs: bucketTS,
			Count:    count,
			Sum:      val * float64(count),
			Min:      val,
			Max:      val,
			Last:     val,
			Sketch:   blob,
		})
		return writeErr
	}))
}

func TestTierAwareMetricQueryRoutingIntegration(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.MaxQueryWindow = 6 * 365 * 24 * time.Hour
	})
	store.nowFunc = func() time.Time { return now }

	// Seed a series in meta.db by ingesting one sample today (inside retention).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{
			{
				Timestamp: now.Add(-30 * time.Minute),
				ProjectID: "1",
				Name:      "service.latency_ms",
				Type:      model.MetricTypeDistribution,
				Unit:      "ms",
				Value:     12.5,
				Service:   "api",
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	matched, _, err := store.matchMetricSeries(ctx, "1", "service.latency_ms", nil)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	seriesID := matched[0].id

	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)
	res1d, ok := config.MetricResolutionByName("1d")
	require.True(t, ok)

	// AC 1: 1-hour range with step=10s reports resolution=10s; step=1m reports resolution=1m.
	res10s, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "service.latency_ms",
		From:         now.Add(-time.Hour),
		To:           now,
		Step:         10 * time.Second,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, res10s.Resolution)
	assert.True(t, res10s.CoveredFrom.IsZero())
	assert.False(t, res10s.Partial)

	res1m, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "service.latency_ms",
		From:         now.Add(-time.Hour),
		To:           now,
		Step:         time.Minute,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, res1m.Resolution)
	assert.True(t, res1m.CoveredFrom.IsZero())
	assert.False(t, res1m.Partial)

	// Populate 30 days of 1h buckets in rollups/1h/ (spanning 2026-05 and 2026-06).
	dayStart30 := now.Truncate(24*time.Hour).AddDate(0, 0, -30)
	for d := range 30 {
		ts := dayStart30.AddDate(0, 0, d).Add(6 * time.Hour)
		seedCoarseBucket(t, store, res1h, seriesID, ts, 40.0+float64(d), 2)
	}

	// AC 2: 30-day range with step=1h routes to 1h coarse tier and returns all 30 days.
	q30d, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "service.latency_ms",
		From:         dayStart30,
		To:           now,
		Step:         time.Hour,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, q30d.Resolution)
	assert.Equal(t, time.Hour, q30d.Step)
	assert.True(t, q30d.CoveredFrom.IsZero())
	assert.False(t, q30d.Partial)
	require.Len(t, q30d.Series, 1)
	assert.Len(t, q30d.Series[0].Points, 30)

	// AC 3: 30-day range with explicit step=5m refuses with ErrResolutionUnavailable naming 1h.
	_, err = store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    dayStart30,
		To:      now,
		Step:    5 * time.Minute,
	})
	require.ErrorIs(t, err, ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "1h")

	// Populate 3 years of 1d buckets (2024, 2025, 2026 up to yesterday).
	start3y := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	yesterday := now.Truncate(24*time.Hour).AddDate(0, 0, -1)
	for cur := start3y; !cur.After(yesterday); cur = cur.AddDate(0, 0, 1) {
		seedCoarseBucket(t, store, res1d, seriesID, cur, 100.0, 5)
	}

	// AC 4: 13-month range with no step reports step=24h and resolution=24h with ~395 points.
	from13m := now.AddDate(0, -13, 0)
	q13m, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "service.latency_ms",
		From:         from13m,
		To:           now,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, q13m.Step)
	assert.Equal(t, 24*time.Hour, q13m.Resolution)
	assert.True(t, q13m.CoveredFrom.IsZero())
	assert.False(t, q13m.Partial)
	require.Len(t, q13m.Series, 1)
	assert.GreaterOrEqual(t, len(q13m.Series[0].Points), 390)
	assert.LessOrEqual(t, len(q13m.Series[0].Points), 400)

	// AC 5: 5-year range against 3 years of retained 1d returns points from retained floor with covered_from.
	from5y := now.AddDate(-5, 0, 0)
	q5y, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "service.latency_ms",
		From:         from5y,
		To:           now,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, q5y.Resolution)
	assert.Equal(t, start3y, q5y.CoveredFrom)
	assert.False(t, q5y.Partial)
	require.Len(t, q5y.Series, 1)
	assert.Equal(t, start3y, q5y.Series[0].Points[0].Timestamp)

	// Distribution queries also route to coarse tiers and disclose resolution / covered_from.
	dist30d, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    dayStart30,
		To:      now,
		Step:    time.Hour,
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, dist30d.Resolution)
	assert.True(t, dist30d.CoveredFrom.IsZero())
	assert.False(t, dist30d.Partial)
	require.Len(t, dist30d.Series, 1)
	assert.Equal(t, int64(60), dist30d.Series[0].Count)

	_, err = store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    dayStart30,
		To:      now,
		Step:    5 * time.Minute,
	})
	require.ErrorIs(t, err, ErrResolutionUnavailable)

	// Open Decision #3: prune middle year 2025.db -> interior hole reports partial=true!
	require.NoError(t, store.pruneRollupPeriod("1d", "2025"))

	qHole, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    start3y,
		To:      now,
		Step:    24 * time.Hour,
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, qHole.Resolution)
	assert.True(t, qHole.CoveredFrom.IsZero())
	assert.True(t, qHole.Partial, "missing 2025.db interior period must disclose partial=true")
	require.Len(t, qHole.Series, 1)
	assert.NotEmpty(t, qHole.Series[0].Points)

	qClippedAndHole, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    from5y,
		To:      now,
		Step:    24 * time.Hour,
	})
	require.NoError(t, err)
	assert.Equal(t, start3y, qClippedAndHole.CoveredFrom)
	assert.True(t, qClippedAndHole.Partial)

	// Finding 6: Query entirely inside missing interior period 2025 reports partial=true.
	qMissingInterior, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "service.latency_ms",
		From:    time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2025, 2, 28, 0, 0, 0, 0, time.UTC),
		Step:    24 * time.Hour,
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, qMissingInterior.Resolution)
	assert.True(t, qMissingInterior.CoveredFrom.IsZero())
	assert.True(t, qMissingInterior.Partial, "query entirely inside missing 2025.db must disclose partial=true")
	assert.Empty(t, qMissingInterior.Series)
}

func TestSingleResolutionInvariantAndUnsealed10sFallbackOnly(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	olderSealedDay := time.Date(2026, 5, 20, 10, 0, 0, 0, time.UTC)
	sealedDay := time.Date(2026, 6, 13, 10, 0, 0, 0, time.UTC)
	unsealedDay := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(olderSealedDay.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	}, WithClock(clock.Now))

	// Ingest distinguishable values on a >14d day (will be sealed into 1h/1d and pruned from daily),
	// a recent past day (sealed into 1m + 1h/1d and retained in daily), and today (remains unsealed).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    olderSealedDay,
		Metrics: []model.MetricSample{
			{Timestamp: olderSealedDay, ProjectID: "1", Name: "mix.check", Type: model.MetricTypeGauge, Value: 5},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(now)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    sealedDay,
		Metrics: []model.MetricSample{
			{Timestamp: sealedDay, ProjectID: "1", Name: "mix.check", Type: model.MetricTypeGauge, Value: 10},
			{Timestamp: sealedDay.Add(10 * time.Second), ProjectID: "1", Name: "mix.check", Type: model.MetricTypeGauge, Value: 20},
		},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    unsealedDay,
		Metrics: []model.MetricSample{
			{Timestamp: unsealedDay, ProjectID: "1", Name: "mix.check", Type: model.MetricTypeGauge, Value: 77},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Seal 2026-05-20 (pruned from daily) and 2026-06-13 (retained in daily), leaving 2026-06-15 unsealed (10s only).
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// 1. Inside raw retention with step=1m: sealed day reads 1m, unsealed day uses 10s fallback.
	rawRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "mix.check",
		From:         sealedDay.Add(-time.Hour),
		To:           unsealedDay.Add(time.Hour),
		Step:         time.Minute,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, rawRes.Resolution)
	require.Len(t, rawRes.Series, 1)
	require.Len(t, rawRes.Series[0].Points, 2)
	assert.InDelta(t, 15.0, rawRes.Series[0].Points[0].Values["avg"], 1e-9)
	assert.InDelta(t, 77.0, rawRes.Series[0].Points[1].Values["avg"], 1e-9)

	// 2. Spanning outside raw retention (30 days back) with step=1h: served wholly from 1h coarse
	// rollup; today's unsealed 10s row (77) is NOT stitched onto the 1h coarse series!
	spanningRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "mix.check",
		From:         now.AddDate(0, 0, -30),
		To:           now,
		Step:         time.Hour,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, spanningRes.Resolution)
	require.Len(t, spanningRes.Series, 1)
	require.Len(t, spanningRes.Series[0].Points, 2, "coarse query must include sealed 1h points and never stitch unsealed raw 10s points")
	assert.InDelta(t, 5.0, spanningRes.Series[0].Points[0].Values["avg"], 1e-9)
	assert.InDelta(t, 15.0, spanningRes.Series[0].Points[1].Values["avg"], 1e-9)
}

func TestMetricQueriesAreReadOnlyAndNeverCreateRollupFiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.MaxQueryWindow = 6 * 365 * 24 * time.Hour
	})
	store.nowFunc = func() time.Time { return now }

	// Seed one series so matchMetricSeries is non-empty and the scan loop actually runs.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{
			{Timestamp: now, ProjectID: "1", Name: "ro.metric", Type: model.MetricTypeDistribution, Value: 5},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Issue both QueryMetrics and QueryMetricDistribution over ranges hitting 1h and 1d tiers.
	_, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1", Name: "ro.metric", From: now.AddDate(0, 0, -30), To: now, Step: time.Hour,
	})
	require.NoError(t, err)
	_, err = store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1", Name: "ro.metric", From: now.AddDate(-2, 0, 0), To: now, Step: 24 * time.Hour,
	})
	require.NoError(t, err)
	_, err = store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1", Name: "ro.metric", From: now.AddDate(0, 0, -30), To: now, Step: time.Hour,
	})
	require.NoError(t, err)

	// Verify zero files or subdirectories were created under rollups/.
	entries, err := os.ReadDir(filepath.Join(store.cfg.DataDir, "rollups"))
	require.NoError(t, err)
	assert.Empty(t, entries, "queries must never create directories or files under rollups/")
}

func TestCorruptCoarsePartitionSurfacesQueryError(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	})
	store.nowFunc = func() time.Time { return now }

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{
			{Timestamp: now, ProjectID: "1", Name: "corrupt.metric", Type: model.MetricTypeDistribution, Value: 1},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Plant a corrupt coarse rollup file for 2026-05.
	tierDir := store.rollupTierDir("1h")
	require.NoError(t, os.MkdirAll(tierDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(tierDir, "2026-05.db"), []byte("not a valid sqlite file"), 0o600))

	_, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "corrupt.metric",
		From:    now.AddDate(0, 0, -30),
		To:      now,
		Step:    time.Hour,
	})
	require.Error(t, err, "corrupt coarse partition must surface as a query error, not degrade to empty")

	_, err = store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "corrupt.metric",
		From:    now.AddDate(0, 0, -30),
		To:      now,
		Step:    time.Hour,
	})
	require.Error(t, err)
}

func TestRollupsDisabledPreservesExistingBehaviorWithResolution(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.MetricRollups.Enabled = new(false)
		cfg.MaxQueryWindow = 90 * 24 * time.Hour
	})
	store.nowFunc = func() time.Time { return now }

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{
			{Timestamp: now.Add(-time.Hour), ProjectID: "1", Name: "disabled.metric", Type: model.MetricTypeCounter, Value: 3},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Query beyond retention_days with step=5m must NOT return ErrResolutionUnavailable when rollups are disabled.
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "disabled.metric",
		From:         now.AddDate(0, 0, -30),
		To:           now,
		Step:         5 * time.Minute,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, res.Resolution)
	assert.True(t, res.CoveredFrom.IsZero())
	assert.False(t, res.Partial)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 3.0, res.Series[0].Summary["sum"], 1e-9)
}

func TestRollupsDisabledPreservesShortWindow10sPrecisionOnSealedDay(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	sealedDay := time.Date(2026, 6, 13, 10, 0, 0, 0, time.UTC)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		cfg.MetricRollups.Enabled = new(false)
	})
	store.nowFunc = func() time.Time { return now }

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    sealedDay,
		Metrics: []model.MetricSample{
			{Timestamp: sealedDay.Add(10 * time.Second), ProjectID: "1", Name: "sealed.precision", Type: model.MetricTypeDistribution, Value: 100},
			{Timestamp: sealedDay.Add(40 * time.Second), ProjectID: "1", Name: "sealed.precision", Type: model.MetricTypeDistribution, Value: 7},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Query 10:00:30..11:00:30 (1h <= 6h) at step=1m with rollups disabled:
	// must read 10s buckets so 10:00:10 is excluded and only 10:00:40 (7) is returned.
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "sealed.precision",
		From:         sealedDay.Add(30 * time.Second),
		To:           sealedDay.Add(time.Hour + 30*time.Second),
		Step:         time.Minute,
		Aggregations: []string{"sum", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, res.Resolution)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 7.0, res.Series[0].Summary["sum"], 1e-9)
	assert.InDelta(t, 1.0, res.Series[0].Summary["count"], 1e-9)

	// QueryMetricDistribution on the same <= 6h window with rollups disabled also reads 10s.
	distRes, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "sealed.precision",
		From:    sealedDay.Add(30 * time.Second),
		To:      sealedDay.Add(time.Hour + 30*time.Second),
		Step:    time.Minute,
	})
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, distRes.Resolution)
	require.Len(t, distRes.Series, 1)
	assert.Equal(t, int64(1), distRes.Series[0].Count)
}

func TestEarlyDailyPruningFallsThroughToRetainedCoarseTier(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	})
	store.nowFunc = func() time.Time { return now }

	// Ingest samples on days 7..5 ago and days 2..0 ago.
	for _, daysAgo := range []int{7, 6, 5, 2, 1, 0} {
		ts := now.Truncate(24*time.Hour).AddDate(0, 0, -daysAgo).Add(10 * time.Hour)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{
				{Timestamp: ts, ProjectID: "1", Name: "disk.pressure.metric", Type: model.MetricTypeGauge, Value: float64(100 - daysAgo)},
			},
		}))
	}
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Simulate early disk-pressure daily pruning down to last 3 days (pruning days 7, 6, 5).
	for _, daysAgo := range []int{7, 6, 5} {
		dayKey := now.Truncate(24*time.Hour).AddDate(0, 0, -daysAgo).Format(dayLayout)
		require.NoError(t, store.pruneDay(dayKey))
	}

	// Query days 7..5 ago (still inside nominal 14d retention_days!) at step=1h:
	// must route to 1h coarse tier and return the retained coarse points rather than empty raw.
	from := now.Truncate(24*time.Hour).AddDate(0, 0, -7)
	to := now.Truncate(24*time.Hour).AddDate(0, 0, -4)
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "disk.pressure.metric",
		From:         from,
		To:           to,
		Step:         time.Hour,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, res.Resolution)
	require.Len(t, res.Series, 1)
	assert.Len(t, res.Series[0].Points, 3)
}

func TestLaterOnDiskHourlyFloorPromotesImplicitAndRefusesExplicit1h(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	maySample := time.Date(2026, 5, 15, 10, 0, 0, 0, time.UTC)
	juneSample := time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(maySample.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	}, WithClock(clock.Now))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    maySample,
		Metrics: []model.MetricSample{
			{Timestamp: maySample, ProjectID: "1", Name: "pruned.hourly", Type: model.MetricTypeGauge, Value: 55},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(now)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    juneSample,
		Metrics: []model.MetricSample{
			{Timestamp: juneSample, ProjectID: "1", Name: "pruned.hourly", Type: model.MetricTypeGauge, Value: 66},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Prune 2026-05.db from 1h while keeping 2026-06.db in 1h and 2026.db in 1d.
	require.NoError(t, store.pruneRollupPeriod("1h", "2026-05"))

	fromMay := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)

	// Implicit step must promote to 1d and serve May from 2026.db.
	implicitRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "pruned.hourly",
		From:         fromMay,
		To:           now,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, implicitRes.Resolution)
	assert.Equal(t, 24*time.Hour, implicitRes.Step)
	require.Len(t, implicitRes.Series, 1)
	require.Len(t, implicitRes.Series[0].Points, 2)
	assert.InDelta(t, 55.0, implicitRes.Series[0].Points[0].Values["avg"], 1e-9)

	// Explicit step=1h must refuse with ErrResolutionUnavailable naming 24h.
	_, err = store.QueryMetrics(ctx, model.MetricQuery{
		Project: "1",
		Name:    "pruned.hourly",
		From:    fromMay,
		To:      now,
		Step:    time.Hour,
	})
	require.ErrorIs(t, err, ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "24h")
}

func TestExplicit24hStepPrefersFinestCovering1hTierAndPreservesNoonBoundary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	earlyMay10 := time.Date(2026, 5, 10, 7, 0, 0, 0, time.UTC)
	lateMay10 := time.Date(2026, 5, 10, 14, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(lateMay10.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	}, WithClock(clock.Now))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    earlyMay10,
		Metrics: []model.MetricSample{
			{Timestamp: earlyMay10, ProjectID: "1", Name: "noon.boundary", Type: model.MetricTypeCounter, Value: 1000},
			{Timestamp: lateMay10, ProjectID: "1", Name: "noon.boundary", Type: model.MetricTypeCounter, Value: 9},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(now)
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Explicit 24h step from May 10 noon..May 15 noon: both 1h and 1d cover May,
	// so explicit step must choose 1h and exclude the May 10 07:00 sample.
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "noon.boundary",
		From:         time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC),
		To:           time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC),
		Step:         24 * time.Hour,
		Aggregations: []string{"sum", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, res.Resolution)
	assert.Equal(t, 24*time.Hour, res.Step)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 9.0, res.Series[0].Summary["sum"], 1e-9)
	assert.InDelta(t, 1.0, res.Series[0].Summary["count"], 1e-9)
}

func TestUnrelatedHistoricalRollupDoesNotDisplaceRecentRawData(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 1, 16, 0, 30, 0, 0, time.UTC)
	decSample := time.Date(2025, 12, 10, 12, 0, 0, 0, time.UTC)
	jan16Sample := time.Date(2026, 1, 16, 0, 10, 0, 0, time.UTC)

	clock := newMutableTestClock(decSample.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	}, WithClock(clock.Now))

	// Ingest a Dec 2025 sample, seal & prune it so Dec 2025 coarse rollups exist
	// (2025-12.db and 2025.db) while no Jan 2026 coarse files exist.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    decSample,
		Metrics: []model.MetricSample{
			{Timestamp: decSample, ProjectID: "1", Name: "midnight.metric", Type: model.MetricTypeGauge, Value: 1},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(now)
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Ingest a live Jan 16 sample so 2026-01-16.db is the only daily partition.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    jan16Sample,
		Metrics: []model.MetricSample{
			{Timestamp: jan16Sample, ProjectID: "1", Name: "midnight.metric", Type: model.MetricTypeGauge, Value: 42},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	from := time.Date(2026, 1, 15, 23, 30, 0, 0, time.UTC)
	to := time.Date(2026, 1, 16, 0, 30, 0, 0, time.UTC)

	// Both omitted step and explicit step=1m must stay on raw and serve the Jan 16 sample.
	for _, step := range []time.Duration{0, time.Minute} {
		res, err := store.QueryMetrics(ctx, model.MetricQuery{
			Project:      "1",
			Name:         "midnight.metric",
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: []string{"avg", "count"},
		})
		require.NoError(t, err, "step=%s", step)
		assert.Equal(t, time.Minute, res.Resolution, "step=%s", step)
		require.Len(t, res.Series, 1, "step=%s", step)
		require.Len(t, res.Series[0].Points, 1, "step=%s", step)
		assert.InDelta(t, 42.0, res.Series[0].Points[0].Values["avg"], 1e-9, "step=%s", step)
	}
}

func TestClippedBranchCSelectsRetainedHourlyOverEmptyDailyTier(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2025, 12, 31, 12, 0, 0, 0, time.UTC)
	dec10 := time.Date(2025, 12, 10, 8, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(dec10.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	}, WithClock(clock.Now))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dec10,
		Metrics: []model.MetricSample{
			{Timestamp: dec10, ProjectID: "1", Name: "hourly.only.ondisk", Type: model.MetricTypeGauge, Value: 88},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(now)
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Remove 1d/2025.db so only 1h/2025-12.db exists on disk while both tiers are configured.
	require.NoError(t, store.pruneRollupPeriod("1d", "2025"))

	fromNov := time.Date(2025, 11, 20, 0, 0, 0, 0, time.UTC)
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "hourly.only.ondisk",
		From:         fromNov,
		To:           now,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, res.Resolution)
	assert.Equal(t, time.Hour, res.Step)
	assert.Equal(t, time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC), res.CoveredFrom)
	assert.False(t, res.Partial)
	require.Len(t, res.Series, 1)
	require.Len(t, res.Series[0].Points, 1)
	assert.InDelta(t, 88.0, res.Series[0].Points[0].Values["avg"], 1e-9)
}

func TestLaterRollupStartingAfterFromDoesNotDisplaceRetainedRawData(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC)
	jan2Sample := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	jan3Live := time.Date(2026, 1, 3, 11, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
	})
	store.nowFunc = func() time.Time { return now }

	// Store begins on Jan 2: seal Jan 2 on Jan 3 (creating 1h/2026-01.db and
	// 1d/2026.db starting at 2026-01-01) and keep a live unsealed Jan 3 sample.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    jan2Sample,
		Metrics: []model.MetricSample{
			{Timestamp: jan2Sample, ProjectID: "1", Name: "newyear.metric", Type: model.MetricTypeGauge, Value: 10},
		},
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    jan3Live,
		Metrics: []model.MetricSample{
			{Timestamp: jan3Live, ProjectID: "1", Name: "newyear.metric", Type: model.MetricTypeGauge, Value: 99},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Query Dec 31..Jan 3 with omitted step: from (Dec 31) predates earliest
	// rollup (Jan 1) and is inside 14d raw retention, so routing must stay on
	// raw and include the live unsealed Jan 3 sample (99).
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "newyear.metric",
		From:         time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC),
		To:           now,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, res.Resolution)
	require.Len(t, res.Series, 1)
	require.Len(t, res.Series[0].Points, 2, "must include both sealed Jan 2 and live unsealed Jan 3 samples")
	assert.InDelta(t, 10.0, res.Series[0].Points[0].Values["avg"], 1e-9)
	assert.InDelta(t, 99.0, res.Series[0].Points[1].Values["avg"], 1e-9)

	// Now prune Jan 2 under disk pressure so Jan 3 is the earliest remaining
	// daily partition. Querying Dec 31..Jan 2 23:59 (step=24h) has ZERO raw
	// days in [from, to], so routing must serve the retained Jan 2 coarse
	// rollup with covered_from = 2026-01-01T00:00:00Z rather than empty raw.
	require.NoError(t, store.pruneDay("2026-01-02"))

	prunedRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "newyear.metric",
		From:         time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC),
		To:           time.Date(2026, 1, 2, 23, 59, 0, 0, time.UTC),
		Step:         24 * time.Hour,
		Aggregations: []string{"avg", "count"},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, prunedRes.Resolution)
	assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), prunedRes.CoveredFrom)
	require.Len(t, prunedRes.Series, 1)
	require.Len(t, prunedRes.Series[0].Points, 1)
	assert.InDelta(t, 10.0, prunedRes.Series[0].Points[0].Values["avg"], 1e-9)
}
