// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogPredicateJSONRoundTrip(t *testing.T) {
	query := LogQuery{
		Project:     "game-server",
		Service:     "uzir-api",
		Environment: "production",
		Attributes:  map[string]string{"region": "us-east"},
		Predicates: []LogPredicate{
			{
				Field:    "service",
				Kind:     LogPredicateFieldPromoted,
				Operator: LogPredicateOperatorMatch,
				Value:    "uzir-*",
			},
			{
				Field:    "environment",
				Kind:     LogPredicateFieldPromoted,
				Operator: LogPredicateOperatorNotMatch,
				Value:    "dev*",
			},
			{
				Field:    "attr.region",
				Kind:     LogPredicateFieldAttribute,
				Operator: LogPredicateOperatorExists,
			},
		},
	}

	raw, err := json.Marshal(query)
	require.NoError(t, err)

	var decoded LogQuery
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, query, decoded)
}
