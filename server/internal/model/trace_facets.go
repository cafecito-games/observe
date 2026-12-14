// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import "time"

// TraceFacetFieldKind identifies whether a discovered trace facet field is a
// promoted trace dimension or a transaction tag.
type TraceFacetFieldKind string

const (
	// TraceFacetFieldPromoted identifies a built-in promoted trace facet field.
	TraceFacetFieldPromoted TraceFacetFieldKind = "promoted"
	// TraceFacetFieldTag identifies a discovered transaction tag facet field.
	TraceFacetFieldTag TraceFacetFieldKind = "tag"
)

const (
	// TraceFacetOutcomeOK is the outcome facet value for traces with zero errors.
	TraceFacetOutcomeOK = "ok"
	// TraceFacetOutcomeError is the outcome facet value for traces with at least one error.
	TraceFacetOutcomeError = "error"
)

// TraceFacetQuery filters distributed traces and bounds returned facet fields and values.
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
	AllowPartial  bool             `json:"allow_partial,omitempty"`
}

// TraceFacetValue is a single concrete value and its matching trace count for a facet field.
type TraceFacetValue struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// TraceFacetField summarizes matching trace coverage and top values for one facet field.
type TraceFacetField struct {
	Key             string              `json:"key"`
	Kind            TraceFacetFieldKind `json:"kind" enum:"promoted,tag"`
	MatchingTraces  int64               `json:"matching_traces"`
	Values          []TraceFacetValue   `json:"values"`
	ValuesTruncated bool                `json:"values_truncated"`
}

// TraceFacetsResponse is the contextual trace facet discovery payload.
type TraceFacetsResponse struct {
	From            time.Time           `json:"from" doc:"Resolved inclusive UTC start timestamp of the requested window. When coverage is present and coverage.partial is true, inspect coverage.effective_from for the actually covered interval."`
	To              time.Time           `json:"to" doc:"Resolved inclusive UTC end timestamp of the requested window."`
	MatchingTraces  int64               `json:"matching_traces"`
	Fields          []TraceFacetField   `json:"fields"`
	FieldsTruncated bool                `json:"fields_truncated"`
	Coverage        *TraceQueryCoverage `json:"coverage,omitempty" doc:"Present when allow_partial=true; reports the exact inclusive UTC interval covered by this response (even when partial is false). Omitted in strict mode."`
}
