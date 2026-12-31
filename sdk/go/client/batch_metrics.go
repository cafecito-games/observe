// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"
)

// BatchMetricSource selects whether a batch leaf operand queries metrics or logs.
type BatchMetricSource string

// Supported leaf query sources for POST /v1/metrics/batch.
const (
	BatchMetricSourceMetrics BatchMetricSource = "metrics"
	BatchMetricSourceLogs    BatchMetricSource = "logs"
)

// BatchMetricOutput selects whether a batch formula returns aligned time-series
// points or a single reduced scalar per label group.
type BatchMetricOutput string

// Supported formula output shapes for POST /v1/metrics/batch.
const (
	BatchMetricOutputSeries BatchMetricOutput = "series"
	BatchMetricOutputScalar BatchMetricOutput = "scalar"
)

// BatchMetricAggOrder selects whether a scalar formula aggregates each operand
// before applying the expression or evaluates per bucket first.
type BatchMetricAggOrder string

// Supported scalar aggregation orders for POST /v1/metrics/batch.
const (
	BatchMetricAggOrderBefore BatchMetricAggOrder = "before"
	BatchMetricAggOrderAfter  BatchMetricAggOrder = "after"
)

// BatchMetricCompare selects an optional comparison window for scalar formulas.
type BatchMetricCompare string

// Supported comparison modes for POST /v1/metrics/batch.
const (
	BatchMetricComparePreviousWindow BatchMetricCompare = "previous_window"
)

// BatchMetricQuery declares one named metric or bucketed log-count leaf operand
// in a POST /v1/metrics/batch request.
type BatchMetricQuery struct {
	Name    string            `json:"name"`
	Source  BatchMetricSource `json:"source,omitempty"`
	Project string            `json:"project,omitempty"`
	Metric  string            `json:"metric,omitempty"`
	Search  string            `json:"q,omitempty"`
	Levels  []string          `json:"levels,omitempty"`
	Where   map[string]string `json:"where,omitempty"`
	GroupBy []string          `json:"group_by,omitempty"`
	Agg     string            `json:"agg,omitempty"`
}

// BatchMetricFormula declares one named arithmetic formula evaluated over
// declared queries and other named formulas in the same batch.
type BatchMetricFormula struct {
	Name       string              `json:"name"`
	Expression string              `json:"expression"`
	Output     BatchMetricOutput   `json:"output,omitempty"`
	Agg        string              `json:"agg,omitempty"`
	AggOrder   BatchMetricAggOrder `json:"agg_order,omitempty"`
	Top        int                 `json:"top,omitempty"`
	Compare    BatchMetricCompare  `json:"compare,omitempty"`
}

// BatchMetricsRequest specifies a bounded batch of named metric/log operands
// and named arithmetic formulas evaluated over a shared window and step via
// POST /v1/metrics/batch.
type BatchMetricsRequest struct {
	From           time.Time            `json:"from"`
	To             time.Time            `json:"to"`
	Step           time.Duration        `json:"step,omitempty"`
	Queries        []BatchMetricQuery   `json:"queries"`
	Formulas       []BatchMetricFormula `json:"formulas,omitempty"`
	IncludeQueries bool                 `json:"include_queries,omitempty"`
}

type batchMetricsRequestWire struct {
	From           time.Time            `json:"from"`
	To             time.Time            `json:"to"`
	Step           string               `json:"step,omitempty"`
	Queries        []BatchMetricQuery   `json:"queries"`
	Formulas       []BatchMetricFormula `json:"formulas,omitempty"`
	IncludeQueries bool                 `json:"include_queries,omitempty"`
}

// MarshalJSON encodes BatchMetricsRequest using the POST /v1/metrics/batch wire
// contract, formatting non-zero Step values as Go duration strings and encoding
// empty query slices as [].
func (r BatchMetricsRequest) MarshalJSON() ([]byte, error) {
	queries := r.Queries
	if queries == nil {
		queries = []BatchMetricQuery{}
	}
	wire := batchMetricsRequestWire{
		From:           r.From.UTC(),
		To:             r.To.UTC(),
		Queries:        queries,
		Formulas:       r.Formulas,
		IncludeQueries: r.IncludeQueries,
	}
	if r.Step != 0 {
		wire.Step = r.Step.String()
	}
	return json.Marshal(wire)
}

// UnmarshalJSON decodes a POST /v1/metrics/batch JSON payload, parsing optional
// Go duration strings in step into time.Duration.
func (r *BatchMetricsRequest) UnmarshalJSON(data []byte) error {
	var wire batchMetricsRequestWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var step time.Duration
	if wire.Step != "" {
		parsed, err := time.ParseDuration(wire.Step)
		if err != nil {
			return fmt.Errorf("invalid batch metrics step %q: %w", wire.Step, err)
		}
		step = parsed
	}
	*r = BatchMetricsRequest{
		From:           wire.From,
		To:             wire.To,
		Step:           step,
		Queries:        wire.Queries,
		Formulas:       wire.Formulas,
		IncludeQueries: wire.IncludeQueries,
	}
	return nil
}

// BatchMetricPoint is a single UTC-aligned bucket value in a batch series
// result. A nil Value represents an explicit gap (missing operand, runtime
// division by zero, or non-finite arithmetic).
type BatchMetricPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     *float64  `json:"value"`
}

// BatchMetricSeries represents one aligned series in either series or scalar
// output form. Labels is omitted for ungrouped series.
type BatchMetricSeries struct {
	Labels           map[string]string  `json:"labels,omitempty"`
	Points           []BatchMetricPoint `json:"points,omitempty"`
	Value            *float64           `json:"value,omitempty"`
	HasValue         bool               `json:"-"`
	PreviousValue    *float64           `json:"previous_value,omitempty"`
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
				Value:     sanitizeBatchFloatPtr(point.Value),
			}
		}
		wire.Points = &points
	}
	if s.HasValue {
		encoded, err := marshalNullableBatchFloat(s.Value)
		if err != nil {
			return nil, err
		}
		wire.Value = encoded
	}
	if s.HasPreviousValue {
		encoded, err := marshalNullableBatchFloat(s.PreviousValue)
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
			s.Value = sanitizeBatchFloatPtr(&parsed)
		}
	}
	if len(wire.PreviousValue) > 0 {
		s.HasPreviousValue = true
		if !bytes.Equal(bytes.TrimSpace(wire.PreviousValue), []byte("null")) {
			var parsed float64
			if err := json.Unmarshal(wire.PreviousValue, &parsed); err != nil {
				return err
			}
			s.PreviousValue = sanitizeBatchFloatPtr(&parsed)
		}
	}
	return nil
}

func sanitizeBatchFloatPtr(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	normalized := *value
	if normalized == 0 {
		normalized = 0
	}
	return &normalized
}

func marshalNullableBatchFloat(value *float64) (json.RawMessage, error) {
	sanitized := sanitizeBatchFloatPtr(value)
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
	Name   string              `json:"name"`
	Output BatchMetricOutput   `json:"output"`
	Series []BatchMetricSeries `json:"series"`
}

// BatchFormulaResult holds the deterministic evaluated result of one declared
// formula. PreviousFrom and PreviousTo are populated when Compare is
// previous_window.
type BatchFormulaResult struct {
	Name         string              `json:"name"`
	Output       BatchMetricOutput   `json:"output"`
	Series       []BatchMetricSeries `json:"series"`
	PreviousFrom *time.Time          `json:"previous_from,omitempty"`
	PreviousTo   *time.Time          `json:"previous_to,omitempty"`
}

// BatchMetricsResult is the response envelope for POST /v1/metrics/batch.
type BatchMetricsResult struct {
	From time.Time     `json:"from"`
	To   time.Time     `json:"to"`
	Step time.Duration `json:"step"`
	// Resolution is the stored metric bucket width that served metric leaves
	// (coarsest resolution across metric leaves; omitted for logs-only batches).
	Resolution time.Duration `json:"resolution,omitempty"`
	// CoveredFrom is the earliest covered timestamp retained by the serving
	// resolution when later than the requested From.
	CoveredFrom time.Time `json:"covered_from,omitzero"`
	// Partial reports whether one or more coarse rollup periods within the
	// covered range were missing on disk.
	Partial  bool                 `json:"partial,omitempty"`
	Formulas []BatchFormulaResult `json:"formulas"`
	Queries  []BatchQueryResult   `json:"queries,omitempty"`
}

// BatchMetricsBackend defines the batch metrics and formula query method
// implemented by Client. It is kept separate from QueryBackend so existing
// QueryBackend implementations remain source-compatible.
type BatchMetricsBackend interface {
	BatchQueryMetrics(ctx context.Context, request BatchMetricsRequest) (*BatchMetricsResult, error)
}

var _ BatchMetricsBackend = (*Client)(nil)

// BatchQueryMetrics executes a bounded batch of named metric/log queries and
// arithmetic formulas against POST /v1/metrics/batch.
func (c *Client) BatchQueryMetrics(
	ctx context.Context,
	request BatchMetricsRequest,
) (*BatchMetricsResult, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode batch metrics request: %w", err)
	}

	body, err := c.doReadAll(ctx, http.MethodPost, "/v1/metrics/batch", nil, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	var result BatchMetricsResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode response /v1/metrics/batch: %w", err)
	}
	if result.Formulas == nil {
		result.Formulas = []BatchFormulaResult{}
	}
	for index := range result.Formulas {
		if result.Formulas[index].Series == nil {
			result.Formulas[index].Series = []BatchMetricSeries{}
		}
	}
	for index := range result.Queries {
		if result.Queries[index].Series == nil {
			result.Queries[index].Series = []BatchMetricSeries{}
		}
	}
	return &result, nil
}
