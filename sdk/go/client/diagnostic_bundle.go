// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DiagnosticBundleOptions configures optional query parameters for GetIssueDiagnosticBundle.
type DiagnosticBundleOptions struct {
	// EventLimit bounds the number of recent events inspected for the issue (<= 0 uses server default).
	EventLimit int
	// IncludeLogs controls whether correlated logs (logs matching trace_id and surrounding service/server logs) are gathered (nil uses server default true). Does not disable the correlated trace waterfall.
	IncludeLogs *bool
	// IncludeAttachments controls whether attachment metadata and bounded UTF-8 text excerpts are included (nil uses server default true).
	IncludeAttachments *bool
	// Note attaches optional human triage notes near the top of the rendered Markdown report.
	Note string
}

// IssueDiagnosticBundle contains the scrubbed, agent-ready diagnostic bundle and rendered
// GitHub-flavored Markdown report returned by GET /v1/issues/{group_id}/diagnostic-bundle.
type IssueDiagnosticBundle struct {
	SuggestedTitle    string                    `json:"suggested_title"`
	Markdown          string                    `json:"markdown"`
	Truncated         bool                      `json:"truncated"`
	MarkdownLength    int                       `json:"markdown_length"`
	MaxMarkdownLength int                       `json:"max_markdown_length"`
	Sections          []DiagnosticBundleSection `json:"sections"`
	Bundle            DiagnosticBundleSummary   `json:"bundle"`
}

// DiagnosticBundleSection describes the inclusion and truncation state of one report section.
type DiagnosticBundleSection struct {
	Key       string `json:"key"`
	Title     string `json:"title"`
	Included  bool   `json:"included"`
	Truncated bool   `json:"truncated"`
	ItemCount int    `json:"item_count"`
}

// DiagnosticHourlyBucket records how many events in the issue group occurred during one UTC hour.
type DiagnosticHourlyBucket struct {
	Hour  time.Time `json:"hour"`
	Count int64     `json:"count"`
}

// DiagnosticStackFrame represents one parsed stack trace frame from an event payload.
type DiagnosticStackFrame struct {
	Filename     string   `json:"filename,omitempty"`
	AbsPath      string   `json:"abs_path,omitempty"`
	Function     string   `json:"function,omitempty"`
	Module       string   `json:"module,omitempty"`
	LineNumber   int      `json:"lineno,omitempty"`
	ColumnNumber int      `json:"colno,omitempty"`
	InApp        bool     `json:"in_app"`
	PreContext   []string `json:"pre_context,omitempty"`
	ContextLine  string   `json:"context_line,omitempty"`
	PostContext  []string `json:"post_context,omitempty"`
}

// DiagnosticException represents one structured exception entry and its stack frames
// ordered innermost (most recent call) first.
type DiagnosticException struct {
	Type      string                 `json:"type,omitempty"`
	Value     string                 `json:"value,omitempty"`
	Mechanism string                 `json:"mechanism,omitempty"`
	Frames    []DiagnosticStackFrame `json:"frames"`
}

// DiagnosticBreadcrumb represents one scrubbed breadcrumb leading up to an event.
type DiagnosticBreadcrumb struct {
	Timestamp string         `json:"timestamp,omitempty"`
	Type      string         `json:"type,omitempty"`
	Category  string         `json:"category,omitempty"`
	Level     string         `json:"level,omitempty"`
	Message   string         `json:"message,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// DiagnosticRequestContext captures scrubbed HTTP request details from an event payload.
type DiagnosticRequestContext struct {
	Method      string            `json:"method,omitempty"`
	URL         string            `json:"url,omitempty"`
	QueryString string            `json:"query_string,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

// DiagnosticEventSummary captures the parsed, scrubbed diagnostic details of the primary event.
type DiagnosticEventSummary struct {
	EventID     string                    `json:"event_id"`
	Timestamp   time.Time                 `json:"timestamp"`
	Level       string                    `json:"level"`
	Service     string                    `json:"service,omitempty"`
	ServerID    string                    `json:"server_id,omitempty"`
	Environment string                    `json:"environment,omitempty"`
	Release     string                    `json:"release,omitempty"`
	Title       string                    `json:"title"`
	Culprit     string                    `json:"culprit,omitempty"`
	Message     string                    `json:"message,omitempty"`
	TraceID     string                    `json:"trace_id,omitempty"`
	SpanID      string                    `json:"span_id,omitempty"`
	Transaction string                    `json:"transaction,omitempty"`
	Exceptions  []DiagnosticException     `json:"exceptions"`
	Tags        map[string]string         `json:"tags,omitempty"`
	Breadcrumbs []DiagnosticBreadcrumb    `json:"breadcrumbs"`
	Request     *DiagnosticRequestContext `json:"request,omitempty"`
	Contexts    map[string]map[string]any `json:"contexts,omitempty"`
	Extra       map[string]any            `json:"extra,omitempty"`
}

// DiagnosticEventBrief summarizes one recent event occurrence in an issue group.
type DiagnosticEventBrief struct {
	EventID     string    `json:"event_id"`
	Timestamp   time.Time `json:"timestamp"`
	Level       string    `json:"level"`
	ServerID    string    `json:"server_id,omitempty"`
	Environment string    `json:"environment,omitempty"`
	Release     string    `json:"release,omitempty"`
	TraceID     string    `json:"trace_id,omitempty"`
	Title       string    `json:"title"`
}

// DiagnosticSpanSummary represents one span inside a correlated trace waterfall.
type DiagnosticSpanSummary struct {
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id,omitempty"`
	Op           string         `json:"op,omitempty"`
	Description  string         `json:"description,omitempty"`
	Status       string         `json:"status,omitempty"`
	DurationMs   float64        `json:"duration_ms"`
	OffsetMs     float64        `json:"offset_ms"`
	Depth        int            `json:"depth"`
	IsError      bool           `json:"is_error"`
	Attributes   map[string]any `json:"attributes,omitempty"`
}

// DiagnosticTransactionSummary summarizes one transaction and its hierarchical spans.
type DiagnosticTransactionSummary struct {
	EventID    string                  `json:"event_id"`
	SpanID     string                  `json:"span_id,omitempty"`
	Name       string                  `json:"name"`
	Op         string                  `json:"op,omitempty"`
	Status     string                  `json:"status,omitempty"`
	DurationMs float64                 `json:"duration_ms"`
	Service    string                  `json:"service,omitempty"`
	ServerID   string                  `json:"server_id,omitempty"`
	SpanCount  int                     `json:"span_count"`
	Spans      []DiagnosticSpanSummary `json:"spans"`
}

// DiagnosticTraceSummary summarizes the correlated trace for an issue's event.
type DiagnosticTraceSummary struct {
	TraceID           string                         `json:"trace_id"`
	RootTransaction   *DiagnosticTransactionSummary  `json:"root_transaction,omitempty"`
	Transactions      []DiagnosticTransactionSummary `json:"transactions"`
	ErrorSpans        []DiagnosticSpanSummary        `json:"error_spans"`
	RelatedEventCount int                            `json:"related_event_count"`
	TraceLogCount     int                            `json:"trace_log_count"`
}

// DiagnosticLogEntry represents a scrubbed correlated log record.
type DiagnosticLogEntry struct {
	Timestamp  time.Time      `json:"timestamp"`
	Level      string         `json:"level"`
	Service    string         `json:"service,omitempty"`
	ServerID   string         `json:"server_id,omitempty"`
	TraceID    string         `json:"trace_id,omitempty"`
	SpanID     string         `json:"span_id,omitempty"`
	Source     string         `json:"source"`
	Body       string         `json:"body"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// DiagnosticFeedbackEntry represents a scrubbed user feedback record linked to an issue event.
type DiagnosticFeedbackEntry struct {
	ID                string    `json:"id"`
	AssociatedEventID string    `json:"associated_event_id,omitempty"`
	Timestamp         time.Time `json:"timestamp"`
	Name              string    `json:"name,omitempty"`
	Message           string    `json:"message"`
	Release           string    `json:"release,omitempty"`
	Environment       string    `json:"environment,omitempty"`
}

// DiagnosticAttachmentEntry describes an event attachment and optional bounded UTF-8 text excerpt.
type DiagnosticAttachmentEntry struct {
	EventID          string `json:"event_id"`
	Filename         string `json:"filename"`
	ContentType      string `json:"content_type,omitempty"`
	AttachmentType   string `json:"attachment_type,omitempty"`
	SizeBytes        int64  `json:"size_bytes"`
	SHA256           string `json:"sha256"`
	TextExcerpt      string `json:"text_excerpt,omitempty"`
	ExcerptTruncated bool   `json:"excerpt_truncated,omitempty"`
}

// DiagnosticReleaseHealth summarizes release session health around the issue's latest release.
type DiagnosticReleaseHealth struct {
	Release          string  `json:"release"`
	Environment      string  `json:"environment,omitempty"`
	WindowHours      int     `json:"window_hours"`
	TotalSessions    int64   `json:"total_sessions"`
	OKSessions       int64   `json:"ok_sessions"`
	ErroredSessions  int64   `json:"errored_sessions"`
	CrashedSessions  int64   `json:"crashed_sessions"`
	AbnormalSessions int64   `json:"abnormal_sessions"`
	CrashFreeRate    float64 `json:"crash_free_rate"`
}

// DiagnosticBundleSummary holds the structured, scrubbed diagnostic data assembled for an issue.
type DiagnosticBundleSummary struct {
	GeneratedAt          time.Time                   `json:"generated_at"`
	ProjectSlug          string                      `json:"project_slug,omitempty"`
	Issue                IssueGroup                  `json:"issue"`
	AdditionalNotes      string                      `json:"additional_notes,omitempty"`
	EventSampleCount     int                         `json:"event_sample_count"`
	HourlyCounts24h      []DiagnosticHourlyBucket    `json:"hourly_counts_24h"`
	AffectedServers      []string                    `json:"affected_servers"`
	AffectedEnvironments []string                    `json:"affected_environments"`
	AffectedReleases     []string                    `json:"affected_releases"`
	PrimaryEvent         *DiagnosticEventSummary     `json:"primary_event,omitempty"`
	RecentEvents         []DiagnosticEventBrief      `json:"recent_events"`
	Trace                *DiagnosticTraceSummary     `json:"trace,omitempty"`
	CorrelatedLogs       []DiagnosticLogEntry        `json:"correlated_logs"`
	Feedback             []DiagnosticFeedbackEntry   `json:"feedback"`
	Attachments          []DiagnosticAttachmentEntry `json:"attachments"`
	ReleaseHealth        *DiagnosticReleaseHealth    `json:"release_health,omitempty"`
	FollowUpCommands     []string                    `json:"follow_up_commands"`
	RedactionsApplied    int                         `json:"redactions_applied"`
}

// GetIssueDiagnosticBundle retrieves an agent-ready diagnostic bundle and rendered Markdown report
// for groupID from GET /v1/issues/{group_id}/diagnostic-bundle.
func (c *Client) GetIssueDiagnosticBundle(
	ctx context.Context,
	groupID string,
	options *DiagnosticBundleOptions,
) (*IssueDiagnosticBundle, error) {
	trimmedGroupID := strings.TrimSpace(groupID)
	if trimmedGroupID == "" {
		return nil, errors.New("observe client: group_id is required")
	}

	params := url.Values{}
	if options != nil {
		if options.EventLimit > 0 {
			params.Set("event_limit", strconv.Itoa(options.EventLimit))
		}
		if options.IncludeLogs != nil {
			params.Set("include_logs", strconv.FormatBool(*options.IncludeLogs))
		}
		if options.IncludeAttachments != nil {
			params.Set("include_attachments", strconv.FormatBool(*options.IncludeAttachments))
		}
		if options.Note != "" {
			params.Set("note", options.Note)
		}
	}

	path := "/v1/issues/" + url.PathEscape(trimmedGroupID) + "/diagnostic-bundle"
	var bundle IssueDiagnosticBundle
	if err := c.getJSON(ctx, path, params, &bundle); err != nil {
		return nil, err
	}
	normalizeDiagnosticBundle(&bundle)
	return &bundle, nil
}

func normalizeDiagnosticBundle(bundle *IssueDiagnosticBundle) {
	if bundle.Sections == nil {
		bundle.Sections = []DiagnosticBundleSection{}
	}
	if bundle.Bundle.HourlyCounts24h == nil {
		bundle.Bundle.HourlyCounts24h = []DiagnosticHourlyBucket{}
	}
	if bundle.Bundle.AffectedServers == nil {
		bundle.Bundle.AffectedServers = []string{}
	}
	if bundle.Bundle.AffectedEnvironments == nil {
		bundle.Bundle.AffectedEnvironments = []string{}
	}
	if bundle.Bundle.AffectedReleases == nil {
		bundle.Bundle.AffectedReleases = []string{}
	}
	if bundle.Bundle.RecentEvents == nil {
		bundle.Bundle.RecentEvents = []DiagnosticEventBrief{}
	}
	if bundle.Bundle.CorrelatedLogs == nil {
		bundle.Bundle.CorrelatedLogs = []DiagnosticLogEntry{}
	}
	if bundle.Bundle.Feedback == nil {
		bundle.Bundle.Feedback = []DiagnosticFeedbackEntry{}
	}
	if bundle.Bundle.Attachments == nil {
		bundle.Bundle.Attachments = []DiagnosticAttachmentEntry{}
	}
	if bundle.Bundle.FollowUpCommands == nil {
		bundle.Bundle.FollowUpCommands = []string{}
	}
	if bundle.Bundle.PrimaryEvent != nil {
		if bundle.Bundle.PrimaryEvent.Exceptions == nil {
			bundle.Bundle.PrimaryEvent.Exceptions = []DiagnosticException{}
		}
		for index := range bundle.Bundle.PrimaryEvent.Exceptions {
			if bundle.Bundle.PrimaryEvent.Exceptions[index].Frames == nil {
				bundle.Bundle.PrimaryEvent.Exceptions[index].Frames = []DiagnosticStackFrame{}
			}
		}
		if bundle.Bundle.PrimaryEvent.Breadcrumbs == nil {
			bundle.Bundle.PrimaryEvent.Breadcrumbs = []DiagnosticBreadcrumb{}
		}
	}
	if bundle.Bundle.Trace != nil {
		if bundle.Bundle.Trace.Transactions == nil {
			bundle.Bundle.Trace.Transactions = []DiagnosticTransactionSummary{}
		}
		if bundle.Bundle.Trace.ErrorSpans == nil {
			bundle.Bundle.Trace.ErrorSpans = []DiagnosticSpanSummary{}
		}
	}
}
