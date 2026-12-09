// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEvaluateScalarsPrecedenceOperatorsAndNestedDAG(t *testing.T) {
	tests := []struct {
		name        string
		expressions map[string]string
		leaves      []string
		values      map[string]Scalar
		expected    map[string]Scalar
	}{
		{
			name: "precedence and parentheses",
			expressions: map[string]string{
				"prec":   "a + b * c",
				"parens": "(a + b) * c",
				"assoc":  "c - b - a",
				"div":    "c / b / a",
				"unary":  "-a + -(b - c)",
				"lit":    ".5 * 1e2 + 2.5",
			},
			leaves: []string{"a", "b", "c"},
			values: map[string]Scalar{
				"a": Number(2),
				"b": Number(4),
				"c": Number(16),
			},
			expected: map[string]Scalar{
				"prec":   Number(66),
				"parens": Number(96),
				"assoc":  Number(10),
				"div":    Number(2),
				"unary":  Number(10),
				"lit":    Number(52.5),
			},
		},
		{
			name: "nested diamond DAG reuse",
			expressions: map[string]string{
				"base":     "errors / total",
				"pct":      "base * 100",
				"diff":     "pct - base",
				"combined": "pct + diff",
			},
			leaves: []string{"errors", "total"},
			values: map[string]Scalar{
				"errors": Number(5),
				"total":  Number(20),
			},
			expected: map[string]Scalar{
				"base":     Number(0.25),
				"pct":      Number(25),
				"diff":     Number(24.75),
				"combined": Number(49.75),
			},
		},
		{
			name: "missing leaf and explicit gaps propagate through every operator",
			expressions: map[string]string{
				"missing_add": "missing + a",
				"gap_sub":     "a - gap",
				"gap_mul0":    "gap * 0",
				"gap_div":     "gap / a",
				"gap_unary":   "-gap",
				"nested_gap":  "missing_add + 5",
			},
			leaves: []string{"a", "gap", "missing"},
			values: map[string]Scalar{
				"a":   Number(10),
				"gap": Gap(),
			},
			expected: map[string]Scalar{
				"missing_add": Gap(),
				"gap_sub":     Gap(),
				"gap_mul0":    Gap(),
				"gap_div":     Gap(),
				"gap_unary":   Gap(),
				"nested_gap":  Gap(),
			},
		},
		{
			name: "runtime zero denominator yields gap",
			expressions: map[string]string{
				"div_pos_zero": "a / zero",
				"div_neg_zero": "a / neg_zero",
				"nested":       "div_pos_zero + 1",
				"ok":           "zero / a",
			},
			leaves: []string{"a", "zero", "neg_zero"},
			values: map[string]Scalar{
				"a":        Number(10),
				"zero":     Number(0),
				"neg_zero": {Value: math.Copysign(0, -1), Valid: true},
			},
			expected: map[string]Scalar{
				"div_pos_zero": Gap(),
				"div_neg_zero": Gap(),
				"nested":       Gap(),
				"ok":           Number(0),
			},
		},
		{
			name: "runtime non-finite inputs and arithmetic overflow yield gap",
			expressions: map[string]string{
				"nan_in":       "nan_leaf",
				"inf_in":       "inf_leaf",
				"ninf_in":      "ninf_leaf",
				"mul_overflow": "huge * 10",
				"add_overflow": "huge + huge",
				"sub_overflow": "-huge - huge",
				"div_overflow": "huge / tiny",
				"underflow_ok": "tiny * tiny",
				"neg_zero_out": "-zero",
			},
			leaves: []string{"nan_leaf", "inf_leaf", "ninf_leaf", "huge", "tiny", "zero"},
			values: map[string]Scalar{
				"nan_leaf":  {Value: math.NaN(), Valid: true},
				"inf_leaf":  {Value: math.Inf(1), Valid: true},
				"ninf_leaf": {Value: math.Inf(-1), Valid: true},
				"huge":      Number(1e308),
				"tiny":      Number(1e-308),
				"zero":      Number(0),
			},
			expected: map[string]Scalar{
				"nan_in":       Gap(),
				"inf_in":       Gap(),
				"ninf_in":      Gap(),
				"mul_overflow": Gap(),
				"add_overflow": Gap(),
				"sub_overflow": Gap(),
				"div_overflow": Gap(),
				"underflow_ok": Number(0),
				"neg_zero_out": Number(0),
			},
		},
		{
			name:        "empty program with empty inputs",
			expressions: nil,
			leaves:      nil,
			values:      nil,
			expected:    map[string]Scalar{},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			program, err := Compile(testCase.expressions, testCase.leaves)
			require.NoError(t, err)

			actual, err := program.EvaluateScalars(context.Background(), testCase.values)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, actual)

			for name, scalar := range actual {
				if scalar.Valid {
					assert.False(t, math.IsNaN(scalar.Value), "formula %q returned NaN", name)
					assert.False(t, math.IsInf(scalar.Value, 0), "formula %q returned Inf", name)
					assert.False(t, math.Signbit(scalar.Value) && scalar.Value == 0, "formula %q returned -0", name)
				}
			}
		})
	}
}

func TestEvaluateSeriesAlignmentBroadcastGapsAndOrdering(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	est := time.FixedZone("EST", -5*3600)

	tests := []struct {
		name        string
		expressions map[string]string
		leaves      []string
		values      map[string][]Series
		expected    map[string][]Series
	}{
		{
			name:        "timestamp union with sparse points, timezone normalization, and runtime zero division",
			expressions: map[string]string{"error_rate": "errors / total * 100"},
			leaves:      []string{"errors", "total"},
			values: map[string][]Series{
				"errors": {
					{
						// Deliberately unsorted timestamps and non-UTC location for t2.
						Points: []Point{
							{Timestamp: t2.In(est), Value: Number(5)},
							{Timestamp: t1, Value: Number(2)},
						},
					},
				},
				"total": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(10)},
							{Timestamp: t2, Value: Number(0)},
							{Timestamp: t3, Value: Number(20)},
						},
					},
				},
			},
			expected: map[string][]Series{
				"error_rate": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(20)},
							{Timestamp: t2, Value: Gap()},
							{Timestamp: t3, Value: Gap()},
						},
					},
				},
			},
		},
		{
			name:        "grouped exact match with missing grouped peers and canonical ordering",
			expressions: map[string]string{"ratio": "errors / total"},
			leaves:      []string{"errors", "total"},
			values: map[string][]Series{
				"errors": {
					{
						Labels: map[string]string{"service": "web", "env": "prod"},
						Points: []Point{{Timestamp: t1, Value: Number(4)}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "api"},
						Points: []Point{{Timestamp: t1, Value: Number(2)}},
					},
					{
						Labels: map[string]string{"env": "dev", "service": "only_errors"},
						Points: []Point{{Timestamp: t1, Value: Number(3)}},
					},
				},
				"total": {
					{
						Labels: map[string]string{"service": "api", "env": "prod"},
						Points: []Point{{Timestamp: t1, Value: Number(10)}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "web"},
						Points: []Point{{Timestamp: t1, Value: Number(0)}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "only_total"},
						Points: []Point{{Timestamp: t1, Value: Number(50)}},
					},
				},
			},
			expected: map[string][]Series{
				"ratio": {
					{
						Labels: map[string]string{"env": "dev", "service": "only_errors"},
						Points: []Point{{Timestamp: t1, Value: Gap()}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "api"},
						Points: []Point{{Timestamp: t1, Value: Number(0.2)}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "only_total"},
						Points: []Point{{Timestamp: t1, Value: Gap()}},
					},
					{
						Labels: map[string]string{"env": "prod", "service": "web"},
						Points: []Point{{Timestamp: t1, Value: Gap()}},
					},
				},
			},
		},
		{
			name: "ungrouped broadcast both left and right across grouped series",
			expressions: map[string]string{
				"share":     "by_service / total * 100",
				"remaining": "total - by_service",
			},
			leaves: []string{"by_service", "total"},
			values: map[string][]Series{
				"by_service": {
					{
						Labels: map[string]string{"service": "payments"},
						Points: []Point{
							{Timestamp: t1, Value: Number(30)},
							{Timestamp: t2, Value: Number(40)},
						},
					},
					{
						Labels: map[string]string{"service": "auth"},
						Points: []Point{
							{Timestamp: t1, Value: Number(10)},
						},
					},
				},
				"total": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(100)},
							{Timestamp: t3, Value: Number(200)},
						},
					},
				},
			},
			expected: map[string][]Series{
				"share": {
					{
						Labels: map[string]string{"service": "auth"},
						Points: []Point{
							{Timestamp: t1, Value: Number(10)},
							{Timestamp: t3, Value: Gap()},
						},
					},
					{
						Labels: map[string]string{"service": "payments"},
						Points: []Point{
							{Timestamp: t1, Value: Number(30)},
							{Timestamp: t2, Value: Gap()},
							{Timestamp: t3, Value: Gap()},
						},
					},
				},
				"remaining": {
					{
						Labels: map[string]string{"service": "auth"},
						Points: []Point{
							{Timestamp: t1, Value: Number(90)},
							{Timestamp: t3, Value: Gap()},
						},
					},
					{
						Labels: map[string]string{"service": "payments"},
						Points: []Point{
							{Timestamp: t1, Value: Number(70)},
							{Timestamp: t2, Value: Gap()},
							{Timestamp: t3, Value: Gap()},
						},
					},
				},
			},
		},
		{
			name: "all-gap preservation when leaf is missing or all denominators are zero",
			expressions: map[string]string{
				"from_missing": "missing / total",
				"from_zero":    "errors / zero_total",
			},
			leaves: []string{"missing", "errors", "total", "zero_total"},
			values: map[string][]Series{
				"total": {
					{
						Labels: map[string]string{"service": "checkout"},
						Points: []Point{{Timestamp: t1, Value: Number(10)}, {Timestamp: t2, Value: Number(20)}},
					},
				},
				"errors": {
					{
						Labels: map[string]string{"service": "checkout"},
						Points: []Point{{Timestamp: t1, Value: Number(1)}, {Timestamp: t2, Value: Number(2)}},
					},
				},
				"zero_total": {
					{
						Labels: map[string]string{"service": "checkout"},
						Points: []Point{{Timestamp: t1, Value: Number(0)}, {Timestamp: t2, Value: Number(0)}},
					},
				},
			},
			expected: map[string][]Series{
				"from_missing": {
					{
						Labels: map[string]string{"service": "checkout"},
						Points: []Point{{Timestamp: t1, Value: Gap()}, {Timestamp: t2, Value: Gap()}},
					},
				},
				"from_zero": {
					{
						Labels: map[string]string{"service": "checkout"},
						Points: []Point{{Timestamp: t1, Value: Gap()}, {Timestamp: t2, Value: Gap()}},
					},
				},
			},
		},
		{
			name: "no operand establishes any series returns no series, while constant nested formula still broadcasts",
			expressions: map[string]string{
				"scale":         "100",
				"only_empty":    "missing + 5",
				"missing_chain": "only_empty + total",
				"scaled":        "total * scale",
			},
			leaves: []string{"missing", "total"},
			values: map[string][]Series{
				"total": {
					{
						Labels: map[string]string{"service": "api"},
						Points: []Point{{Timestamp: t1, Value: Number(3)}},
					},
				},
			},
			expected: map[string][]Series{
				"scale":      nil,
				"only_empty": nil,
				"missing_chain": {
					{
						Labels: map[string]string{"service": "api"},
						Points: []Point{{Timestamp: t1, Value: Gap()}},
					},
				},
				"scaled": {
					{
						Labels: map[string]string{"service": "api"},
						Points: []Point{{Timestamp: t1, Value: Number(300)}},
					},
				},
			},
		},
		{
			name: "empty inputs return no series",
			expressions: map[string]string{
				"error_rate": "errors / total",
			},
			leaves: []string{"errors", "total"},
			values: map[string][]Series{},
			expected: map[string][]Series{
				"error_rate": nil,
			},
		},
		{
			name: "nested diamond DAG over grouped series with unary minus and overflow",
			expressions: map[string]string{
				"base":     "a + b",
				"neg_base": "-base",
				"combined": "base * 2 + neg_base",
				"overflow": "a * 1e308",
			},
			leaves: []string{"a", "b"},
			values: map[string][]Series{
				"a": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Number(10)},
							{Timestamp: t2, Value: Scalar{Value: math.NaN(), Valid: true}},
						},
					},
				},
				"b": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Number(5)},
							{Timestamp: t2, Value: Number(5)},
						},
					},
				},
			},
			expected: map[string][]Series{
				"base": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Number(15)},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
				"neg_base": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Number(-15)},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
				"combined": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Number(15)},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
				"overflow": {
					{
						Labels: map[string]string{"service": "s1"},
						Points: []Point{
							{Timestamp: t1, Value: Gap()},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
			},
		},
		{
			name: "constant on left of series, unary on empty and constant, trailing grouped peers, and zero-point series",
			expressions: map[string]string{
				"inv":           "1 / x",
				"const_a":       "10",
				"const_neg":     "-const_a",
				"const_sum":     "const_a + const_neg",
				"empty_unary":   "-missing",
				"const_empty":   "10 + missing",
				"empty_empty":   "missing + missing_b",
				"right_empty":   "x + missing",
				"trailing_left": "left_g + right_g",
				"zero_pts":      "empty_pts + 1",
			},
			leaves: []string{"x", "missing", "missing_b", "left_g", "right_g", "empty_pts"},
			values: map[string][]Series{
				"x": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(2)},
							{Timestamp: t2, Value: Number(0)},
						},
					},
				},
				"left_g": {
					{Labels: map[string]string{"s": "a"}, Points: []Point{{Timestamp: t1, Value: Number(1)}}},
					{Labels: map[string]string{"s": "z"}, Points: []Point{{Timestamp: t1, Value: Number(9)}}},
				},
				"right_g": {
					{Labels: map[string]string{"s": "a"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}},
				},
				"empty_pts": {
					{Labels: map[string]string{"s": "empty"}, Points: nil},
				},
			},
			expected: map[string][]Series{
				"inv": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(0.5)},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
				"const_a":     nil,
				"const_neg":   nil,
				"const_sum":   nil,
				"empty_unary": nil,
				"const_empty": nil,
				"empty_empty": nil,
				"right_empty": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Gap()},
							{Timestamp: t2, Value: Gap()},
						},
					},
				},
				"trailing_left": {
					{Labels: map[string]string{"s": "a"}, Points: []Point{{Timestamp: t1, Value: Number(3)}}},
					{Labels: map[string]string{"s": "z"}, Points: []Point{{Timestamp: t1, Value: Gap()}}},
				},
				"zero_pts": {
					{Labels: map[string]string{"s": "empty"}, Points: nil},
				},
			},
		},
		{
			name:        "label values containing delimiter characters do not collide",
			expressions: map[string]string{"combined": "a + b"},
			leaves:      []string{"a", "b"},
			values: map[string][]Series{
				"a": {
					{
						Labels: map[string]string{"k1": "x=1,k2=y", "k2": "z"},
						Points: []Point{{Timestamp: t1, Value: Number(1)}},
					},
					{
						Labels: map[string]string{"k1": "x", "k2": "1,k2=y,z"},
						Points: []Point{{Timestamp: t1, Value: Number(10)}},
					},
				},
				"b": {
					{
						Labels: map[string]string{"k1": "x=1,k2=y", "k2": "z"},
						Points: []Point{{Timestamp: t1, Value: Number(2)}},
					},
					{
						Labels: map[string]string{"k1": "x", "k2": "1,k2=y,z"},
						Points: []Point{{Timestamp: t1, Value: Number(20)}},
					},
				},
			},
			expected: map[string][]Series{
				"combined": {
					{
						Labels: map[string]string{"k1": "x", "k2": "1,k2=y,z"},
						Points: []Point{{Timestamp: t1, Value: Number(30)}},
					},
					{
						Labels: map[string]string{"k1": "x=1,k2=y", "k2": "z"},
						Points: []Point{{Timestamp: t1, Value: Number(3)}},
					},
				},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			program, err := Compile(testCase.expressions, testCase.leaves)
			require.NoError(t, err)

			actual, err := program.EvaluateSeries(context.Background(), testCase.values)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, actual)
		})
	}
}

func TestEvaluateSeriesRejectsIncompatibleDimensionsAndMalformedLeaves(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		expressions    map[string]string
		leaves         []string
		values         map[string][]Series
		expectedSubstr string
	}{
		{
			name: "two grouped operands with different label dimensions",
			expressions: map[string]string{
				"good": "a + 1",
				"bad":  "a / b",
			},
			leaves: []string{"a", "b"},
			values: map[string][]Series{
				"a": {{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(1)}}}},
				"b": {{Labels: map[string]string{"env": "prod"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}}},
			},
			expectedSubstr: "incompatible label dimensions: [service] vs [env]",
		},
		{
			name:        "incompatible dimensions still caught after missing operand",
			expressions: map[string]string{"bad": "(missing + a) + b"},
			leaves:      []string{"missing", "a", "b"},
			values: map[string][]Series{
				"a": {{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(1)}}}},
				"b": {{Labels: map[string]string{"env": "prod"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}}},
			},
			expectedSubstr: "incompatible label dimensions: [service] vs [env]",
		},
		{
			name:        "inconsistent label dimensions inside one leaf",
			expressions: map[string]string{"shifted": "a + 1"},
			leaves:      []string{"a"},
			values: map[string][]Series{
				"a": {
					{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(1)}}},
					{Labels: map[string]string{"env": "prod"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}},
				},
			},
			expectedSubstr: "inconsistent label dimensions within leaf",
		},
		{
			name:        "mixed grouped and ungrouped inside one leaf",
			expressions: map[string]string{"shifted": "a + 1"},
			leaves:      []string{"a"},
			values: map[string][]Series{
				"a": {
					{Labels: nil, Points: []Point{{Timestamp: t1, Value: Number(1)}}},
					{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}},
				},
			},
			expectedSubstr: "inconsistent label dimensions within leaf",
		},
		{
			name:        "duplicate label set inside one leaf",
			expressions: map[string]string{"shifted": "a + 1"},
			leaves:      []string{"a"},
			values: map[string][]Series{
				"a": {
					{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(1)}}},
					{Labels: map[string]string{"service": "api"}, Points: []Point{{Timestamp: t1, Value: Number(2)}}},
				},
			},
			expectedSubstr: "duplicate series for label set",
		},
		{
			name:        "duplicate ungrouped series inside one leaf",
			expressions: map[string]string{"shifted": "a + 1"},
			leaves:      []string{"a"},
			values: map[string][]Series{
				"a": {
					{Labels: nil, Points: []Point{{Timestamp: t1, Value: Number(1)}}},
					{Labels: map[string]string{}, Points: []Point{{Timestamp: t1, Value: Number(2)}}},
				},
			},
			expectedSubstr: "duplicate series for label set {}",
		},
		{
			name:        "duplicate timestamp inside one series",
			expressions: map[string]string{"shifted": "a + 1"},
			leaves:      []string{"a"},
			values: map[string][]Series{
				"a": {
					{
						Points: []Point{
							{Timestamp: t1, Value: Number(1)},
							{Timestamp: t1.In(time.FixedZone("EST", -5*3600)), Value: Number(2)},
						},
					},
				},
			},
			expectedSubstr: "duplicate timestamp",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			program, err := Compile(testCase.expressions, testCase.leaves)
			require.NoError(t, err)

			results, err := program.EvaluateSeries(context.Background(), testCase.values)
			require.Error(t, err)
			assert.Nil(t, results, "failed evaluation must return no partial results")

			var evalErr *EvalError
			require.ErrorAs(t, err, &evalErr)
			assert.Contains(t, err.Error(), testCase.expectedSubstr)
		})
	}
}

func TestEvaluateSeriesDeterministicAndImmutable(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	program, err := Compile(
		map[string]string{
			"base":   "a + b",
			"copied": "base",
			"scaled": "base * 2",
		},
		[]string{"a", "b"},
	)
	require.NoError(t, err)

	inputA := []Series{
		{
			Labels: map[string]string{"z": "2", "a": "1"},
			Points: []Point{
				{Timestamp: t2, Value: Number(20)},
				{Timestamp: t1, Value: Number(10)},
			},
		},
		{
			Labels: map[string]string{"a": "0", "z": "9"},
			Points: []Point{
				{Timestamp: t1, Value: Number(1)},
			},
		},
	}
	inputB := []Series{
		{
			Labels: map[string]string{"a": "1", "z": "2"},
			Points: []Point{
				{Timestamp: t1, Value: Number(5)},
				{Timestamp: t2, Value: Number(10)},
			},
		},
	}
	leaves := map[string][]Series{"a": inputA, "b": inputB}

	first, err := program.EvaluateSeries(context.Background(), leaves)
	require.NoError(t, err)

	// Verify caller input slices and maps were not reordered or mutated.
	assert.Equal(t, "2", inputA[0].Labels["z"])
	assert.Equal(t, t2, inputA[0].Points[0].Timestamp)
	assert.Equal(t, t1, inputA[0].Points[1].Timestamp)

	// Mutate output from first run; sibling formulas and future runs must stay unaffected.
	first["base"][0].Labels["a"] = "mutated"
	first["base"][0].Points[0].Value = Number(999)
	assert.Equal(t, "0", first["copied"][0].Labels["a"])
	assert.Equal(t, Gap(), first["copied"][0].Points[0].Value)

	// Reversed input slice order must yield byte-for-byte identical result.
	leavesReversed := map[string][]Series{
		"a": {inputA[1], inputA[0]},
		"b": inputB,
	}
	second, err := program.EvaluateSeries(context.Background(), leavesReversed)
	require.NoError(t, err)
	third, err := program.EvaluateSeries(context.Background(), leaves)
	require.NoError(t, err)
	assert.Equal(t, second, third)
}

func TestEvaluateRespectsContextCancellation(t *testing.T) {
	program, err := Compile(
		map[string]string{"error_rate": "errors / total * 100"},
		[]string{"errors", "total"},
	)
	require.NoError(t, err)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	scalarRes, err := program.EvaluateScalars(canceledCtx, map[string]Scalar{
		"errors": Number(1),
		"total":  Number(2),
	})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, scalarRes)

	seriesRes, err := program.EvaluateSeries(canceledCtx, map[string][]Series{
		"errors": {{Points: []Point{{Timestamp: time.Now(), Value: Number(1)}}}},
		"total":  {{Points: []Point{{Timestamp: time.Now(), Value: Number(2)}}}},
	})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, seriesRes)

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()

	_, err = program.EvaluateSeries(deadlineCtx, nil)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestNilProgramEvaluationFailsClosed(t *testing.T) {
	var program *Program

	scalarRes, err := program.EvaluateScalars(context.Background(), nil)
	require.Error(t, err)
	assert.Nil(t, scalarRes)

	seriesRes, err := program.EvaluateSeries(context.Background(), nil)
	require.Error(t, err)
	assert.Nil(t, seriesRes)
}
