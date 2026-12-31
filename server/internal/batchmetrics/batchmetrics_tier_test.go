// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/model"
)

type tierStubMetricBackend struct {
	fn func(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error)
}

func (b *tierStubMetricBackend) QueryMetricsWithOptions(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error) {
	return b.fn(ctx, query, opts)
}

func TestBatchMetricsAggregatesResolutionCoveredFromAndPartial(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	prevFrom := from.Add(-24 * time.Hour)
	coveredCur := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	coveredPrev := time.Date(2026, 6, 1, 6, 0, 0, 0, time.UTC)

	metricBackend := &tierStubMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			if query.From.Equal(prevFrom) {
				return &model.MetricQueryResult{
					Name:        query.Name,
					From:        query.From,
					To:          query.To,
					Step:        query.Step,
					Resolution:  24 * time.Hour,
					CoveredFrom: coveredPrev,
					Partial:     true,
					Series: []model.MetricSeriesResult{{
						Name:    query.Name,
						Type:    model.MetricTypeCounter,
						Points:  []model.MetricPoint{{Timestamp: prevFrom, Values: map[string]float64{"sum": 5}, Count: 1}},
						Summary: map[string]float64{"sum": 5},
					}},
				}, nil
			}
			return &model.MetricQueryResult{
				Name:        query.Name,
				From:        query.From,
				To:          query.To,
				Step:        query.Step,
				Resolution:  time.Hour,
				CoveredFrom: coveredCur,
				Partial:     false,
				Series: []model.MetricSeriesResult{{
					Name:    query.Name,
					Type:    model.MetricTypeCounter,
					Points:  []model.MetricPoint{{Timestamp: from, Values: map[string]float64{"sum": 10}, Count: 1}},
					Summary: map[string]float64{"sum": 10},
				}},
			}, nil
		},
	}

	svc := NewService(metricBackend, nil, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from,
		To:   to,
		Step: 24 * time.Hour,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Metric: "m", Agg: "sum"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar, Agg: "sum", Compare: dashboard.ComparePreviousWindow},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, res.Resolution, "should report coarsest resolution across metric leaves")
	assert.Equal(t, coveredPrev, res.CoveredFrom, "should report latest covered_from across metric leaves")
	assert.True(t, res.Partial, "should OR partial across metric leaves")
}

func TestBatchMetricsPropagatesErrResolutionUnavailable(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	metricBackend := &tierStubMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			return nil, &model.ResolutionUnavailableError{
				From:              query.From,
				To:                query.To,
				RequestedStep:     query.Step,
				MinStep:           time.Hour,
				ServingResolution: "1h",
			}
		},
	}

	svc := NewService(metricBackend, nil, model.QueryLimits{})
	_, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from,
		To:   to,
		Step: 5 * time.Minute,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Metric: "m"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "f", Expression: "a"},
		},
	})
	require.ErrorIs(t, err, model.ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "1h")
}
