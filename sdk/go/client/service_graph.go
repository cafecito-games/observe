// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ServiceGraphQuery selects one project's observed inter-service calls by child start.
type ServiceGraphQuery struct {
	Project string
	From    time.Time
	To      time.Time
	Limit   int
}

// ServiceGraph is the observed graph over an inclusive UTC time window.
type ServiceGraph struct {
	ProjectID       string               `json:"project_id"`
	From            time.Time            `json:"from"`
	To              time.Time            `json:"to"`
	Edges           []ServiceGraphEdge   `json:"edges"`
	SamplingUnknown bool                 `json:"sampling_unknown"`
	Truncated       bool                 `json:"truncated"`
	Coverage        ServiceGraphCoverage `json:"coverage"`
}

// ServiceGraphEdge describes direct parent-to-child calls between two services.
type ServiceGraphEdge struct {
	Source            string                `json:"source"`
	Target            string                `json:"target"`
	Calls             int                   `json:"calls"`
	CallsPerSecond    float64               `json:"calls_per_second"`
	Errors            int                   `json:"errors"`
	UnknownOutcomes   int                   `json:"unknown_outcomes"`
	ErrorFraction     *float64              `json:"error_fraction,omitempty"`
	MissingDurations  int                   `json:"missing_durations"`
	P95Ms             *float64              `json:"p95_ms,omitempty"`
	Examples          []ServiceGraphExample `json:"examples"`
	ExamplesTruncated bool                  `json:"examples_truncated"`
}

// ServiceGraphExample identifies a representative trace within the selected project.
type ServiceGraphExample struct {
	ProjectID string `json:"project_id"`
	TraceID   string `json:"trace_id"`
}

// ServiceGraphCoverage describes the scan and skipped span identities.
type ServiceGraphCoverage struct {
	ScannedSpans     int  `json:"scanned_spans"`
	Duplicates       int  `json:"duplicates"`
	InvalidSpans     int  `json:"invalid_spans"`
	AmbiguousSpans   int  `json:"ambiguous_spans"`
	Orphans          int  `json:"orphans"`
	AmbiguousParents int  `json:"ambiguous_parents"`
	MissingService   int  `json:"missing_service"`
	SameService      int  `json:"same_service"`
	ScanTruncated    bool `json:"scan_truncated"`
	EdgesTruncated   bool `json:"edges_truncated"`
}

// QueryServiceGraph retrieves bounded, directed service dependencies in one request.
// The project is required. The default window is the hour ending now.
func (c *Client) QueryServiceGraph(ctx context.Context, query ServiceGraphQuery) (*ServiceGraph, error) {
	const path = "/v1/traces/service-graph"
	params := url.Values{"project": {query.Project}}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if query.Limit != 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	body, err := c.doReadAll(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return nil, err
	}
	var graph ServiceGraph
	if err := decodeStrictJSONObject(body, path, &graph); err != nil {
		return nil, err
	}
	if graph.ProjectID == "" || graph.Edges == nil || graph.From.IsZero() || !graph.To.After(graph.From) {
		return nil, errors.New("decode response /v1/traces/service-graph: missing project, window or edges")
	}
	return &graph, nil
}
