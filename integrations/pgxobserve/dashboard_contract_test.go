// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/cafecito-games/observe/integrations/pgxobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestPostgreSQLDashboardMatchesMetricInventory(t *testing.T) {
	boardPath := filepath.Join("..", "..", "server", "configs", "dashboards.postgresql.example.yaml")
	rawYAML, err := os.ReadFile(boardPath)
	require.NoError(t, err)

	var board dashboard.Dashboard
	decoder := yaml.NewDecoder(bytes.NewReader(rawYAML))
	decoder.KnownFields(true)
	require.NoError(t, decoder.Decode(&board), "dashboards.postgresql.example.yaml must decode strictly")

	require.NoError(t, board.Validate(), "dashboards.postgresql.example.yaml must pass sdk/go/dashboard validation")
	assert.Empty(t, board.Lint(), "dashboards.postgresql.example.yaml should have no lint warnings")

	inventory := make(map[string]pgxobserve.MetricDescriptor)
	for _, descriptor := range pgxobserve.MetricInventory() {
		inventory[descriptor.Name] = descriptor
	}

	referencedMetrics := make(map[string]bool)

	checkDimensions := func(metricName string, where map[string]string, groupBy []string) {
		descriptor, known := inventory[metricName]
		require.True(t, known, "dashboard references unknown metric %q not in pgxobserve.MetricInventory()", metricName)
		referencedMetrics[metricName] = true

		for key := range where {
			assert.True(t, slices.Contains(descriptor.Labels, key),
				"metric %q filtered by unsupported label %q (allowed: %v)", metricName, key, descriptor.Labels)
		}
		for _, key := range groupBy {
			assert.True(t, slices.Contains(descriptor.Labels, key),
				"metric %q grouped by unsupported label %q (allowed: %v)", metricName, key, descriptor.Labels)
		}
	}

	for queryName, query := range board.Queries {
		require.NotEqual(t, dashboard.QuerySourceLogs, query.Source, "query %q should target metrics", queryName)
		checkDimensions(query.Metric, query.Where, query.GroupBy)
	}

	for _, section := range board.Sections {
		for _, row := range section.Rows {
			for _, widget := range row.Widgets {
				if widget.Type == dashboard.WidgetTypeNote {
					continue
				}
				var metricName string
				if widget.Query != "" {
					namedQuery, exists := board.Queries[widget.Query]
					require.True(t, exists, "widget %q references unknown query %q", widget.Title, widget.Query)
					metricName = namedQuery.Metric
				} else if widget.Metric != "" {
					metricName = widget.Metric
					checkDimensions(widget.Metric, widget.Where, widget.GroupBy)
				} else {
					continue
				}

				descriptor := inventory[metricName]
				switch descriptor.Type {
				case observe.MetricGauge:
					assert.Equal(t, "last", widget.Agg,
						"gauge widget %q (%s) must use last aggregation", widget.Title, metricName)
				case observe.MetricCounter:
					assert.Equal(t, "sum", widget.Agg,
						"counter widget %q (%s) must use sum aggregation", widget.Title, metricName)
				case observe.MetricDistribution:
					if widget.Type == dashboard.WidgetTypeQuantileBand {
						assert.Equal(t, []string{"p50", "p95", "p99"}, widget.Aggs,
							"distribution quantile_band %q (%s) must show p50/p95/p99", widget.Title, metricName)
					} else {
						assert.Contains(t, []string{"p50", "p95", "p99"}, widget.Agg,
							"distribution widget %q (%s) must use p50/p95/p99 aggregation", widget.Title, metricName)
					}
					assert.Equal(t, "ms", widget.Unit, "distribution widget %q (%s) must display ms unit", widget.Title, metricName)
				}
			}
		}
	}

	for metricName := range inventory {
		assert.True(t, referencedMetrics[metricName],
			"metric %q in pgxobserve.MetricInventory() is not displayed on dashboards.postgresql.example.yaml", metricName)
	}
}
