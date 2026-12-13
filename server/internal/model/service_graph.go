// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import "time"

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
	Edges           []ServiceGraphEdge   `json:"edges" doc:"Ordered by observed calls descending, then source and target ascending."`
	SamplingUnknown bool                 `json:"sampling_unknown" doc:"Sampling rate is unavailable. Counts and rates describe retained observations only."`
	Truncated       bool                 `json:"truncated" doc:"A scan, edge or example cap omitted data."`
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
	ErrorFraction     *float64              `json:"error_fraction,omitempty" doc:"Errors divided by calls with known outcomes. Absent when all outcomes are unknown."`
	MissingDurations  int                   `json:"missing_durations"`
	P95Ms             *float64              `json:"p95_ms,omitempty" doc:"Nearest-rank 95th percentile of available child durations in milliseconds. Absent without durations."`
	Examples          []ServiceGraphExample `json:"examples" doc:"Up to three distinct traces in trace ID order."`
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
