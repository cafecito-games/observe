// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MetricDistributionQuery specifies a grouped metric distribution query against
// GET /v1/metrics/distribution over a single inclusive time window.
type MetricDistributionQuery struct {
	Project string            `json:"project,omitempty"`
	Name    string            `json:"name"`
	From    time.Time         `json:"from"`
	To      time.Time         `json:"to"`
	Where   map[string]string `json:"where,omitempty"`
	GroupBy []string          `json:"group_by,omitempty"`
	Top     int               `json:"top,omitempty"`
	Step    time.Duration     `json:"step,omitempty"`
}

// MetricDistributionSlice represents an aligned time interval. Missing
// intervals have count zero and omit counts, unlike observed zero-valued bins.
type MetricDistributionSlice struct {
	Start  time.Time `json:"start"`
	Count  int64     `json:"count"`
	Counts []int64   `json:"counts,omitempty"`
}

// MetricDistributionBucket is one adaptive approximate numeric interval
// [Lower, Upper] and the integer sample count projected into it.
type MetricDistributionBucket struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
	Count int64   `json:"count"`
}

// MetricDistributionSeries is one grouped adaptive histogram returned by
// GetMetricDistribution. P25, P50, and P75 are approximate quartiles of the
// merged sketch. Older servers omit them (nil), distinct from observed zeros.
type MetricDistributionSeries struct {
	Slices           []MetricDistributionSlice  `json:"slices,omitempty"`
	Type             MetricType                 `json:"type"`
	Unit             string                     `json:"unit,omitempty"`
	Labels           map[string]string          `json:"labels,omitempty"`
	Count            int64                      `json:"count"`
	Min              float64                    `json:"min"`
	Max              float64                    `json:"max"`
	P25              *float64                   `json:"p25,omitempty"`
	P50              *float64                   `json:"p50,omitempty"`
	P75              *float64                   `json:"p75,omitempty"`
	RelativeAccuracy float64                    `json:"relative_accuracy"`
	Buckets          []MetricDistributionBucket `json:"buckets"`
}

// MetricDistributionResult is the response envelope for
// GET /v1/metrics/distribution.
type MetricDistributionResult struct {
	StepSeconds int64     `json:"step_seconds,omitempty"`
	Boundaries  []float64 `json:"boundaries,omitempty"`
	Name        string    `json:"name"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	// Resolution is the stored metric bucket width that served the request,
	// distinct from StepSeconds.
	Resolution time.Duration `json:"resolution"`
	// CoveredFrom is the earliest covered timestamp retained by the serving
	// resolution when later than the requested From.
	CoveredFrom time.Time `json:"covered_from,omitzero"`
	// Partial reports whether one or more coarse rollup periods within the
	// covered range were missing on disk.
	Partial bool                       `json:"partial,omitempty"`
	Series  []MetricDistributionSeries `json:"series"`
}

// MetricDistributionBackend defines the metric distribution read method
// implemented by Client. It is kept separate from QueryBackend so existing
// QueryBackend implementations remain source-compatible.
type MetricDistributionBackend interface {
	GetMetricDistribution(ctx context.Context, query MetricDistributionQuery) (*MetricDistributionResult, error)
}

var _ MetricDistributionBackend = (*Client)(nil)

// GetMetricDistribution retrieves grouped adaptive histogram bins for a metric
// over an inclusive time window from GET /v1/metrics/distribution. Set Step to
// a positive multiple of ten seconds to also request a shared histogram grid.
// StepSeconds remains zero when a legacy server ignores Step.
func (c *Client) GetMetricDistribution(
	ctx context.Context,
	query MetricDistributionQuery,
) (*MetricDistributionResult, error) {
	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if query.Name != "" {
		params.Set("name", query.Name)
	}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if len(query.Where) > 0 {
		keys := sortedMapKeys(query.Where)
		for _, key := range keys {
			params.Add("where", key+"="+query.Where[key])
		}
	}
	if len(query.GroupBy) > 0 {
		params.Set("group_by", strings.Join(query.GroupBy, ","))
	}
	if query.Step != 0 {
		params.Set("step", query.Step.String())
	}
	if query.Top != 0 {
		params.Set("top", strconv.Itoa(query.Top))
	}

	var result MetricDistributionResult
	if err := c.getJSON(ctx, "/v1/metrics/distribution", params, &result); err != nil {
		return nil, err
	}
	if result.Series == nil {
		result.Series = []MetricDistributionSeries{}
	}
	return &result, nil
}
