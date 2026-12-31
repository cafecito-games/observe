// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
)

// ErrQueryBudgetExceeded is returned by a QueryBackend when a query would scan
// or materialize more than the configured budget allows. Scanning, grouping,
// and aggregation all happen before a result limit could take effect, so work
// that exceeds the budget is refused rather than truncated.
//
// It lives here rather than in the storage package because it is part of the
// QueryBackend contract: every surface that calls a QueryBackend, including the
// Prometheus and Loki compatibility handlers, must be able to tell this apart
// from an internal failure and answer with a client error.
var ErrQueryBudgetExceeded = errors.New("query exceeds the configured work budget")

// ErrResolutionUnavailable is returned by a QueryBackend when an explicit step
// cannot be tiled by any retained metric resolution covering the requested
// window. Answering at a coarser resolution that does not tile the step would
// misalign buckets, so the request is refused with a client error naming the
// smallest step that works.
var ErrResolutionUnavailable = errors.New("requested metric resolution is unavailable")

// ResolutionUnavailableError carries structured context for an
// ErrResolutionUnavailable refusal so HTTP handlers return an actionable error
// and adapters such as Prometheus can promote to MinStep instead of refusing.
type ResolutionUnavailableError struct {
	From              time.Time
	To                time.Time
	RequestedStep     time.Duration
	MinStep           time.Duration
	ServingResolution string
	RetainedBefore    time.Time
}

// Error formats the requested range, requested step, and minimum workable step.
func (e *ResolutionUnavailableError) Error() string {
	if e == nil {
		return ErrResolutionUnavailable.Error()
	}
	rangeSpan := e.To.Sub(e.From).Round(time.Second)
	minStepLabel := e.MinStep.String()
	if e.ServingResolution != "" && e.ServingResolution != minStepLabel {
		minStepLabel = e.ServingResolution + " (" + minStepLabel + ")"
	}
	return fmt.Sprintf(
		"%s: requested range %s..%s (%s) cannot be served at step %s; minimum workable step is %s",
		ErrResolutionUnavailable,
		e.From.UTC().Format(time.RFC3339),
		e.To.UTC().Format(time.RFC3339),
		rangeSpan,
		e.RequestedStep,
		minStepLabel,
	)
}

// Unwrap allows errors.Is(err, ErrResolutionUnavailable).
func (e *ResolutionUnavailableError) Unwrap() error {
	return ErrResolutionUnavailable
}

// MetricAggregations is the canonical ordered set of aggregation names a metric
// query may request. A query may request all of them at once, so this is also
// the worst case for the size of a single MetricPoint, which is what the
// server's query point budget is sized against.
//
// This list is the single source of truth: the storage evaluator is tested
// against it, so adding a name here without implementing it fails that test.
var MetricAggregations = []string{
	"avg", "sum", "min", "max", "last", "count", "rate",
	"p50", "p90", "p95", "p99",
}

// MetricType represents the Sentry trace metric kind.
type MetricType string

const (
	MetricTypeCounter      MetricType = "counter"
	MetricTypeGauge        MetricType = "gauge"
	MetricTypeDistribution MetricType = "distribution"
)

// IssueStatus represents the lifecycle state of a grouped issue.
type IssueStatus string

const (
	IssueStatusUnresolved IssueStatus = "unresolved"
	IssueStatusResolved   IssueStatus = "resolved"
	IssueStatusIgnored    IssueStatus = "ignored"
)

// AlertStatus represents the state machine status of an alert rule.
type AlertStatus string

const (
	AlertStatusOK      AlertStatus = "ok"
	AlertStatusPending AlertStatus = "pending"
	AlertStatusFiring  AlertStatus = "firing"
)

// ProjectSummary describes a configured project and its observed activity.
type ProjectSummary struct {
	ID               string   `json:"id"`
	Slug             string   `json:"slug"`
	System           bool     `json:"system,omitempty" doc:"True for Observe's built-in system project."`
	StripIP          bool     `json:"strip_ip"`
	AllowedOrigins   []string `json:"allowed_origins,omitempty"`
	GitHubRepo       string   `json:"github_repo,omitempty"`
	GitHubConfigured bool     `json:"github_configured"`
}

// MetricSample is a single decoded Sentry trace_metric data point.
type MetricSample struct {
	Timestamp   time.Time      `json:"timestamp"`
	ProjectID   string         `json:"project_id"`
	Name        string         `json:"name"`
	Type        MetricType     `json:"type" enum:"counter,gauge,distribution"`
	Value       float64        `json:"value"`
	Unit        string         `json:"unit,omitempty"`
	Service     string         `json:"service,omitempty"`
	ServerID    string         `json:"server_id,omitempty"`
	Environment string         `json:"environment,omitempty"`
	Release     string         `json:"release,omitempty"`
	TraceID     string         `json:"trace_id,omitempty"`
	SpanID      string         `json:"span_id,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// MetricNameInfo describes a catalogued metric, its provenance, and its known attribute values.
type MetricNameInfo struct {
	ProjectID  string              `json:"project_id"`
	Name       string              `json:"name"`
	Type       MetricType          `json:"type" enum:"counter,gauge,distribution"`
	Unit       string              `json:"unit,omitempty"`
	Origin     string              `json:"origin,omitempty" enum:"derived,ingested" doc:"Metric provenance: derived for server-derived span.* series, ingested otherwise."`
	Series     int                 `json:"series"`
	Attributes map[string][]string `json:"attributes,omitempty"`
}

// MetricQuery specifies a time-series metric query.
type MetricQuery struct {
	Project      string            `json:"project,omitempty"`
	Name         string            `json:"name"`
	From         time.Time         `json:"from"`
	To           time.Time         `json:"to"`
	Step         time.Duration     `json:"step"`
	Aggregations []string          `json:"aggregations"` // see MetricAggregations
	Where        map[string]string `json:"where,omitempty"`
	GroupBy      []string          `json:"group_by,omitempty"`
	Top          int               `json:"top,omitempty"`
	// RawOnly forces raw daily partition routing (10s/1m) regardless of coarse
	// tier configuration or window length. Set internally by the alert
	// evaluator so long alert windows (for example, a 48h absence rule) never
	// evaluate exclusively against sealed coarse rollups and miss live unsealed
	// samples.
	RawOnly bool `json:"-"`
	// ImplicitStep marks a non-zero Step that was defaulted or pre-promoted on
	// behalf of a caller that omitted step (for example, batch metric execution)
	// so tier routing retains omitted-step semantics.
	ImplicitStep bool `json:"-"`
}

// MetricPoint is a single time bucket in a metric query response.
type MetricPoint struct {
	Timestamp time.Time          `json:"timestamp"`
	Values    map[string]float64 `json:"values"`
	Count     int64              `json:"count"`
}

// MetricSeriesResult is one grouped series returned by QueryMetrics.
type MetricSeriesResult struct {
	Name    string             `json:"name"`
	Type    MetricType         `json:"type" enum:"counter,gauge,distribution"`
	Unit    string             `json:"unit,omitempty"`
	Labels  map[string]string  `json:"labels,omitempty"`
	Points  []MetricPoint      `json:"points"`
	Summary map[string]float64 `json:"summary,omitempty"`
}

// MetricQueryResult is the response envelope for metric queries.
type MetricQueryResult struct {
	Name        string               `json:"name"`
	From        time.Time            `json:"from"`
	To          time.Time            `json:"to"`
	Step        time.Duration        `json:"step"`
	Resolution  time.Duration        `json:"resolution" doc:"Stored metric bucket width in nanoseconds that served the request, distinct from step."`
	CoveredFrom time.Time            `json:"covered_from,omitzero" doc:"Earliest covered timestamp retained by the serving resolution when later than the requested from."`
	Partial     bool                 `json:"partial,omitempty" doc:"True when one or more coarse rollup periods within the covered range are missing on disk."`
	Series      []MetricSeriesResult `json:"series"`
}

// LogRecord is a single decoded Sentry structured log record.
type LogRecord struct {
	ID          int64          `json:"id,omitempty" doc:"Partition-local SQLite row ID (positive integer starting at 1 in each UTC daily partition). Present on persisted logs from GET /v1/logs and GET /v1/traces/{trace_id}; omitted on pre-persistence live logs from GET /v1/logs/tail. Combine with the UTC calendar date of timestamp ((utc_partition_day, id)) for a globally unique persisted log identity."`
	Timestamp   time.Time      `json:"timestamp" doc:"Log timestamp in UTC serialized as RFC 3339 with up to nanosecond precision (RFC3339Nano), backed by int64 Unix nanoseconds (ts_ns) in storage."`
	ProjectID   string         `json:"project_id" doc:"Resolved Observe project identifier."`
	Level       string         `json:"level" doc:"Normalized log level string (trace, debug, info, warn, error, fatal)."`
	Severity    int            `json:"severity" doc:"Numeric OpenTelemetry severity number."`
	Service     string         `json:"service,omitempty" doc:"Promoted service dimension."`
	ServerID    string         `json:"server_id,omitempty" doc:"Promoted host or server identifier."`
	Environment string         `json:"environment,omitempty" doc:"Promoted deployment environment dimension."`
	Release     string         `json:"release,omitempty" doc:"Promoted release identifier."`
	TraceID     string         `json:"trace_id,omitempty" doc:"Correlated 32-character hexadecimal trace ID when present."`
	SpanID      string         `json:"span_id,omitempty" doc:"Correlated 16-character hexadecimal span ID when present."`
	Body        string         `json:"body" doc:"Log message body."`
	Attributes  map[string]any `json:"attributes,omitempty" doc:"Structured key-value log attributes."`
}

// LogPredicateFieldKind identifies whether a log predicate targets a promoted
// log dimension or a structured attribute under the attr.<key> namespace.
type LogPredicateFieldKind string

const (
	LogPredicateFieldPromoted  LogPredicateFieldKind = "promoted"
	LogPredicateFieldAttribute LogPredicateFieldKind = "attribute"
)

// LogPredicateOperator identifies how a log predicate evaluates a field value.
type LogPredicateOperator string

const (
	LogPredicateOperatorMatch    LogPredicateOperator = "match"
	LogPredicateOperatorNotMatch LogPredicateOperator = "not_match"
	LogPredicateOperatorExists   LogPredicateOperator = "exists"
)

// LogPredicate is a canonical, normalized filter predicate on a promoted log
// dimension or structured attribute.
type LogPredicate struct {
	Field    string                `json:"field"`
	Kind     LogPredicateFieldKind `json:"kind" enum:"promoted,attribute"`
	Operator LogPredicateOperator  `json:"operator" enum:"match,not_match,exists"`
	Value    string                `json:"value,omitempty"`
}

// LogQuery filters structured logs across partitions.
type LogQuery struct {
	Project      string            `json:"project,omitempty"`
	From         time.Time         `json:"from"`
	To           time.Time         `json:"to"`
	Search       string            `json:"q,omitempty"`
	Levels       []string          `json:"levels,omitempty"`
	Service      string            `json:"service,omitempty"`
	ServerID     string            `json:"server_id,omitempty"`
	Environment  string            `json:"environment,omitempty"`
	Release      string            `json:"release,omitempty"`
	TraceID      string            `json:"trace_id,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
	Predicates   []LogPredicate    `json:"predicates,omitempty"`
	Limit        int               `json:"limit,omitempty"`
	Cursor       string            `json:"cursor,omitempty"`
	SearchBudget time.Duration     `json:"-"`
}

// LogPage is a paginated log query result.
type LogPage struct {
	Logs       []LogRecord `json:"logs" doc:"Matching persisted log records ordered deterministically by (ts_ns DESC, id DESC) across retained UTC daily partitions."`
	NextCursor string      `json:"next_cursor,omitempty" doc:"Opaque URL-safe keyset pagination cursor for the next older page in (ts_ns DESC, id DESC) order, positioned at the last returned row or (when a text search hits its per-request scan budget) the last scanned row. Present when has_more is true; omitted on the final page. Pass verbatim as the cursor query parameter even when logs is empty."`
	HasMore    bool        `json:"has_more" doc:"True when older matching log records exist or older logs in the query window have not been searched yet (for example, when a full-text search reaches its per-request time budget). Keep following next_cursor while has_more is true, even across empty pages; a final page may also be empty."`
}

// LogFacetFieldKind identifies whether a discovered log facet field is a
// promoted log dimension or a structured attribute.
type LogFacetFieldKind string

const (
	LogFacetFieldPromoted  LogFacetFieldKind = "promoted"
	LogFacetFieldAttribute LogFacetFieldKind = "attribute"
)

// LogFacetQuery filters structured logs and bounds returned facet fields and values.
type LogFacetQuery struct {
	Project     string            `json:"project,omitempty"`
	From        time.Time         `json:"from"`
	To          time.Time         `json:"to"`
	Search      string            `json:"q,omitempty"`
	Levels      []string          `json:"levels,omitempty"`
	Service     string            `json:"service,omitempty"`
	ServerID    string            `json:"server_id,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Release     string            `json:"release,omitempty"`
	TraceID     string            `json:"trace_id,omitempty"`
	Attributes  map[string]string `json:"attributes,omitempty"`
	Predicates  []LogPredicate    `json:"predicates,omitempty"`
	FieldLimit  int               `json:"field_limit,omitempty"`
	ValueLimit  int               `json:"value_limit,omitempty"`
}

// LogFacetValue is a single concrete value and its matching log count for a facet field.
type LogFacetValue struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// LogFacetField summarizes matching log coverage and top values for one facet field.
type LogFacetField struct {
	Key             string            `json:"key"`
	Kind            LogFacetFieldKind `json:"kind" enum:"promoted,attribute"`
	MatchingLogs    int64             `json:"matching_logs"`
	Values          []LogFacetValue   `json:"values"`
	ValuesTruncated bool              `json:"values_truncated"`
}

// LogFacetsResponse is the contextual log facet discovery payload.
type LogFacetsResponse struct {
	From            time.Time       `json:"from"`
	To              time.Time       `json:"to"`
	MatchingLogs    int64           `json:"matching_logs"`
	Fields          []LogFacetField `json:"fields"`
	FieldsTruncated bool            `json:"fields_truncated"`
}

// EventRecord is a decoded Sentry error/message event.
type EventRecord struct {
	EventID              string              `json:"event_id"`
	GroupID              string              `json:"group_id"`
	Timestamp            time.Time           `json:"timestamp"`
	ProjectID            string              `json:"project_id"`
	Level                string              `json:"level"`
	Service              string              `json:"service,omitempty"`
	ServerID             string              `json:"server_id,omitempty"`
	Environment          string              `json:"environment,omitempty"`
	Release              string              `json:"release,omitempty"`
	Title                string              `json:"title"`
	Culprit              string              `json:"culprit,omitempty"`
	ExceptionType        string              `json:"exception_type,omitempty"`
	ExceptionValue       string              `json:"exception_value,omitempty"`
	TraceID              string              `json:"trace_id,omitempty"`
	Tags                 map[string]string   `json:"tags,omitempty"`
	RawPayload           json.RawMessage     `json:"payload,omitempty"`
	Attachments          []AttachmentMeta    `json:"attachments,omitempty"`
	SymbolicationStatus  SymbolicationStatus `json:"symbolication_status,omitempty" enum:"not_applicable,symbolicated,partial,missing_symbols,failed"`
	ResolvedExceptions   []ExceptionInfo     `json:"resolved_exceptions,omitempty"`
	ResolvedThreads      []ThreadInfo        `json:"resolved_threads,omitempty"`
	Exceptions           []ExceptionInfo     `json:"-"`
	Threads              []ThreadInfo        `json:"-"`
	DebugImages          []DebugImage        `json:"-"`
	DebugImagesTruncated bool                `json:"-"`
	Fingerprint          []string            `json:"-"`
	Logger               string              `json:"-"`
	Message              string              `json:"-"`
}

// IssueGroup represents a fingerprinted error issue in meta.db.
type IssueGroup struct {
	GroupID      string            `json:"group_id"`
	ProjectID    string            `json:"project_id"`
	Status       IssueStatus       `json:"status" enum:"unresolved,resolved,ignored"`
	Level        string            `json:"level"`
	Title        string            `json:"title"`
	Culprit      string            `json:"culprit,omitempty"`
	Service      string            `json:"service,omitempty"`
	FirstSeen    time.Time         `json:"first_seen"`
	LastSeen     time.Time         `json:"last_seen"`
	EventCount   int64             `json:"event_count"`
	LastEventID  string            `json:"last_event_id"`
	LastRelease  string            `json:"last_release,omitempty"`
	LastEnv      string            `json:"last_env,omitempty"`
	GitHubIssues []IssueGitHubLink `json:"github_issues,omitempty"`
}

// IssueQuery filters issue groups.
type IssueQuery struct {
	Project string      `json:"project,omitempty"`
	Status  IssueStatus `json:"status,omitempty" enum:"unresolved,resolved,ignored"`
	Level   string      `json:"level,omitempty"`
	Service string      `json:"service,omitempty"`
	Search  string      `json:"q,omitempty"`
	Limit   int         `json:"limit,omitempty"`
}

// IssueDetail pairs an IssueGroup with its recent events.
type IssueDetail struct {
	Issue  IssueGroup    `json:"issue"`
	Events []EventRecord `json:"events"`
}

// AttachmentMeta is metadata for an event attachment stored on disk.
type AttachmentMeta struct {
	ID             int64     `json:"id,omitempty"`
	EventID        string    `json:"event_id"`
	ProjectID      string    `json:"project_id"`
	Timestamp      time.Time `json:"timestamp"`
	Filename       string    `json:"filename"`
	ContentType    string    `json:"content_type,omitempty"`
	AttachmentType string    `json:"attachment_type,omitempty"`
	SizeBytes      int64     `json:"size_bytes"`
	SHA256         string    `json:"sha256"`
	RelPath        string    `json:"rel_path,omitempty"`
}

// AttachmentInput carries an incoming attachment payload before persistence.
type AttachmentInput struct {
	EventID        string
	ProjectID      string
	Timestamp      time.Time
	Filename       string
	ContentType    string
	AttachmentType string
	Data           []byte
}

// FeedbackRecord stores a Sentry v2 feedback or legacy user_report entry.
type FeedbackRecord struct {
	ID                string          `json:"id"`
	AssociatedEventID string          `json:"associated_event_id,omitempty"`
	ProjectID         string          `json:"project_id"`
	Timestamp         time.Time       `json:"timestamp"`
	Name              string          `json:"name,omitempty"`
	Message           string          `json:"message"`
	Release           string          `json:"release,omitempty"`
	Environment       string          `json:"environment,omitempty"`
	Payload           json.RawMessage `json:"payload,omitempty"`
}

// FeedbackQuery filters feedback records.
type FeedbackQuery struct {
	Project string    `json:"project,omitempty"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Search  string    `json:"q,omitempty"`
	Limit   int       `json:"limit,omitempty"`
}

// TransactionRecord stores a Sentry performance transaction and its spans.
type TransactionRecord struct {
	EventID     string            `json:"event_id"`
	TraceID     string            `json:"trace_id"`
	SpanID      string            `json:"span_id"`
	Timestamp   time.Time         `json:"timestamp"`
	ProjectID   string            `json:"project_id"`
	Name        string            `json:"name"`
	Route       string            `json:"-"`
	Op          string            `json:"op,omitempty"`
	Status      string            `json:"status,omitempty"`
	DurationMs  float64           `json:"duration_ms"`
	Service     string            `json:"service,omitempty"`
	ServerID    string            `json:"server_id,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Release     string            `json:"release,omitempty"`
	SpanCount   int               `json:"span_count"`
	Tags        map[string]string `json:"tags,omitempty"`
	RawPayload  json.RawMessage   `json:"payload,omitempty"`
}

// TransactionQuery filters performance transactions.
type TransactionQuery struct {
	Project       string    `json:"project,omitempty"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Op            string    `json:"op,omitempty"`
	Name          string    `json:"name,omitempty"`
	Service       string    `json:"service,omitempty"`
	ServerID      string    `json:"server_id,omitempty"`
	MinDurationMs float64   `json:"min_ms,omitempty"`
	Limit         int       `json:"limit,omitempty"`
}

// TraceQuery configures a single-trace correlation lookup (GET /v1/traces/{trace_id}).
type TraceQuery struct {
	TraceID     string    `json:"trace_id"`
	From        time.Time `json:"from,omitzero"`
	To          time.Time `json:"to,omitzero"`
	LogLimit    int       `json:"log_limit,omitempty"`
	LogLimitSet bool      `json:"-"`
}

// TraceBundle correlates transactions, logs, and events for a single trace_id.
type TraceBundle struct {
	TraceID       string              `json:"trace_id"`
	Transactions  []TransactionRecord `json:"transactions"`
	Logs          []LogRecord         `json:"logs"`
	Events        []EventRecord       `json:"events"`
	LogsTruncated bool                `json:"logs_truncated,omitempty"`
}

// SessionUpdate represents one incoming release-health session event.
type SessionUpdate struct {
	ProjectID   string
	Timestamp   time.Time
	Release     string
	Environment string
	Status      string // ok, exited, errored, crashed, abnormal
}

// SessionRollup represents hourly aggregated release-health counts.
type SessionRollup struct {
	ProjectID     string    `json:"project_id"`
	BucketHour    time.Time `json:"bucket_hour"`
	Release       string    `json:"release"`
	Environment   string    `json:"environment"`
	Total         int64     `json:"total"`
	OK            int64     `json:"ok"`
	Errored       int64     `json:"errored"`
	Crashed       int64     `json:"crashed"`
	Abnormal      int64     `json:"abnormal"`
	CrashFreeRate float64   `json:"crash_free_rate"`
}

// SessionQuery filters release-health session rollups.
type SessionQuery struct {
	Project     string    `json:"project,omitempty"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Release     string    `json:"release,omitempty"`
	Environment string    `json:"environment,omitempty"`
}

// ClientReportDiscard represents SDK-reported discarded telemetry items.
type ClientReportDiscard struct {
	ProjectID string `json:"project_id"`
	Reason    string `json:"reason"`
	Category  string `json:"category"`
	Quantity  int64  `json:"quantity"`
}

// AlertState tracks the live evaluation state of a rule (or rule+group).
type AlertState struct {
	RuleID       string      `json:"rule_id"`
	GroupKey     string      `json:"group_key,omitempty"`
	State        AlertStatus `json:"state" enum:"ok,pending,firing"`
	Severity     string      `json:"severity,omitempty"`
	Since        time.Time   `json:"since"`
	LastEval     time.Time   `json:"last_eval"`
	LastNotified time.Time   `json:"last_notified,omitzero"`
	LastValue    *float64    `json:"last_value,omitempty"`
	LastMessage  string      `json:"last_message,omitempty"`
}

// AlertTransition records a historical alert state transition.
type AlertTransition struct {
	ID           int64       `json:"id"`
	RuleID       string      `json:"rule_id"`
	GroupKey     string      `json:"group_key,omitempty"`
	TransitionAt time.Time   `json:"transition_at"`
	FromState    AlertStatus `json:"from_state" enum:"ok,pending,firing"`
	ToState      AlertStatus `json:"to_state" enum:"ok,pending,firing"`
	Value        *float64    `json:"value,omitempty"`
	Summary      string      `json:"summary"`
	Notified     bool        `json:"notified"`
	NotifyError  string      `json:"notify_error,omitempty"`
}

// AlertsSnapshot bundles current rule states with recent history.
type AlertsSnapshot struct {
	States  []AlertState      `json:"states"`
	History []AlertTransition `json:"history"`
}

// PartitionInfo describes a daily SQLite partition on disk.
type PartitionInfo struct {
	Day       string `json:"day"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	Sealed    bool   `json:"sealed"`
	Archived  bool   `json:"archived"`
}

// SDKDiscardCount is one SDK-reported discard bucket.
type SDKDiscardCount struct {
	ProjectID string `json:"project_id"`
	Reason    string `json:"reason"`
	Category  string `json:"category"`
	Quantity  int64  `json:"quantity"`
}

// ProjectRejectionCount breaks down rejected ingest requests by configured
// project ID (or "unknown") and canonical rejection reason (or "other").
type ProjectRejectionCount struct {
	ProjectID string `json:"project_id"`
	Reason    string `json:"reason"`
	Count     int64  `json:"count"`
	Bytes     int64  `json:"bytes,omitempty"`
}

// IngestSaturationStats reports normalized utilization ratios and active
// shedding state for Observe's ingest and storage budgets.
type IngestSaturationStats struct {
	InflightUtilization    float64  `json:"inflight_utilization"`
	QueuedBytesUtilization float64  `json:"queued_bytes_utilization"`
	QueueDepthUtilization  float64  `json:"queue_depth_utilization"`
	DiskBudgetUtilization  *float64 `json:"disk_budget_utilization,omitempty"`
	DiskBudgetShedding     *bool    `json:"disk_budget_shedding,omitempty"`
}

// ServerStats exposes Observe self-observability telemetry.
type ServerStats struct {
	UptimeSeconds      int64 `json:"uptime_seconds"`
	EnvelopesAccepted  int64 `json:"envelopes_accepted"`
	EnvelopesRejected  int64 `json:"envelopes_rejected"`
	MetricsIngested    int64 `json:"metrics_ingested"`
	LogsIngested       int64 `json:"logs_ingested"`
	EventsIngested     int64 `json:"events_ingested"`
	AttachmentsStored  int64 `json:"attachments_stored"`
	FeedbackIngested   int64 `json:"feedback_ingested"`
	TransactionsStored int64 `json:"transactions_stored"`
	SessionsIngested   int64 `json:"sessions_ingested"`

	// SDKDiscardedEvents is the category-blind sum of every client-report
	// quantity. It double-counts a sampled-out transaction (once as
	// "transaction", once as "span") and adds log_byte payload sizes to item
	// counts, so it is a saturation signal only. Read SDKDiscards to tell
	// deliberate client-side sampling apart from telemetry that was lost.
	SDKDiscardedEvents int64 `json:"sdk_discarded_events"`

	// SDKDiscards breaks those discards down by project, reason and category.
	SDKDiscards []SDKDiscardCount `json:"sdk_discards,omitempty"`

	UnknownItems       int64 `json:"unknown_items"`
	DroppedOnBackpress int64 `json:"dropped_on_backpressure"`
	QueueDepth         int   `json:"queue_depth"`

	// IngestInflightBytes is the envelope payload currently reserved by the
	// ingest admission budget, and IngestQueuedBytes the payload held by the
	// storage writer queue. Together they are what bounds ingest memory.
	IngestInflightBytes int64 `json:"ingest_inflight_bytes"`
	IngestQueuedBytes   int64 `json:"ingest_queued_bytes"`

	// IngestRejections counts rejected ingest requests by reason, so a
	// saturated server can be told apart from a misconfigured one.
	IngestRejections map[string]int64 `json:"ingest_rejections,omitempty"`

	// IngestProjectRejections breaks rejected ingest requests down by
	// configured project ID ("unknown" fallback) and canonical reason
	// ("other" fallback), including known rejected bytes when available.
	IngestProjectRejections []ProjectRejectionCount `json:"ingest_project_rejections,omitempty"`

	// IngestSaturation reports normalized utilization ratios for ingest and
	// storage budgets so operators can spot pressure before or during shedding.
	IngestSaturation *IngestSaturationStats `json:"ingest_saturation,omitempty"`

	SeriesCount    int             `json:"series_count"`
	TotalDiskBytes int64           `json:"total_disk_bytes"`
	Partitions     []PartitionInfo `json:"partitions"`
}

// DecodedEnvelope holds all decoded telemetry items from one Sentry HTTP envelope.
type DecodedEnvelope struct {
	ProjectID     string
	EventID       string
	SentAt        time.Time
	SelfTelemetry bool
	Metrics       []MetricSample
	Logs          []LogRecord
	Events        []EventRecord
	Attachments   []AttachmentInput
	Feedback      []FeedbackRecord
	Transactions  []TransactionRecord
	Sessions      []SessionUpdate
	ClientReports []ClientReportDiscard
	UnknownItems  int
}

// QueryBackend defines the read interface implemented by both storage.Store and pkg/client.Client.
type QueryBackend interface {
	Stats(ctx context.Context) (*ServerStats, error)
	ListMetricNames(ctx context.Context, project string) ([]MetricNameInfo, error)
	QueryMetrics(ctx context.Context, query MetricQuery) (*MetricQueryResult, error)
	QueryLogs(ctx context.Context, query LogQuery) (*LogPage, error)
	ListIssues(ctx context.Context, query IssueQuery) ([]IssueGroup, error)
	GetIssue(ctx context.Context, groupID string, eventLimit int) (*IssueDetail, error)
	UpdateIssueStatus(ctx context.Context, groupID string, status IssueStatus) (*IssueGroup, error)
	GetEvent(ctx context.Context, eventID string) (*EventRecord, error)
	GetAttachment(ctx context.Context, eventID, filename string) (*AttachmentMeta, []byte, error)
	QueryFeedback(ctx context.Context, query FeedbackQuery) ([]FeedbackRecord, error)
	QueryTransactions(ctx context.Context, query TransactionQuery) ([]TransactionRecord, error)
	QueryTraceSummaries(ctx context.Context, query TraceSummaryQuery) (*TracePage, error)
	QueryTraceFacets(ctx context.Context, query TraceFacetQuery) (*TraceFacetsResponse, error)
	GetTrace(ctx context.Context, traceID string) (*TraceBundle, error)
	QuerySessions(ctx context.Context, query SessionQuery) ([]SessionRollup, error)
	GetAlerts(ctx context.Context, historyLimit int) (*AlertsSnapshot, error)
}

// AlertStore persists alert state transitions in meta.db.
type AlertStore interface {
	LoadAlertStates(ctx context.Context) ([]AlertState, error)
	SaveAlertState(ctx context.Context, state AlertState) error
	AppendAlertTransition(ctx context.Context, transition AlertTransition) error
	ListAlertHistory(ctx context.Context, limit int) ([]AlertTransition, error)
}

// AlertRuleSet is a named, declaratively replaced collection of submitted alert rules.
type AlertRuleSet struct {
	Name      string                  `json:"name"`
	Revision  int64                   `json:"revision"`
	RuleCount int                     `json:"rule_count,omitempty"`
	UpdatedAt time.Time               `json:"updated_at"`
	Source    string                  `json:"source,omitempty"`
	Rules     []config.AlertRuleEntry `json:"rules"`
}

// AlertRuleSetSubmission carries the payload and query options for PUT /v1/alerts/rulesets/{name}.
type AlertRuleSetSubmission struct {
	Rules  []config.AlertRuleEntry `json:"rules"`
	Source string                  `json:"source,omitempty"`
	// Prune controls whether stored rules absent from Rules are deleted.
	// Nil and false both send prune=false so an incomplete struct literal is
	// non-destructive; pass a pointer to true to enable pruning.
	Prune *bool `json:"-"`
	// DryRun previews the diff without persisting changes or pruning alert states.
	DryRun bool `json:"-"`
}

// AlertRuleSetDiff describes the changes applied (or previewed under dry run) by submitting a rule set.
type AlertRuleSetDiff struct {
	RuleSet               string   `json:"ruleset"`
	Revision              int64    `json:"revision"`
	DryRun                bool     `json:"dry_run"`
	Created               []string `json:"created"`
	Updated               []string `json:"updated"`
	Deleted               []string `json:"deleted"`
	Unchanged             []string `json:"unchanged"`
	ResolvedNotifications []string `json:"resolved_notifications"`
}

// AlertNotifierInfo describes a configured alert notification destination without exposing secrets.
type AlertNotifierInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Mode    string `json:"mode,omitempty"`
	Default bool   `json:"default"`
}

// AlertRuleSetStore persists submitted alert rule sets in meta.db.
type AlertRuleSetStore interface {
	ListAlertRuleSets(ctx context.Context) ([]AlertRuleSet, error)
	GetAlertRuleSet(ctx context.Context, name string) (AlertRuleSet, bool, error)
	PutAlertRuleSet(ctx context.Context, set AlertRuleSet) error
	DeleteAlertRuleSet(ctx context.Context, name string) error
	DeleteAlertStates(ctx context.Context, ruleIDs []string) error
}

const (
	// DeviceGrantQuery allows querying telemetry (metrics, logs, issues, events, traces, sessions, alerts).
	DeviceGrantQuery = "query"
	// DeviceGrantIssueStatus allows updating issue status (resolve/ignore/reopen).
	DeviceGrantIssueStatus = "issue-status"
	// DeviceGrantAlertPush allows registering a push token and receiving alert push notifications.
	DeviceGrantAlertPush = "alert-push"
	// DeviceGrantAlertRules allows creating and updating submitted alert rules.
	DeviceGrantAlertRules = "alert-rules"
	// DeviceGrantGitHub allows connecting a GitHub account and managing project-to-GitHub repository links.
	DeviceGrantGitHub = "github"
)

// DefaultDeviceGrants returns a fresh slice containing the fixed grants assigned to enrolled devices.
func DefaultDeviceGrants() []string {
	return []string{
		DeviceGrantQuery,
		DeviceGrantIssueStatus,
		DeviceGrantAlertPush,
		DeviceGrantAlertRules,
		DeviceGrantGitHub,
	}
}

// EnrollRequest configures a request to mint a single-use enrollment code.
type EnrollRequest struct {
	Label string `json:"label,omitempty"`
}

// EnrollResponse describes a minted single-use enrollment code and server connection details.
type EnrollResponse struct {
	Code            string    `json:"code"`
	Label           string    `json:"label,omitempty"`
	Grants          []string  `json:"grants"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	ServerURL       string    `json:"server_url,omitempty"`
	CertFingerprint string    `json:"cert_fingerprint,omitempty"`
}

// EnrollClaimRequest carries the single-use enrollment code and device display name to claim.
type EnrollClaimRequest struct {
	Code        string `json:"code"`
	DisplayName string `json:"display_name"`
}

// EnrollClaimResponse is the wire payload returned when an enrollment code is redeemed.
type EnrollClaimResponse struct {
	DeviceID    string    `json:"device_id"`
	DisplayName string    `json:"display_name"`
	Token       string    `json:"token"`
	Grants      []string  `json:"grants"`
	CreatedAt   time.Time `json:"created_at"`
}

// EnrollCode describes a newly minted single-use enrollment code and its metadata.
type EnrollCode struct {
	Code      string    `json:"code"`
	Label     string    `json:"label,omitempty"`
	Grants    []string  `json:"grants"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Device describes an enrolled client device without exposing its hashed bearer token.
type Device struct {
	ID              string     `json:"id"`
	DisplayName     string     `json:"display_name"`
	Grants          []string   `json:"grants"`
	CreatedAt       time.Time  `json:"created_at"`
	LastSeenAt      *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	PushToken       string     `json:"push_token,omitempty"`
	PushEnvironment string     `json:"push_environment,omitempty"`
	PushPlatform    string     `json:"push_platform,omitempty"`
}

// ClaimedDevice is returned once when a single-use enrollment code is atomically redeemed.
type ClaimedDevice struct {
	Device Device `json:"device"`
	Token  string `json:"token"`
}

const (
	// PushEnvironmentSandbox identifies Apple's sandbox (development) APNs environment.
	PushEnvironmentSandbox = "sandbox"
	// PushEnvironmentProduction identifies Apple's production APNs environment.
	PushEnvironmentProduction = "production"

	// PushPlatformIOS identifies Apple's iOS and iPadOS APNs platform.
	PushPlatformIOS = config.PushPlatformIOS
	// PushPlatformMacOS identifies Apple's native macOS APNs platform.
	PushPlatformMacOS = config.PushPlatformMacOS

	// MaxPushTokenLength bounds accepted APNs push token strings.
	MaxPushTokenLength = 4096
)

// IsValidPushEnvironment reports whether environment is a supported APNs environment.
func IsValidPushEnvironment(environment string) bool {
	return environment == PushEnvironmentSandbox || environment == PushEnvironmentProduction
}

// IsValidPushPlatform reports whether platform is a supported APNs client platform.
func IsValidPushPlatform(platform string) bool {
	return config.IsValidPushPlatform(platform)
}

// DevicePushRequest registers, updates, or clears an enrolled device's APNs push token.
type DevicePushRequest struct {
	PushToken   string `json:"push_token"`
	Environment string `json:"environment,omitempty" enum:"sandbox,production"`
	Platform    string `json:"platform,omitempty" enum:"ios,macos"`
}

// DevicePushResponse confirms an enrolled device's updated APNs push registration state.
type DevicePushResponse struct {
	DeviceID    string `json:"device_id"`
	Registered  bool   `json:"registered"`
	Environment string `json:"environment,omitempty" enum:"sandbox,production"`
	Platform    string `json:"platform,omitempty" enum:"ios,macos"`
}

// PushTarget identifies an active enrolled device eligible to receive APNs push notifications.
type PushTarget struct {
	DeviceID        string `json:"device_id"`
	PushToken       string `json:"push_token"`
	PushEnvironment string `json:"push_environment"`
	PushPlatform    string `json:"push_platform,omitempty"`
}

// EnrollStore manages single-use device enrollment codes and enrolled device tokens in meta.db.
type EnrollStore interface {
	CreateCode(ctx context.Context, label string, grants []string, ttl time.Duration) (EnrollCode, error)
	ClaimCode(ctx context.Context, code, displayName string) (ClaimedDevice, error)
	ListDevices(ctx context.Context) ([]Device, error)
	RevokeDevice(ctx context.Context, deviceID string) error
	TouchDevice(ctx context.Context, deviceID string) error
	LookupDeviceByToken(ctx context.Context, token string) (Device, error)
	SetDevicePushToken(ctx context.Context, deviceID, pushToken, environment, platform string) error
	ClearDevicePushToken(ctx context.Context, deviceID string) error
	ClearDevicePushTokenIfMatch(ctx context.Context, deviceID, pushToken, environment, platform string) error
	ListActivePushTargets(ctx context.Context) ([]PushTarget, error)
	PruneExpiredCodes(ctx context.Context) (int64, error)
}

const (
	// QuarantineRuleKindRate identifies an anomaly triggered by a per-category or all-records rate rule.
	QuarantineRuleKindRate = "rate"

	// QuarantineRuleKindDistribution identifies an anomaly triggered by a per-metric distribution rule.
	QuarantineRuleKindDistribution = "distribution"
)

// QuarantineSample represents one scrubbed, TTL-expiring suspect telemetry
// batch isolated in meta.db for authorized operator inspection.
type QuarantineSample struct {
	ID            int64           `json:"id"`
	ProjectID     string          `json:"project_id"`
	DetectedAt    time.Time       `json:"detected_at"`
	ExpiresAt     time.Time       `json:"expires_at"`
	RuleKind      string          `json:"rule_kind" enum:"rate,distribution"`
	RuleTarget    string          `json:"rule_target,omitempty"`
	Reason        string          `json:"reason"`
	RecordCount   int             `json:"record_count"`
	EnvelopeBytes int64           `json:"envelope_bytes"`
	SizeBytes     int64           `json:"size_bytes"`
	Payload       json.RawMessage `json:"payload"`
}

// ProjectUsageWarmupState enumerates the lifecycle of the background
// per-project retained storage accounting rebuild that runs after startup.
type ProjectUsageWarmupState string

const (
	// ProjectUsageWarmupPending means the rebuild has not started scanning yet.
	ProjectUsageWarmupPending ProjectUsageWarmupState = "pending"
	// ProjectUsageWarmupReconciling means partitions are still being scanned.
	// Per-project storage quotas fail closed in this state.
	ProjectUsageWarmupReconciling ProjectUsageWarmupState = "reconciling"
	// ProjectUsageWarmupReady means every partition has an exact baseline.
	ProjectUsageWarmupReady ProjectUsageWarmupState = "ready"
	// ProjectUsageWarmupUnavailable means the rebuild failed or was cancelled.
	// Per-project storage quotas fail closed in this state.
	ProjectUsageWarmupUnavailable ProjectUsageWarmupState = "unavailable"
)

// ProjectUsageWarmup reports the progress of the background per-project
// retained storage accounting rebuild. The server binds and serves queries
// while this is in progress; only per-project storage quota enforcement waits
// for it, failing closed until the state is ready.
type ProjectUsageWarmup struct {
	State              ProjectUsageWarmupState `json:"state" enum:"pending,reconciling,ready,unavailable" doc:"Lifecycle state of the background per-project retained storage accounting rebuild."`
	PartitionsTotal    int                     `json:"partitions_total" doc:"Daily partitions the rebuild must scan."`
	PartitionsComplete int                     `json:"partitions_complete" doc:"Daily partitions the rebuild has finished scanning."`
	ElapsedSeconds     int64                   `json:"elapsed_seconds" doc:"Seconds the rebuild has been running, or took to finish."`
	Error              string                  `json:"error,omitempty" doc:"Why the rebuild failed, when the state is unavailable."`
}
