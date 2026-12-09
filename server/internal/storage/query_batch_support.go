// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"

	"github.com/cafecito-games/observe/server/internal/model"
)

// QueryLimits returns the configured single-query and aggregate batch limits
// enforced by this store.
func (s *Store) QueryLimits() model.QueryLimits {
	if s == nil {
		return model.QueryLimits{}
	}
	return model.QueryLimits{
		MaxWindow:        s.cfg.MaxQueryWindow,
		MaxMatchedSeries: s.cfg.MaxQueryMatchedSeries,
		MaxPoints:        s.cfg.MaxQueryPoints,
	}
}

// QueryMetricsWithOptions executes a metric query with optional half-open
// window bounds and shared batch budget accounting while preserving all
// single-query storage limits.
func (s *Store) QueryMetricsWithOptions(
	ctx context.Context,
	query model.MetricQuery,
	opts model.QueryOptions,
) (*model.MetricQueryResult, error) {
	return s.queryMetrics(ctx, query, opts)
}

// QueryLogCountsWithOptions executes a bucketed log-count query with optional
// half-open window bounds and shared batch budget accounting while preserving
// all single-query storage limits.
func (s *Store) QueryLogCountsWithOptions(
	ctx context.Context,
	query model.LogCountQuery,
	opts model.QueryOptions,
) (*model.LogCountResult, error) {
	return s.queryLogCounts(ctx, query, opts)
}
