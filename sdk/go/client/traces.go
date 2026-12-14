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

// TraceCoverageReason identifies the budget limit that bounded an opted-in
// partial trace summary or trace facet response.
type TraceCoverageReason string

// Supported trace coverage reasons returned by QueryTraceSummaries and
// QueryTraceFacets when Coverage.Partial is true.
const (
	// TraceCoverageReasonMaterializedTraceLimit reports that candidate discovery
	// stopped at the configured distinct trace candidate cap and covered only the
	// largest provable recent sub-interval.
	TraceCoverageReasonMaterializedTraceLimit TraceCoverageReason = "materialized_trace_limit"
)

// TraceQueryCoverage describes the exact inclusive UTC time interval covered by
// an opted-in trace summary or trace facet response.
type TraceQueryCoverage struct {
	// Partial is true when candidate discovery hit the configured distinct trace
	// candidate limit and covered only the most recent provable sub-interval.
	// When true, unsearched history strictly before EffectiveFrom may still
	// contain matching traces even when HasMore is false.
	Partial bool `json:"partial"`
	// Reason is populated only when Partial is true and identifies the budget
	// limit that bounded the covered window.
	Reason TraceCoverageReason `json:"reason,omitempty"`
	// RequestedFrom is the resolved inclusive UTC start timestamp of the
	// requested window.
	RequestedFrom time.Time `json:"requested_from"`
	// RequestedTo is the resolved inclusive UTC end timestamp of the requested
	// window.
	RequestedTo time.Time `json:"requested_to"`
	// EffectiveFrom is the exact inclusive UTC start timestamp provably covered
	// by the response (equals RequestedFrom when Partial is false; strictly after
	// RequestedFrom when Partial is true).
	EffectiveFrom time.Time `json:"effective_from"`
	// EffectiveTo is the exact inclusive UTC end timestamp provably covered by
	// the response (equals RequestedTo).
	EffectiveTo time.Time `json:"effective_to"`
	// CandidatesExamined is the number of distinct candidate trace IDs evaluated
	// before whole-trace filters on this request; may vary across pages.
	CandidatesExamined int `json:"candidates_examined"`
	// CandidateLimit is the configured positive distinct trace candidate limit
	// enforced on this request.
	CandidateLimit int `json:"candidate_limit"`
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
	// AllowPartial opts in to bounded partial trace coverage via
	// allow_partial=true. When false (the default), allow_partial is omitted and
	// strict mode is preserved; any partial response is rejected.
	AllowPartial bool `json:"allow_partial,omitempty"`
}

// TracePage is a cursor-paginated response of aggregated trace summaries from
// GET /v1/traces.
type TracePage struct {
	Traces     []TraceSummary `json:"traces"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
	// Coverage reports the exact inclusive UTC interval covered by this response
	// when provided by the server (populated for allow_partial=true requests on
	// current servers; nil for legacy responses without coverage). Inspect
	// Coverage.Partial independently of HasMore.
	Coverage *TraceQueryCoverage `json:"coverage,omitempty"`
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
	// AllowPartial opts in to bounded partial trace coverage via
	// allow_partial=true. When false (the default), allow_partial is omitted and
	// strict mode is preserved; any partial response is rejected.
	AllowPartial bool `json:"allow_partial,omitempty"`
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
	// Coverage reports the exact inclusive UTC interval covered by this response
	// when provided by the server (populated for allow_partial=true requests on
	// current servers; nil for legacy responses without coverage). Inspect
	// Coverage.Partial independently of FieldsTruncated and ValuesTruncated.
	Coverage *TraceQueryCoverage `json:"coverage,omitempty"`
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
	var wirePage wireTracePage
	if err := decodeStrictJSONObject(body, "/v1/traces", &wirePage); err != nil {
		return nil, err
	}
	page, err := convertWireTracePage(&wirePage, query.AllowPartial)
	if err != nil {
		return nil, fmt.Errorf("decode response /v1/traces: %w", err)
	}
	return page, nil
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
	var wireResponse wireTraceFacetsResponse
	if err := decodeStrictJSONObject(body, "/v1/traces/facets", &wireResponse); err != nil {
		return nil, err
	}
	response, err := convertWireTraceFacetsResponse(&wireResponse, query.AllowPartial)
	if err != nil {
		return nil, fmt.Errorf("decode response /v1/traces/facets: %w", err)
	}
	return response, nil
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
	AllowPartial  bool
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
		AllowPartial:  query.AllowPartial,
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
		AllowPartial:  query.AllowPartial,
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
	if input.AllowPartial {
		params.Set("allow_partial", "true")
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

type wireTraceSummary struct {
	TraceID          *string    `json:"trace_id"`
	ProjectID        string     `json:"project_id,omitempty"`
	Name             *string    `json:"name"`
	StartedAt        *time.Time `json:"started_at"`
	LastActivityAt   *time.Time `json:"last_activity_at"`
	DurationMs       *float64   `json:"duration_ms"`
	Services         []*string  `json:"services"`
	SpanCount        *int       `json:"span_count"`
	TransactionCount *int       `json:"transaction_count"`
	ErrorCount       *int       `json:"error_count"`
	Environment      string     `json:"environment,omitempty"`
	Release          string     `json:"release,omitempty"`
}

type wireTraceQueryCoverage struct {
	Partial            *bool           `json:"partial"`
	Reason             json.RawMessage `json:"reason,omitempty"`
	RequestedFrom      *time.Time      `json:"requested_from"`
	RequestedTo        *time.Time      `json:"requested_to"`
	EffectiveFrom      *time.Time      `json:"effective_from"`
	EffectiveTo        *time.Time      `json:"effective_to"`
	CandidatesExamined *int            `json:"candidates_examined"`
	CandidateLimit     *int            `json:"candidate_limit"`
}

type wireTracePage struct {
	Traces     []*wireTraceSummary `json:"traces"`
	NextCursor string              `json:"next_cursor,omitempty"`
	HasMore    *bool               `json:"has_more"`
	Coverage   json.RawMessage     `json:"coverage,omitempty"`
}

type wireTraceFacetValue struct {
	Value *string `json:"value"`
	Count *int64  `json:"count"`
}

type wireTraceFacetField struct {
	Key             *string                `json:"key"`
	Kind            *TraceFacetFieldKind   `json:"kind"`
	MatchingTraces  *int64                 `json:"matching_traces"`
	Values          []*wireTraceFacetValue `json:"values"`
	ValuesTruncated *bool                  `json:"values_truncated"`
}

type wireTraceFacetsResponse struct {
	From            *time.Time             `json:"from"`
	To              *time.Time             `json:"to"`
	MatchingTraces  *int64                 `json:"matching_traces"`
	Fields          []*wireTraceFacetField `json:"fields"`
	FieldsTruncated *bool                  `json:"fields_truncated"`
	Coverage        json.RawMessage        `json:"coverage,omitempty"`
}

func decodeStrictJSONObject(body []byte, path string, out any) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("decode response %s: expected JSON object", path)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("decode response %s: %w", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode response %s: unexpected trailing JSON data", path)
	}
	return nil
}

func convertWireTraceQueryCoverage(raw json.RawMessage, allowPartial bool) (*TraceQueryCoverage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("coverage must be a JSON object")
	}
	var wire wireTraceQueryCoverage
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return nil, fmt.Errorf("coverage: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("coverage: unexpected trailing JSON data")
	}

	if wire.Partial == nil {
		return nil, errors.New("coverage missing required 'partial' field")
	}
	if wire.RequestedFrom == nil {
		return nil, errors.New("coverage missing required 'requested_from' field")
	}
	if wire.RequestedFrom.IsZero() {
		return nil, errors.New("coverage 'requested_from' must not be zero")
	}
	if wire.RequestedTo == nil {
		return nil, errors.New("coverage missing required 'requested_to' field")
	}
	if wire.RequestedTo.IsZero() {
		return nil, errors.New("coverage 'requested_to' must not be zero")
	}
	if wire.EffectiveFrom == nil {
		return nil, errors.New("coverage missing required 'effective_from' field")
	}
	if wire.EffectiveFrom.IsZero() {
		return nil, errors.New("coverage 'effective_from' must not be zero")
	}
	if wire.EffectiveTo == nil {
		return nil, errors.New("coverage missing required 'effective_to' field")
	}
	if wire.EffectiveTo.IsZero() {
		return nil, errors.New("coverage 'effective_to' must not be zero")
	}
	if wire.CandidatesExamined == nil {
		return nil, errors.New("coverage missing required 'candidates_examined' field")
	}
	if wire.CandidateLimit == nil {
		return nil, errors.New("coverage missing required 'candidate_limit' field")
	}

	requestedFrom := wire.RequestedFrom.UTC()
	requestedTo := wire.RequestedTo.UTC()
	effectiveFrom := wire.EffectiveFrom.UTC()
	effectiveTo := wire.EffectiveTo.UTC()

	if requestedTo.Before(requestedFrom) {
		return nil, fmt.Errorf(
			"coverage 'requested_from' (%s) must not be after 'requested_to' (%s)",
			requestedFrom.Format(time.RFC3339Nano),
			requestedTo.Format(time.RFC3339Nano),
		)
	}
	if effectiveTo.Before(effectiveFrom) {
		return nil, fmt.Errorf(
			"coverage 'effective_from' (%s) must not be after 'effective_to' (%s)",
			effectiveFrom.Format(time.RFC3339Nano),
			effectiveTo.Format(time.RFC3339Nano),
		)
	}
	if !effectiveTo.Equal(requestedTo) {
		return nil, fmt.Errorf(
			"coverage 'effective_to' (%s) must equal 'requested_to' (%s)",
			effectiveTo.Format(time.RFC3339Nano),
			requestedTo.Format(time.RFC3339Nano),
		)
	}
	if effectiveFrom.Before(requestedFrom) {
		return nil, fmt.Errorf(
			"coverage 'effective_from' (%s) must not precede 'requested_from' (%s)",
			effectiveFrom.Format(time.RFC3339Nano),
			requestedFrom.Format(time.RFC3339Nano),
		)
	}

	if *wire.CandidateLimit <= 0 {
		return nil, fmt.Errorf("coverage 'candidate_limit' must be positive (got %d)", *wire.CandidateLimit)
	}
	if *wire.CandidatesExamined < 0 {
		return nil, fmt.Errorf("coverage 'candidates_examined' must be non-negative (got %d)", *wire.CandidatesExamined)
	}
	if *wire.CandidatesExamined > *wire.CandidateLimit {
		return nil, fmt.Errorf(
			"coverage 'candidates_examined' (%d) must not exceed 'candidate_limit' (%d)",
			*wire.CandidatesExamined, *wire.CandidateLimit,
		)
	}

	var (
		reason    TraceCoverageReason
		hasReason bool
	)
	if len(wire.Reason) > 0 {
		trimmedReason := bytes.TrimSpace(wire.Reason)
		if bytes.Equal(trimmedReason, []byte("null")) {
			return nil, errors.New("coverage 'reason' must not be null")
		}
		if err := json.Unmarshal(trimmedReason, &reason); err != nil {
			return nil, fmt.Errorf("coverage 'reason' must be a string: %w", err)
		}
		hasReason = true
	}

	if *wire.Partial {
		if !allowPartial {
			return nil, errors.New("unexpected partial coverage when allow_partial is false")
		}
		if !effectiveFrom.After(requestedFrom) {
			return nil, fmt.Errorf(
				"partial coverage 'effective_from' (%s) must be strictly after 'requested_from' (%s)",
				effectiveFrom.Format(time.RFC3339Nano),
				requestedFrom.Format(time.RFC3339Nano),
			)
		}
		if !hasReason || reason == "" {
			return nil, errors.New("partial coverage missing required 'reason' field")
		}
		if reason != TraceCoverageReasonMaterializedTraceLimit {
			return nil, fmt.Errorf("partial coverage has unknown 'reason' %q", reason)
		}
		if *wire.CandidatesExamined <= 0 {
			return nil, fmt.Errorf("partial coverage 'candidates_examined' must be positive (got %d)", *wire.CandidatesExamined)
		}
	} else {
		if !effectiveFrom.Equal(requestedFrom) {
			return nil, fmt.Errorf(
				"complete coverage 'effective_from' (%s) must equal 'requested_from' (%s)",
				effectiveFrom.Format(time.RFC3339Nano),
				requestedFrom.Format(time.RFC3339Nano),
			)
		}
		if hasReason {
			return nil, fmt.Errorf("complete coverage must not include 'reason' (got %q)", reason)
		}
	}

	return &TraceQueryCoverage{
		Partial:            *wire.Partial,
		Reason:             reason,
		RequestedFrom:      requestedFrom,
		RequestedTo:        requestedTo,
		EffectiveFrom:      effectiveFrom,
		EffectiveTo:        effectiveTo,
		CandidatesExamined: *wire.CandidatesExamined,
		CandidateLimit:     *wire.CandidateLimit,
	}, nil
}

func convertWireTracePage(wire *wireTracePage, allowPartial bool) (*TracePage, error) {
	if wire.Traces == nil {
		return nil, errors.New("missing required 'traces' array")
	}
	if wire.HasMore == nil {
		return nil, errors.New("missing required 'has_more' field")
	}
	if *wire.HasMore && strings.TrimSpace(wire.NextCursor) == "" {
		return nil, errors.New("has_more is true but next_cursor is empty")
	}
	if !*wire.HasMore && wire.NextCursor != "" {
		return nil, errors.New("has_more is false but next_cursor is non-empty")
	}
	coverage, err := convertWireTraceQueryCoverage(wire.Coverage, allowPartial)
	if err != nil {
		return nil, err
	}

	traces := make([]TraceSummary, 0, len(wire.Traces))
	for index, item := range wire.Traces {
		if item == nil {
			return nil, fmt.Errorf("traces[%d] must not be null", index)
		}
		if item.TraceID == nil || *item.TraceID == "" {
			return nil, fmt.Errorf("traces[%d] missing required 'trace_id'", index)
		}
		if item.Name == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'name'", index)
		}
		if item.StartedAt == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'started_at'", index)
		}
		if item.LastActivityAt == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'last_activity_at'", index)
		}
		if item.DurationMs == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'duration_ms'", index)
		}
		if math.IsNaN(*item.DurationMs) || math.IsInf(*item.DurationMs, 0) || *item.DurationMs < 0 {
			return nil, fmt.Errorf("traces[%d] has invalid duration_ms %g", index, *item.DurationMs)
		}
		if item.Services == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'services' array", index)
		}
		services := make([]string, 0, len(item.Services))
		for serviceIndex, servicePtr := range item.Services {
			if servicePtr == nil {
				return nil, fmt.Errorf("traces[%d].services[%d] must not be null", index, serviceIndex)
			}
			services = append(services, *servicePtr)
		}
		if item.SpanCount == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'span_count'", index)
		}
		if *item.SpanCount < 0 {
			return nil, fmt.Errorf("traces[%d] has negative span_count %d", index, *item.SpanCount)
		}
		if item.TransactionCount == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'transaction_count'", index)
		}
		if *item.TransactionCount < 0 {
			return nil, fmt.Errorf("traces[%d] has negative transaction_count %d", index, *item.TransactionCount)
		}
		if item.ErrorCount == nil {
			return nil, fmt.Errorf("traces[%d] missing required 'error_count'", index)
		}
		if *item.ErrorCount < 0 {
			return nil, fmt.Errorf("traces[%d] has negative error_count %d", index, *item.ErrorCount)
		}

		traces = append(traces, TraceSummary{
			TraceID:          *item.TraceID,
			ProjectID:        item.ProjectID,
			Name:             *item.Name,
			StartedAt:        *item.StartedAt,
			LastActivityAt:   *item.LastActivityAt,
			DurationMs:       *item.DurationMs,
			Services:         services,
			SpanCount:        *item.SpanCount,
			TransactionCount: *item.TransactionCount,
			ErrorCount:       *item.ErrorCount,
			Environment:      item.Environment,
			Release:          item.Release,
		})
	}

	return &TracePage{
		Traces:     traces,
		NextCursor: wire.NextCursor,
		HasMore:    *wire.HasMore,
		Coverage:   coverage,
	}, nil
}

func convertWireTraceFacetsResponse(wire *wireTraceFacetsResponse, allowPartial bool) (*TraceFacetsResponse, error) {
	if wire.From == nil {
		return nil, errors.New("missing required 'from' field")
	}
	if wire.From.IsZero() {
		return nil, errors.New("response 'from' must not be zero")
	}
	if wire.To == nil {
		return nil, errors.New("missing required 'to' field")
	}
	if wire.To.IsZero() {
		return nil, errors.New("response 'to' must not be zero")
	}
	if wire.To.Before(*wire.From) {
		return nil, fmt.Errorf(
			"response 'from' (%s) must not be after 'to' (%s)",
			wire.From.UTC().Format(time.RFC3339Nano),
			wire.To.UTC().Format(time.RFC3339Nano),
		)
	}
	if wire.MatchingTraces == nil {
		return nil, errors.New("missing required 'matching_traces' field")
	}
	if *wire.MatchingTraces < 0 {
		return nil, fmt.Errorf("negative matching_traces %d", *wire.MatchingTraces)
	}
	if wire.Fields == nil {
		return nil, errors.New("missing required 'fields' array")
	}
	if wire.FieldsTruncated == nil {
		return nil, errors.New("missing required 'fields_truncated' field")
	}
	coverage, err := convertWireTraceQueryCoverage(wire.Coverage, allowPartial)
	if err != nil {
		return nil, err
	}
	if coverage != nil {
		if !coverage.RequestedFrom.Equal(*wire.From) {
			return nil, fmt.Errorf(
				"coverage 'requested_from' (%s) does not match response 'from' (%s)",
				coverage.RequestedFrom.Format(time.RFC3339Nano),
				wire.From.UTC().Format(time.RFC3339Nano),
			)
		}
		if !coverage.RequestedTo.Equal(*wire.To) {
			return nil, fmt.Errorf(
				"coverage 'requested_to' (%s) does not match response 'to' (%s)",
				coverage.RequestedTo.Format(time.RFC3339Nano),
				wire.To.UTC().Format(time.RFC3339Nano),
			)
		}
	}

	fields := make([]TraceFacetField, 0, len(wire.Fields))
	for fieldIndex, field := range wire.Fields {
		if field == nil {
			return nil, fmt.Errorf("fields[%d] must not be null", fieldIndex)
		}
		if field.Key == nil || *field.Key == "" {
			return nil, fmt.Errorf("fields[%d] missing required 'key'", fieldIndex)
		}
		if field.Kind == nil {
			return nil, fmt.Errorf("fields[%d] missing required 'kind'", fieldIndex)
		}
		if *field.Kind != TraceFacetFieldPromoted && *field.Kind != TraceFacetFieldTag {
			return nil, fmt.Errorf("fields[%d] has unknown kind %q", fieldIndex, *field.Kind)
		}
		if field.MatchingTraces == nil {
			return nil, fmt.Errorf("fields[%d] missing required 'matching_traces'", fieldIndex)
		}
		if *field.MatchingTraces < 0 {
			return nil, fmt.Errorf("fields[%d] has negative matching_traces %d", fieldIndex, *field.MatchingTraces)
		}
		if field.Values == nil {
			return nil, fmt.Errorf("fields[%d] missing required 'values' array", fieldIndex)
		}
		if field.ValuesTruncated == nil {
			return nil, fmt.Errorf("fields[%d] missing required 'values_truncated'", fieldIndex)
		}

		values := make([]TraceFacetValue, 0, len(field.Values))
		for valueIndex, value := range field.Values {
			if value == nil {
				return nil, fmt.Errorf("fields[%d].values[%d] must not be null", fieldIndex, valueIndex)
			}
			if value.Value == nil {
				return nil, fmt.Errorf("fields[%d].values[%d] missing required 'value'", fieldIndex, valueIndex)
			}
			if value.Count == nil {
				return nil, fmt.Errorf("fields[%d].values[%d] missing required 'count'", fieldIndex, valueIndex)
			}
			if *value.Count < 0 {
				return nil, fmt.Errorf("fields[%d].values[%d] has negative count %d", fieldIndex, valueIndex, *value.Count)
			}
			values = append(values, TraceFacetValue{
				Value: *value.Value,
				Count: *value.Count,
			})
		}

		fields = append(fields, TraceFacetField{
			Key:             *field.Key,
			Kind:            *field.Kind,
			MatchingTraces:  *field.MatchingTraces,
			Values:          values,
			ValuesTruncated: *field.ValuesTruncated,
		})
	}

	return &TraceFacetsResponse{
		From:            *wire.From,
		To:              *wire.To,
		MatchingTraces:  *wire.MatchingTraces,
		Fields:          fields,
		FieldsTruncated: *wire.FieldsTruncated,
		Coverage:        coverage,
	}, nil
}
