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
	Lower float64 `json:"lower" doc:"Approximate lower bound of this adaptive histogram bin (ordered, finite)."`
	Upper float64 `json:"upper" doc:"Approximate upper bound of this adaptive histogram bin (ordered, finite, upper >= lower)."`
	Count int64   `json:"count" minimum:"1" doc:"Approximate integer sample count projected into this adaptive bin."`
}

// MetricDistributionSeries is one grouped distribution returned by
// QueryMetricDistribution.
type MetricDistributionSeries struct {
	Type             MetricType                 `json:"type" enum:"counter,gauge,distribution" doc:"Metric kind."`
	Unit             string                     `json:"unit,omitempty" doc:"Optional metric unit."`
	Labels           map[string]string          `json:"labels,omitempty" doc:"Optional grouped dimension labels."`
	Count            int64                      `json:"count" minimum:"1" doc:"Total merged sample count across all bins in this series."`
	Min              float64                    `json:"min" doc:"Minimum observed sample value across the merged sketch."`
	Max              float64                    `json:"max" doc:"Maximum observed sample value across the merged sketch."`
	P25              *float64                   `json:"p25,omitempty" doc:"Approximate 25th percentile of the merged DDSketch, bounded by the observed min and max. Older servers omit this field."`
	P50              *float64                   `json:"p50,omitempty" doc:"Approximate median of the merged DDSketch, bounded by the observed min and max. Older servers omit this field."`
	P75              *float64                   `json:"p75,omitempty" doc:"Approximate 75th percentile of the merged DDSketch, bounded by the observed min and max. Older servers omit this field."`
	RelativeAccuracy float64                    `json:"relative_accuracy" doc:"DDSketch relative accuracy parameter governing adaptive bin widths."`
	Buckets          []MetricDistributionBucket `json:"buckets" minItems:"1" doc:"Ascending adaptive approximate histogram bins covering the observed value interval."`
}

// MetricDistributionResult is the response envelope for metric distribution
// queries.
type MetricDistributionResult struct {
	Name   string                     `json:"name" doc:"Resolved metric name."`
	From   time.Time                  `json:"from" doc:"Resolved inclusive query window start timestamp."`
	To     time.Time                  `json:"to" doc:"Resolved inclusive query window end timestamp."`
	Series []MetricDistributionSeries `json:"series" doc:"Grouped adaptive distributions (empty array when no samples match; count zero is represented by absence of a series)."`
}
