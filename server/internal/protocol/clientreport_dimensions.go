// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import "strings"

const (
	discardReasonOther   = "other"
	discardCategoryOther = "other"
)

// Discard reasons Observe recognizes, as the union of what the SDKs in use
// report: sentry-go (report/reason.go), the Godot SDK
// (observe-sdk-godot src/wire/observe_envelope.cpp), and the Sentry
// client-report spec. Anything else folds into discardReasonOther so a
// buggy or hostile client cannot grow the stats map without bound.
var knownDiscardReasons = map[string]struct{}{
	"backpressure":         {},
	"before_send":          {},
	"buffer_overflow":      {},
	"cache_overflow":       {},
	"event_processor":      {},
	"insufficient_data":    {},
	"internal_sdk_error":   {},
	"invalid_record":       {},
	"network_error":        {},
	"permanent_http_error": {},
	"queue_overflow":       {},
	"ratelimit_backoff":    {},
	"sample_rate":          {},
	"send_error":           {},
	"size_limit":           {},
	"throttled":            {},
}

var knownDiscardCategories = map[string]struct{}{
	"attachment":     {},
	"default":        {},
	"error":          {},
	"feedback":       {},
	"log_byte":       {},
	"log_item":       {},
	"metric_bucket":  {},
	"monitor":        {},
	"profile":        {},
	"replay":         {},
	"session":        {},
	"span":           {},
	"trace_metric":   {},
	"transaction":    {},
	"user_report_v2": {},
}

func normalizeDiscardReason(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := knownDiscardReasons[normalized]; ok {
		return normalized
	}
	return discardReasonOther
}

func normalizeDiscardCategory(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := knownDiscardCategories[normalized]; ok {
		return normalized
	}
	return discardCategoryOther
}
