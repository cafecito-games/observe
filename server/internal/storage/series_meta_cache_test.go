// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// seriesMetaFixtureSamples returns metric samples that exercise every shape the
// series metadata cache has to reproduce: stable and volatile attributes,
// absent attributes, several metric names and types, and two projects.
func seriesMetaFixtureSamples(base time.Time) []model.MetricSample {
	var samples []model.MetricSample
	for index := range 24 {
		samples = append(samples,
			model.MetricSample{
				Timestamp:   base.Add(time.Duration(index) * time.Second),
				ProjectID:   "game-server",
				Name:        "game.tick.duration_ms",
				Type:        model.MetricTypeDistribution,
				Value:       float64(index),
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    fmt.Sprintf("node-%d", index%4),
				Environment: "prod",
				Release:     "v1.2.3",
				Attributes: map[string]any{
					"region":     fmt.Sprintf("us-east-%d", index%3),
					"http.route": "/api/v1/tick",
					// Volatile keys must not reach the cached metadata.
					"trace_id":        fmt.Sprintf("%032x", index),
					"sentry.sdk.name": "sentry.go",
				},
			},
			// No attributes at all, so attrs_canonical is "{}" and the cached
			// attribute map must be nil rather than an empty map.
			model.MetricSample{
				Timestamp: base.Add(time.Duration(index) * time.Second),
				ProjectID: "game-server",
				Name:      "game.players.online",
				Type:      model.MetricTypeGauge,
				Value:     float64(100 + index),
			},
			model.MetricSample{
				Timestamp:   base.Add(time.Duration(index) * time.Second),
				ProjectID:   "game-client",
				Name:        "client.frame.duration_ms",
				Type:        model.MetricTypeDistribution,
				Value:       float64(index) / 2,
				Unit:        "millisecond",
				Service:     "client",
				Environment: "prod",
				Attributes: map[string]any{
					"platform": fmt.Sprintf("plat-%d", index%2),
				},
			},
		)
	}
	return samples
}

func ingestSeriesMetaFixture(t *testing.T, store *Store, base time.Time) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Metrics:   seriesMetaFixtureSamples(base),
	}))
	require.NoError(t, store.Flush(ctx))
}

// requireSeriesMetaEqual compares a cached metadata set against the metric_series
// table scan it replaces, field by field. Both sides are ordered by series_id
// first: the table scan's row order depends on whichever index SQLite picks for
// the filter, and no query result depends on it, so only the set and the per
// series fields have to agree.
func requireSeriesMetaEqual(t *testing.T, expected, actual []*seriesMeta) {
	t.Helper()
	require.Len(t, actual, len(expected))
	expected = sortSeriesMetaByID(expected)
	actual = sortSeriesMetaByID(actual)
	for index := range expected {
		want, got := expected[index], actual[index]
		require.Equal(t, want.id, got.id, "series_id at %d", index)
		require.Equal(t, want.projectID, got.projectID, "project_id of series %d", want.id)
		require.Equal(t, want.name, got.name, "name of series %d", want.id)
		require.Equal(t, want.metricType, got.metricType, "metric_type of series %d", want.id)
		require.Equal(t, want.unit, got.unit, "unit of series %d", want.id)
		require.Equal(t, want.service, got.service, "service of series %d", want.id)
		require.Equal(t, want.serverID, got.serverID, "server_id of series %d", want.id)
		require.Equal(t, want.environment, got.environment, "environment of series %d", want.id)
		require.Equal(t, want.release, got.release, "release of series %d", want.id)
		require.Equal(t, want.attrsCanonical, got.attrsCanonical, "attrs_canonical of series %d", want.id)
		require.Equal(t, want.attrs, got.attrs, "attrs of series %d", want.id)
	}
}

// tableScanMatching reproduces the pre-cache behaviour: scan metric_series and
// filter the rows in Go.
func sortSeriesMetaByID(list []*seriesMeta) []*seriesMeta {
	sorted := slices.Clone(list)
	slices.SortFunc(sorted, func(left, right *seriesMeta) int {
		return int(left.id - right.id)
	})
	return sorted
}

func tableScanMatching(t *testing.T, store *Store, projectID, metricName string, where map[string]string) []*seriesMeta {
	t.Helper()
	all, err := store.loadSeriesMeta(context.Background(), projectID, metricName)
	require.NoError(t, err)
	matched := make([]*seriesMeta, 0, len(all))
	for _, meta := range all {
		if matchesWhere(meta, where) {
			matched = append(matched, meta)
		}
	}
	return matched
}

func TestCachedSeriesMetaMatchesTableScan(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ingestSeriesMetaFixture(t, store, base)

	cases := []struct {
		name       string
		projectID  string
		metricName string
		where      map[string]string
	}{
		{name: "all series", projectID: "", metricName: ""},
		{name: "one project", projectID: "1"},
		{name: "project and name", projectID: "1", metricName: "game.tick.duration_ms"},
		{name: "name without attributes", projectID: "1", metricName: "game.players.online"},
		{name: "name across projects", metricName: "client.frame.duration_ms"},
		{name: "unknown name", projectID: "1", metricName: "does.not.exist"},
		{name: "unknown project", projectID: "99", metricName: "game.tick.duration_ms"},
		{
			name: "where on dedicated column", projectID: "1", metricName: "game.tick.duration_ms",
			where: map[string]string{"server_id": "node-2"},
		},
		{
			name: "where on canonical attribute", projectID: "1", metricName: "game.tick.duration_ms",
			where: map[string]string{"region": "us-east-1"},
		},
		{
			name: "where on volatile attribute never matches", projectID: "1", metricName: "game.tick.duration_ms",
			where: map[string]string{"trace_id": fmt.Sprintf("%032x", 1)},
		},
		{
			name: "where on several keys", projectID: "1", metricName: "game.tick.duration_ms",
			where: map[string]string{"environment": "prod", "http.route": "/api/v1/tick", "region": "us-east-0"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			expected := tableScanMatching(t, store, testCase.projectID, testCase.metricName, testCase.where)
			actual := store.cachedSeriesMatching(testCase.projectID, testCase.metricName, testCase.where)
			requireSeriesMetaEqual(t, expected, actual)
		})
	}

	// The fixture must actually produce series, or the comparisons above are vacuous.
	// The fixture's distinct label combinations: 4 server_ids x 3 regions for
	// game.tick.duration_ms, one attribute-less game.players.online, and two
	// client.frame.duration_ms platforms.
	allCached := store.cachedSeriesMatching("", "", nil)
	require.Len(t, allCached, 15)

	// The cache hands out series in series_id order, which a table scan does
	// not guarantee, so grouped results stay stable between queries.
	require.IsNonDecreasing(t, seriesIDsOf(allCached))
	require.IsNonDecreasing(t, seriesIDsOf(store.cachedSeriesMatching("1", "game.tick.duration_ms", nil)))
}

func seriesIDsOf(list []*seriesMeta) []int64 {
	ids := make([]int64, 0, len(list))
	for _, meta := range list {
		ids = append(ids, meta.id)
	}
	return ids
}

func TestSeriesMetaCacheReloadedOnOpen(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 50000,
		FlushInterval:       50 * time.Millisecond,
	}
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	first, err := Open(cfg, testProjects(), fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	ingestSeriesMetaFixture(t, first, base)
	before := first.cachedSeriesMatching("", "", nil)
	require.NotEmpty(t, before)
	require.NoError(t, first.Close())

	second, err := Open(cfg, testProjects())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })

	requireSeriesMetaEqual(t, before, second.cachedSeriesMatching("", "", nil))
	requireSeriesMetaEqual(t, tableScanMatching(t, second, "", "", nil), second.cachedSeriesMatching("", "", nil))

	// Re-ingesting the same samples must resolve to the preloaded series rather
	// than registering duplicates.
	ingestSeriesMetaFixture(t, second, base.Add(time.Hour))
	requireSeriesMetaEqual(t, before, second.cachedSeriesMatching("", "", nil))
}

func TestSeriesMetaCacheRegistersNewSeriesDuringIngest(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	require.Empty(t, store.cachedSeriesMatching("1", "late.metric", nil))

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    base,
		Metrics: []model.MetricSample{{
			Timestamp:  base,
			ProjectID:  "game-server",
			Name:       "late.metric",
			Type:       model.MetricTypeCounter,
			Value:      1,
			Unit:       "none",
			Service:    "gameserver",
			Attributes: map[string]any{"shard": "a"},
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	cached := store.cachedSeriesMatching("1", "late.metric", nil)
	require.Len(t, cached, 1)
	require.Equal(t, map[string]string{"shard": "a"}, cached[0].attrs)
	requireSeriesMetaEqual(t, tableScanMatching(t, store, "1", "late.metric", nil), cached)
}

// BenchmarkMatchMetricSeries measures the per-query cost of resolving the
// series a metric query touches, which is the hot path a metric query enters
// before it scans any bucket rows.
func BenchmarkMatchMetricSeries(b *testing.B) {
	cfg := config.StorageConfig{
		DataDir:             b.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 100000,
		FlushInterval:       time.Hour,
	}
	store, err := Open(cfg, testProjects(), fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	// The three label dimensions are chosen to be independent, so the fixture
	// really does produce seriesCount distinct series.
	const seriesCount = 2000
	samples := make([]model.MetricSample, 0, seriesCount)
	for index := range seriesCount {
		samples = append(samples, model.MetricSample{
			Timestamp:   base,
			ProjectID:   "game-server",
			Name:        "game.tick.duration_ms",
			Type:        model.MetricTypeDistribution,
			Value:       float64(index),
			Unit:        "millisecond",
			Service:     "gameserver",
			ServerID:    fmt.Sprintf("node-%d", index%100),
			Environment: "prod",
			Release:     "v1.2.3",
			Attributes: map[string]any{
				"region":     fmt.Sprintf("us-east-%d", (index/100)%4),
				"http.route": fmt.Sprintf("/api/v1/resource/%d", (index/400)%5),
			},
		})
	}
	if err := store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "game-server", SentAt: base, Metrics: samples}); err != nil {
		b.Fatal(err)
	}
	if err := store.Flush(ctx); err != nil {
		b.Fatal(err)
	}

	where := map[string]string{"environment": "prod"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		matched, _, err := store.matchMetricSeries(ctx, "game-server", "game.tick.duration_ms", where)
		if err != nil {
			b.Fatal(err)
		}
		if len(matched) != seriesCount {
			b.Fatalf("matched %d series, want %d", len(matched), seriesCount)
		}
	}
}
