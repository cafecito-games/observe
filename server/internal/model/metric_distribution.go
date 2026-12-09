// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"errors"
	"time"
)

// ErrInvalidQuery is returned when a storage query fails input validation
// before any partition or metadata scan begins.
var ErrInvalidQuery = errors.New("invalid query")

// MetricDistributionQuery specifies a grouped metric distribution query over a
// single inclusive time window.
type MetricDistributionQuery struct {
	Project string            `json:"project,omitempty"`
	Name    string            `json:"name"`
	From    time.Time         `json:"from"`
	To      time.Time         `json:"to"`
	Where   map[string]string `json:"where,omitempty"`
	GroupBy []string          `json:"group_by,omitempty"`
	Top     int               `json:"top,omitempty"`
}

// MetricDistributionBucket is one adaptive numeric interval [Lower, Upper] and
// the number of samples projected into it.
type MetricDistributionBucket struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
	Count int64   `json:"count"`
}

// MetricDistributionSeries is one grouped distribution returned by
// QueryMetricDistribution.
type MetricDistributionSeries struct {
	Type             MetricType                 `json:"type" enum:"counter,gauge,distribution"`
	Unit             string                     `json:"unit,omitempty"`
	Labels           map[string]string          `json:"labels,omitempty"`
	Count            int64                      `json:"count"`
	Min              float64                    `json:"min"`
	Max              float64                    `json:"max"`
	RelativeAccuracy float64                    `json:"relative_accuracy"`
	Buckets          []MetricDistributionBucket `json:"buckets"`
}

// MetricDistributionResult is the response envelope for metric distribution
// queries.
type MetricDistributionResult struct {
	Name   string                     `json:"name"`
	From   time.Time                  `json:"from"`
	To     time.Time                  `json:"to"`
	Series []MetricDistributionSeries `json:"series"`
}
