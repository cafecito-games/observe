// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
	"github.com/cafecito-games/observe/server/internal/model"
)

type labelPair struct {
	key   string
	value string
}

func canonicalLabelPairs(labels map[string]string) ([]labelPair, string) {
	if len(labels) == 0 {
		return nil, ""
	}
	keys := slices.Sorted(maps.Keys(labels))
	pairs := make([]labelPair, len(keys))
	var builder strings.Builder
	for index, key := range keys {
		value := labels[key]
		pairs[index] = labelPair{key: key, value: value}
		builder.WriteString(strconv.Itoa(len(key)))
		builder.WriteByte(':')
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(strconv.Itoa(len(value)))
		builder.WriteByte(':')
		builder.WriteString(value)
		builder.WriteByte(';')
	}
	return pairs, builder.String()
}

func compareLabelPairs(left, right []labelPair) int {
	limit := min(len(left), len(right))
	for index := range limit {
		if order := strings.Compare(left[index].key, right[index].key); order != 0 {
			return order
		}
		if order := strings.Compare(left[index].value, right[index].value); order != 0 {
			return order
		}
	}
	return cmp.Compare(len(left), len(right))
}

func reduceFormulaPoints(ctx context.Context, points []formula.Point, agg string, windowSeconds float64) (formula.Scalar, error) {
	values := make([]float64, 0, len(points))
	for index, point := range points {
		if index&255 == 0 {
			if err := ctx.Err(); err != nil {
				return formula.Gap(), err
			}
		}
		if !point.Value.Valid || math.IsNaN(point.Value.Value) || math.IsInf(point.Value.Value, 0) {
			continue
		}
		values = append(values, point.Value.Value)
	}
	return reduceFiniteValues(values, agg, windowSeconds), nil
}

func reduceFiniteValues(values []float64, agg string, windowSeconds float64) formula.Scalar {
	if len(values) == 0 {
		return formula.Gap()
	}

	switch agg {
	case "count":
		return formula.Number(float64(len(values)))
	case "last":
		return formula.Number(values[len(values)-1])
	case "sum":
		sum := 0.0
		for _, value := range values {
			sum += value
		}
		return formula.Number(sum)
	case "avg":
		sum := 0.0
		for _, value := range values {
			sum += value
		}
		return formula.Number(sum / float64(len(values)))
	case "min":
		minVal := values[0]
		for _, value := range values[1:] {
			if value < minVal {
				minVal = value
			}
		}
		return formula.Number(minVal)
	case "max":
		maxVal := values[0]
		for _, value := range values[1:] {
			if value > maxVal {
				maxVal = value
			}
		}
		return formula.Number(maxVal)
	case "rate":
		if windowSeconds <= 0 {
			return formula.Gap()
		}
		sum := 0.0
		for _, value := range values {
			sum += value
		}
		return formula.Number(sum / windowSeconds)
	case "p50":
		return exactPercentile(values, 0.50)
	case "p90":
		return exactPercentile(values, 0.90)
	case "p95":
		return exactPercentile(values, 0.95)
	case "p99":
		return exactPercentile(values, 0.99)
	default:
		return formula.Gap()
	}
}

// exactPercentile computes the exact R-7 linearly interpolated quantile over
// non-empty finite values without mutating the caller's slice.
func exactPercentile(values []float64, quantile float64) formula.Scalar {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	count := len(sorted)
	if count == 1 {
		return formula.Number(sorted[0])
	}
	rank := quantile * float64(count-1)
	lower := int(math.Floor(rank))
	upper := int(math.Ceil(rank))
	if lower == upper {
		return formula.Number(sorted[lower])
	}
	weight := rank - float64(lower)
	interpolated := sorted[lower] + weight*(sorted[upper]-sorted[lower])
	return formula.Number(interpolated)
}

type rankedBatchSeries struct {
	pairs  []labelPair
	score  formula.Scalar
	series model.BatchMetricSeries
}

func rankTopSeries(items []rankedBatchSeries, top int) []model.BatchMetricSeries {
	if len(items) == 0 {
		return []model.BatchMetricSeries{}
	}
	if top > 0 {
		slices.SortFunc(items, func(left, right rankedBatchSeries) int {
			switch {
			case left.score.Valid && !right.score.Valid:
				return -1
			case !left.score.Valid && right.score.Valid:
				return 1
			case left.score.Valid && right.score.Valid && left.score.Value != right.score.Value:
				if left.score.Value > right.score.Value {
					return -1
				}
				return 1
			default:
				return compareLabelPairs(left.pairs, right.pairs)
			}
		})
		if len(items) > top {
			items = items[:top]
		}
	} else {
		slices.SortFunc(items, func(left, right rankedBatchSeries) int {
			return compareLabelPairs(left.pairs, right.pairs)
		})
	}

	output := make([]model.BatchMetricSeries, len(items))
	for index, item := range items {
		output[index] = item.series
	}
	return output
}

func scalarToFloatPtr(value formula.Scalar) *float64 {
	if !value.Valid || math.IsNaN(value.Value) || math.IsInf(value.Value, 0) {
		return nil
	}
	normalized := value.Value
	if normalized == 0 {
		normalized = 0
	}
	return &normalized
}
