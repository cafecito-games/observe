// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// TraceTagFilter matches an exact key/value transaction tag on a distributed trace.
type TraceTagFilter struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// TraceSummary aggregates all retained transactions for a single distributed trace.
type TraceSummary struct {
	TraceID          string    `json:"trace_id"`
	ProjectID        string    `json:"project_id,omitempty"`
	Name             string    `json:"name"`
	StartedAt        time.Time `json:"started_at"`
	LastActivityAt   time.Time `json:"last_activity_at"`
	DurationMs       float64   `json:"duration_ms"`
	Services         []string  `json:"services"`
	SpanCount        int       `json:"span_count"`
	TransactionCount int       `json:"transaction_count"`
	ErrorCount       int       `json:"error_count"`
	Environment      string    `json:"environment,omitempty"`
	Release          string    `json:"release,omitempty"`
}

// TraceSummaryQuery filters and paginates aggregated distributed trace summaries
// via GET /v1/traces.
//
// Unlike TransactionQuery (GET /v1/transactions), which lists individual
// transaction events, TraceSummaryQuery returns one summary per distributed
// trace_id across partitions. Repeated Services and Ops are ORed within each
// field; distinct fields and Tags are ANDed. Cursor is an opaque continuation
// token preserved byte-for-byte.
type TraceSummaryQuery struct {
	Project       string           `json:"project,omitempty"`
	From          time.Time        `json:"from"`
	To            time.Time        `json:"to"`
	Search        string           `json:"q,omitempty"`
	Services      []string         `json:"service,omitempty"`
	Environment   string           `json:"env,omitempty"`
	Release       string           `json:"release,omitempty"`
	Ops           []string         `json:"op,omitempty"`
	ServerID      string           `json:"server_id,omitempty"`
	ErrorsOnly    bool             `json:"errors_only,omitempty"`
	MinDurationMs *float64         `json:"min_ms,omitempty"`
	MaxDurationMs *float64         `json:"max_ms,omitempty"`
	Tags          []TraceTagFilter `json:"tag,omitempty"`
	Limit         int              `json:"limit,omitempty"`
	Cursor        string           `json:"cursor,omitempty"`
}

// TracePage is a cursor-paginated response of aggregated trace summaries from
// GET /v1/traces.
type TracePage struct {
	Traces     []TraceSummary `json:"traces"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
}

// TraceFacetFieldKind identifies whether a discovered trace facet field is a
// promoted trace dimension or a transaction tag.
type TraceFacetFieldKind string

// Supported trace facet field kinds returned by QueryTraceFacets.
const (
	// TraceFacetFieldPromoted identifies a built-in promoted trace facet field.
	TraceFacetFieldPromoted TraceFacetFieldKind = "promoted"
	// TraceFacetFieldTag identifies a discovered transaction tag facet field.
	TraceFacetFieldTag TraceFacetFieldKind = "tag"
)

// Supported outcome facet values returned under the promoted "outcome" field.
const (
	// TraceFacetOutcomeOK is the outcome facet value for traces with zero errors.
	TraceFacetOutcomeOK = "ok"
	// TraceFacetOutcomeError is the outcome facet value for traces with at least one error.
	TraceFacetOutcomeError = "error"
)

// TraceFacetQuery filters distributed traces and bounds returned facet fields
// and values for GET /v1/traces/facets.
type TraceFacetQuery struct {
	Project       string           `json:"project,omitempty"`
	From          time.Time        `json:"from"`
	To            time.Time        `json:"to"`
	Search        string           `json:"q,omitempty"`
	Services      []string         `json:"service,omitempty"`
	Environment   string           `json:"env,omitempty"`
	Release       string           `json:"release,omitempty"`
	Ops           []string         `json:"op,omitempty"`
	ServerID      string           `json:"server_id,omitempty"`
	ErrorsOnly    bool             `json:"errors_only,omitempty"`
	MinDurationMs *float64         `json:"min_ms,omitempty"`
	MaxDurationMs *float64         `json:"max_ms,omitempty"`
	Tags          []TraceTagFilter `json:"tag,omitempty"`
	FieldLimit    int              `json:"field_limit,omitempty"`
	ValueLimit    int              `json:"value_limit,omitempty"`
}

// TraceFacetValue is a single concrete value and its matching trace count for a
// facet field.
type TraceFacetValue struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// TraceFacetField summarizes matching trace coverage and top values for one
// discovered trace facet field.
type TraceFacetField struct {
	Key             string              `json:"key"`
	Kind            TraceFacetFieldKind `json:"kind"`
	MatchingTraces  int64               `json:"matching_traces"`
	Values          []TraceFacetValue   `json:"values"`
	ValuesTruncated bool                `json:"values_truncated"`
}

// TraceFacetsResponse is the contextual trace facet discovery payload returned
// by GET /v1/traces/facets.
type TraceFacetsResponse struct {
	From            time.Time         `json:"from"`
	To              time.Time         `json:"to"`
	MatchingTraces  int64             `json:"matching_traces"`
	Fields          []TraceFacetField `json:"fields"`
	FieldsTruncated bool              `json:"fields_truncated"`
}

// TraceSummaryBackend defines the aggregated trace summary and contextual facet
// read methods implemented by Client. It is kept separate from QueryBackend so
// existing QueryBackend implementations remain source-compatible.
type TraceSummaryBackend interface {
	QueryTraceSummaries(ctx context.Context, query TraceSummaryQuery) (*TracePage, error)
	QueryTraceFacets(ctx context.Context, query TraceFacetQuery) (*TraceFacetsResponse, error)
}

var _ TraceSummaryBackend = (*Client)(nil)

// QueryTraceSummaries retrieves cursor-paginated aggregated trace summaries
// from GET /v1/traces.
func (c *Client) QueryTraceSummaries(ctx context.Context, query TraceSummaryQuery) (*TracePage, error) {
	params, err := encodeTraceSummaryQuery(query)
	if err != nil {
		return nil, err
	}
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/traces", params, nil)
	if err != nil {
		return nil, err
	}
	var page TracePage
	if err := decodeStrictJSONObject(body, "/v1/traces", &page); err != nil {
		return nil, err
	}
	if err := validateTracePage(&page); err != nil {
		return nil, fmt.Errorf("decode response /v1/traces: %w", err)
	}
	return &page, nil
}

// QueryTraceFacets discovers contextual promoted and transaction-tag trace
// facets via GET /v1/traces/facets for traces matching query.
func (c *Client) QueryTraceFacets(ctx context.Context, query TraceFacetQuery) (*TraceFacetsResponse, error) {
	params, err := encodeTraceFacetQuery(query)
	if err != nil {
		return nil, err
	}
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/traces/facets", params, nil)
	if err != nil {
		return nil, err
	}
	var response TraceFacetsResponse
	if err := decodeStrictJSONObject(body, "/v1/traces/facets", &response); err != nil {
		return nil, err
	}
	if err := validateTraceFacetsResponse(&response); err != nil {
		return nil, fmt.Errorf("decode response /v1/traces/facets: %w", err)
	}
	return &response, nil
}

type traceFilterEncodeInput struct {
	Project       string
	From          time.Time
	To            time.Time
	Search        string
	Services      []string
	Environment   string
	Release       string
	Ops           []string
	ServerID      string
	ErrorsOnly    bool
	MinDurationMs *float64
	MaxDurationMs *float64
	Tags          []TraceTagFilter
}

func encodeTraceSummaryQuery(query TraceSummaryQuery) (url.Values, error) {
	if query.Limit < 0 {
		return nil, fmt.Errorf("observe client: limit must be non-negative (got %d)", query.Limit)
	}
	params, err := encodeTraceFilterParams(traceFilterEncodeInput{
		Project:       query.Project,
		From:          query.From,
		To:            query.To,
		Search:        query.Search,
		Services:      query.Services,
		Environment:   query.Environment,
		Release:       query.Release,
		Ops:           query.Ops,
		ServerID:      query.ServerID,
		ErrorsOnly:    query.ErrorsOnly,
		MinDurationMs: query.MinDurationMs,
		MaxDurationMs: query.MaxDurationMs,
		Tags:          query.Tags,
	})
	if err != nil {
		return nil, err
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Cursor != "" {
		params.Set("cursor", query.Cursor)
	}
	return params, nil
}

func encodeTraceFacetQuery(query TraceFacetQuery) (url.Values, error) {
	if query.FieldLimit < 0 {
		return nil, fmt.Errorf("observe client: field_limit must be non-negative (got %d)", query.FieldLimit)
	}
	if query.ValueLimit < 0 {
		return nil, fmt.Errorf("observe client: value_limit must be non-negative (got %d)", query.ValueLimit)
	}
	params, err := encodeTraceFilterParams(traceFilterEncodeInput{
		Project:       query.Project,
		From:          query.From,
		To:            query.To,
		Search:        query.Search,
		Services:      query.Services,
		Environment:   query.Environment,
		Release:       query.Release,
		Ops:           query.Ops,
		ServerID:      query.ServerID,
		ErrorsOnly:    query.ErrorsOnly,
		MinDurationMs: query.MinDurationMs,
		MaxDurationMs: query.MaxDurationMs,
		Tags:          query.Tags,
	})
	if err != nil {
		return nil, err
	}
	if query.FieldLimit > 0 {
		params.Set("field_limit", strconv.Itoa(query.FieldLimit))
	}
	if query.ValueLimit > 0 {
		params.Set("value_limit", strconv.Itoa(query.ValueLimit))
	}
	return params, nil
}

func encodeTraceFilterParams(input traceFilterEncodeInput) (url.Values, error) {
	params := url.Values{}

	if input.Project != "" {
		trimmed := strings.TrimSpace(input.Project)
		if trimmed == "" {
			return nil, errors.New("observe client: project must not be whitespace-only")
		}
		params.Set("project", trimmed)
	}
	if !input.From.IsZero() && !input.To.IsZero() && input.To.Before(input.From) {
		return nil, fmt.Errorf(
			"observe client: invalid query window: from (%s) must not be after to (%s)",
			input.From.UTC().Format(time.RFC3339Nano),
			input.To.UTC().Format(time.RFC3339Nano),
		)
	}
	if !input.From.IsZero() {
		params.Set("from", input.From.UTC().Format(time.RFC3339Nano))
	}
	if !input.To.IsZero() {
		params.Set("to", input.To.UTC().Format(time.RFC3339Nano))
	}
	if trimmed := strings.TrimSpace(input.Search); trimmed != "" {
		params.Set("q", trimmed)
	}

	services, err := normalizeClientRepeatedValues(input.Services, "service")
	if err != nil {
		return nil, err
	}
	for _, service := range services {
		params.Add("service", service)
	}

	if input.Environment != "" {
		trimmed := strings.TrimSpace(input.Environment)
		if trimmed == "" {
			return nil, errors.New("observe client: env must not be whitespace-only")
		}
		params.Set("env", trimmed)
	}
	if input.Release != "" {
		trimmed := strings.TrimSpace(input.Release)
		if trimmed == "" {
			return nil, errors.New("observe client: release must not be whitespace-only")
		}
		params.Set("release", trimmed)
	}

	ops, err := normalizeClientRepeatedValues(input.Ops, "op")
	if err != nil {
		return nil, err
	}
	for _, op := range ops {
		params.Add("op", op)
	}

	if input.ServerID != "" {
		trimmed := strings.TrimSpace(input.ServerID)
		if trimmed == "" {
			return nil, errors.New("observe client: server_id must not be whitespace-only")
		}
		params.Set("server_id", trimmed)
	}
	if input.ErrorsOnly {
		params.Set("errors_only", "true")
	}

	if input.MinDurationMs != nil {
		value := *input.MinDurationMs
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return nil, fmt.Errorf("observe client: min_ms must be a finite non-negative number (got %g)", value)
		}
		params.Set("min_ms", strconv.FormatFloat(value, 'f', -1, 64))
	}
	if input.MaxDurationMs != nil {
		value := *input.MaxDurationMs
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return nil, fmt.Errorf("observe client: max_ms must be a finite non-negative number (got %g)", value)
		}
		params.Set("max_ms", strconv.FormatFloat(value, 'f', -1, 64))
	}
	if input.MinDurationMs != nil && input.MaxDurationMs != nil && *input.MinDurationMs > *input.MaxDurationMs {
		return nil, fmt.Errorf(
			"observe client: min_ms (%g) must not exceed max_ms (%g)",
			*input.MinDurationMs, *input.MaxDurationMs,
		)
	}

	tags, err := normalizeClientTraceTags(input.Tags)
	if err != nil {
		return nil, err
	}
	for _, tag := range tags {
		params.Add("tag", tag.Key+"="+tag.Value)
	}

	return params, nil
}

func normalizeClientRepeatedValues(rawValues []string, fieldName string) ([]string, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(rawValues))
	normalized := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("observe client: %s filter value must not be empty", fieldName)
		}
		if _, exists := seen[trimmed]; !exists {
			seen[trimmed] = struct{}{}
			normalized = append(normalized, trimmed)
		}
	}
	slices.Sort(normalized)
	return normalized, nil
}

func normalizeClientTraceTags(tags []TraceTagFilter) ([]TraceTagFilter, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	byKey := make(map[string]string, len(tags))
	for _, tag := range tags {
		key := strings.TrimSpace(tag.Key)
		if key == "" {
			return nil, errors.New("observe client: tag filter key must not be empty")
		}
		value := strings.TrimSpace(tag.Value)
		if value == "" {
			return nil, fmt.Errorf("observe client: tag filter value for key %q must not be empty", key)
		}
		if existing, exists := byKey[key]; exists {
			if existing != value {
				return nil, fmt.Errorf(
					"observe client: duplicate conflicting tag filter for key %q (%q vs %q)",
					key, existing, value,
				)
			}
			continue
		}
		byKey[key] = value
	}
	normalized := make([]TraceTagFilter, 0, len(byKey))
	for key, value := range byKey {
		normalized = append(normalized, TraceTagFilter{
			Key:   key,
			Value: value,
		})
	}
	slices.SortFunc(normalized, func(left, right TraceTagFilter) int {
		return cmp.Compare(left.Key, right.Key)
	})
	return normalized, nil
}

func decodeStrictJSONObject(body []byte, path string, out any) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("decode response %s: expected JSON object", path)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("decode response %s: %w", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode response %s: unexpected trailing JSON data", path)
	}
	return nil
}

func validateTracePage(page *TracePage) error {
	if page.Traces == nil {
		return errors.New("missing required 'traces' array")
	}
	if page.HasMore && page.NextCursor == "" {
		return errors.New("has_more is true but next_cursor is empty")
	}
	for index, summary := range page.Traces {
		if summary.TraceID == "" {
			return fmt.Errorf("trace[%d] missing trace_id", index)
		}
		if summary.Services == nil {
			return fmt.Errorf("trace[%d] missing required 'services' array", index)
		}
		if math.IsNaN(summary.DurationMs) || math.IsInf(summary.DurationMs, 0) || summary.DurationMs < 0 {
			return fmt.Errorf("trace[%d] has invalid duration_ms %g", index, summary.DurationMs)
		}
		if summary.SpanCount < 0 {
			return fmt.Errorf("trace[%d] has negative span_count %d", index, summary.SpanCount)
		}
		if summary.TransactionCount < 0 {
			return fmt.Errorf("trace[%d] has negative transaction_count %d", index, summary.TransactionCount)
		}
		if summary.ErrorCount < 0 {
			return fmt.Errorf("trace[%d] has negative error_count %d", index, summary.ErrorCount)
		}
	}
	return nil
}

func validateTraceFacetsResponse(response *TraceFacetsResponse) error {
	if response.MatchingTraces < 0 {
		return fmt.Errorf("negative matching_traces %d", response.MatchingTraces)
	}
	if response.Fields == nil {
		return errors.New("missing required 'fields' array")
	}
	for fieldIndex, field := range response.Fields {
		if field.Key == "" {
			return fmt.Errorf("fields[%d] missing key", fieldIndex)
		}
		if field.Kind != TraceFacetFieldPromoted && field.Kind != TraceFacetFieldTag {
			return fmt.Errorf("fields[%d] has unknown kind %q", fieldIndex, field.Kind)
		}
		if field.MatchingTraces < 0 {
			return fmt.Errorf("fields[%d] has negative matching_traces %d", fieldIndex, field.MatchingTraces)
		}
		if field.Values == nil {
			return fmt.Errorf("fields[%d] missing required 'values' array", fieldIndex)
		}
		for valueIndex, value := range field.Values {
			if value.Count < 0 {
				return fmt.Errorf("fields[%d].values[%d] has negative count %d", fieldIndex, valueIndex, value.Count)
			}
		}
	}
	return nil
}
