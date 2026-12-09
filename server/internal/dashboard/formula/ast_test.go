// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseASTTypes(t *testing.T) {
	expression, err := Parse("errors / total * 100")
	require.NoError(t, err)

	outer, ok := expression.(*BinaryExpr)
	require.True(t, ok)
	assert.Equal(t, OpMul, outer.Op)

	inner, ok := outer.Left.(*BinaryExpr)
	require.True(t, ok)
	assert.Equal(t, OpDiv, inner.Op)

	leftRef, ok := inner.Left.(*QueryRefExpr)
	require.True(t, ok)
	assert.Equal(t, "errors", leftRef.Name)

	rightRef, ok := inner.Right.(*QueryRefExpr)
	require.True(t, ok)
	assert.Equal(t, "total", rightRef.Name)

	factor, ok := outer.Right.(*NumberExpr)
	require.True(t, ok)
	assert.InDelta(t, 100.0, factor.Value, 1e-9)
	assert.Equal(t, "100", factor.Raw)
}

func TestParseRecordsNodePositions(t *testing.T) {
	expression, err := Parse("errors / total * 100")
	require.NoError(t, err)

	outer, ok := expression.(*BinaryExpr)
	require.True(t, ok)
	assert.Equal(t, 15, outer.Position, "position of the * operator")

	inner, ok := outer.Left.(*BinaryExpr)
	require.True(t, ok)
	assert.Equal(t, 7, inner.Position, "position of the / operator")

	leftRef, ok := inner.Left.(*QueryRefExpr)
	require.True(t, ok)
	assert.Equal(t, 0, leftRef.Position)
	assert.Equal(t, len("errors"), leftRef.Length)

	factor, ok := outer.Right.(*NumberExpr)
	require.True(t, ok)
	assert.Equal(t, 17, factor.Position)
	assert.Equal(t, len("100"), factor.Length)

	negated, err := Parse("-errors")
	require.NoError(t, err)
	unary, ok := negated.(*UnaryExpr)
	require.True(t, ok)
	assert.Equal(t, 0, unary.Position, "position of the unary minus")
}

func TestExpressionStringRoundTrips(t *testing.T) {
	inputs := []string{
		"errors / total * 100",
		"-(a + b) * 2",
		"((a + b) / (c - d)) * 100.5",
		"a - b - c",
		"bytes / 1e6",
		".5 * a",
		"total-errors/total*100",
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			first, err := Parse(input)
			require.NoError(t, err)
			second, err := Parse(first.String())
			require.NoError(t, err, "canonical form must re-parse")
			assert.Equal(t, first.String(), second.String())
		})
	}
}
