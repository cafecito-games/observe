// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// Scalar represents either a finite numeric value or an explicit gap.
// The zero value of Scalar is a gap (Valid == false).
type Scalar struct {
	Value float64
	Valid bool
}

// Number returns a finite Scalar, or a Gap if value is NaN or infinite.
func Number(value float64) Scalar {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return Scalar{}
	}
	if value == 0 {
		value = 0
	}
	return Scalar{Value: value, Valid: true}
}

// Gap returns an explicit missing or undefined Scalar value.
func Gap() Scalar {
	return Scalar{}
}

// Point is a single timestamped bucket value in a Series.
type Point struct {
	Timestamp time.Time
	Value     Scalar
}

// Series is a single numeric time series identified by its label set.
// A nil or empty Labels map denotes an ungrouped series.
type Series struct {
	Labels map[string]string
	Points []Point
}

// EvalError describes a runtime failure during formula evaluation, such as
// combining two grouped operands with different label dimensions.
type EvalError struct {
	Formula string
	Leaf    string
	Message string
}

// Error returns a human-readable description of the evaluation failure.
func (e *EvalError) Error() string {
	switch {
	case e.Formula != "":
		return fmt.Sprintf("formula %q: %s", e.Formula, e.Message)
	case e.Leaf != "":
		return fmt.Sprintf("leaf %q: %s", e.Leaf, e.Message)
	default:
		return e.Message
	}
}

// EvaluateScalars evaluates every compiled formula in topological order against
// caller-supplied scalar leaf values. Missing leaves and runtime zero
// denominators or non-finite arithmetic produce explicit gaps. Caller inputs
// are never mutated. On failure or context cancellation, no partial results are
// returned.
func (p *Program) EvaluateScalars(ctx context.Context, leaves map[string]Scalar) (map[string]Scalar, error) {
	if p == nil {
		return nil, &EvalError{Message: "cannot evaluate nil formula program"}
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}

	results := make(map[string]Scalar, len(p.order))
	for _, name := range p.order {
		if err := contextErr(ctx); err != nil {
			return nil, err
		}
		value, err := p.evalScalarExpr(ctx, name, p.expressions[name], leaves, results)
		if err != nil {
			return nil, err
		}
		results[name] = value
	}
	return results, nil
}

func (p *Program) evalScalarExpr(
	ctx context.Context,
	formulaName string,
	node Expr,
	leaves map[string]Scalar,
	computed map[string]Scalar,
) (Scalar, error) {
	if err := contextErr(ctx); err != nil {
		return Scalar{}, err
	}
	switch typed := node.(type) {
	case *NumberExpr:
		return Number(typed.Value), nil
	case *QueryRefExpr:
		if value, ok := computed[typed.Name]; ok {
			return value, nil
		}
		if _, isLeaf := p.leaves[typed.Name]; isLeaf {
			return sanitizeScalar(leaves[typed.Name]), nil
		}
		return Scalar{}, &EvalError{
			Formula: formulaName,
			Message: fmt.Sprintf("unresolved symbol %q", typed.Name),
		}
	case *UnaryExpr:
		operand, err := p.evalScalarExpr(ctx, formulaName, typed.Operand, leaves, computed)
		if err != nil {
			return Scalar{}, err
		}
		value, err := applyUnary(typed.Op, operand)
		if err != nil {
			return Scalar{}, &EvalError{Formula: formulaName, Message: err.Error()}
		}
		return value, nil
	case *BinaryExpr:
		left, err := p.evalScalarExpr(ctx, formulaName, typed.Left, leaves, computed)
		if err != nil {
			return Scalar{}, err
		}
		right, err := p.evalScalarExpr(ctx, formulaName, typed.Right, leaves, computed)
		if err != nil {
			return Scalar{}, err
		}
		value, err := applyBinary(typed.Op, left, right)
		if err != nil {
			return Scalar{}, &EvalError{Formula: formulaName, Message: err.Error()}
		}
		return value, nil
	default:
		return Scalar{}, &EvalError{
			Formula: formulaName,
			Message: fmt.Sprintf("unsupported expression node %T", node),
		}
	}
}

type seriesValueKind int

const (
	seriesValueConstant seriesValueKind = iota
	seriesValueEmpty
	seriesValueUngrouped
	seriesValueGrouped
)

type labelPair struct {
	key   string
	value string
}

type internalSeries struct {
	labels map[string]string
	pairs  []labelPair
	points []Point
}

type seriesValue struct {
	kind   seriesValueKind
	scalar Scalar
	dims   []string
	series []internalSeries
}

// EvaluateSeries evaluates every compiled formula in topological order over
// caller-supplied aligned series leaf values. Points align by UTC timestamp
// instant, grouped series align by canonical sorted label set, and an ungrouped
// series broadcasts across every grouped series. Missing leaves, missing
// grouped peers, missing timestamps, runtime zero denominators, and non-finite
// arithmetic produce explicit local gaps without removing known series. If no
// operand establishes any series, that formula returns no series. Caller inputs
// are never mutated, and output is ordered deterministically by canonical label
// key and ascending timestamp. On failure or context cancellation, no partial
// results are returned.
func (p *Program) EvaluateSeries(ctx context.Context, leaves map[string][]Series) (map[string][]Series, error) {
	if p == nil {
		return nil, &EvalError{Message: "cannot evaluate nil formula program"}
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}

	leafValues := make(map[string]seriesValue, len(p.usedLeaves))
	for _, leafName := range p.usedLeaves {
		if err := contextErr(ctx); err != nil {
			return nil, err
		}
		normalized, err := normalizeLeafSeries(ctx, leafName, leaves[leafName])
		if err != nil {
			return nil, err
		}
		leafValues[leafName] = normalized
	}

	computed := make(map[string]seriesValue, len(p.order))
	results := make(map[string][]Series, len(p.order))
	for _, name := range p.order {
		if err := contextErr(ctx); err != nil {
			return nil, err
		}
		evaluated, err := p.evalSeriesExpr(ctx, name, p.expressions[name], leafValues, computed)
		if err != nil {
			return nil, err
		}
		computed[name] = evaluated
		results[name] = materializeSeries(evaluated)
	}
	return results, nil
}

func (p *Program) evalSeriesExpr(
	ctx context.Context,
	formulaName string,
	node Expr,
	leafValues map[string]seriesValue,
	computed map[string]seriesValue,
) (seriesValue, error) {
	if err := contextErr(ctx); err != nil {
		return seriesValue{}, err
	}
	switch typed := node.(type) {
	case *NumberExpr:
		return seriesValue{
			kind:   seriesValueConstant,
			scalar: Number(typed.Value),
		}, nil
	case *QueryRefExpr:
		if value, ok := computed[typed.Name]; ok {
			return value, nil
		}
		if value, ok := leafValues[typed.Name]; ok {
			return value, nil
		}
		if _, isLeaf := p.leaves[typed.Name]; isLeaf {
			return seriesValue{kind: seriesValueEmpty}, nil
		}
		return seriesValue{}, &EvalError{
			Formula: formulaName,
			Message: fmt.Sprintf("unresolved symbol %q", typed.Name),
		}
	case *UnaryExpr:
		operand, err := p.evalSeriesExpr(ctx, formulaName, typed.Operand, leafValues, computed)
		if err != nil {
			return seriesValue{}, err
		}
		return evalSeriesUnary(ctx, formulaName, typed.Op, operand)
	case *BinaryExpr:
		left, err := p.evalSeriesExpr(ctx, formulaName, typed.Left, leafValues, computed)
		if err != nil {
			return seriesValue{}, err
		}
		right, err := p.evalSeriesExpr(ctx, formulaName, typed.Right, leafValues, computed)
		if err != nil {
			return seriesValue{}, err
		}
		return evalSeriesBinary(ctx, formulaName, typed.Op, left, right)
	default:
		return seriesValue{}, &EvalError{
			Formula: formulaName,
			Message: fmt.Sprintf("unsupported expression node %T", node),
		}
	}
}

func evalSeriesUnary(ctx context.Context, formulaName string, op Operator, operand seriesValue) (seriesValue, error) {
	switch operand.kind {
	case seriesValueConstant:
		value, err := applyUnary(op, operand.scalar)
		if err != nil {
			return seriesValue{}, &EvalError{Formula: formulaName, Message: err.Error()}
		}
		return seriesValue{kind: seriesValueConstant, scalar: value}, nil
	case seriesValueEmpty:
		return seriesValue{kind: seriesValueEmpty}, nil
	case seriesValueUngrouped, seriesValueGrouped:
		outSeries := make([]internalSeries, len(operand.series))
		for index, item := range operand.series {
			if err := contextErr(ctx); err != nil {
				return seriesValue{}, err
			}
			points := make([]Point, len(item.points))
			for pointIndex, point := range item.points {
				if pointIndex&255 == 0 {
					if err := contextErr(ctx); err != nil {
						return seriesValue{}, err
					}
				}
				value, err := applyUnary(op, point.Value)
				if err != nil {
					return seriesValue{}, &EvalError{Formula: formulaName, Message: err.Error()}
				}
				points[pointIndex] = Point{Timestamp: point.Timestamp, Value: value}
			}
			outSeries[index] = internalSeries{
				labels: item.labels,
				pairs:  item.pairs,
				points: points,
			}
		}
		return seriesValue{
			kind:   operand.kind,
			dims:   operand.dims,
			series: outSeries,
		}, nil
	default:
		return seriesValue{}, &EvalError{Formula: formulaName, Message: "unsupported series value kind"}
	}
}

func evalSeriesBinary(ctx context.Context, formulaName string, op Operator, left, right seriesValue) (seriesValue, error) {
	if err := contextErr(ctx); err != nil {
		return seriesValue{}, err
	}

	switch {
	case left.kind == seriesValueConstant && right.kind == seriesValueConstant:
		value, err := applyBinary(op, left.scalar, right.scalar)
		if err != nil {
			return seriesValue{}, &EvalError{Formula: formulaName, Message: err.Error()}
		}
		return seriesValue{kind: seriesValueConstant, scalar: value}, nil

	case left.kind == seriesValueEmpty && (right.kind == seriesValueEmpty || right.kind == seriesValueConstant):
		return seriesValue{kind: seriesValueEmpty}, nil

	case right.kind == seriesValueEmpty && left.kind == seriesValueConstant:
		return seriesValue{kind: seriesValueEmpty}, nil

	case left.kind == seriesValueEmpty:
		return gapSeriesValue(ctx, right)

	case right.kind == seriesValueEmpty:
		return gapSeriesValue(ctx, left)

	case left.kind == seriesValueConstant:
		return applyConstantLeft(ctx, formulaName, op, left.scalar, right)

	case right.kind == seriesValueConstant:
		return applyConstantRight(ctx, formulaName, op, left, right.scalar)

	case left.kind == seriesValueUngrouped && right.kind == seriesValueUngrouped:
		points, err := alignPoints(ctx, formulaName, op, left.series[0].points, right.series[0].points)
		if err != nil {
			return seriesValue{}, err
		}
		return seriesValue{
			kind: seriesValueUngrouped,
			series: []internalSeries{{
				points: points,
			}},
		}, nil

	case left.kind == seriesValueUngrouped && right.kind == seriesValueGrouped:
		outSeries := make([]internalSeries, len(right.series))
		ungroupedPoints := left.series[0].points
		for index, item := range right.series {
			if err := contextErr(ctx); err != nil {
				return seriesValue{}, err
			}
			points, err := alignPoints(ctx, formulaName, op, ungroupedPoints, item.points)
			if err != nil {
				return seriesValue{}, err
			}
			outSeries[index] = internalSeries{
				labels: item.labels,
				pairs:  item.pairs,
				points: points,
			}
		}
		return seriesValue{
			kind:   seriesValueGrouped,
			dims:   right.dims,
			series: outSeries,
		}, nil

	case left.kind == seriesValueGrouped && right.kind == seriesValueUngrouped:
		outSeries := make([]internalSeries, len(left.series))
		ungroupedPoints := right.series[0].points
		for index, item := range left.series {
			if err := contextErr(ctx); err != nil {
				return seriesValue{}, err
			}
			points, err := alignPoints(ctx, formulaName, op, item.points, ungroupedPoints)
			if err != nil {
				return seriesValue{}, err
			}
			outSeries[index] = internalSeries{
				labels: item.labels,
				pairs:  item.pairs,
				points: points,
			}
		}
		return seriesValue{
			kind:   seriesValueGrouped,
			dims:   left.dims,
			series: outSeries,
		}, nil

	case left.kind == seriesValueGrouped && right.kind == seriesValueGrouped:
		return alignGroupedSeries(ctx, formulaName, op, left, right)

	default:
		return seriesValue{}, &EvalError{Formula: formulaName, Message: "unsupported series value combination"}
	}
}

func applyConstantLeft(ctx context.Context, formulaName string, op Operator, leftScalar Scalar, right seriesValue) (seriesValue, error) {
	outSeries := make([]internalSeries, len(right.series))
	for index, item := range right.series {
		if err := contextErr(ctx); err != nil {
			return seriesValue{}, err
		}
		points := make([]Point, len(item.points))
		for pointIndex, point := range item.points {
			if pointIndex&255 == 0 {
				if err := contextErr(ctx); err != nil {
					return seriesValue{}, err
				}
			}
			value, err := applyBinary(op, leftScalar, point.Value)
			if err != nil {
				return seriesValue{}, &EvalError{Formula: formulaName, Message: err.Error()}
			}
			points[pointIndex] = Point{Timestamp: point.Timestamp, Value: value}
		}
		outSeries[index] = internalSeries{
			labels: item.labels,
			pairs:  item.pairs,
			points: points,
		}
	}
	return seriesValue{
		kind:   right.kind,
		dims:   right.dims,
		series: outSeries,
	}, nil
}

func applyConstantRight(ctx context.Context, formulaName string, op Operator, left seriesValue, rightScalar Scalar) (seriesValue, error) {
	outSeries := make([]internalSeries, len(left.series))
	for index, item := range left.series {
		if err := contextErr(ctx); err != nil {
			return seriesValue{}, err
		}
		points := make([]Point, len(item.points))
		for pointIndex, point := range item.points {
			if pointIndex&255 == 0 {
				if err := contextErr(ctx); err != nil {
					return seriesValue{}, err
				}
			}
			value, err := applyBinary(op, point.Value, rightScalar)
			if err != nil {
				return seriesValue{}, &EvalError{Formula: formulaName, Message: err.Error()}
			}
			points[pointIndex] = Point{Timestamp: point.Timestamp, Value: value}
		}
		outSeries[index] = internalSeries{
			labels: item.labels,
			pairs:  item.pairs,
			points: points,
		}
	}
	return seriesValue{
		kind:   left.kind,
		dims:   left.dims,
		series: outSeries,
	}, nil
}

func gapSeriesValue(ctx context.Context, source seriesValue) (seriesValue, error) {
	outSeries := make([]internalSeries, len(source.series))
	for index, item := range source.series {
		if err := contextErr(ctx); err != nil {
			return seriesValue{}, err
		}
		points, err := gapPoints(ctx, item.points)
		if err != nil {
			return seriesValue{}, err
		}
		outSeries[index] = internalSeries{
			labels: item.labels,
			pairs:  item.pairs,
			points: points,
		}
	}
	return seriesValue{
		kind:   source.kind,
		dims:   source.dims,
		series: outSeries,
	}, nil
}

func alignGroupedSeries(ctx context.Context, formulaName string, op Operator, left, right seriesValue) (seriesValue, error) {
	if !slices.Equal(left.dims, right.dims) {
		return seriesValue{}, &EvalError{
			Formula: formulaName,
			Message: fmt.Sprintf("incompatible label dimensions: [%s] vs [%s]", strings.Join(left.dims, ","), strings.Join(right.dims, ",")),
		}
	}

	outSeries := make([]internalSeries, 0, max(len(left.series), len(right.series)))
	leftIndex, rightIndex := 0, 0
	for leftIndex < len(left.series) || rightIndex < len(right.series) {
		if err := contextErr(ctx); err != nil {
			return seriesValue{}, err
		}
		switch {
		case leftIndex >= len(left.series):
			item := right.series[rightIndex]
			rightIndex++
			points, err := gapPoints(ctx, item.points)
			if err != nil {
				return seriesValue{}, err
			}
			outSeries = append(outSeries, internalSeries{
				labels: item.labels,
				pairs:  item.pairs,
				points: points,
			})
		case rightIndex >= len(right.series):
			item := left.series[leftIndex]
			leftIndex++
			points, err := gapPoints(ctx, item.points)
			if err != nil {
				return seriesValue{}, err
			}
			outSeries = append(outSeries, internalSeries{
				labels: item.labels,
				pairs:  item.pairs,
				points: points,
			})
		default:
			cmp := compareLabelPairs(left.series[leftIndex].pairs, right.series[rightIndex].pairs)
			switch {
			case cmp < 0:
				item := left.series[leftIndex]
				leftIndex++
				points, err := gapPoints(ctx, item.points)
				if err != nil {
					return seriesValue{}, err
				}
				outSeries = append(outSeries, internalSeries{
					labels: item.labels,
					pairs:  item.pairs,
					points: points,
				})
			case cmp > 0:
				item := right.series[rightIndex]
				rightIndex++
				points, err := gapPoints(ctx, item.points)
				if err != nil {
					return seriesValue{}, err
				}
				outSeries = append(outSeries, internalSeries{
					labels: item.labels,
					pairs:  item.pairs,
					points: points,
				})
			default:
				leftItem := left.series[leftIndex]
				rightItem := right.series[rightIndex]
				leftIndex++
				rightIndex++
				points, err := alignPoints(ctx, formulaName, op, leftItem.points, rightItem.points)
				if err != nil {
					return seriesValue{}, err
				}
				outSeries = append(outSeries, internalSeries{
					labels: leftItem.labels,
					pairs:  leftItem.pairs,
					points: points,
				})
			}
		}
	}

	return seriesValue{
		kind:   seriesValueGrouped,
		dims:   left.dims,
		series: outSeries,
	}, nil
}

func alignPoints(ctx context.Context, formulaName string, op Operator, leftPoints, rightPoints []Point) ([]Point, error) {
	result := make([]Point, 0, max(len(leftPoints), len(rightPoints)))
	leftIndex, rightIndex := 0, 0
	for leftIndex < len(leftPoints) || rightIndex < len(rightPoints) {
		if (leftIndex+rightIndex)&255 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
		}
		var timestamp time.Time
		var leftValue, rightValue Scalar

		switch {
		case leftIndex >= len(leftPoints):
			timestamp = rightPoints[rightIndex].Timestamp
			rightValue = rightPoints[rightIndex].Value
			rightIndex++
		case rightIndex >= len(rightPoints):
			timestamp = leftPoints[leftIndex].Timestamp
			leftValue = leftPoints[leftIndex].Value
			leftIndex++
		default:
			order := leftPoints[leftIndex].Timestamp.Compare(rightPoints[rightIndex].Timestamp)
			switch {
			case order < 0:
				timestamp = leftPoints[leftIndex].Timestamp
				leftValue = leftPoints[leftIndex].Value
				leftIndex++
			case order > 0:
				timestamp = rightPoints[rightIndex].Timestamp
				rightValue = rightPoints[rightIndex].Value
				rightIndex++
			default:
				timestamp = leftPoints[leftIndex].Timestamp
				leftValue = leftPoints[leftIndex].Value
				rightValue = rightPoints[rightIndex].Value
				leftIndex++
				rightIndex++
			}
		}

		value, err := applyBinary(op, leftValue, rightValue)
		if err != nil {
			return nil, &EvalError{Formula: formulaName, Message: err.Error()}
		}
		result = append(result, Point{Timestamp: timestamp, Value: value})
	}
	return result, nil
}

func gapPoints(ctx context.Context, source []Point) ([]Point, error) {
	if len(source) == 0 {
		return nil, nil
	}
	points := make([]Point, len(source))
	for index, point := range source {
		if index&255 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
		}
		points[index] = Point{Timestamp: point.Timestamp}
	}
	return points, nil
}

func normalizeLeafSeries(ctx context.Context, leafName string, input []Series) (seriesValue, error) {
	if len(input) == 0 {
		return seriesValue{kind: seriesValueEmpty}, nil
	}

	normalized := make([]internalSeries, 0, len(input))
	var expectedDims []string

	for index, item := range input {
		if err := contextErr(ctx); err != nil {
			return seriesValue{}, err
		}
		pairs, dims, clonedLabels := canonicalizeLabels(item.Labels)
		if index == 0 {
			expectedDims = dims
		} else if !slices.Equal(expectedDims, dims) {
			return seriesValue{}, &EvalError{
				Leaf:    leafName,
				Message: fmt.Sprintf("inconsistent label dimensions within leaf: [%s] vs [%s]", strings.Join(expectedDims, ","), strings.Join(dims, ",")),
			}
		}

		points, err := normalizePoints(ctx, leafName, item.Points)
		if err != nil {
			return seriesValue{}, err
		}
		normalized = append(normalized, internalSeries{
			labels: clonedLabels,
			pairs:  pairs,
			points: points,
		})
	}

	slices.SortFunc(normalized, func(left, right internalSeries) int {
		return compareLabelPairs(left.pairs, right.pairs)
	})
	for index := 1; index < len(normalized); index++ {
		if compareLabelPairs(normalized[index-1].pairs, normalized[index].pairs) == 0 {
			return seriesValue{}, &EvalError{
				Leaf:    leafName,
				Message: fmt.Sprintf("duplicate series for label set %s", formatLabelPairs(normalized[index].pairs)),
			}
		}
	}

	kind := seriesValueUngrouped
	if len(expectedDims) > 0 {
		kind = seriesValueGrouped
	}
	return seriesValue{
		kind:   kind,
		dims:   expectedDims,
		series: normalized,
	}, nil
}

func normalizePoints(ctx context.Context, leafName string, input []Point) ([]Point, error) {
	if len(input) == 0 {
		return nil, nil
	}
	points := make([]Point, len(input))
	for index, point := range input {
		if index&255 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
		}
		points[index] = Point{
			Timestamp: point.Timestamp.UTC().Round(0),
			Value:     sanitizeScalar(point.Value),
		}
	}
	slices.SortFunc(points, func(left, right Point) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	for index := 1; index < len(points); index++ {
		if points[index-1].Timestamp.Equal(points[index].Timestamp) {
			return nil, &EvalError{
				Leaf:    leafName,
				Message: fmt.Sprintf("duplicate timestamp %s in series", points[index].Timestamp.Format(time.RFC3339Nano)),
			}
		}
	}
	return points, nil
}

func materializeSeries(value seriesValue) []Series {
	if value.kind != seriesValueUngrouped && value.kind != seriesValueGrouped {
		return nil
	}
	output := make([]Series, len(value.series))
	for index, item := range value.series {
		var clonedLabels map[string]string
		if len(item.labels) > 0 {
			clonedLabels = maps.Clone(item.labels)
		}
		var clonedPoints []Point
		if len(item.points) > 0 {
			clonedPoints = slices.Clone(item.points)
		}
		output[index] = Series{
			Labels: clonedLabels,
			Points: clonedPoints,
		}
	}
	return output
}

func canonicalizeLabels(labels map[string]string) ([]labelPair, []string, map[string]string) {
	if len(labels) == 0 {
		return nil, nil, nil
	}
	dims := slices.Sorted(maps.Keys(labels))
	pairs := make([]labelPair, len(dims))
	cloned := make(map[string]string, len(dims))
	for index, key := range dims {
		value := labels[key]
		pairs[index] = labelPair{key: key, value: value}
		cloned[key] = value
	}
	return pairs, dims, cloned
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

func formatLabelPairs(pairs []labelPair) string {
	if len(pairs) == 0 {
		return "{}"
	}
	parts := make([]string, len(pairs))
	for index, pair := range pairs {
		parts[index] = fmt.Sprintf("%s=%q", pair.key, pair.value)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func sanitizeScalar(value Scalar) Scalar {
	if !value.Valid || math.IsNaN(value.Value) || math.IsInf(value.Value, 0) {
		return Scalar{}
	}
	if value.Value == 0 {
		value.Value = 0
	}
	return value
}

func applyUnary(op Operator, operand Scalar) (Scalar, error) {
	if op != OpSub {
		return Scalar{}, fmt.Errorf("unsupported unary operator %q", op)
	}
	operand = sanitizeScalar(operand)
	if !operand.Valid {
		return Scalar{}, nil
	}
	return Number(-operand.Value), nil
}

func applyBinary(op Operator, left, right Scalar) (Scalar, error) {
	left = sanitizeScalar(left)
	right = sanitizeScalar(right)
	if !left.Valid || !right.Valid {
		return Scalar{}, nil
	}
	var result float64
	switch op {
	case OpAdd:
		result = left.Value + right.Value
	case OpSub:
		result = left.Value - right.Value
	case OpMul:
		result = left.Value * right.Value
	case OpDiv:
		if right.Value == 0 {
			return Scalar{}, nil
		}
		result = left.Value / right.Value
	default:
		return Scalar{}, fmt.Errorf("unsupported binary operator %q", op)
	}
	return Number(result), nil
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}
