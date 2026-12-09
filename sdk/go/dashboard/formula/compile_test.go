// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileTopologicalOrderAndFolding(t *testing.T) {
	program, err := Compile(
		map[string]string{
			"total_pct":  "error_rate + retry_rate",
			"error_rate": "errors / total * (2 * 50)",
			"retry_rate": "retries / total * 100",
			"doubled":    "total_pct * 2",
		},
		[]string{"errors", "retries", "total"},
	)
	require.NoError(t, err)
	require.NotNil(t, program)

	assert.Equal(t, []string{"error_rate", "retry_rate", "total_pct", "doubled"}, program.Order())
	assert.Equal(t, []string{"errors", "total"}, program.LeafRefs("error_rate"))
	assert.Equal(t, []string{"errors", "total", "retries"}, program.LeafRefs("total_pct"))
	assert.Equal(t, []string{"errors", "total", "retries"}, program.LeafRefs("doubled"))

	folded, ok := program.Expr("error_rate")
	require.True(t, ok)
	assert.Equal(t, "((errors / total) * 100)", folded.String())

	_, ok = program.Expr("nonexistent")
	assert.False(t, ok)
}

func TestCompileEmptyProgram(t *testing.T) {
	program, err := Compile(nil, []string{"errors"})
	require.NoError(t, err)
	require.NotNil(t, program)
	assert.Empty(t, program.Order())
}

func TestCompileRejectsParseAndFoldErrorsPreservingFormulaError(t *testing.T) {
	tests := []struct {
		name            string
		expression      string
		expectedMessage string
		expectedPos     int
		expectedLength  int
	}{
		{
			name:            "empty expression",
			expression:      "   ",
			expectedMessage: "formula expression is empty",
			expectedPos:     NoPosition,
			expectedLength:  0,
		},
		{
			name:            "malformed expression",
			expression:      "errors / ",
			expectedMessage: "unexpected end of formula",
			expectedPos:     9,
			expectedLength:  0,
		},
		{
			name:            "oversized expression",
			expression:      strings.Repeat("a + ", 1200) + "a",
			expectedMessage: "formula exceeds maximum length of 4096 bytes",
			expectedPos:     NoPosition,
			expectedLength:  0,
		},
		{
			name:            "too deeply nested expression",
			expression:      strings.Repeat("(", 65) + "errors" + strings.Repeat(")", 65),
			expectedMessage: "formula exceeds maximum nesting depth of 64",
			expectedPos:     64,
			expectedLength:  1,
		},
		{
			name:            "constant zero denominator",
			expression:      "errors / 0",
			expectedMessage: "division by zero",
			expectedPos:     7,
			expectedLength:  1,
		},
		{
			name:            "folded constant zero denominator",
			expression:      "errors / (3 - 3)",
			expectedMessage: "division by zero",
			expectedPos:     7,
			expectedLength:  1,
		},
		{
			name:            "non-finite constant overflow",
			expression:      "errors + (1e308 * 10)",
			expectedMessage: "constant subexpression overflows to a non-finite value",
			expectedPos:     10,
			expectedLength:  len("1e308 * 10"),
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			program, err := Compile(
				map[string]string{
					"ok":     "errors + 1",
					"broken": testCase.expression,
				},
				[]string{"errors", "a"},
			)
			require.Error(t, err)
			assert.Nil(t, program)

			var compileErr *CompileError
			require.ErrorAs(t, err, &compileErr)
			assert.Equal(t, "broken", compileErr.Formula)

			var formulaErr *Error
			require.ErrorAs(t, err, &formulaErr)
			assert.Equal(t, testCase.expectedMessage, formulaErr.Message)
			assert.Equal(t, testCase.expectedPos, formulaErr.Position)
			assert.Equal(t, testCase.expectedLength, formulaErr.Length)
		})
	}
}

func TestCompileRejectsNamesReferencesAndCycles(t *testing.T) {
	tests := []struct {
		name            string
		expressions     map[string]string
		leaves          []string
		expectedFormula string
		expectedSymbol  string
		expectedCycle   []string
		expectedSubstr  string
	}{
		{
			name:           "invalid leaf name",
			expressions:    map[string]string{"ok": "1"},
			leaves:         []string{"bad-leaf"},
			expectedSymbol: "bad-leaf",
			expectedSubstr: `invalid leaf name "bad-leaf"`,
		},
		{
			name:           "empty leaf name",
			expressions:    map[string]string{"ok": "1"},
			leaves:         []string{""},
			expectedSymbol: "",
			expectedSubstr: `invalid leaf name ""`,
		},
		{
			name:           "reserved leaf name",
			expressions:    map[string]string{"ok": "1"},
			leaves:         []string{"Rate"},
			expectedSymbol: "Rate",
			expectedSubstr: `leaf name "Rate" is reserved`,
		},
		{
			name:           "duplicate leaf name",
			expressions:    map[string]string{"ok": "errors + 1"},
			leaves:         []string{"errors", "errors"},
			expectedSymbol: "errors",
			expectedSubstr: `duplicate leaf name "errors"`,
		},
		{
			name:            "invalid formula name",
			expressions:     map[string]string{"bad-formula": "errors + 1"},
			leaves:          []string{"errors"},
			expectedFormula: "bad-formula",
			expectedSymbol:  "bad-formula",
			expectedSubstr:  `invalid formula name "bad-formula"`,
		},
		{
			name:            "reserved formula name",
			expressions:     map[string]string{"min": "errors + 1"},
			leaves:          []string{"errors"},
			expectedFormula: "min",
			expectedSymbol:  "min",
			expectedSubstr:  `"min" is reserved`,
		},
		{
			name:            "duplicate leaf and formula name",
			expressions:     map[string]string{"errors": "total + 1"},
			leaves:          []string{"errors", "total"},
			expectedFormula: "errors",
			expectedSymbol:  "errors",
			expectedSubstr:  `"errors" is declared as both a leaf and a formula`,
		},
		{
			name:            "unknown symbol reference",
			expressions:     map[string]string{"error_rate": "errors / missing"},
			leaves:          []string{"errors"},
			expectedFormula: "error_rate",
			expectedSymbol:  "missing",
			expectedSubstr:  `references unknown symbol "missing"`,
		},
		{
			name:            "reserved symbol reference",
			expressions:     map[string]string{"error_rate": "errors / sum"},
			leaves:          []string{"errors"},
			expectedFormula: "error_rate",
			expectedSymbol:  "sum",
			expectedSubstr:  `"sum" is reserved`,
		},
		{
			name:            "direct self cycle",
			expressions:     map[string]string{"loop": "loop + 1"},
			leaves:          []string{"errors"},
			expectedFormula: "loop",
			expectedCycle:   []string{"loop", "loop"},
			expectedSubstr:  "formula reference cycle: loop -> loop",
		},
		{
			name: "mutual two-node cycle",
			expressions: map[string]string{
				"alpha": "beta + 1",
				"beta":  "alpha + 1",
			},
			leaves:          []string{"errors"},
			expectedFormula: "alpha",
			expectedCycle:   []string{"alpha", "beta", "alpha"},
			expectedSubstr:  "formula reference cycle: alpha -> beta -> alpha",
		},
		{
			name: "transitive three-node cycle reached through entry node",
			expressions: map[string]string{
				"entry": "b + errors",
				"b":     "c + 1",
				"c":     "d + 1",
				"d":     "b + 1",
			},
			leaves:          []string{"errors"},
			expectedFormula: "b",
			expectedCycle:   []string{"b", "c", "d", "b"},
			expectedSubstr:  "formula reference cycle: b -> c -> d -> b",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			program, err := Compile(testCase.expressions, testCase.leaves)
			require.Error(t, err)
			assert.Nil(t, program)

			var compileErr *CompileError
			require.ErrorAs(t, err, &compileErr)
			assert.Equal(t, testCase.expectedFormula, compileErr.Formula)
			assert.Equal(t, testCase.expectedSymbol, compileErr.Symbol)
			assert.Equal(t, testCase.expectedCycle, compileErr.Cycle)
			assert.Contains(t, err.Error(), testCase.expectedSubstr)
		})
	}
}

func TestProgramImmutability(t *testing.T) {
	leaves := []string{"errors", "total"}
	expressions := map[string]string{
		"error_rate": "errors / total",
		"negated":    "-errors + 5",
	}

	program, err := Compile(expressions, leaves)
	require.NoError(t, err)

	// Mutating inputs after compilation must not affect the compiled program.
	leaves[0] = "mutated"
	expressions["error_rate"] = "total + 1"

	order := program.Order()
	order[0] = "corrupted"
	assert.Equal(t, []string{"error_rate", "negated"}, program.Order())

	refs := program.LeafRefs("error_rate")
	refs[0] = "corrupted"
	assert.Equal(t, []string{"errors", "total"}, program.LeafRefs("error_rate"))

	expr, ok := program.Expr("error_rate")
	require.True(t, ok)
	binary, ok := expr.(*BinaryExpr)
	require.True(t, ok)
	binary.Op = OpAdd

	freshExpr, ok := program.Expr("error_rate")
	require.True(t, ok)
	assert.Equal(t, "(errors / total)", freshExpr.String())

	negExpr, ok := program.Expr("negated")
	require.True(t, ok)
	negBinary, ok := negExpr.(*BinaryExpr)
	require.True(t, ok)
	negBinary.Left.(*UnaryExpr).Op = OpAdd
	negBinary.Right.(*NumberExpr).Value = 999

	freshNeg, ok := program.Expr("negated")
	require.True(t, ok)
	assert.Equal(t, "((-errors) + 5)", freshNeg.String())
}

func TestNilProgramMethodsFailClosed(t *testing.T) {
	var program *Program
	assert.Nil(t, program.Order())
	assert.Nil(t, program.LeafRefs("a"))
	expr, ok := program.Expr("a")
	assert.Nil(t, expr)
	assert.False(t, ok)
}
