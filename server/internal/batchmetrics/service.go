// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

// ErrInvalidRequest is wrapped by every validation error returned before
// executing storage queries.
var ErrInvalidRequest = errors.New("invalid batch metrics request")

// ValidationError describes a fail-closed validation rejection on a batch
// request before any storage backend is invoked.
type ValidationError struct {
	Field   string
	Query   string
	Formula string
	Message string
	Err     error
}

// Error returns a human-readable diagnostic naming the failing query, formula,
// or field.
func (e *ValidationError) Error() string {
	var prefixParts []string
	if e.Query != "" {
		prefixParts = append(prefixParts, fmt.Sprintf("query %q", e.Query))
	}
	if e.Formula != "" {
		prefixParts = append(prefixParts, fmt.Sprintf("formula %q", e.Formula))
	}
	if e.Field != "" {
		prefixParts = append(prefixParts, e.Field)
	}
	if len(prefixParts) == 0 {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", strings.Join(prefixParts, " "), e.Message)
}

// Unwrap exposes any underlying compile or formula parse error.
func (e *ValidationError) Unwrap() error {
	return e.Err
}

// Is allows callers to match any ValidationError with errors.Is(err, ErrInvalidRequest).
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidRequest
}

// MetricBackend executes individual metric leaf queries with shared batch
// budget and half-open window options.
type MetricBackend interface {
	QueryMetricsWithOptions(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error)
}

// MetricStepPromoter is optionally implemented by a MetricBackend (such as
// *storage.Store) so batch requests with an omitted step can promote step and
// resolution consistently across current and comparison windows before
// enforcing point budgets or fetching leaves.
type MetricStepPromoter interface {
	ResolveMetricQueryStep(ctx context.Context, from, to time.Time, exclusiveTo bool, step time.Duration, explicitStep bool) (time.Duration, error)
}

// LogCountBackend executes individual bucketed log-count leaf queries with
// shared batch budget and half-open window options.
type LogCountBackend interface {
	QueryLogCountsWithOptions(ctx context.Context, query model.LogCountQuery, opts model.QueryOptions) (*model.LogCountResult, error)
}

// LimitsProvider supplies the storage query budget limits enforced across a batch.
type LimitsProvider interface {
	QueryLimits() model.QueryLimits
}

// StoreBackend combines metric querying, log-count querying, and storage budget
// configuration, matching *storage.Store.
type StoreBackend interface {
	MetricBackend
	LogCountBackend
	LimitsProvider
}

// Service validates and executes bounded mixed-source batch metric/formula
// requests deterministically.
type Service struct {
	metrics MetricBackend
	logs    LogCountBackend
	limits  model.QueryLimits
}

// NewService constructs a batch execution service from explicit narrow metric
// and log-count backends and aggregate work limits.
func NewService(metrics MetricBackend, logs LogCountBackend, limits model.QueryLimits) *Service {
	return &Service{
		metrics: metrics,
		logs:    logs,
		limits:  limits,
	}
}

// NewServiceFromStore constructs a batch execution service backed by a unified
// storage implementation using its configured query limits.
func NewServiceFromStore(store StoreBackend) *Service {
	if store == nil {
		return &Service{}
	}
	return NewService(store, store, store.QueryLimits())
}

// Execute validates req, deduplicates required leaf queries, enforces aggregate
// work budgets, evaluates formulas in topological order, and returns a
// deterministic response. On any validation, budget, cancellation, or backend
// failure, Execute returns nil and a non-nil error with no partial results.
func (s *Service) Execute(ctx context.Context, req model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("batch metrics service is not configured")
	}

	plan, err := planBatch(req)
	if err != nil {
		return nil, err
	}

	return s.executePlan(ctx, plan)
}
