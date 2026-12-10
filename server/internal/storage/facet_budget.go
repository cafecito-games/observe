// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import "fmt"

// normalizeFacetOutputLimits validates and defaults facet field_limit and
// value_limit output bounds, failing closed when either is negative or exceeds
// its hard maximum.
func normalizeFacetOutputLimits(
	fieldLimit int,
	valueLimit int,
	defaultFieldLimit int,
	maxFieldLimit int,
	defaultValueLimit int,
	maxValueLimit int,
) (int, int, error) {
	if fieldLimit < 0 {
		return 0, 0, fmt.Errorf("%w: field_limit must be non-negative", ErrInvalidQuery)
	}
	if fieldLimit == 0 {
		fieldLimit = defaultFieldLimit
	}
	if fieldLimit > maxFieldLimit {
		return 0, 0, fmt.Errorf("%w: field_limit %d exceeds maximum of %d", ErrInvalidQuery, fieldLimit, maxFieldLimit)
	}

	if valueLimit < 0 {
		return 0, 0, fmt.Errorf("%w: value_limit must be non-negative", ErrInvalidQuery)
	}
	if valueLimit == 0 {
		valueLimit = defaultValueLimit
	}
	if valueLimit > maxValueLimit {
		return 0, 0, fmt.Errorf("%w: value_limit %d exceeds maximum of %d", ErrInvalidQuery, valueLimit, maxValueLimit)
	}

	return fieldLimit, valueLimit, nil
}

// facetDistinctBudget tracks materialized distinct (field, value) entries and
// fails closed before allocating past the configured maximum.
type facetDistinctBudget struct {
	maxDistinct int
	used        int
	scope       string
}

func newFacetDistinctBudget(maxDistinct int, scope string) facetDistinctBudget {
	return facetDistinctBudget{
		maxDistinct: maxDistinct,
		scope:       scope,
	}
}

func (budget *facetDistinctBudget) charge() error {
	if budget.maxDistinct > 0 && budget.used+1 > budget.maxDistinct {
		return fmt.Errorf(
			"%w: %s exceeded maximum of %d distinct values; narrow the time window or add filters",
			ErrQueryBudgetExceeded, budget.scope, budget.maxDistinct,
		)
	}
	budget.used++
	return nil
}
