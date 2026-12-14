// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// TraceCursorVersionCurrent is the canonical version tag encoded in strict
// opaque trace-summary pagination cursors.
const TraceCursorVersionCurrent = 1

// TraceCursorVersionCoverage is the canonical version tag encoded in opted-in
// partial-coverage trace-summary pagination cursors.
const TraceCursorVersionCoverage = 2

// TraceCoverageReason identifies the budget limit that bounded an opted-in
// partial trace response.
type TraceCoverageReason string

const (
	// TraceCoverageReasonMaterializedTraceLimit reports that candidate discovery
	// stopped at the configured distinct trace candidate cap and covered only the
	// largest provable recent sub-interval.
	TraceCoverageReasonMaterializedTraceLimit TraceCoverageReason = "materialized_trace_limit"
)

// TraceQueryCoverage describes the exact inclusive UTC time interval covered by
// an opted-in trace list or trace facet response.
type TraceQueryCoverage struct {
	Partial            bool                `json:"partial" doc:"True when candidate discovery hit the configured distinct trace candidate limit and covered only the most recent provable sub-interval. When true, unsearched history strictly before effective_from may still contain matching traces; narrow the time window or select a project to search further back."`
	Reason             TraceCoverageReason `json:"reason,omitempty" enum:"materialized_trace_limit" doc:"Present only when partial is true; identifies the budget limit that bounded the covered window."`
	RequestedFrom      time.Time           `json:"requested_from" doc:"Resolved inclusive UTC start timestamp of the requested window (RFC 3339 with optional nanoseconds)."`
	RequestedTo        time.Time           `json:"requested_to" doc:"Resolved inclusive UTC end timestamp of the requested window (RFC 3339 with optional nanoseconds)."`
	EffectiveFrom      time.Time           `json:"effective_from" doc:"Exact inclusive UTC start timestamp provably covered by this response (equals requested_from when partial is false; strictly after requested_from when partial is true)."`
	EffectiveTo        time.Time           `json:"effective_to" doc:"Exact inclusive UTC end timestamp provably covered by this response (equals requested_to)."`
	CandidatesExamined int                 `json:"candidates_examined" minimum:"0" doc:"Distinct candidate trace IDs evaluated before whole-trace filters on this page request. For recent unfiltered GET /v1/traces queries served incrementally without materializing the full window, this reports per-page work (and may vary across pages or be smaller than total window cardinality) while effective_from and effective_to cover the full requested window (partial=false)."`
	CandidateLimit     int                 `json:"candidate_limit" minimum:"1" doc:"Configured positive distinct trace candidate limit enforced on this request."`
}

// TraceTagFilter matches an exact key/value transaction tag on a trace.
type TraceTagFilter struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ParseTraceTagFilter parses a "key=value" transaction tag predicate.
// Keys and values must be non-empty after whitespace trimming; values may
// contain additional "=" characters.
func ParseTraceTagFilter(raw string) (TraceTagFilter, error) {
	key, value, hasEquals := strings.Cut(raw, "=")
	if !hasEquals {
		return TraceTagFilter{}, fmt.Errorf("%w: malformed tag filter %q: expected key=value", ErrInvalidQuery, raw)
	}
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return TraceTagFilter{}, fmt.Errorf("%w: tag filter key must not be empty", ErrInvalidQuery)
	}
	trimmedValue := strings.TrimSpace(value)
	if trimmedValue == "" {
		return TraceTagFilter{}, fmt.Errorf("%w: tag filter value for key %q must not be empty", ErrInvalidQuery, trimmedKey)
	}
	return TraceTagFilter{
		Key:   trimmedKey,
		Value: trimmedValue,
	}, nil
}

// ParseTraceTagFilters parses and normalizes a list of repeated "key=value"
// transaction tag predicates. Identical clauses deduplicate once, conflicting
// duplicate keys fail with ErrInvalidQuery, and the result is sorted by key.
func ParseTraceTagFilters(rawFilters []string) ([]TraceTagFilter, error) {
	if len(rawFilters) == 0 {
		return nil, nil
	}
	parsed := make([]TraceTagFilter, 0, len(rawFilters))
	for _, raw := range rawFilters {
		filter, err := ParseTraceTagFilter(raw)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, filter)
	}
	return NormalizeTraceTagFilters(parsed)
}

// NormalizeTraceTagFilters validates, deduplicates, and deterministically sorts
// transaction tag predicates. Empty keys or values and conflicting duplicate
// keys fail with ErrInvalidQuery.
func NormalizeTraceTagFilters(tags []TraceTagFilter) ([]TraceTagFilter, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	byKey := make(map[string]string, len(tags))
	for _, tag := range tags {
		key := strings.TrimSpace(tag.Key)
		if key == "" {
			return nil, fmt.Errorf("%w: tag filter key must not be empty", ErrInvalidQuery)
		}
		value := strings.TrimSpace(tag.Value)
		if value == "" {
			return nil, fmt.Errorf("%w: tag filter value for key %q must not be empty", ErrInvalidQuery, key)
		}
		if existing, exists := byKey[key]; exists {
			if existing != value {
				return nil, fmt.Errorf(
					"%w: duplicate conflicting tag filter for key %q (%q vs %q)",
					ErrInvalidQuery, key, existing, value,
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

// TraceSummaryQuery filters and paginates aggregated distributed trace summaries.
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
	AllowPartial  bool             `json:"allow_partial,omitempty"`
}

// TracePage is a cursor-paginated response of aggregated trace summaries.
type TracePage struct {
	Traces     []TraceSummary      `json:"traces"`
	NextCursor string              `json:"next_cursor,omitempty"`
	HasMore    bool                `json:"has_more"`
	Coverage   *TraceQueryCoverage `json:"coverage,omitempty" doc:"Present when allow_partial=true; reports the exact inclusive UTC interval covered by this response (even when partial is false). Omitted in strict mode."`
}

// TraceCursor identifies a deterministic position in the trace-summary total
// order (last_activity_ns DESC, trace_id ASC). Version 1 cursors are used by
// strict pagination; version 2 cursors are used by allow_partial=true
// pagination and additionally pin the resolved request bounds, coverage floor,
// and canonical project+predicate fingerprint.
type TraceCursor struct {
	Version         int    `json:"v"`
	LastActivityNS  int64  `json:"t"`
	TraceID         string `json:"id"`
	RequestedFromNS int64  `json:"rf,omitempty"`
	RequestedToNS   int64  `json:"rt,omitempty"`
	EffectiveFromNS int64  `json:"ef,omitempty"`
	FilterHash      string `json:"f,omitempty"`
}

type traceCursorV1Wire struct {
	Version        int    `json:"v"`
	LastActivityNS int64  `json:"t"`
	TraceID        string `json:"id"`
}

type traceCursorV2Wire struct {
	Version         int    `json:"v"`
	LastActivityNS  int64  `json:"t"`
	TraceID         string `json:"id"`
	RequestedFromNS int64  `json:"rf"`
	RequestedToNS   int64  `json:"rt"`
	EffectiveFromNS int64  `json:"ef"`
	FilterHash      string `json:"f"`
}

type traceCursorVersionProbe struct {
	Version int `json:"v"`
}

func isValidTraceCursorFilterHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for index := range len(hash) {
		ch := hash[index]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// EncodeTraceCursor encodes cursor into a canonical URL-safe opaque token.
func EncodeTraceCursor(cursor TraceCursor) (string, error) {
	if cursor.LastActivityNS < 0 {
		return "", fmt.Errorf("%w: trace cursor timestamp must be non-negative", ErrInvalidQuery)
	}
	if cursor.TraceID == "" || strings.TrimSpace(cursor.TraceID) != cursor.TraceID {
		return "", fmt.Errorf("%w: trace cursor trace_id must be non-empty without surrounding whitespace", ErrInvalidQuery)
	}

	var wirePayload any
	switch cursor.Version {
	case TraceCursorVersionCurrent:
		if cursor.RequestedFromNS != 0 || cursor.RequestedToNS != 0 || cursor.EffectiveFromNS != 0 || cursor.FilterHash != "" {
			return "", fmt.Errorf("%w: v1 trace cursor must not include coverage metadata", ErrInvalidQuery)
		}
		wirePayload = traceCursorV1Wire{
			Version:        cursor.Version,
			LastActivityNS: cursor.LastActivityNS,
			TraceID:        cursor.TraceID,
		}
	case TraceCursorVersionCoverage:
		if cursor.RequestedFromNS < 0 || cursor.RequestedToNS < 0 || cursor.EffectiveFromNS < 0 {
			return "", fmt.Errorf("%w: trace cursor coverage bounds must be non-negative", ErrInvalidQuery)
		}
		if cursor.EffectiveFromNS < cursor.RequestedFromNS || cursor.RequestedToNS < cursor.EffectiveFromNS {
			return "", fmt.Errorf("%w: trace cursor coverage bounds are invalid", ErrInvalidQuery)
		}
		if cursor.LastActivityNS < cursor.EffectiveFromNS {
			return "", fmt.Errorf("%w: trace cursor timestamp precedes coverage floor", ErrInvalidQuery)
		}
		if !isValidTraceCursorFilterHash(cursor.FilterHash) {
			return "", fmt.Errorf("%w: trace cursor filter binding is invalid", ErrInvalidQuery)
		}
		wirePayload = traceCursorV2Wire(cursor)
	default:
		return "", fmt.Errorf("%w: unsupported trace cursor version %d", ErrInvalidQuery, cursor.Version)
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(wirePayload); err != nil {
		return "", fmt.Errorf("%w: encode trace cursor: %v", ErrInvalidQuery, err)
	}
	canonicalJSON := bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
	return base64.RawURLEncoding.EncodeToString(canonicalJSON), nil
}

// DecodeTraceCursor strictly decodes and validates a canonical URL-safe trace
// cursor token. Non-canonical encodings, unknown fields, version mismatches,
// and raw timestamps fail closed with ErrInvalidQuery.
func DecodeTraceCursor(token string) (TraceCursor, error) {
	if token == "" || strings.TrimSpace(token) != token {
		return TraceCursor{}, fmt.Errorf("%w: malformed trace cursor", ErrInvalidQuery)
	}

	rawJSON, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor encoding", ErrInvalidQuery)
	}

	var probe traceCursorVersionProbe
	if err := json.Unmarshal(rawJSON, &probe); err != nil {
		return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor payload", ErrInvalidQuery)
	}

	decoder := json.NewDecoder(bytes.NewReader(rawJSON))
	decoder.DisallowUnknownFields()

	var cursor TraceCursor
	switch probe.Version {
	case TraceCursorVersionCurrent:
		var wire traceCursorV1Wire
		if err := decoder.Decode(&wire); err != nil {
			return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor payload", ErrInvalidQuery)
		}
		cursor = TraceCursor{
			Version:        wire.Version,
			LastActivityNS: wire.LastActivityNS,
			TraceID:        wire.TraceID,
		}
	case TraceCursorVersionCoverage:
		var wire traceCursorV2Wire
		if err := decoder.Decode(&wire); err != nil {
			return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor payload", ErrInvalidQuery)
		}
		cursor = TraceCursor(wire)
	default:
		return TraceCursor{}, fmt.Errorf("%w: unsupported trace cursor version %d", ErrInvalidQuery, probe.Version)
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor payload", ErrInvalidQuery)
	}

	canonicalToken, err := EncodeTraceCursor(cursor)
	if err != nil {
		return TraceCursor{}, err
	}
	if canonicalToken != token {
		return TraceCursor{}, fmt.Errorf("%w: non-canonical trace cursor", ErrInvalidQuery)
	}
	return cursor, nil
}
