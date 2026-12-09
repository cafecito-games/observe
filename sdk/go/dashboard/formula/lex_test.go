// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
