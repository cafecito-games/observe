// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// openMetricScanFixture builds a store holding distribution samples for
// seriesCount series across bucketCount ten-second buckets, which is the shape
// a dashboard's grouped quantile panel scans.
func openMetricScanFixture(b *testing.B, seriesCount, bucketCount int) (*Store, time.Time, time.Time) {
	b.Helper()
	cfg := config.StorageConfig{
		DataDir:             b.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 100000,
		FlushInterval:       time.Hour,
	}
	store, err := Open(cfg, testProjects())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	for bucket := range bucketCount {
		ts := base.Add(time.Duration(bucket*10) * time.Second)
		samples := make([]model.MetricSample, 0, seriesCount*4)
		for series := range seriesCount {
			// Four samples per series per bucket, so each stored bucket carries
			// a real sketch rather than a single-value one.
			for repeat := range 4 {
				samples = append(samples, model.MetricSample{
					Timestamp:   ts,
					ProjectID:   "game-server",
					Name:        "http.server.request.duration",
					Type:        model.MetricTypeDistribution,
					Value:       float64((series*7+repeat*13+bucket*3)%250) + 0.5,
					Unit:        "millisecond",
					Service:     "gameserver",
					ServerID:    fmt.Sprintf("node-%d", series%32),
					Environment: "prod",
					Release:     "v1.2.3",
					Attributes: map[string]any{
						"region":     fmt.Sprintf("us-east-%d", (series/32)%4),
						"http.route": fmt.Sprintf("/api/v1/resource/%d", (series/128)%8),
					},
				})
			}
		}
		if err := store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    ts,
			Metrics:   samples,
		}); err != nil {
			b.Fatal(err)
		}
	}
	if err := store.Flush(ctx); err != nil {
		b.Fatal(err)
	}

	from := base.Add(-time.Minute)
	to := base.Add(time.Duration(bucketCount*10) * time.Second).Add(time.Minute)
	return store, from, to
}

// BenchmarkQueryMetricsGroupedQuantiles measures the bucket scan loop, where
// cost is paid once per stored row: sketch decode, group resolution and merge.
func BenchmarkQueryMetricsGroupedQuantiles(b *testing.B) {
	const (
		seriesCount = 256
		bucketCount = 30
	)
	store, from, to := openMetricScanFixture(b, seriesCount, bucketCount)
	ctx := context.Background()

	query := model.MetricQuery{
		Project:      "game-server",
		Name:         "http.server.request.duration",
		From:         from,
		To:           to,
		Step:         time.Minute,
		Aggregations: []string{"avg", "p95", "p99"},
		GroupBy:      []string{"server_id"},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := store.QueryMetrics(ctx, query)
		if err != nil {
			b.Fatal(err)
		}
		if len(result.Series) == 0 {
			b.Fatal("no series returned")
		}
	}
}

// BenchmarkQueryMetricsUngroupedQuantiles covers the same scan without
// group_by, where every row folds into one series.
func BenchmarkQueryMetricsUngroupedQuantiles(b *testing.B) {
	const (
		seriesCount = 256
		bucketCount = 30
	)
	store, from, to := openMetricScanFixture(b, seriesCount, bucketCount)
	ctx := context.Background()

	query := model.MetricQuery{
		Project:      "game-server",
		Name:         "http.server.request.duration",
		From:         from,
		To:           to,
		Step:         10 * time.Second,
		Aggregations: []string{"avg", "p95", "p99", "count"},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := store.QueryMetrics(ctx, query)
		if err != nil {
			b.Fatal(err)
		}
		if len(result.Series) != 1 {
			b.Fatalf("got %d series, want 1", len(result.Series))
		}
	}
}
