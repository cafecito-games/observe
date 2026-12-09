// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"slices"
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

func TestQueryRefsNil(t *testing.T) {
	assert.Nil(t, QueryRefs(nil))
}

func TestParseErrorLocatesSpan(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		message  string
		position int
		length   int
	}{
		{
			name:     "unexpected character",
			input:    "a % b",
			message:  `unexpected character '%'`,
			position: 2,
			length:   1,
		},
		{
			name:     "unexpected token spans the whole identifier",
			input:    "a b",
			message:  `unexpected token "b"`,
			position: 2,
			length:   1,
		},
		{
			name:     "unclosed parenthesis points at the opening paren",
			input:    "(a + b",
			message:  `expected closing ')' for '('`,
			position: 0,
			length:   1,
		},
		{
			name:     "end of input has zero length",
			input:    "a +",
			message:  "unexpected end of formula",
			position: 3,
			length:   0,
		},
		{
			name:     "malformed numeric literal spans the literal",
			input:    "1 + 123abc",
			message:  `malformed numeric literal "123abc"`,
			position: 4,
			length:   6,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Parse(testCase.input)
			var formulaError *Error
			require.ErrorAs(t, err, &formulaError)
			assert.Equal(t, testCase.message, formulaError.Message)
			assert.Equal(t, testCase.position, formulaError.Position)
			assert.Equal(t, testCase.length, formulaError.Length)
			assert.Equal(t, testCase.message+fmt.Sprintf(" at position %d", testCase.position), formulaError.Error())
		})
	}
}

func TestParseErrorWithoutPositionOmitsOffset(t *testing.T) {
	_, err := Parse("   ")
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, -1, formulaError.Position)
	assert.Equal(t, "formula expression is empty", formulaError.Error())
}

func TestParseReportsSmartPunctuationHelpfully(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		message  string
		position int
	}{
		{
			name:     "en dash from autocorrect",
			input:    "a – b",
			message:  "en dash '–' is not an operator (use '-')",
			position: 2,
		},
		{
			name:     "em dash from autocorrect",
			input:    "a — b",
			message:  "em dash '—' is not an operator (use '-')",
			position: 2,
		},
		{
			name:     "unicode minus sign",
			input:    "a − b",
			message:  "minus sign '−' is not an operator (use '-')",
			position: 2,
		},
		{
			name:     "multiplication sign",
			input:    "a × b",
			message:  "multiplication sign '×' is not an operator (use '*')",
			position: 2,
		},
		{
			name:     "division sign",
			input:    "a ÷ b",
			message:  "division sign '÷' is not an operator (use '/')",
			position: 2,
		},
		{
			name:     "non-breaking space",
			input:    "a + b",
			message:  "non-breaking space is not valid whitespace (use a plain space)",
			position: 1,
		},
		{
			name:     "curly double quote",
			input:    "a + “b”",
			message:  "curly quote '“' is not valid in a formula",
			position: 4,
		},
		{
			name:     "curly single quote",
			input:    "a + ‘b’",
			message:  "curly quote '‘' is not valid in a formula",
			position: 4,
		},
		{
			name:     "fullwidth parenthesis",
			input:    "a + （b）",
			message:  "fullwidth parenthesis '（' is not valid in a formula (use '(')",
			position: 4,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Parse(testCase.input)
			var formulaError *Error
			require.ErrorAs(t, err, &formulaError)
			assert.Equal(t, testCase.message, formulaError.Message)
			assert.Equal(t, testCase.position, formulaError.Position)
			assert.Equal(t, 1, formulaError.Length)
		})
	}
}

func TestParseDecodesUnexpectedRuneInsteadOfMojibake(t *testing.T) {
	_, err := Parse("\u00e4 + b")
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, "unexpected character '\u00e4'", formulaError.Message)
	assert.Equal(t, 0, formulaError.Position)
	assert.Equal(t, 1, formulaError.Length, "one rune, not its three UTF-8 bytes")
}

func TestParseRejectsInvalidUTF8(t *testing.T) {
	_, err := Parse("a \xff b")
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, "invalid UTF-8 byte 0xff", formulaError.Message)
	assert.Equal(t, 2, formulaError.Position)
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

func TestParseNumericLiteralForms(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		canonical string
	}{
		{name: "positive exponent", input: "1e6", canonical: "1000000"},
		{name: "uppercase exponent", input: "1E6", canonical: "1000000"},
		{name: "explicitly signed exponent", input: "1e+6", canonical: "1000000"},
		{name: "negative exponent", input: "1.5e-3", canonical: "0.0015"},
		{name: "leading decimal point", input: ".5", canonical: "0.5"},
		{name: "leading decimal point with exponent", input: ".5e2", canonical: "50"},
		{name: "exponent in a larger expression", input: "bytes / 1e6", canonical: "(bytes / 1000000)"},
		{name: "canonicalized trailing zeroes", input: "1.50", canonical: "1.5"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			assert.Equal(t, testCase.canonical, expression.String())
		})
	}
}

func TestParseMalformedNumericLiteralForms(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		message string
	}{
		{name: "exponent with no digits", input: "1e", message: `malformed numeric literal "1e"`},
		{name: "exponent with sign but no digits", input: "1e+", message: `malformed numeric literal "1e+"`},
		{name: "exponent followed by letter", input: "1ex", message: `malformed numeric literal "1ex"`},
		{name: "exponent out of range", input: "1e500", message: `numeric literal "1e500" out of range`},
		{name: "bare decimal point", input: ".", message: `unexpected character '.'`},
		{name: "trailing decimal point", input: "5.", message: `malformed decimal literal "5."`},
		{name: "two exponents", input: "1e5e5", message: `malformed numeric literal "1e5e5"`},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Parse(testCase.input)
			var formulaError *Error
			require.ErrorAs(t, err, &formulaError)
			assert.Equal(t, testCase.message, formulaError.Message)
		})
	}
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

func TestIsReservedName(t *testing.T) {
	for _, name := range []string{"min", "max", "sum", "avg", "count", "rate", "abs", "clamp", "coalesce", "if", "quantile", "offset"} {
		assert.True(t, IsReservedName(name), "%q must be reserved for a future function", name)
	}
	for _, name := range []string{"MIN", "Max", "Sum"} {
		assert.True(t, IsReservedName(name), "%q must be reserved case-insensitively", name)
	}
	for _, name := range []string{"errors", "total", "error_rate", "requests", "p99_latency", "summary", "counter"} {
		assert.False(t, IsReservedName(name), "%q must remain usable as a query name", name)
	}
	assert.NotEmpty(t, ReservedNames())
	assert.Equal(t, ReservedNames(), slices.Sorted(slices.Values(ReservedNames())), "ReservedNames must be sorted for deterministic messages")
}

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
	expression, err := Parse("1e308 * 10")
	require.NoError(t, err)
	_, err = Fold(expression)
	var formulaError *Error
	require.ErrorAs(t, err, &formulaError)
	assert.Equal(t, "constant subexpression overflows to a non-finite value", formulaError.Message)
	assert.Equal(t, 6, formulaError.Position)
}

func TestFoldNil(t *testing.T) {
	folded, err := Fold(nil)
	require.NoError(t, err)
	assert.Nil(t, folded)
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

func TestHasDivision(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{input: "errors / total", want: true},
		{input: "errors / total * 100", want: true},
		{input: "a + b * (c - d / e)", want: true},
		{input: "-(a / b)", want: true},
		{input: "errors + total", want: false},
		{input: "errors * 100", want: false},
		{input: "-errors", want: false},
		{input: "errors", want: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.input, func(t *testing.T) {
			expression, err := Parse(testCase.input)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, HasDivision(expression))
		})
	}
	assert.False(t, HasDivision(nil))
}
