// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Canonical Sentry envelope categories supported by Observe.
// These exact lowercase names form the single source of truth shared by config
// validation, protocol classification, ingest enforcement, and scoped tokens.
const (
	CategoryTraceMetric  = "trace_metric"
	CategoryLog          = "log"
	CategoryEvent        = "event"
	CategoryAttachment   = "attachment"
	CategoryFeedback     = "feedback"
	CategoryTransaction  = "transaction"
	CategorySession      = "session"
	CategoryClientReport = "client_report"
)

var canonicalEnvelopeCategories = []string{
	CategoryTraceMetric,
	CategoryLog,
	CategoryEvent,
	CategoryAttachment,
	CategoryFeedback,
	CategoryTransaction,
	CategorySession,
	CategoryClientReport,
}

var canonicalEnvelopeCategorySet = map[string]struct{}{
	CategoryTraceMetric:  {},
	CategoryLog:          {},
	CategoryEvent:        {},
	CategoryAttachment:   {},
	CategoryFeedback:     {},
	CategoryTransaction:  {},
	CategorySession:      {},
	CategoryClientReport: {},
}

// CanonicalEnvelopeCategories returns the canonical envelope category names
// supported by Observe in deterministic order.
func CanonicalEnvelopeCategories() []string {
	return slices.Clone(canonicalEnvelopeCategories)
}

// IsValidEnvelopeCategory reports whether category is an exact canonical
// lowercase envelope category name.
func IsValidEnvelopeCategory(category string) bool {
	_, ok := canonicalEnvelopeCategorySet[category]
	return ok
}

// ValidateAllowedCategories checks a project's optional allowed_categories
// setting fail-closed. A nil pointer means no category restriction is
// configured (legacy allow-all). A non-nil pointer to an empty slice is a
// valid explicit deny-all policy.
func ValidateAllowedCategories(categories *[]string) error {
	_, err := BuildAllowedCategorySet(categories)
	return err
}

// BuildAllowedCategorySet validates categories and compiles it into a lookup
// set. It returns (nil, nil) when categories is nil (unrestricted legacy
// behavior), or a non-nil (possibly empty) map when an explicit policy is
// configured.
func BuildAllowedCategorySet(categories *[]string) (map[string]struct{}, error) {
	if categories == nil {
		return nil, nil
	}

	validList := strings.Join(canonicalEnvelopeCategories, ", ")
	allowed := make(map[string]struct{}, len(*categories))
	var errs []error

	for index, raw := range *categories {
		if strings.TrimSpace(raw) == "" {
			errs = append(errs, fmt.Errorf("allowed_categories[%d]: category name must not be empty (valid: %s)", index, validList))
			continue
		}
		if !IsValidEnvelopeCategory(raw) {
			normalized := strings.ToLower(strings.TrimSpace(raw))
			switch normalized {
			case "user_report":
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (wire user_report items are covered by %q; valid: %s)",
					index, raw, CategoryFeedback, validList,
				))
			case "metric", "metrics", "metric_bucket":
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (use %q for metrics; valid: %s)",
					index, raw, CategoryTraceMetric, validList,
				))
			default:
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (must use exact lowercase canonical name; valid: %s; wire user_report items are covered by %q)",
					index, raw, validList, CategoryFeedback,
				))
			}
			continue
		}
		if _, exists := allowed[raw]; exists {
			errs = append(errs, fmt.Errorf("allowed_categories[%d]: duplicate category %q", index, raw))
			continue
		}
		allowed[raw] = struct{}{}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return allowed, nil
}
