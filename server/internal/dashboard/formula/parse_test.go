// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseValidExpressions(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		canonical string
		refs      []string
	}{
		{
			name:      "single query identifier",
			input:     "errors",
			canonical: "errors",
			refs:      []string{"errors"},
		},
		{
			name:      "decimal literal integer",
			input:     "100",
			canonical: "100",
			refs:      nil,
		},
		{
			name:      "decimal literal fraction",
			input:     "0.05",
			canonical: "0.05",
			refs:      nil,
		},
		{
			name:      "design doc error rate formula",
			input:     "errors / total * 100",
			canonical: "((errors / total) * 100)",
			refs:      []string{"errors", "total"},
		},
		{
			name:      "multiplication binds tighter than addition",
			input:     "a + b * c",
			canonical: "(a + (b * c))",
			refs:      []string{"a", "b", "c"},
		},
		{
			name:      "division binds tighter than subtraction",
			input:     "a - b / c",
			canonical: "(a - (b / c))",
			refs:      []string{"a", "b", "c"},
		},
		{
			name:      "parentheses override precedence",
			input:     "(a + b) * c",
			canonical: "((a + b) * c)",
			refs:      []string{"a", "b", "c"},
		},
		{
			name:      "nested parentheses",
			input:     "((a + b) / (c - d)) * 100.5",
			canonical: "(((a + b) / (c - d)) * 100.5)",
			refs:      []string{"a", "b", "c", "d"},
		},
		{
			name:      "left associative subtraction",
			input:     "a - b - c",
			canonical: "((a - b) - c)",
			refs:      []string{"a", "b", "c"},
		},
		{
			name:      "left associative division",
			input:     "a / b / c",
			canonical: "((a / b) / c)",
			refs:      []string{"a", "b", "c"},
		},
		{
			name:      "no spaces around operators",
			input:     "total-errors/total*100",
			canonical: "(total - ((errors / total) * 100))",
			refs:      []string{"total", "errors"},
		},
		{
			name:      "unary negation on query",
			input:     "-errors + total",
			canonical: "((-errors) + total)",
			refs:      []string{"errors", "total"},
		},
		{
			name:      "unary negation on parenthesized expression",
			input:     "-(a + b) * 2",
			canonical: "((-(a + b)) * 2)",
			refs:      []string{"a", "b"},
		},
		{
			name:      "unary negation on right operand of multiplication",
			input:     "a * -1.5",
			canonical: "(a * (-1.5))",
			refs:      []string{"a"},
		},
		{
			name:      "underscores and digits in identifiers",
			input:     "_q1 + q_2 / Q3_total",
			canonical: "(_q1 + (q_2 / Q3_total))",
			refs:      []string{"_q1", "q_2", "Q3_total"},
		},
		{
			name:      "duplicate query references deduplicated in order",
			input:     "(errors + retries) / (errors + successes)",
			canonical: "((errors + retries) / (errors + successes))",
			refs:      []string{"errors", "retries", "successes"},
		},
		{
			name:      "tabs and newlines whitespace",
			input:     " \t errors \n / \r\n total ",
			canonical: "(errors / total)",
			refs:      []string{"errors", "total"},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			require.NotNil(t, expression)
			assert.Equal(t, testCase.canonical, expression.String())
			assert.Equal(t, testCase.refs, QueryRefs(expression))
		})
	}
}

func TestParseMalformedExpressionsDoNotPanic(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "whitespace only", input: "   \t\n  "},
		{name: "trailing plus", input: "a +"},
		{name: "trailing slash", input: "a /"},
		{name: "leading star", input: "* a"},
		{name: "leading slash", input: "/ a"},
		{name: "leading plus", input: "+a"},
		{name: "double unary minus", input: "--a"},
		{name: "adjacent operators", input: "a + * b"},
		{name: "empty parentheses", input: "()"},
		{name: "empty nested parentheses", input: "(a + ())"},
		{name: "unclosed parenthesis", input: "(a + b"},
		{name: "unmatched closing parenthesis", input: "a + b)"},
		{name: "missing operator between identifiers", input: "a b"},
		{name: "missing operator between number and identifier", input: "2 a"},
		{name: "missing operator before parenthesis", input: "2(a + b)"},
		{name: "function call syntax", input: "sum(a)"},
		{name: "trailing decimal dot", input: "5."},
		{name: "multiple decimal dots", input: "1.2.3"},
		{name: "digits immediately followed by letters", input: "123abc"},
		{name: "overflowing numeric literal", input: "1" + strings.Repeat("0", 400)},
		{name: "unsupported modulo operator", input: "a % b"},
		{name: "unsupported power operator", input: "a ^ b"},
		{name: "variable syntax inside formula", input: "$errors / total"},
		{name: "comparison operator", input: "a > b"},
		{name: "logical operator", input: "a && b"},
		{name: "semicolon", input: "a; b"},
		{name: "unicode character", input: "a × b"},
		{name: "null byte", input: "a\x00b"},
		{name: "standalone minus", input: "-"},
		{name: "deeply nested parentheses exceeding limit", input: strings.Repeat("(", 100) + "a" + strings.Repeat(")", 100)},
		{name: "excessively long expression", input: strings.Repeat("a+", 3000) + "a"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				expression, err := Parse(testCase.input)
				assert.Error(t, err)
				assert.Nil(t, expression)
			})
		})
	}
}

func TestParseReportsFunctionCallForMultiArgumentCall(t *testing.T) {
	_, err := Parse("max(a, b)")
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, `unexpected "(" after identifier "max" (functions are not supported)`, formulaError.Message)
	assert.Equal(t, 3, formulaError.Position)
}

func TestParseStrayComma(t *testing.T) {
	_, err := Parse("a, b")
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, `unexpected token ","`, formulaError.Message)
	assert.Equal(t, 1, formulaError.Position)
}

func TestDeeplyChainedExpressionIsWalkedSafely(t *testing.T) {
	// maxExpressionLength bounds the node count, so the deepest tree the parser
	// can build is a left-leaning chain of roughly maxExpressionLength/2 nodes.
	input := "a" + strings.Repeat("+a", 2000)
	expression, err := Parse(input)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, QueryRefs(expression))
	folded, err := Fold(expression)
	require.NoError(t, err)
	assert.NotNil(t, folded)
}
