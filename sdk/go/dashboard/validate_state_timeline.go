// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"math"
	"strings"
)

type validatedStateMatcher struct {
	index int
	exact *float64
	min   *float64
	max   *float64
}

func normalizeZero(value float64) float64 {
	if value == 0 {
		return 0
	}
	return value
}

func stateMatchersOverlap(first, second validatedStateMatcher) bool {
	switch {
	case first.exact != nil && second.exact != nil:
		return *first.exact == *second.exact
	case first.exact != nil:
		return exactMatchesHalfOpenRange(*first.exact, second.min, second.max)
	case second.exact != nil:
		return exactMatchesHalfOpenRange(*second.exact, first.min, first.max)
	default:
		firstBeforeSecondEnd := second.max == nil || first.min == nil || *first.min < *second.max
		secondBeforeFirstEnd := first.max == nil || second.min == nil || *second.min < *first.max
		return firstBeforeSecondEnd && secondBeforeFirstEnd
	}
}

func exactMatchesHalfOpenRange(value float64, minBound, maxBound *float64) bool {
	if minBound != nil && value < *minBound {
		return false
	}
	if maxBound != nil && value >= *maxBound {
		return false
	}
	return true
}

func validateStateMap(mappings []StateMapping, addWidgetError func(field, message string)) {
	if len(mappings) == 0 {
		addWidgetError("state_map", "state_timeline widget requires at least one entry in state_map")
		return
	}

	seenLabels := make(map[string]struct{}, len(mappings))
	validMatchers := make([]validatedStateMatcher, 0, len(mappings))

	for index, entry := range mappings {
		prefix := fmt.Sprintf("state_map[%d]", index)

		trimmedLabel := strings.TrimSpace(entry.Label)
		if trimmedLabel == "" {
			addWidgetError(prefix+".label", "state_map label is required")
		} else {
			normalizedLabel := strings.ToLower(trimmedLabel)
			if _, duplicate := seenLabels[normalizedLabel]; duplicate {
				addWidgetError(prefix+".label", fmt.Sprintf("duplicate state_map label %q", trimmedLabel))
			} else {
				seenLabels[normalizedLabel] = struct{}{}
			}
		}

		if entry.Tone == "" {
			addWidgetError(prefix+".tone", "state_map tone is required (must be healthy, warning, critical, info, or neutral)")
		} else if !IsValidStateTone(entry.Tone) {
			addWidgetError(prefix+".tone", fmt.Sprintf("invalid state_map tone %q (must be healthy, warning, critical, info, or neutral)", entry.Tone))
		}

		matcherValid := true
		if entry.Value == nil && entry.Min == nil && entry.Max == nil {
			addWidgetError(prefix, "state_map entry must specify either value or at least one of min/max")
			matcherValid = false
		} else if entry.Value != nil && (entry.Min != nil || entry.Max != nil) {
			addWidgetError(prefix, "state_map entry cannot combine value with min or max")
			matcherValid = false
		}

		if entry.Value != nil && (math.IsNaN(*entry.Value) || math.IsInf(*entry.Value, 0)) {
			addWidgetError(prefix+".value", "state_map value must be a finite number")
			matcherValid = false
		}
		if entry.Min != nil && (math.IsNaN(*entry.Min) || math.IsInf(*entry.Min, 0)) {
			addWidgetError(prefix+".min", "state_map min must be a finite number")
			matcherValid = false
		}
		if entry.Max != nil && (math.IsNaN(*entry.Max) || math.IsInf(*entry.Max, 0)) {
			addWidgetError(prefix+".max", "state_map max must be a finite number")
			matcherValid = false
		}

		if matcherValid && entry.Min != nil && entry.Max != nil && *entry.Min >= *entry.Max {
			addWidgetError(prefix, "state_map min must be strictly less than max for half-open [min, max) range")
			matcherValid = false
		}

		if !matcherValid {
			continue
		}

		matcher := validatedStateMatcher{index: index}
		if entry.Value != nil {
			normalized := normalizeZero(*entry.Value)
			matcher.exact = &normalized
		} else {
			if entry.Min != nil {
				normalized := normalizeZero(*entry.Min)
				matcher.min = &normalized
			}
			if entry.Max != nil {
				normalized := normalizeZero(*entry.Max)
				matcher.max = &normalized
			}
		}
		validMatchers = append(validMatchers, matcher)
	}

	for secondIndex := 1; secondIndex < len(validMatchers); secondIndex++ {
		second := validMatchers[secondIndex]
		for firstIndex := 0; firstIndex < secondIndex; firstIndex++ {
			first := validMatchers[firstIndex]
			if stateMatchersOverlap(first, second) {
				addWidgetError(
					fmt.Sprintf("state_map[%d]", second.index),
					fmt.Sprintf("state_map entry overlaps with state_map[%d]", first.index),
				)
				break
			}
		}
	}
}
