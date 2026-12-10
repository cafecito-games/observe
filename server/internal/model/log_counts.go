// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import "time"

// LogCountQuery specifies a time-bucketed log count query for formula operands.
type LogCountQuery struct {
	Project    string            `json:"project,omitempty"`
	From       time.Time         `json:"from"`
	To         time.Time         `json:"to"`
	Step       time.Duration     `json:"step"`
	Search     string            `json:"q,omitempty"`
	Levels     []string          `json:"levels,omitempty"`
	Where      map[string]string `json:"where,omitempty"`
	Predicates []LogPredicate    `json:"predicates,omitempty"`
}

// LogCountPoint is a single UTC-aligned time bucket in a log count query response.
type LogCountPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Count     int64     `json:"count"`
}

// LogCountResult is the response envelope for bucketed log count queries.
type LogCountResult struct {
	From   time.Time       `json:"from"`
	To     time.Time       `json:"to"`
	Step   time.Duration   `json:"step"`
	Points []LogCountPoint `json:"points"`
	Total  int64           `json:"total"`
}
