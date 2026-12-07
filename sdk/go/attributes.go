// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"math"
	"strings"
)

// Attributes are the typed key/value pairs attached to a metric, log record,
// or span.
//
// A value must be one of:
//   - string
//   - bool
//   - any signed integer type, or any unsigned integer type whose value fits
//     in an int64
//   - float32 or float64 holding a finite value
//
// Keys must be non-empty after trimming whitespace. Structured values (maps,
// slices, structs, pointers), NaN, infinity, and unsigned integers that
// overflow int64 are rejected synchronously. The SDK copies every map and
// value it accepts, so mutating an Attributes map after an API call cannot
// race with serialization.
type Attributes map[string]any

// normalizeAttributes validates and deep-copies attributes into the canonical
// scalar representation (string, bool, int64, float64) used on the wire.
func normalizeAttributes(attributes Attributes, context string) (map[string]any, error) {
	if len(attributes) == 0 {
		return nil, nil
	}
	normalized := make(map[string]any, len(attributes))
	for key, value := range attributes {
		if strings.TrimSpace(key) == "" {
			return nil, invalidTelemetry("%s: attribute key must not be empty or whitespace", context)
		}
		scalar, err := normalizeAttributeValue(value)
		if err != nil {
			return nil, invalidTelemetry("%s: attribute %q: %s", context, key, err.Error())
		}
		normalized[key] = scalar
	}
	return normalized, nil
}

// normalizeAttributeValue converts one supported scalar to its canonical form.
// The returned error carries only a reason, which the caller wraps.
func normalizeAttributeValue(value any) (any, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case bool:
		return typed, nil
	case int:
		return int64(typed), nil
	case int8:
		return int64(typed), nil
	case int16:
		return int64(typed), nil
	case int32:
		return int64(typed), nil
	case int64:
		return typed, nil
	case uint:
		return unsignedToInt64(uint64(typed))
	case uint8:
		return int64(typed), nil
	case uint16:
		return int64(typed), nil
	case uint32:
		return int64(typed), nil
	case uint64:
		return unsignedToInt64(typed)
	case uintptr:
		return nil, errUnsupportedAttribute
	case float32:
		return finiteFloat(float64(typed))
	case float64:
		return finiteFloat(typed)
	default:
		return nil, errUnsupportedAttribute
	}
}

func unsignedToInt64(value uint64) (any, error) {
	if value > math.MaxInt64 {
		return nil, errAttributeOverflow
	}
	return int64(value), nil
}

func finiteFloat(value float64) (any, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, errNonFiniteAttribute
	}
	return value, nil
}

type attributeReason string

func (r attributeReason) Error() string { return string(r) }

const (
	errUnsupportedAttribute = attributeReason("unsupported value type; use a string, bool, integer, or finite float")
	errAttributeOverflow    = attributeReason("unsigned integer overflows int64")
	errNonFiniteAttribute   = attributeReason("value must be finite")
)

// copyStringMap deep-copies a caller-owned tag map, rejecting blank keys.
func copyStringMap(source map[string]string, context string) (map[string]string, error) {
	if len(source) == 0 {
		return nil, nil
	}
	copied := make(map[string]string, len(source))
	for key, value := range source {
		if strings.TrimSpace(key) == "" {
			return nil, invalidTelemetry("%s: tag key must not be empty or whitespace", context)
		}
		copied[key] = value
	}
	return copied, nil
}
