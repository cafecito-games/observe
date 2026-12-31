// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

const (
	// MaxBatchQueries is the maximum number of named leaf queries allowed in one batch request.
	MaxBatchQueries = 64

	// MaxBatchFormulas is the maximum number of named formulas allowed in one batch request.
	MaxBatchFormulas = 64
)

// BatchMetricOutput selects whether a batch formula produces a time series or a
// single scalar value per aligned label group.
type BatchMetricOutput string

const (
	// BatchMetricOutputSeries evaluates a formula per aligned time bucket.
	BatchMetricOutputSeries BatchMetricOutput = "series"

	// BatchMetricOutputScalar reduces a formula to one scalar value per aligned series.
	BatchMetricOutputScalar BatchMetricOutput = "scalar"
)

// QueryLimits holds the configured admission and materialization bounds for
// single and batch telemetry queries. Zero values disable the corresponding bound.
type QueryLimits struct {
	MaxWindow        time.Duration
	MaxMatchedSeries int
	MaxPoints        int
}

// QueryBudget tracks aggregate matched input series and materialized points
// across all leaf queries, formulas, and comparison windows of one batch request.
type QueryBudget struct {
	mu            sync.Mutex
	limits        QueryLimits
	matchedSeries int
	points        int
}

// NewQueryBudget constructs a shared query budget meter enforcing limits.
func NewQueryBudget(limits QueryLimits) *QueryBudget {
	return &QueryBudget{limits: limits}
}

// Limits returns the configured bounds enforced by this budget.
func (b *QueryBudget) Limits() QueryLimits {
	if b == nil {
		return QueryLimits{}
	}
	return b.limits
}

// CheckWindow verifies that the span [from, to] does not exceed MaxWindow.
func (b *QueryBudget) CheckWindow(from, to time.Time) error {
	if b == nil || b.limits.MaxWindow <= 0 {
		return nil
	}
	span := to.Sub(from)
	if span > b.limits.MaxWindow {
		return fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, span.Round(time.Second), b.limits.MaxWindow,
		)
	}
	return nil
}

// ChargeMatchedSeries records count matched input series against MaxMatchedSeries.
func (b *QueryBudget) ChargeMatchedSeries(count int) error {
	if b == nil || count <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.matchedSeries + count
	if b.limits.MaxMatchedSeries > 0 && next > b.limits.MaxMatchedSeries {
		return fmt.Errorf(
			"%w: batch matched series (%d) exceeds the maximum of %d; narrow 'where' filters or reduce queries",
			ErrQueryBudgetExceeded, next, b.limits.MaxMatchedSeries,
		)
	}
	b.matchedSeries = next
	return nil
}

// ChargePoints records count materialized input or output points against MaxPoints.
func (b *QueryBudget) ChargePoints(count int) error {
	if b == nil || count <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.points + count
	if b.limits.MaxPoints > 0 && next > b.limits.MaxPoints {
		return fmt.Errorf(
			"%w: batch materialized points (%d) exceeds the maximum of %d; widen 'step', narrow the range, or reduce formulas",
			ErrQueryBudgetExceeded, next, b.limits.MaxPoints,
		)
	}
	b.points = next
	return nil
}

// CheckAdditionalPoints verifies without mutating the meter whether count more
// materialized points would fit within MaxPoints.
func (b *QueryBudget) CheckAdditionalPoints(count int) error {
	if b == nil || count <= 0 || b.limits.MaxPoints <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.points + count
	if next > b.limits.MaxPoints {
		return fmt.Errorf(
			"%w: batch materialized points (%d) exceeds the maximum of %d; widen 'step', narrow the range, or reduce formulas",
			ErrQueryBudgetExceeded, next, b.limits.MaxPoints,
		)
	}
	return nil
}

// MatchedSeries returns the cumulative matched series charged so far.
func (b *QueryBudget) MatchedSeries() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.matchedSeries
}

// Points returns the cumulative materialized points charged so far.
func (b *QueryBudget) Points() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.points
}

// QueryOptions controls window boundary semantics and shared work accounting
// for storage leaf queries executed on behalf of a batch request.
type QueryOptions struct {
	// ExclusiveTo treats the query window as half-open [From, To) so a previous
	// comparison window [from-(to-from), from) never overlaps points at From.
	ExclusiveTo bool

	// StrictBucketBounds restricts metric scans to stored buckets whose start
	// timestamps lie inside the requested window ([From, To) when ExclusiveTo
	// is true, or [From, To] when false), rounding unaligned lower and
	// exclusive upper bounds upward to the serving bucket width instead of
	// flooring From down into an earlier bucket.
	StrictBucketBounds bool

	// Budget, when non-nil, charges matched series and materialized points to a
	// shared batch meter so work stops as soon as any aggregate limit is crossed.
	Budget *QueryBudget
}

// BatchMetricsRequest specifies a bounded batch of named metric/log operands
// and named arithmetic formulas evaluated over a shared window and step.
type BatchMetricsRequest struct {
	From           time.Time            `json:"from"`
	To             time.Time            `json:"to"`
	Step           time.Duration        `json:"step,omitempty"`
	Queries        []BatchMetricQuery   `json:"queries"`
	Formulas       []BatchMetricFormula `json:"formulas,omitempty"`
	IncludeQueries bool                 `json:"include_queries,omitempty"`
}

// BatchMetricQuery declares one named metric or bucketed log-count leaf operand.
type BatchMetricQuery struct {
	Name    string                `json:"name"`
	Source  dashboard.QuerySource `json:"source,omitempty"`
	Project string                `json:"project,omitempty"`
	Metric  string                `json:"metric,omitempty"`
	Search  string                `json:"q,omitempty"`
	Levels  []string              `json:"levels,omitempty"`
	Where   map[string]string     `json:"where,omitempty"`
	GroupBy []string              `json:"group_by,omitempty"`
	Agg     string                `json:"agg,omitempty"`
	Top     int                   `json:"top,omitempty"`
}

// BatchMetricFormula declares one named formula evaluated over leaf queries
// and other named formulas in the same batch.
type BatchMetricFormula struct {
	Name       string                `json:"name"`
	Expression string                `json:"expression"`
	Output     BatchMetricOutput     `json:"output,omitempty"`
	Agg        string                `json:"agg,omitempty"`
	AggOrder   dashboard.AggOrder    `json:"agg_order,omitempty"`
	Top        int                   `json:"top,omitempty"`
	Compare    dashboard.CompareMode `json:"compare,omitempty"`
}

// BatchMetricPoint is a single UTC-aligned bucket value in a batch series result.
// A nil Value encodes an explicit gap (missing operand, runtime division by zero,
// or non-finite arithmetic), never zero or NaN.
type BatchMetricPoint struct {
	Timestamp time.Time `json:"timestamp" doc:"UTC-aligned bucket timestamp."`
	Value     *float64  `json:"value" nullable:"true" doc:"Evaluated bucket value, or null for an explicit gap (missing operand, runtime division by zero, or non-finite arithmetic)."`
}

// BatchMetricSeries represents one aligned series in either series or scalar
// output form. Labels is omitted for ungrouped series.
type BatchMetricSeries struct {
	Labels           map[string]string  `json:"labels,omitempty" doc:"Optional grouped dimension labels (omitted for ungrouped series)."`
	Points           []BatchMetricPoint `json:"points,omitempty" doc:"Ordered UTC-aligned bucket points (present when output is series)."`
	Value            *float64           `json:"value,omitempty" nullable:"true" doc:"Evaluated scalar value, or null for an explicit gap (present when output is scalar)."`
	HasValue         bool               `json:"-"`
	PreviousValue    *float64           `json:"previous_value,omitempty" nullable:"true" doc:"Previous-window scalar value, or null for an explicit gap (present when output is scalar with compare=previous_window)."`
	HasPreviousValue bool               `json:"-"`
}

type batchMetricSeriesWire struct {
	Labels        map[string]string   `json:"labels,omitempty"`
	Points        *[]BatchMetricPoint `json:"points,omitempty"`
	Value         json.RawMessage     `json:"value,omitempty"`
	PreviousValue json.RawMessage     `json:"previous_value,omitempty"`
}

// MarshalJSON encodes BatchMetricSeries with explicit JSON null for scalar gaps
// and compared previous-window gaps while omitting scalar fields on series output.
func (s BatchMetricSeries) MarshalJSON() ([]byte, error) {
	wire := batchMetricSeriesWire{
		Labels: s.Labels,
	}
	if s.Points != nil {
		points := make([]BatchMetricPoint, len(s.Points))
		for index, point := range s.Points {
			points[index] = BatchMetricPoint{
				Timestamp: point.Timestamp,
				Value:     sanitizeFloatPtr(point.Value),
			}
		}
		wire.Points = &points
	}
	if s.HasValue {
		encoded, err := marshalNullableFloat(s.Value)
		if err != nil {
			return nil, err
		}
		wire.Value = encoded
	}
	if s.HasPreviousValue {
		encoded, err := marshalNullableFloat(s.PreviousValue)
		if err != nil {
			return nil, err
		}
		wire.PreviousValue = encoded
	}
	return json.Marshal(wire)
}

// UnmarshalJSON decodes BatchMetricSeries while preserving HasValue and
// HasPreviousValue for explicit JSON null gaps.
func (s *BatchMetricSeries) UnmarshalJSON(data []byte) error {
	var wire batchMetricSeriesWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var points []BatchMetricPoint
	if wire.Points != nil {
		points = *wire.Points
		if points == nil {
			points = []BatchMetricPoint{}
		}
	}
	*s = BatchMetricSeries{
		Labels: wire.Labels,
		Points: points,
	}
	if len(wire.Value) > 0 {
		s.HasValue = true
		if !bytes.Equal(bytes.TrimSpace(wire.Value), []byte("null")) {
			var parsed float64
			if err := json.Unmarshal(wire.Value, &parsed); err != nil {
				return err
			}
			s.Value = sanitizeFloatPtr(&parsed)
		}
	}
	if len(wire.PreviousValue) > 0 {
		s.HasPreviousValue = true
		if !bytes.Equal(bytes.TrimSpace(wire.PreviousValue), []byte("null")) {
			var parsed float64
			if err := json.Unmarshal(wire.PreviousValue, &parsed); err != nil {
				return err
			}
			s.PreviousValue = sanitizeFloatPtr(&parsed)
		}
	}
	return nil
}

func sanitizeFloatPtr(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	normalized := *value
	if normalized == 0 {
		normalized = 0
	}
	return &normalized
}

func marshalNullableFloat(value *float64) (json.RawMessage, error) {
	sanitized := sanitizeFloatPtr(value)
	if sanitized == nil {
		return json.RawMessage("null"), nil
	}
	encoded, err := json.Marshal(*sanitized)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

// BatchQueryResult holds one normalized operand query returned when
// IncludeQueries is true.
type BatchQueryResult struct {
	Name   string              `json:"name" doc:"Declared leaf query name."`
	Output BatchMetricOutput   `json:"output" enum:"series" doc:"Result output shape (always series for leaf queries)."`
	Series []BatchMetricSeries `json:"series" doc:"Ordered leaf query series (empty array when no samples match)."`
}

// BatchFormulaResult holds the deterministic evaluated result of one declared
// formula. PreviousFrom and PreviousTo are populated when Compare is
// previous_window.
type BatchFormulaResult struct {
	Name         string              `json:"name" doc:"Declared formula name."`
	Output       BatchMetricOutput   `json:"output" enum:"series,scalar" doc:"Result output shape (series or scalar)."`
	Series       []BatchMetricSeries `json:"series" doc:"Ordered evaluated formula series (empty array when no samples match)."`
	PreviousFrom *time.Time          `json:"previous_from,omitempty" doc:"Inclusive start timestamp of the previous comparison window (present when compare=previous_window)."`
	PreviousTo   *time.Time          `json:"previous_to,omitempty" doc:"Exclusive end timestamp of the previous comparison window (present when compare=previous_window)."`
}

// BatchMetricsResult is the response envelope for a bounded batch metrics execution.
type BatchMetricsResult struct {
	From        time.Time            `json:"from" doc:"Resolved inclusive query window start timestamp."`
	To          time.Time            `json:"to" doc:"Resolved inclusive query window end timestamp."`
	Step        time.Duration        `json:"step" doc:"Resolved bucket aggregation step in nanoseconds (matching GET /v1/metrics/query)."`
	Resolution  time.Duration        `json:"resolution,omitempty" doc:"Stored metric bucket width in nanoseconds that served metric leaves (coarsest resolution across metric leaves; omitted for logs-only batches)."`
	CoveredFrom time.Time            `json:"covered_from,omitzero" doc:"Earliest covered timestamp retained by the serving resolution when later than the requested from."`
	Partial     bool                 `json:"partial,omitempty" doc:"True when one or more coarse rollup periods within the covered range are missing on disk."`
	Formulas    []BatchFormulaResult `json:"formulas" doc:"Ordered evaluated formula results (empty array when no formulas were declared)."`
	Queries     []BatchQueryResult   `json:"queries,omitempty" doc:"Ordered normalized leaf query results (present only when include_queries is true)."`
}
