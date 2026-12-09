// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFoldConstantSubexpressions(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		canonical string
	}{
		{name: "pure arithmetic", input: "1 + 2", canonical: "3"},
		{name: "constant factor", input: "errors * (2 * 50)", canonical: "(errors * 100)"},
		{name: "nothing to fold", input: "errors / total", canonical: "(errors / total)"},
		{name: "negated constant", input: "-5", canonical: "-5"},
		{name: "negated query is preserved", input: "-errors", canonical: "(-errors)"},
		{name: "mixed tree folds only the constant side", input: "errors / total * (100 / 2)", canonical: "((errors / total) * 50)"},
		{name: "exponent literal", input: "bytes / (2 * 1e6)", canonical: "(bytes / 2000000)"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			folded, err := Fold(expression)
			require.NoError(t, err)
			assert.Equal(t, testCase.canonical, folded.String())
		})
	}
}

func TestFoldPreservesQueryReferenceOrder(t *testing.T) {
	expression, err := Parse("(errors + retries) / (2 * 1) - successes")
	require.NoError(t, err)
	folded, err := Fold(expression)
	require.NoError(t, err)
	assert.Equal(t, []string{"errors", "retries", "successes"}, QueryRefs(folded))
}

func TestFoldRejectsDivisionByZero(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		message  string
		position int
	}{
		{name: "literal zero divisor", input: "errors / 0", message: "division by zero", position: 7},
		{name: "folded zero divisor", input: "errors / (3 - 3)", message: "division by zero", position: 7},
		{name: "zero divided by zero", input: "0 / 0", message: "division by zero", position: 2},
		{name: "negative zero divisor", input: "errors / -0", message: "division by zero", position: 7},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			_, err = Fold(expression)
			var formulaError *Error
			require.ErrorAs(t, err, &formulaError)
			assert.Equal(t, testCase.message, formulaError.Message)
			assert.Equal(t, testCase.position, formulaError.Position)
		})
	}
}

func TestFoldRejectsNonFiniteResult(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		position int
		length   int
	}{
		{name: "whole expression overflows", input: "1e308 * 10", position: 0, length: len("1e308 * 10")},
		{name: "nested constant subtree overflows", input: "errors + (1e308 * 10)", position: 10, length: len("1e308 * 10")},
		{name: "repeated multiplication overflows", input: "1e308 * 10 * 10", position: 0, length: len("1e308 * 10")},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			_, err = Fold(expression)
			var formulaError *Error
			require.ErrorAs(t, err, &formulaError)
			assert.Equal(t, "constant subexpression overflows to a non-finite value", formulaError.Message)
			assert.Equal(t, testCase.position, formulaError.Position)
			assert.Equal(t, testCase.length, formulaError.Length)
			assert.LessOrEqual(t, formulaError.Position+formulaError.Length, len(testCase.input),
				"span must stay inside the expression so an editor can underline it")
		})
	}
}

func TestFoldNil(t *testing.T) {
	folded, err := Fold(nil)
	require.NoError(t, err)
	assert.Nil(t, folded)
}

func TestFoldedConstantCarriesSourceSpan(t *testing.T) {
	expression, err := Parse("errors * (2 * 50)")
	require.NoError(t, err)
	folded, err := Fold(expression)
	require.NoError(t, err)

	binary, ok := folded.(*BinaryExpr)
	require.True(t, ok)
	number, ok := binary.Right.(*NumberExpr)
	require.True(t, ok)
	assert.Equal(t, 10, number.Position, "start of the text the constant replaced")
	assert.Equal(t, len("2 * 50"), number.Length)
}
