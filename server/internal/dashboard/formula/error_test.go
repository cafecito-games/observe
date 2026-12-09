// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
