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

// TraceCursorVersionCurrent is the canonical version tag encoded in opaque
// trace-summary pagination cursors.
const TraceCursorVersionCurrent = 1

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
}

// TracePage is a cursor-paginated response of aggregated trace summaries.
type TracePage struct {
	Traces     []TraceSummary `json:"traces"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
}

// TraceCursor identifies a deterministic position in the trace-summary total
// order (last_activity_ns DESC, trace_id ASC).
type TraceCursor struct {
	Version        int    `json:"v"`
	LastActivityNS int64  `json:"t"`
	TraceID        string `json:"id"`
}

// EncodeTraceCursor encodes cursor into a canonical URL-safe opaque token.
func EncodeTraceCursor(cursor TraceCursor) (string, error) {
	if cursor.Version != TraceCursorVersionCurrent {
		return "", fmt.Errorf("%w: unsupported trace cursor version %d", ErrInvalidQuery, cursor.Version)
	}
	if cursor.LastActivityNS < 0 {
		return "", fmt.Errorf("%w: trace cursor timestamp must be non-negative", ErrInvalidQuery)
	}
	if cursor.TraceID == "" || strings.TrimSpace(cursor.TraceID) != cursor.TraceID {
		return "", fmt.Errorf("%w: trace cursor trace_id must be non-empty without surrounding whitespace", ErrInvalidQuery)
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(cursor); err != nil {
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

	decoder := json.NewDecoder(bytes.NewReader(rawJSON))
	decoder.DisallowUnknownFields()

	var cursor TraceCursor
	if err := decoder.Decode(&cursor); err != nil {
		return TraceCursor{}, fmt.Errorf("%w: invalid trace cursor payload", ErrInvalidQuery)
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
