// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// MetricType represents the telemetry metric kind.
type MetricType string

// Supported metric kinds returned by Observe's Query API.
const (
	MetricTypeCounter      MetricType = "counter"
	MetricTypeGauge        MetricType = "gauge"
	MetricTypeDistribution MetricType = "distribution"
)

// IssueStatus represents the lifecycle state of a grouped issue.
type IssueStatus string

// Supported issue lifecycle states.
const (
	IssueStatusUnresolved IssueStatus = "unresolved"
	IssueStatusResolved   IssueStatus = "resolved"
	IssueStatusIgnored    IssueStatus = "ignored"
)

// AlertStatus represents the state machine status of an alert rule.
type AlertStatus string

// Supported alert rule evaluation states.
const (
	AlertStatusOK      AlertStatus = "ok"
	AlertStatusPending AlertStatus = "pending"
	AlertStatusFiring  AlertStatus = "firing"
)

// ProjectSummary describes a configured project and its observed activity.
type ProjectSummary struct {
	ID               string   `json:"id"`
	Slug             string   `json:"slug"`
	System           bool     `json:"system,omitempty"`
	StripIP          bool     `json:"strip_ip"`
	AllowedOrigins   []string `json:"allowed_origins,omitempty"`
	GitHubRepo       string   `json:"github_repo,omitempty"`
	GitHubConfigured bool     `json:"github_configured"`
}

// Supported metric provenance values returned by Observe's Query API.
const (
	MetricOriginDerived  = "derived"
	MetricOriginIngested = "ingested"
)

// MetricNameInfo describes a catalogued metric, its provenance, and its known attribute values.
type MetricNameInfo struct {
	ProjectID  string              `json:"project_id"`
	Name       string              `json:"name"`
	Type       MetricType          `json:"type"`
	Unit       string              `json:"unit,omitempty"`
	Origin     string              `json:"origin,omitempty"`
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
	Aggregations []string          `json:"aggregations"` // avg, sum, min, max, last, count, rate, p50, p90, p95, p99
	Where        map[string]string `json:"where,omitempty"`
	GroupBy      []string          `json:"group_by,omitempty"`
	Top          int               `json:"top,omitempty"`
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
	Type    MetricType         `json:"type"`
	Unit    string             `json:"unit,omitempty"`
	Labels  map[string]string  `json:"labels,omitempty"`
	Points  []MetricPoint      `json:"points"`
	Summary map[string]float64 `json:"summary,omitempty"`
}

// MetricQueryResult is the response envelope for metric queries.
type MetricQueryResult struct {
	Name   string               `json:"name"`
	From   time.Time            `json:"from"`
	To     time.Time            `json:"to"`
	Step   time.Duration        `json:"step"`
	Series []MetricSeriesResult `json:"series"`
}

// LogRecord is a single structured log record returned by the Query API
// (GET /v1/logs, GET /v1/logs/tail, or GET /v1/traces/{trace_id}).
//
// For persisted records, ID is a positive partition-local SQLite row ID
// starting at 1 in each UTC daily partition, so unique cross-day identity is
// (Timestamp.UTC().Format("2006-01-02"), ID). Live records from TailLogs are
// broadcast on ingest enqueue before SQLite persistence and have ID == 0.
type LogRecord struct {
	ID          int64          `json:"id,omitempty"`
	Timestamp   time.Time      `json:"timestamp"`
	ProjectID   string         `json:"project_id"`
	Level       string         `json:"level"`
	Severity    int            `json:"severity"`
	Service     string         `json:"service,omitempty"`
	ServerID    string         `json:"server_id,omitempty"`
	Environment string         `json:"environment,omitempty"`
	Release     string         `json:"release,omitempty"`
	TraceID     string         `json:"trace_id,omitempty"`
	SpanID      string         `json:"span_id,omitempty"`
	Body        string         `json:"body"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// LogPredicateFieldKind identifies whether a log predicate targets a promoted
// log dimension or a structured attribute under the attr.<key> namespace.
type LogPredicateFieldKind string

// Supported log predicate field kinds.
const (
	// LogPredicateFieldPromoted targets a promoted log column
	// (service, server_id, environment, release, or trace_id).
	LogPredicateFieldPromoted LogPredicateFieldKind = "promoted"
	// LogPredicateFieldAttribute targets a structured attribute under attr.<key>.
	LogPredicateFieldAttribute LogPredicateFieldKind = "attribute"
)

// LogPredicateOperator identifies how a log predicate evaluates a field value.
type LogPredicateOperator string

// Supported log predicate operators.
const (
	// LogPredicateOperatorMatch matches logs whose field value satisfies the
	// full-value case-sensitive glob pattern in Value.
	LogPredicateOperatorMatch LogPredicateOperator = "match"
	// LogPredicateOperatorNotMatch matches logs whose field value does not
	// satisfy the full-value case-sensitive glob pattern in Value (including
	// logs where the field is absent).
	LogPredicateOperatorNotMatch LogPredicateOperator = "not_match"
	// LogPredicateOperatorExists matches logs where the field is present and
	// non-empty. Value must be empty for this operator.
	LogPredicateOperatorExists LogPredicateOperator = "exists"
)

// LogPredicate is a canonical filter predicate on a promoted log dimension
// (service, server_id, environment, release, trace_id) or structured attribute
// (attr.<key>). Kind is optional when constructing requests; if omitted it is
// inferred from Field, and if specified it must match Field.
type LogPredicate struct {
	Field    string                `json:"field"`
	Kind     LogPredicateFieldKind `json:"kind,omitempty"`
	Operator LogPredicateOperator  `json:"operator"`
	Value    string                `json:"value,omitempty"`
}

// LogQuery filters structured logs across retained UTC daily partitions.
//
// From and To are inclusive nanosecond bounds (encoded as UTC RFC3339Nano).
// Cursor accepts an opaque LogPage.NextCursor token verbatim (or a legacy
// non-negative decimal Unix nanosecond timestamp) to continue pagination in
// deterministic (ts_ns DESC, id DESC) order.
//
// Legacy scalar/map fields (Service, ServerID, Environment, Release, TraceID,
// Attributes) are preserved as backward-compatible positive match conveniences
// and may contain full-value case-sensitive glob patterns (* and ?, escaped
// via \*, \?, \\). A given canonical field may appear at most once across
// legacy fields and Predicates.
type LogQuery struct {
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
	Limit       int               `json:"limit,omitempty"`
	Cursor      string            `json:"cursor,omitempty"`
}

// LogPage is a paginated log query result ordered deterministically by
// (ts_ns DESC, id DESC). When HasMore is true, either older matching logs
// exist or older logs in the query window have not been searched yet (for
// example, when a full-text search reaches its per-request scan budget); pass
// NextCursor verbatim as LogQuery.Cursor with the same filters and window to
// continue. A page with HasMore true may contain fewer than Limit records or
// be empty, and the final page after scanning the remainder of the window may
// also be empty.
type LogPage struct {
	Logs       []LogRecord `json:"logs"`
	NextCursor string      `json:"next_cursor,omitempty"`
	HasMore    bool        `json:"has_more"`
}

// UnmarshalJSON decodes a paginated log response, accepting both canonical
// opaque string cursors and legacy non-negative integer nanosecond cursors
// returned by older servers.
func (p *LogPage) UnmarshalJSON(data []byte) error {
	type wireLogPage struct {
		Logs       []LogRecord     `json:"logs"`
		NextCursor json.RawMessage `json:"next_cursor,omitempty"`
		HasMore    bool            `json:"has_more"`
	}
	var wire wireLogPage
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	nextCursor, err := decodeWireLogCursor(wire.NextCursor)
	if err != nil {
		return err
	}
	p.Logs = wire.Logs
	p.NextCursor = nextCursor
	p.HasMore = wire.HasMore
	return nil
}

func decodeWireLogCursor(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var cursor string
		if err := json.Unmarshal(trimmed, &cursor); err != nil {
			return "", fmt.Errorf("observe client: invalid log next_cursor: %w", err)
		}
		return cursor, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return "", fmt.Errorf("observe client: invalid log next_cursor: expected string or non-negative integer")
	}
	parsed, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil || parsed < 0 {
		return "", fmt.Errorf("observe client: invalid numeric log next_cursor %q", num.String())
	}
	if parsed == 0 {
		return "", nil
	}
	return strconv.FormatInt(parsed, 10), nil
}

// LogFacetFieldKind identifies whether a discovered log facet field is a
// promoted log dimension or a structured attribute.
type LogFacetFieldKind string

// Supported log facet field kinds returned by QueryLogFacets.
const (
	// LogFacetFieldPromoted identifies a promoted log dimension facet.
	LogFacetFieldPromoted LogFacetFieldKind = "promoted"
	// LogFacetFieldAttribute identifies a structured attribute facet.
	LogFacetFieldAttribute LogFacetFieldKind = "attribute"
)

// LogFacetQuery filters structured logs and bounds returned facet fields and
// values for GET /v1/logs/facets.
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

// LogFacetValue is a single concrete value and its matching log count for a
// facet field.
type LogFacetValue struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// LogFacetField summarizes matching log coverage and top values for one
// discovered facet field.
type LogFacetField struct {
	Key             string            `json:"key"`
	Kind            LogFacetFieldKind `json:"kind"`
	MatchingLogs    int64             `json:"matching_logs"`
	Values          []LogFacetValue   `json:"values"`
	ValuesTruncated bool              `json:"values_truncated"`
}

// LogFacetsResponse is the contextual log facet discovery payload returned by
// GET /v1/logs/facets.
type LogFacetsResponse struct {
	From            time.Time       `json:"from"`
	To              time.Time       `json:"to"`
	MatchingLogs    int64           `json:"matching_logs"`
	Fields          []LogFacetField `json:"fields"`
	FieldsTruncated bool            `json:"fields_truncated"`
}

// SymbolicationStatus records the outcome of native frame symbolication for an event.
type SymbolicationStatus string

// Supported event symbolication statuses returned by Observe's Query API.
const (
	SymbolicationStatusNotApplicable  SymbolicationStatus = "not_applicable"
	SymbolicationStatusSymbolicated   SymbolicationStatus = "symbolicated"
	SymbolicationStatusPartial        SymbolicationStatus = "partial"
	SymbolicationStatusMissingSymbols SymbolicationStatus = "missing_symbols"
	SymbolicationStatusFailed         SymbolicationStatus = "failed"
)

// StackFrame holds stack frame attributes returned on symbolicated events.
type StackFrame struct {
	Module          string `json:"module,omitempty"`
	Filename        string `json:"filename,omitempty"`
	AbsPath         string `json:"abs_path,omitempty"`
	Function        string `json:"function,omitempty"`
	RawFunction     string `json:"raw_function,omitempty"`
	Package         string `json:"package,omitempty"`
	InstructionAddr uint64 `json:"instruction_addr,omitempty"`
	AddrMode        string `json:"addr_mode,omitempty"`
	SymbolAddr      uint64 `json:"symbol_addr,omitempty"`
	LineNumber      int    `json:"lineno,omitempty"`
	ColumnNumber    int    `json:"colno,omitempty"`
	InApp           bool   `json:"in_app,omitempty"`
	Resolved        bool   `json:"resolved,omitempty"`
}

// ExceptionInfo holds a single exception and its stacktrace frames.
type ExceptionInfo struct {
	Type   string       `json:"type,omitempty"`
	Value  string       `json:"value,omitempty"`
	Frames []StackFrame `json:"frames,omitempty"`
}

// ThreadInfo holds a single thread and its stacktrace frames.
type ThreadInfo struct {
	ID      string       `json:"id,omitempty"`
	Name    string       `json:"name,omitempty"`
	Crashed bool         `json:"crashed,omitempty"`
	Current bool         `json:"current,omitempty"`
	Frames  []StackFrame `json:"frames,omitempty"`
}

// EventRecord is an error or message event returned by the Query API.
type EventRecord struct {
	EventID             string              `json:"event_id"`
	GroupID             string              `json:"group_id"`
	Timestamp           time.Time           `json:"timestamp"`
	ProjectID           string              `json:"project_id"`
	Level               string              `json:"level"`
	Service             string              `json:"service,omitempty"`
	ServerID            string              `json:"server_id,omitempty"`
	Environment         string              `json:"environment,omitempty"`
	Release             string              `json:"release,omitempty"`
	Title               string              `json:"title"`
	Culprit             string              `json:"culprit,omitempty"`
	ExceptionType       string              `json:"exception_type,omitempty"`
	ExceptionValue      string              `json:"exception_value,omitempty"`
	TraceID             string              `json:"trace_id,omitempty"`
	Tags                map[string]string   `json:"tags,omitempty"`
	RawPayload          json.RawMessage     `json:"payload,omitempty"`
	Attachments         []AttachmentMeta    `json:"attachments,omitempty"`
	SymbolicationStatus SymbolicationStatus `json:"symbolication_status,omitempty"`
	ResolvedExceptions  []ExceptionInfo     `json:"resolved_exceptions,omitempty"`
	ResolvedThreads     []ThreadInfo        `json:"resolved_threads,omitempty"`
}

// IssueGroup represents a fingerprinted error issue.
type IssueGroup struct {
	GroupID      string            `json:"group_id"`
	ProjectID    string            `json:"project_id"`
	Status       IssueStatus       `json:"status"`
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
	Status  IssueStatus `json:"status,omitempty"`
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

// AttachmentMeta is metadata for an event attachment stored by the server.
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

// FeedbackRecord stores a user feedback entry.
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

// TransactionRecord stores a performance transaction and its spans.
type TransactionRecord struct {
	EventID     string            `json:"event_id"`
	TraceID     string            `json:"trace_id"`
	SpanID      string            `json:"span_id"`
	Timestamp   time.Time         `json:"timestamp"`
	ProjectID   string            `json:"project_id"`
	Name        string            `json:"name"`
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

// GetTraceOptions configures optional time-window scoping and correlated log limits
// for GET /v1/traces/{trace_id}.
type GetTraceOptions struct {
	From     time.Time `json:"from,omitzero"`
	To       time.Time `json:"to,omitzero"`
	LogLimit *int      `json:"log_limit,omitempty"`
}

// TraceBundle correlates transactions, logs, and events for a single trace_id.
type TraceBundle struct {
	TraceID       string              `json:"trace_id"`
	Transactions  []TransactionRecord `json:"transactions"`
	Logs          []LogRecord         `json:"logs"`
	Events        []EventRecord       `json:"events"`
	LogsTruncated bool                `json:"logs_truncated,omitempty"`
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

// AlertState tracks the live evaluation state of a rule (or rule+group).
type AlertState struct {
	RuleID       string      `json:"rule_id"`
	GroupKey     string      `json:"group_key,omitempty"`
	State        AlertStatus `json:"state"`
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
	FromState    AlertStatus `json:"from_state"`
	ToState      AlertStatus `json:"to_state"`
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

	SeriesCount    int             `json:"series_count"`
	TotalDiskBytes int64           `json:"total_disk_bytes"`
	Partitions     []PartitionInfo `json:"partitions"`
}

// AlertRuleEntry defines a single alert rule in an alert rule set.
type AlertRuleEntry struct {
	ID             string            `yaml:"id"`
	Type           string            `yaml:"type"`                       // metric_threshold | log_rate | new_issue | absence
	Severity       string            `yaml:"severity" json:",omitempty"` // critical | warning | info
	Project        string            `yaml:"project" json:",omitempty"`
	Metric         string            `yaml:"metric" json:",omitempty"`
	Agg            string            `yaml:"agg" json:",omitempty"`
	Window         time.Duration     `yaml:"window" json:",omitempty"`
	Where          map[string]string `yaml:"where" json:",omitempty"`
	GroupBy        []string          `yaml:"group_by" json:",omitempty"`
	Op             string            `yaml:"op" json:",omitempty"` // >, >=, <, <=, ==
	Threshold      float64           `yaml:"threshold" json:",omitempty"`
	Levels         []string          `yaml:"levels" json:",omitempty"`
	Service        string            `yaml:"service" json:",omitempty"`
	ServerID       string            `yaml:"server_id" json:",omitempty"`
	Search         string            `yaml:"q" json:",omitempty"`
	For            time.Duration     `yaml:"for" json:",omitempty"`
	RepeatInterval time.Duration     `yaml:"repeat_interval" json:",omitempty"`
	NotifyResolved bool              `yaml:"notify_resolved" json:",omitempty"`
	Notify         string            `yaml:"notify" json:",omitempty"`
	MentionRoleID  string            `yaml:"mention_role_id" json:",omitempty"`
}

// AlertRuleSet is a named, declaratively replaced collection of submitted alert rules.
type AlertRuleSet struct {
	Name      string           `json:"name"`
	Revision  int64            `json:"revision"`
	RuleCount int              `json:"rule_count,omitempty"`
	UpdatedAt time.Time        `json:"updated_at"`
	Source    string           `json:"source,omitempty"`
	Rules     []AlertRuleEntry `json:"rules"`
}

// AlertRuleSetSubmission carries the payload and query options for PUT /v1/alerts/rulesets/{name}.
type AlertRuleSetSubmission struct {
	Rules  []AlertRuleEntry `json:"rules"`
	Source string           `json:"source,omitempty"`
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
	PushPlatformIOS = "ios"
	// PushPlatformMacOS identifies Apple's native macOS APNs platform.
	PushPlatformMacOS = "macos"

	// MaxPushTokenLength bounds accepted APNs push token strings.
	MaxPushTokenLength = 4096
)

// IsValidPushEnvironment reports whether environment is a supported APNs environment.
func IsValidPushEnvironment(environment string) bool {
	return environment == PushEnvironmentSandbox || environment == PushEnvironmentProduction
}

// IsValidPushPlatform reports whether platform is a supported APNs client platform.
func IsValidPushPlatform(platform string) bool {
	return platform == PushPlatformIOS || platform == PushPlatformMacOS
}

// DevicePushRequest registers, updates, or clears an enrolled device's APNs push token.
type DevicePushRequest struct {
	PushToken   string `json:"push_token"`
	Environment string `json:"environment,omitempty"`
	Platform    string `json:"platform,omitempty"`
}

// DevicePushResponse confirms an enrolled device's updated APNs push registration state.
type DevicePushResponse struct {
	DeviceID    string `json:"device_id"`
	Registered  bool   `json:"registered"`
	Environment string `json:"environment,omitempty"`
	Platform    string `json:"platform,omitempty"`
}

// QueryBackend defines the read and triage interface implemented by Client.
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
	GetTrace(ctx context.Context, traceID string) (*TraceBundle, error)
	QuerySessions(ctx context.Context, query SessionQuery) ([]SessionRollup, error)
	GetAlerts(ctx context.Context, historyLimit int) (*AlertsSnapshot, error)
}
