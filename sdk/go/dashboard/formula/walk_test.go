// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryRefsNil(t *testing.T) {
	assert.Nil(t, QueryRefs(nil))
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
