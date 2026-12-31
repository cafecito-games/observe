// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type rawQueryParam[T any] struct {
	Raw string
}

func (rawQueryParam[T]) Schema(registry huma.Registry) *huma.Schema {
	return huma.SchemaFromType(registry, reflect.TypeFor[T]())
}

func (r *rawQueryParam[T]) Receiver() reflect.Value {
	return reflect.ValueOf(r).Elem().Field(0)
}

type rawURLQuery struct {
	values url.Values
}

func (q *rawURLQuery) Resolve(ctx huma.Context) []error {
	requestURL := ctx.URL()
	q.values = (&requestURL).Query()
	return nil
}

type healthResponse struct {
	Status string `json:"status" enum:"ok" doc:"Liveness probe status."`
}

type healthResponseOutput struct {
	Body healthResponse
}

type readyResponse struct {
	Status       string                   `json:"status" enum:"ready" doc:"Readiness probe status."`
	ProjectUsage model.ProjectUsageWarmup `json:"project_usage" doc:"Progress of the background per-project retained storage accounting rebuild. The server is ready to serve queries and ingest while this is reconciling; only per-project storage quota enforcement waits for it, failing closed until the state is ready."`
}

type readyResponseOutput struct {
	Body readyResponse
}

type statsOutput struct {
	Body *model.ServerStats
}

type projectListResponse struct {
	Projects []model.ProjectSummary `json:"projects" doc:"Configured projects."`
}

type projectListOutput struct {
	Body projectListResponse
}

type listMetricNamesInput struct {
	Project string `query:"project" doc:"Project ID or slug to filter by."`
}

type metricNameListResponse struct {
	Metrics []model.MetricNameInfo `json:"metrics" doc:"Ingested metric metadata."`
}

type metricNameListOutput struct {
	Body metricNameListResponse
}

type queryMetricsInput struct {
	rawURLQuery
	Project string                   `query:"project" doc:"Project ID or slug to filter by."`
	Name    string                   `query:"name" required:"true" minLength:"1" doc:"Exact metric name to query (required)."`
	From    rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	To      rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	Step    string                   `query:"step" example:"1m0s" doc:"Bucket aggregation step as a positive Go duration string (e.g. 10s, 1m0s, 5m0s, 1h0m0s) or positive seconds. Minimum effective step is 10s."`
	Agg     []string                 `query:"agg" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Comma-separated aggregation functions to compute (defaults to avg)."`
	Where   []string                 `query:"where,explode" doc:"Repeated key=value series dimension filter."`
	GroupBy []string                 `query:"group_by" doc:"Comma-separated dimension names to group series by."`
	Top     rawQueryParam[int]       `query:"top" minimum:"0" doc:"Limit to the top N series ranked descending by the first requested aggregation. Zero or omitted returns all series."`
}

type queryMetricsOutput struct {
	Body *model.MetricQueryResult
}

type getMetricDistributionInput struct {
	rawURLQuery
	Step    string                   `query:"step" example:"1m" doc:"Optional positive Go duration divisible by 10s. Also returns Unix-aligned time slices on a shared value axis. The inclusive end may start a new slice."`
	Project string                   `query:"project" doc:"Project ID or slug to filter by."`
	Name    string                   `query:"name" required:"true" minLength:"1" doc:"Exact metric name to query (required)."`
	From    rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	To      rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	Where   []string                 `query:"where,explode" doc:"Repeated key=value series dimension filter."`
	GroupBy []string                 `query:"group_by" doc:"Comma-separated or repeated dimension names to group series by."`
	Top     rawQueryParam[int]       `query:"top" minimum:"0" doc:"Limit to the top N series ranked descending by total sample count. Zero or omitted returns all series."`
}

type getMetricDistributionOutput struct {
	Body *model.MetricDistributionResult
}

type queryLogsInput struct {
	rawURLQuery
	Project     string                   `query:"project" doc:"Project ID or slug to filter by."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (ts_ns >= from). Accepts RFC 3339 with up to nanosecond precision (recommended for exact nanosecond boundaries) or Unix epoch seconds. Omitted leaves the lower bound open."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (ts_ns <= to). Accepts RFC 3339 with up to nanosecond precision (recommended for exact nanosecond boundaries) or Unix epoch seconds. Omitted leaves the upper bound open; if from > to, returns an empty page."`
	Q           string                   `query:"q" doc:"FTS5 full-text search query across log bodies and attributes. Evaluated under a 5s per-request scan budget; when the budget is reached before the window is exhausted, returns matches found so far (possibly empty) with has_more=true and next_cursor positioned at the last scanned row."`
	Level       []string                 `query:"level" doc:"Comma-separated log levels to match case-insensitively (e.g. warn,error)."`
	Service     string                   `query:"service" doc:"Filter by service name (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	ServerID    string                   `query:"server_id" doc:"Filter by server identifier (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	Env         string                   `query:"env" doc:"Filter by environment name (supports full-value case-sensitive globs; returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (supports full-value case-sensitive globs; returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	TraceID     string                   `query:"trace_id" doc:"Filter logs correlated with a specific trace ID (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	Attr        []string                 `query:"attr,explode" doc:"Repeated key=value structured attribute filter (splits on first =; supports full-value case-sensitive globs; legacy attr.* parameters return 400)."`
	Not         []string                 `query:"not,explode" doc:"Repeated field=value negated filter for promoted dimensions (service, server_id, environment, release, trace_id) or attr.<key> attributes; supports full-value case-sensitive globs (* and ?, escaped via \\*, \\?, \\\\)."`
	Exists      []string                 `query:"exists,explode" doc:"Repeated field existence filter requiring promoted dimensions (service, server_id, environment, release, trace_id) or attr.<key> attributes to be present and non-empty."`
	Limit       rawQueryParam[int]       `query:"limit" minimum:"0" doc:"Maximum log records per page (<= 0 defaults to 100, capped at 5000)."`
	Cursor      string                   `query:"cursor" doc:"Opaque keyset pagination cursor (next_cursor from a previous response) positioning strictly after (ts_ns DESC, id DESC) so tied nanosecond timestamps and UTC midnight boundaries paginate without skips or duplicates. Clients must pass it verbatim without parsing. Legacy non-negative decimal Unix nanosecond timestamps are also accepted ('0' = first page; positive values filter strictly ts_ns < cursor and may skip rows sharing the boundary nanosecond). Malformed or non-canonical values return 400."`
}

type queryLogsOutput struct {
	Body *model.LogPage
}

type queryLogFacetsInput struct {
	rawURLQuery
	Project     string                   `query:"project" doc:"Project ID or slug to filter by."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (ts_ns >= from; RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to 1 hour before 'to'; returns 400 if from > to."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (ts_ns <= to; RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to now; returns 400 if from > to."`
	Q           string                   `query:"q" doc:"FTS5 full-text search query across log bodies and attributes."`
	Level       []string                 `query:"level" doc:"Comma-separated log levels to match case-insensitively (e.g. warn,error)."`
	Service     string                   `query:"service" doc:"Filter by service name (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	ServerID    string                   `query:"server_id" doc:"Filter by server identifier (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	Env         string                   `query:"env" doc:"Filter by environment name (supports full-value case-sensitive globs; returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (supports full-value case-sensitive globs; returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	TraceID     string                   `query:"trace_id" doc:"Filter logs correlated with a specific trace ID (supports full-value case-sensitive globs with * and ?, escaped via \\*, \\?, \\\\)."`
	Attr        []string                 `query:"attr,explode" doc:"Repeated key=value structured attribute filter (splits on first =; supports full-value case-sensitive globs; legacy attr.* parameters return 400)."`
	Not         []string                 `query:"not,explode" doc:"Repeated field=value negated filter for promoted dimensions (service, server_id, environment, release, trace_id) or attr.<key> attributes; supports full-value case-sensitive globs (* and ?, escaped via \\*, \\?, \\\\)."`
	Exists      []string                 `query:"exists,explode" doc:"Repeated field existence filter requiring promoted dimensions (service, server_id, environment, release, trace_id) or attr.<key> attributes to be present and non-empty."`
	FieldLimit  rawQueryParam[int]       `query:"field_limit" minimum:"0" maximum:"100" doc:"Maximum facet fields to return (0 or omitted defaults to 32; maximum 100)."`
	ValueLimit  rawQueryParam[int]       `query:"value_limit" minimum:"0" maximum:"100" doc:"Maximum values per facet field to return (0 or omitted defaults to 20; maximum 100)."`
}

type queryLogFacetsOutput struct {
	Body *model.LogFacetsResponse
}

type listIssuesInput struct {
	Project string             `query:"project" doc:"Project ID or slug to filter by."`
	Status  model.IssueStatus  `query:"status" enum:"unresolved,resolved,ignored" doc:"Filter by issue lifecycle status."`
	Level   string             `query:"level" doc:"Filter by issue severity level (case-insensitive exact match)."`
	Service string             `query:"service" doc:"Filter by service name."`
	Q       string             `query:"q" doc:"Case-insensitive substring match against title or culprit, or exact group_id."`
	Limit   rawQueryParam[int] `query:"limit" minimum:"0" doc:"Maximum issue groups to return (<= 0 defaults to 100)."`
}

type issueListResponse struct {
	Issues []model.IssueGroup `json:"issues" doc:"Matching issue groups."`
}

type issueListOutput struct {
	Body issueListResponse
}

type getIssueInput struct {
	GroupID string             `path:"group_id" minLength:"1" doc:"Fingerprinted issue group identifier."`
	Limit   rawQueryParam[int] `query:"limit" minimum:"0" doc:"Maximum recent events to include (<= 0 defaults to 20)."`
}

type getIssueOutput struct {
	Body *model.IssueDetail
}

type updateIssueStatusRequest struct {
	Status model.IssueStatus `json:"status" enum:"unresolved,resolved,ignored" doc:"Target issue lifecycle status."`
}

type patchIssueInput struct {
	GroupID string `path:"group_id" minLength:"1" doc:"Fingerprinted issue group identifier."`
	Body    updateIssueStatusRequest
	RawBody []byte
}

func (i *patchIssueInput) Resolve(ctx huma.Context) []error {
	contentType := strings.ToLower(strings.TrimSpace(ctx.Header("Content-Type")))
	if contentType != "" && !strings.Contains(contentType, "json") {
		return nil
	}
	if len(i.RawBody) == 0 || !json.Valid(i.RawBody) {
		return nil
	}
	if !isValidIssueStatus(i.Body.Status) {
		return []error{huma.Error400BadRequest(fmt.Sprintf("invalid issue status %q", i.Body.Status))}
	}
	return nil
}

type patchIssueOutput struct {
	Body *model.IssueGroup
}

type getEventInput struct {
	EventID string `path:"event_id" minLength:"1" doc:"Event identifier."`
}

type getEventOutput struct {
	Body *model.EventRecord
}

type getEventAttachmentInput struct {
	EventID string `path:"event_id" minLength:"1" doc:"Event identifier."`
	Name    string `path:"name" minLength:"1" doc:"Attachment filename as stored on the event."`
}

type queryFeedbackInput struct {
	Project string                   `query:"project" doc:"Project ID or slug to filter by."`
	From    rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	To      rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	Q       string                   `query:"q" doc:"Case-insensitive substring search across message and name."`
	Limit   rawQueryParam[int]       `query:"limit" minimum:"0" doc:"Maximum feedback records to return (<= 0 defaults to 100)."`
}

type feedbackListResponse struct {
	Feedback []model.FeedbackRecord `json:"feedback" doc:"Matching feedback records."`
}

type feedbackListOutput struct {
	Body feedbackListResponse
}

type queryTransactionsInput struct {
	Project  string                   `query:"project" doc:"Project ID or slug to filter by."`
	From     rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	To       rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	Op       string                   `query:"op" doc:"Exact match on transaction operation name."`
	Name     string                   `query:"name" doc:"Case-insensitive substring match on transaction name."`
	Service  string                   `query:"service" doc:"Filter by service name."`
	ServerID string                   `query:"server_id" doc:"Filter by server identifier."`
	MinMs    rawQueryParam[float64]   `query:"min_ms" minimum:"0" doc:"Minimum transaction duration in milliseconds (>= 0)."`
	Limit    rawQueryParam[int]       `query:"limit" minimum:"0" doc:"Maximum transaction records to return (<= 0 defaults to 100)."`
}

type transactionListResponse struct {
	Transactions []model.TransactionRecord `json:"transactions" doc:"Matching performance transactions."`
}

type transactionListOutput struct {
	Body transactionListResponse
}

type queryTracesInput struct {
	rawURLQuery
	Project      string                   `query:"project" doc:"Project ID or slug to filter by."`
	From         rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to 1 hour before 'to'. A trace enters the candidate set when at least one retained transaction ends inside [from, to]."`
	To           rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to now."`
	Q            string                   `query:"q" doc:"Case-insensitive substring match against transaction names in the trace. Use GET /v1/traces/{trace_id} for direct trace ID lookup."`
	Service      []string                 `query:"service,explode" doc:"Repeated service filter (ORed across values; matches if any transaction or child span in the trace belongs to a listed service). Empty values return 400."`
	Env          string                   `query:"env" doc:"Exact environment filter (returns 400 if both env and environment are supplied with different values)."`
	Environment  string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release      string                   `query:"release" doc:"Exact release version filter."`
	Op           []string                 `query:"op,explode" doc:"Repeated operation filter (ORed across values; matches if any transaction in the trace has a listed operation). Empty values return 400."`
	ServerID     string                   `query:"server_id" doc:"Exact server identifier filter."`
	ErrorsOnly   rawQueryParam[bool]      `query:"errors_only" doc:"When true, returns only traces where any retained transaction or child span has a non-empty, non-ok, non-unknown, non-unset status."`
	MinMs        rawQueryParam[float64]   `query:"min_ms" minimum:"0" doc:"Minimum whole-trace duration in milliseconds (>= 0; must not exceed max_ms)."`
	MaxMs        rawQueryParam[float64]   `query:"max_ms" minimum:"0" doc:"Maximum whole-trace duration in milliseconds (>= 0; must be >= min_ms)."`
	Tag          []string                 `query:"tag,explode" doc:"Repeated key=value transaction tag filter (ANDed across distinct keys; empty keys/values or duplicate conflicting keys return 400)."`
	Limit        rawQueryParam[int]       `query:"limit" minimum:"0" maximum:"200" doc:"Maximum trace summaries per page (0 or omitted defaults to 50; maximum 200)."`
	Cursor       string                   `query:"cursor" doc:"Opaque keyset pagination cursor (next_cursor from a previous response). Clients must pass it verbatim without parsing. Opted-in allow_partial=true pagination uses version 2 cursors pinned to the resolved window, coverage floor, project, and normalized filters."`
	AllowPartial rawQueryParam[bool]      `query:"allow_partial" doc:"Optional boolean ('true' or 'false'). Absent or 'false' preserves strict mode (omits coverage and fails closed when the distinct trace candidate cap is exceeded). 'true' returns a coverage object on both complete and partial 200 responses, covering the largest provable recent sub-interval when the candidate cap is hit; unsearched history strictly before coverage.effective_from may still contain matches. Narrow the time window or select a project to search further back."`
}

type queryTracesOutput struct {
	Body *model.TracePage
}

type queryServiceGraphInput struct {
	rawURLQuery
	Project string                   `query:"project" required:"true" minLength:"1" doc:"Configured project ID or slug."`
	From    rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive child start time (RFC 3339 or Unix seconds), default one hour before to."`
	To      rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive upper bound on child start time, strictly after from. Defaults to now."`
	Limit   rawQueryParam[int]       `query:"limit" minimum:"0" maximum:"200" doc:"Maximum directed edges. Zero or omitted defaults to 50."`
}

type queryServiceGraphOutput struct {
	Body *model.ServiceGraph
}

type queryTraceFacetsInput struct {
	rawURLQuery
	Project      string                   `query:"project" doc:"Project ID or slug to filter by."`
	From         rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to 1 hour before 'to'."`
	To           rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Defaults to now."`
	Q            string                   `query:"q" doc:"Case-insensitive substring match against transaction names in the trace."`
	Service      []string                 `query:"service,explode" doc:"Repeated service filter (ORed across values; matches if any transaction or child span in the trace belongs to a listed service). Empty values return 400."`
	Env          string                   `query:"env" doc:"Exact environment filter (returns 400 if both env and environment are supplied with different values)."`
	Environment  string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release      string                   `query:"release" doc:"Exact release version filter."`
	Op           []string                 `query:"op,explode" doc:"Repeated operation filter (ORed across values; matches if any transaction in the trace has a listed operation). Empty values return 400."`
	ServerID     string                   `query:"server_id" doc:"Exact server identifier filter."`
	ErrorsOnly   rawQueryParam[bool]      `query:"errors_only" doc:"When true, narrows facets to traces where any retained transaction or child span has an error status."`
	MinMs        rawQueryParam[float64]   `query:"min_ms" minimum:"0" doc:"Minimum whole-trace duration in milliseconds (>= 0; must not exceed max_ms)."`
	MaxMs        rawQueryParam[float64]   `query:"max_ms" minimum:"0" doc:"Maximum whole-trace duration in milliseconds (>= 0; must be >= min_ms)."`
	Tag          []string                 `query:"tag,explode" doc:"Repeated key=value transaction tag filter (ANDed across distinct keys; empty keys/values or duplicate conflicting keys return 400)."`
	FieldLimit   rawQueryParam[int]       `query:"field_limit" minimum:"0" maximum:"100" doc:"Maximum facet fields to return (0 or omitted defaults to 32; maximum 100)."`
	ValueLimit   rawQueryParam[int]       `query:"value_limit" minimum:"0" maximum:"100" doc:"Maximum values per facet field to return (0 or omitted defaults to 20; maximum 100)."`
	AllowPartial rawQueryParam[bool]      `query:"allow_partial" doc:"Optional boolean ('true' or 'false'). Absent or 'false' preserves strict mode (omits coverage and fails closed when the distinct trace candidate cap is exceeded). 'true' returns a coverage object on both complete and partial 200 responses, counting matching traces inside the largest provable recent sub-interval; unsearched history strictly before coverage.effective_from may still contain matches. Narrow the time window or select a project to search further back."`
}

type queryTraceFacetsOutput struct {
	Body *model.TraceFacetsResponse
}

type getTraceInput struct {
	TraceID  string                   `path:"trace_id" minLength:"1" doc:"Hexadecimal trace identifier."`
	From     rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Optional inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds) to scope partition scanning. Omitted scans from the oldest retained partition."`
	To       rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Optional inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds) to scope partition scanning. Omitted scans through the newest retained partition."`
	LogLimit rawQueryParam[int]       `query:"log_limit" minimum:"0" maximum:"5000" doc:"Maximum correlated log records to return (omitted defaults to 500, capped at 5000; 0 omits correlated log queries)."`
}

type getTraceOutput struct {
	Body *model.TraceBundle
}

type querySessionsInput struct {
	Project     string                   `query:"project" doc:"Project ID or slug to filter by."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds)."`
	Release     string                   `query:"release" doc:"Filter by release version string."`
	Env         string                   `query:"env" doc:"Filter by environment name (takes precedence if environment is also supplied)."`
	Environment string                   `query:"environment" doc:"Alias for env used when env is omitted."`
}

type sessionListResponse struct {
	Sessions []model.SessionRollup `json:"sessions" doc:"Hourly release-health session rollups."`
}

type sessionListOutput struct {
	Body sessionListResponse
}

type getAlertsInput struct {
	Limit rawQueryParam[int] `query:"limit" minimum:"0" doc:"Maximum transition history entries to return (<= 0 defaults to 50)."`
}

type getAlertsOutput struct {
	Body *model.AlertsSnapshot
}

func (s *Server) registerQueryHumaOperations(api huma.API) {
	queryAuth := huma.Middlewares{s.humaQueryOrDeviceAuth(api, model.DeviceGrantQuery)}
	issueStatusAuth := huma.Middlewares{s.humaQueryOrDeviceAuth(api, model.DeviceGrantIssueStatus)}

	huma.Register(api, huma.Operation{
		OperationID: "getHealthz",
		Method:      http.MethodGet,
		Path:        "/v1/healthz",
		Summary:     "Liveness probe",
		Description: "Returns `{\"status\":\"ok\"}` when the HTTP server is responding. Exempt from Bearer authentication.",
		Tags:        []string{"Health"},
		Security:    []map[string][]string{},
	}, s.humaHealthz)

	huma.Register(api, huma.Operation{
		OperationID: "getReadyz",
		Method:      http.MethodGet,
		Path:        "/v1/readyz",
		Summary:     "Readiness probe",
		Description: "Verifies that the server is started, not shutting down, and able to query storage. Exempt from Bearer authentication.",
		Tags:        []string{"Health"},
		Security:    []map[string][]string{},
		Errors:      []int{http.StatusServiceUnavailable},
	}, s.humaReadyz)

	huma.Register(api, huma.Operation{
		OperationID: "getStats",
		Method:      http.MethodGet,
		Path:        "/v1/stats",
		Summary:     "Get server statistics",
		Description: "Returns Observe ingestion counters, queue depth, active series count, disk usage, and daily partition status.",
		Tags:        []string{"System"},
		Middlewares: queryAuth,
		Errors:      []int{http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaStats)

	huma.Register(api, huma.Operation{
		OperationID: "listProjects",
		Method:      http.MethodGet,
		Path:        "/v1/projects",
		Summary:     "List configured projects",
		Description: "Returns all projects configured on this Observe server.",
		Tags:        []string{"System"},
		Middlewares: queryAuth,
		Errors:      []int{http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaListProjects)

	huma.Register(api, huma.Operation{
		OperationID: "listMetricNames",
		Method:      http.MethodGet,
		Path:        "/v1/metrics/names",
		Summary:     "List metric names",
		Description: "Lists distinct ingested metric names, metric types, units, series counts, and known attribute values.",
		Tags:        []string{"Metrics"},
		Middlewares: queryAuth,
		Errors:      []int{http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaListMetricNames)

	huma.Register(api, huma.Operation{
		OperationID:        "queryMetrics",
		Method:             http.MethodGet,
		Path:               "/v1/metrics/query",
		Summary:            "Query metric time series",
		Description:        "Executes a cross-partition time-series metric query, merging 10s/1m buckets and DDSketches across the requested step, agg functions, where filters, and group_by dimensions.",
		Tags:               []string{"Metrics"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryMetrics)

	huma.Register(api, huma.Operation{
		OperationID:        "getMetricDistribution",
		Method:             http.MethodGet,
		Path:               "/v1/metrics/distribution",
		Summary:            "Get metric distribution",
		Description:        "Merges persisted DDSketch blobs across the requested inclusive time window per label group and returns approximate p25, p50 and p75 quartiles alongside adaptive histogram bins. Empty distributions return series: [].",
		Tags:               []string{"Metrics"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaGetMetricDistribution)

	s.registerBatchMetricsHumaOperations(api, queryAuth)

	huma.Register(api, huma.Operation{
		OperationID:        "queryLogs",
		Method:             http.MethodGet,
		Path:               "/v1/logs",
		Summary:            "Search structured logs",
		Description:        "Searches persisted structured logs across retained UTC daily SQLite partitions (newest-first) using FTS5 full-text search, level/dimension filters, wildcard-aware canonical predicates (attr, not, exists), inclusive [from, to] nanosecond bounds, and deterministic (ts_ns DESC, id DESC) ordering with composite opaque keyset pagination (next_cursor, has_more). When q is set, the search runs under a 5s per-request scan budget and may return a partial (possibly empty) page with has_more=true and next_cursor positioned at the last scanned row; clients must keep following next_cursor while has_more is true. Persisted log IDs are partition-local per UTC day, so unique log identity across days is (utc_partition_day, id).",
		Tags:               []string{"Logs"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryLogs)

	huma.Register(api, huma.Operation{
		OperationID:        "queryLogFacets",
		Method:             http.MethodGet,
		Path:               "/v1/logs/facets",
		Summary:            "Discover contextual log facets",
		Description:        "Returns bounded, deterministically ordered promoted fields (service, environment, server_id, release) and discovered structured attributes with concrete value counts for logs matching the active time window and predicates.",
		Tags:               []string{"Logs"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryLogFacets)

	huma.Register(api, huma.Operation{
		OperationID:        "listIssues",
		Method:             http.MethodGet,
		Path:               "/v1/issues",
		Summary:            "List fingerprinted issues",
		Description:        "Returns fingerprinted error issue groups ordered by last_seen descending.",
		Tags:               []string{"Issues"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaListIssues)

	huma.Register(api, huma.Operation{
		OperationID:        "getIssue",
		Method:             http.MethodGet,
		Path:               "/v1/issues/{group_id}",
		Summary:            "Get issue details",
		Description:        "Returns an issue group and its most recent error events across partitions.",
		Tags:               []string{"Issues"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, s.humaGetIssue)

	huma.Register(api, huma.Operation{
		OperationID:        "patchIssue",
		Method:             http.MethodPatch,
		Path:               "/v1/issues/{group_id}",
		Summary:            "Update issue status",
		Description:        "Transitions an issue group's status to unresolved, resolved, or ignored.",
		Tags:               []string{"Issues"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		Middlewares:        issueStatusAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusRequestEntityTooLarge,
		},
	}, s.humaPatchIssue)

	s.registerDiagnosticHumaOperations(api, queryAuth)
	s.registerIssueGitHubFilingHumaOperations(api)

	huma.Register(api, huma.Operation{
		OperationID:        "getEvent",
		Method:             http.MethodGet,
		Path:               "/v1/events/{event_id}",
		Summary:            "Get event by ID",
		Description:        "Retrieves a full decompressed error/message event record and its attachment metadata.",
		Tags:               []string{"Events"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, s.humaGetEvent)

	huma.Register(api, huma.Operation{
		OperationID:        "getEventAttachment",
		Method:             http.MethodGet,
		Path:               "/v1/events/{event_id}/attachments/{name}",
		Summary:            "Download event attachment",
		Description:        "Streams the raw bytes of a stored event attachment with checksum and disposition metadata headers.",
		Tags:               []string{"Events"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Raw attachment payload bytes with its stored Content-Type (defaults to application/octet-stream).",
				Headers: map[string]*huma.Param{
					"Content-Disposition": {
						Description: "Attachment filename disposition (`attachment; filename=\"<filename>\"`).",
						Schema:      &huma.Schema{Type: huma.TypeString},
					},
					"X-Observe-SHA256": {
						Description: "Lowercase hex SHA-256 digest of the attachment payload.",
						Schema:      &huma.Schema{Type: huma.TypeString},
					},
					"X-Attachment-SHA256": {
						Description: "Lowercase hex SHA-256 digest of the attachment payload (legacy alias header).",
						Schema:      &huma.Schema{Type: huma.TypeString},
					},
					"X-Attachment-Type": {
						Description: "Sentry attachment type (e.g. event.attachment, event.minidump).",
						Schema:      &huma.Schema{Type: huma.TypeString},
					},
				},
				Content: map[string]*huma.MediaType{
					"*/*": {
						Schema: &huma.Schema{
							Type:   huma.TypeString,
							Format: "binary",
						},
					},
				},
			},
		},
	}, s.humaGetAttachment)

	huma.Register(api, huma.Operation{
		OperationID:        "queryFeedback",
		Method:             http.MethodGet,
		Path:               "/v1/feedback",
		Summary:            "Query player feedback",
		Description:        "Returns Sentry v2 feedback and legacy user_report records across partitions.",
		Tags:               []string{"Feedback"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryFeedback)

	huma.Register(api, huma.Operation{
		OperationID:        "queryTransactions",
		Method:             http.MethodGet,
		Path:               "/v1/transactions",
		Summary:            "Query performance transactions",
		Description:        "Searches individual performance transaction events across partitions ordered by timestamp descending. For one aggregated summary per distributed trace with cursor pagination and full trace filters, use GET /v1/traces.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryTransactions)

	huma.Register(api, huma.Operation{
		OperationID:        "queryTraces",
		Method:             http.MethodGet,
		Path:               "/v1/traces",
		Summary:            "Query aggregated trace summaries",
		Description:        "Returns one deterministic summary per distributed trace_id across daily partitions, ordered by newest trace activity descending with opaque keyset pagination (next_cursor, has_more). Unlike GET /v1/transactions, which lists individual transaction events, GET /v1/traces groups all retained transactions for each matching trace_id across partitions, computes whole-trace duration (max(end) - min(start)), span/transaction/error counts, and sorted services. Repeated service and op filters are ORed within each field and match if any transaction (or child span for service) in the trace matches; different filter fields and repeated tag=key=value transaction tag clauses are ANDed. Recent unfiltered queries with no eligible transaction ending after 'to' stream exact pages incrementally without materializing the entire requested window, so both strict and allow_partial=true modes return complete coverage (partial=false, effective_from=requested_from, effective_to=requested_to) with coverage.candidates_examined reporting actual per-page distinct candidates evaluated. Strict mode (default or allow_partial=false) omits coverage and fails closed when candidate evaluation exceeds the configured materialized trace limit. Passing allow_partial=true returns a coverage object on both complete and partial 200 responses; when partial is true (reason=materialized_trace_limit), unsearched history strictly before coverage.effective_from may still contain matching traces — narrow the time window or select a project to search further back. Opted-in pagination pins resolved bounds, coverage floor, project, and normalized filters in a version 2 cursor and fails closed on changed parameters or if the pinned interval can no longer advance within the candidate limit.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryTraces)

	huma.Register(api, huma.Operation{
		OperationID:        "queryServiceGraph",
		Method:             http.MethodGet,
		Path:               "/v1/traces/service-graph",
		Summary:            "Aggregate directed service dependencies",
		Description:        "Groups retained direct parent and child span pairs by service in one project. Reports observed calls, rates, outcomes, p95 child duration, representative traces and coverage. Unknown outcomes do not enter the error fraction. Inspect truncated and coverage before interpreting sparse results.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryServiceGraph)

	huma.Register(api, huma.Operation{
		OperationID:        "queryTraceFacets",
		Method:             http.MethodGet,
		Path:               "/v1/traces/facets",
		Summary:            "Discover contextual trace facets",
		Description:        "Returns bounded, deterministically ordered promoted trace fields (service, environment, operation, release, server_id, outcome) and discovered transaction tags (trace_id is never discoverable) with contextual per-trace value counts and explicit truncation flags for traces matching the active filters and time window. Each matching trace contributes at most once per facet value. Strict mode (default or allow_partial=false) fails closed when candidate discovery exceeds the configured materialized trace limit and omits coverage. Passing allow_partial=true returns a coverage object on both complete and partial 200 responses, counting matching traces within [coverage.effective_from, coverage.effective_to] while preserving fields_truncated and values_truncated independently. When coverage.partial is true (reason=materialized_trace_limit), unsearched history strictly before coverage.effective_from may still contain matching traces — narrow the time window or select a project to search further back.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQueryTraceFacets)

	huma.Register(api, huma.Operation{
		OperationID:        "getTrace",
		Method:             http.MethodGet,
		Path:               "/v1/traces/{trace_id}",
		Summary:            "Get correlated trace bundle",
		Description:        "Correlates transactions, persisted structured logs, and error events sharing trace_id across retained UTC daily partitions, ordered chronologically (ascending timestamp). Optional from/to query parameters scope partition scanning to overlapping UTC days; optional log_limit bounds correlated logs (default 500, max 5000, 0 omits logs) and sets logs_truncated when truncated. Returned logs carry their partition-local SQLite id, so cross-day log identity is (utc_partition_day, id). Returns 404 when no scanned partition holds any transaction, log, or event for trace_id.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, s.humaGetTrace)

	huma.Register(api, huma.Operation{
		OperationID:        "querySessions",
		Method:             http.MethodGet,
		Path:               "/v1/sessions",
		Summary:            "Query release-health sessions",
		Description:        "Returns hourly aggregated release-health session rollups and crash-free rates across partitions.",
		Tags:               []string{"Sessions"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaQuerySessions)

	huma.Register(api, huma.Operation{
		OperationID:        "getAlerts",
		Method:             http.MethodGet,
		Path:               "/v1/alerts",
		Summary:            "Get alert states and history",
		Description:        "Returns live alert rule evaluation states and recent state transition history from meta.db.",
		Tags:               []string{"Alerts"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaGetAlerts)

	s.registerAlertHumaOperations(api)
	s.registerDashboardHumaOperations(api)
	s.registerDeviceHumaOperations(api)
	s.registerGitHubHumaOperations(api)
	s.registerDebugFileHumaOperations(api)
	s.registerResymbolicateHumaOperations(api)
	s.registerTelemetryDeleteHumaOperations(api)
	s.registerQuarantineHumaOperations(api, queryAuth)
}

func (s *Server) humaHealthz(_ context.Context, _ *struct{}) (*healthResponseOutput, error) {
	return &healthResponseOutput{
		Body: healthResponse{Status: "ok"},
	}, nil
}

func (s *Server) humaReadyz(ctx context.Context, _ *struct{}) (*readyResponseOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error503ServiceUnavailable("not ready")
	}
	s.mu.Lock()
	ready := s.started && !s.stopped
	s.mu.Unlock()
	if !ready {
		return nil, huma.Error503ServiceUnavailable("not ready")
	}
	if _, err := s.store.Stats(ctx); err != nil {
		return nil, huma.Error503ServiceUnavailable("not ready")
	}
	return &readyResponseOutput{
		Body: readyResponse{
			Status:       "ready",
			ProjectUsage: s.store.ProjectUsageWarmup(),
		},
	}, nil
}

func (s *Server) humaStats(ctx context.Context, _ *struct{}) (*statsOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	stats, err := s.store.Stats(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	s.mu.Lock()
	startedAt := s.startedAt
	s.mu.Unlock()
	if !startedAt.IsZero() {
		stats.UptimeSeconds = int64(time.Since(startedAt).Seconds())
	}
	stats.QueueDepth += s.queueDepth()
	stats.DroppedOnBackpress += s.droppedOnBackpressure.Load()
	stats.IngestInflightBytes = s.budget.inflightBytes()
	stats.IngestRejections = s.ingestTelemetry.rejectionCounts()
	stats.IngestProjectRejections = s.ingestTelemetry.projectRejectionCounts()
	stats.IngestSaturation = s.ingestSaturationStats(stats.IngestInflightBytes, stats.IngestQueuedBytes)
	if stats.Partitions == nil {
		stats.Partitions = []model.PartitionInfo{}
	}

	return &statsOutput{Body: stats}, nil
}

func (s *Server) humaListProjects(ctx context.Context, _ *struct{}) (*projectListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if projects == nil {
		projects = []model.ProjectSummary{}
	}
	return &projectListOutput{
		Body: projectListResponse{Projects: projects},
	}, nil
}

func (s *Server) humaListMetricNames(ctx context.Context, input *listMetricNamesInput) (*metricNameListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	project := strings.TrimSpace(input.Project)
	names, err := s.store.ListMetricNames(ctx, project)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if names == nil {
		names = []model.MetricNameInfo{}
	}
	return &metricNameListOutput{
		Body: metricNameListResponse{Metrics: names},
	}, nil
}

func (s *Server) humaQueryMetrics(ctx context.Context, input *queryMetricsInput) (*queryMetricsOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	rawAggregations := input.Agg
	rawGroupBy := input.GroupBy
	rawWhere := input.Where
	if input.values != nil {
		rawAggregations = input.values["agg"]
		rawGroupBy = input.values["group_by"]
		rawWhere = input.values["where"]
	}

	query := model.MetricQuery{
		Project:      strings.TrimSpace(input.Project),
		Name:         strings.TrimSpace(input.Name),
		Aggregations: parseCSVParams(rawAggregations),
		GroupBy:      parseCSVParams(rawGroupBy),
	}
	if query.Name == "" {
		return nil, huma.Error400BadRequest("query parameter 'name' is required")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	query.From = fromTime
	query.To = toTime

	if rawStep := strings.TrimSpace(input.Step); rawStep != "" {
		step, stepErr := parseQueryDuration(rawStep)
		if stepErr != nil {
			return nil, huma.Error400BadRequest(fmt.Sprintf("invalid 'step': %v", stepErr))
		}
		query.Step = step
	}

	whereMap, whereErr := parseKeyValueFilters(rawWhere, "where")
	if whereErr != nil {
		return nil, huma.Error400BadRequest(whereErr.Error())
	}
	query.Where = whereMap

	top, topErr := parseOptionalNonNegativeInt(input.Top.Raw, "top")
	if topErr != nil {
		return nil, huma.Error400BadRequest(topErr.Error())
	}
	query.Top = top

	result, err := s.store.QueryMetrics(ctx, query)
	if err != nil {
		// A query refused for exceeding its work budget or asking for an
		// unavailable resolution is a client error: the message says which
		// knob or minimum workable step to use.
		if errors.Is(err, storage.ErrQueryBudgetExceeded) || errors.Is(err, storage.ErrResolutionUnavailable) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if result.Series == nil {
		result.Series = []model.MetricSeriesResult{}
	}
	return &queryMetricsOutput{Body: result}, nil
}

func (s *Server) humaGetMetricDistribution(
	ctx context.Context,
	input *getMetricDistributionInput,
) (*getMetricDistributionOutput, error) {
	if s == nil || (s.store == nil && s.queryMetricDistributionFunc == nil) {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	rawGroupBy := input.GroupBy
	rawWhere := input.Where
	if input.values != nil {
		rawGroupBy = input.values["group_by"]
		rawWhere = input.values["where"]
	}

	metricName := strings.TrimSpace(input.Name)
	if metricName == "" {
		return nil, huma.Error400BadRequest("query parameter 'name' is required")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if !fromTime.IsZero() && !toTime.IsZero() && toTime.Before(fromTime) {
		return nil, huma.Error400BadRequest(fmt.Sprintf(
			"invalid query window: 'from' (%s) must not be after 'to' (%s)",
			fromTime.Format(time.RFC3339Nano),
			toTime.Format(time.RFC3339Nano),
		))
	}

	whereMap, whereErr := parseKeyValueFilters(rawWhere, "where")
	if whereErr != nil {
		return nil, huma.Error400BadRequest(whereErr.Error())
	}

	groupBy, groupByErr := parseDistributionGroupBy(rawGroupBy)
	if groupByErr != nil {
		return nil, huma.Error400BadRequest(groupByErr.Error())
	}

	top, topErr := parseOptionalNonNegativeInt(input.Top.Raw, "top")
	if topErr != nil {
		return nil, huma.Error400BadRequest(topErr.Error())
	}

	var step time.Duration
	if input.Step != "" || input.values.Has("step") {
		for _, key := range []string{"project", "from", "to", "name", "top"} {
			if values := input.values[key]; len(values) > 1 || (len(values) == 1 && strings.TrimSpace(values[0]) == "") {
				return nil, huma.Error400BadRequest(fmt.Sprintf("expected a single non-empty '%s' parameter", key))
			}
		}
		step, err = time.ParseDuration(input.Step)
		if err != nil || step <= 0 || step%(10*time.Second) != 0 || len(input.values["step"]) > 1 {
			return nil, huma.Error400BadRequest("step must be a positive duration divisible by 10s")
		}
	}
	query := model.MetricDistributionQuery{
		Step:    step,
		Project: strings.TrimSpace(input.Project),
		Name:    metricName,
		From:    fromTime,
		To:      toTime,
		Where:   whereMap,
		GroupBy: groupBy,
		Top:     top,
	}

	queryFn := s.queryMetricDistributionFunc
	if queryFn == nil {
		queryFn = s.store.QueryMetricDistribution
	}
	result, err := queryFn(ctx, query)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) || errors.Is(err, storage.ErrQueryBudgetExceeded) || errors.Is(err, storage.ErrResolutionUnavailable) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if err := validateMetricDistributionResult(result); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if result.Series == nil {
		result.Series = []model.MetricDistributionSeries{}
	}
	return &getMetricDistributionOutput{Body: result}, nil
}

func parseDistributionGroupBy(rawValues []string) ([]string, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}
	dimensions := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		for part := range strings.SplitSeq(raw, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				return nil, errors.New("invalid 'group_by': dimension must not be empty")
			}
			dimensions = append(dimensions, trimmed)
		}
	}
	return dimensions, nil
}

func validateMetricDistributionResult(result *model.MetricDistributionResult) error {
	if result == nil {
		return errors.New("metric distribution result is nil")
	}
	for seriesIndex := range result.Series {
		series := &result.Series[seriesIndex]
		if !isFiniteFloat(series.Min) || !isFiniteFloat(series.Max) || !isFiniteFloat(series.RelativeAccuracy) {
			return fmt.Errorf("metric distribution series %d contains non-finite summary values", seriesIndex)
		}
		if series.Min > series.Max {
			return fmt.Errorf("metric distribution series %d has inverted observed bounds [%v, %v]", seriesIndex, series.Min, series.Max)
		}
		if series.Count <= 0 || len(series.Buckets) == 0 {
			return fmt.Errorf("metric distribution series %d has invalid count %d or empty buckets", seriesIndex, series.Count)
		}
		if series.P25 == nil || series.P50 == nil || series.P75 == nil ||
			!(series.Min <= *series.P25 && *series.P25 <= *series.P50 && *series.P50 <= *series.P75 && *series.P75 <= series.Max) {
			return fmt.Errorf("metric distribution series %d has missing, unordered or out-of-range quartiles", seriesIndex)
		}
		var bucketCountSum int64
		for bucketIndex, bucket := range series.Buckets {
			if !isFiniteFloat(bucket.Lower) || !isFiniteFloat(bucket.Upper) {
				return fmt.Errorf("metric distribution series %d bucket %d contains non-finite bounds", seriesIndex, bucketIndex)
			}
			if bucket.Lower > bucket.Upper {
				return fmt.Errorf("metric distribution series %d bucket %d has inverted bounds [%v, %v]", seriesIndex, bucketIndex, bucket.Lower, bucket.Upper)
			}
			if bucket.Lower < series.Min || bucket.Upper > series.Max {
				return fmt.Errorf("metric distribution series %d bucket %d bounds [%v, %v] exceed observed [%v, %v]", seriesIndex, bucketIndex, bucket.Lower, bucket.Upper, series.Min, series.Max)
			}
			if bucketIndex > 0 && series.Buckets[bucketIndex-1].Upper > bucket.Lower {
				return fmt.Errorf("metric distribution series %d bucket %d overlaps previous bucket", seriesIndex, bucketIndex)
			}
			if bucket.Count <= 0 {
				return fmt.Errorf("metric distribution series %d bucket %d has non-positive count %d", seriesIndex, bucketIndex, bucket.Count)
			}
			if bucket.Count > math.MaxInt64-bucketCountSum {
				return fmt.Errorf("metric distribution series %d bucket count sum overflow", seriesIndex)
			}
			bucketCountSum += bucket.Count
		}
		if bucketCountSum != series.Count {
			return fmt.Errorf("metric distribution series %d bucket count sum %d differs from series count %d", seriesIndex, bucketCountSum, series.Count)
		}
	}
	return nil
}

func isFiniteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

const defaultLogSearchBudget = 5 * time.Second

func (s *Server) humaQueryLogs(ctx context.Context, input *queryLogsInput) (*queryLogsOutput, error) {
	if s == nil || (s.store == nil && s.queryLogsFunc == nil) {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	query, _, err := parseLogQuery(input.values)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if strings.TrimSpace(query.Search) != "" {
		query.SearchBudget = defaultLogSearchBudget
	}

	queryFn := s.queryLogsFunc
	if queryFn == nil {
		queryFn = s.store.QueryLogs
	}
	page, err := queryFn(ctx, query)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) || errors.Is(err, logpredicate.ErrInvalidPredicate) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if page.Logs == nil {
		page.Logs = []model.LogRecord{}
	}
	return &queryLogsOutput{Body: page}, nil
}

func (s *Server) humaQueryLogFacets(ctx context.Context, input *queryLogFacetsInput) (*queryLogFacetsOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	query, err := parseLogFacetQuery(input.values)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.QueryLogFacets(ctx, query)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) ||
			errors.Is(err, logpredicate.ErrInvalidPredicate) ||
			errors.Is(err, storage.ErrQueryBudgetExceeded) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if result.Fields == nil {
		result.Fields = []model.LogFacetField{}
	}
	return &queryLogFacetsOutput{Body: result}, nil
}

func (s *Server) humaListIssues(ctx context.Context, input *listIssuesInput) (*issueListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	limit, err := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	query := model.IssueQuery{
		Project: strings.TrimSpace(input.Project),
		Status:  model.IssueStatus(strings.TrimSpace(string(input.Status))),
		Level:   strings.TrimSpace(input.Level),
		Service: strings.TrimSpace(input.Service),
		Search:  strings.TrimSpace(input.Q),
		Limit:   limit,
	}

	issues, err := s.store.ListIssues(ctx, query)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if issues == nil {
		issues = []model.IssueGroup{}
	}
	return &issueListOutput{
		Body: issueListResponse{Issues: issues},
	}, nil
}

func (s *Server) humaGetIssue(ctx context.Context, input *getIssueInput) (*getIssueOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	groupID := strings.TrimSpace(input.GroupID)
	if groupID == "" {
		return nil, huma.Error400BadRequest("group_id is required")
	}

	eventLimit, err := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	detail, err := s.store.GetIssue(ctx, groupID, eventLimit)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if detail.Events == nil {
		detail.Events = []model.EventRecord{}
	}
	return &getIssueOutput{Body: detail}, nil
}

func (s *Server) humaPatchIssue(ctx context.Context, input *patchIssueInput) (*patchIssueOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	groupID := strings.TrimSpace(input.GroupID)
	if groupID == "" {
		return nil, huma.Error400BadRequest("group_id is required")
	}
	if !isValidIssueStatus(input.Body.Status) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid issue status %q", input.Body.Status))
	}

	updatedIssue, err := s.store.UpdateIssueStatus(ctx, groupID, input.Body.Status)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &patchIssueOutput{Body: updatedIssue}, nil
}

func (s *Server) humaGetEvent(ctx context.Context, input *getEventInput) (*getEventOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	eventID := strings.TrimSpace(input.EventID)
	if eventID == "" {
		return nil, huma.Error400BadRequest("event_id is required")
	}

	event, err := s.store.GetEvent(ctx, eventID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("event not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &getEventOutput{Body: event}, nil
}

func (s *Server) humaGetAttachment(ctx context.Context, input *getEventAttachmentInput) (*huma.StreamResponse, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	eventID := strings.TrimSpace(input.EventID)
	attachmentName := strings.TrimSpace(input.Name)
	if eventID == "" || attachmentName == "" {
		return nil, huma.Error400BadRequest("event_id and attachment name are required")
	}

	attachmentMeta, attachmentData, err := s.store.GetAttachment(ctx, eventID, attachmentName)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("attachment not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}

	contentType := strings.TrimSpace(attachmentMeta.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return &huma.StreamResponse{
		Body: func(responseContext huma.Context) {
			responseContext.SetHeader("Content-Type", contentType)
			responseContext.SetHeader("Content-Length", strconv.Itoa(len(attachmentData)))
			responseContext.SetHeader("Content-Disposition", fmt.Sprintf("attachment; filename=%q", attachmentMeta.Filename))
			if attachmentMeta.SHA256 != "" {
				responseContext.SetHeader("X-Observe-SHA256", attachmentMeta.SHA256)
				responseContext.SetHeader("X-Attachment-SHA256", attachmentMeta.SHA256)
			}
			if attachmentMeta.AttachmentType != "" {
				responseContext.SetHeader("X-Attachment-Type", attachmentMeta.AttachmentType)
			}
			responseContext.SetStatus(http.StatusOK)
			_, _ = responseContext.BodyWriter().Write(attachmentData)
		},
	}, nil
}

func (s *Server) humaQueryFeedback(ctx context.Context, input *queryFeedbackInput) (*feedbackListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	limit, limitErr := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if limitErr != nil {
		return nil, huma.Error400BadRequest(limitErr.Error())
	}

	query := model.FeedbackQuery{
		Project: strings.TrimSpace(input.Project),
		From:    fromTime,
		To:      toTime,
		Search:  strings.TrimSpace(input.Q),
		Limit:   limit,
	}

	records, err := s.store.QueryFeedback(ctx, query)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if records == nil {
		records = []model.FeedbackRecord{}
	}
	return &feedbackListOutput{
		Body: feedbackListResponse{Feedback: records},
	}, nil
}

func (s *Server) humaQueryTransactions(ctx context.Context, input *queryTransactionsInput) (*transactionListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	minimumMilliseconds, minErr := parseOptionalNonNegativeFloat(input.MinMs.Raw, "min_ms")
	if minErr != nil {
		return nil, huma.Error400BadRequest(minErr.Error())
	}

	limit, limitErr := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if limitErr != nil {
		return nil, huma.Error400BadRequest(limitErr.Error())
	}

	query := model.TransactionQuery{
		Project:       strings.TrimSpace(input.Project),
		From:          fromTime,
		To:            toTime,
		Op:            strings.TrimSpace(input.Op),
		Name:          strings.TrimSpace(input.Name),
		Service:       strings.TrimSpace(input.Service),
		ServerID:      strings.TrimSpace(input.ServerID),
		MinDurationMs: minimumMilliseconds,
		Limit:         limit,
	}

	records, err := s.store.QueryTransactions(ctx, query)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if records == nil {
		records = []model.TransactionRecord{}
	}
	return &transactionListOutput{
		Body: transactionListResponse{Transactions: records},
	}, nil
}

func (s *Server) humaQueryTraces(ctx context.Context, input *queryTracesInput) (*queryTracesOutput, error) {
	if s == nil || (s.store == nil && s.queryTraceSummariesFunc == nil) {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	query, err := parseTraceSummaryQuery(input.values)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	queryFn := s.queryTraceSummariesFunc
	if queryFn == nil {
		queryFn = s.store.QueryTraceSummaries
	}
	page, err := queryFn(ctx, query)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) || errors.Is(err, storage.ErrQueryBudgetExceeded) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if page == nil {
		return nil, huma.Error500InternalServerError("trace summary query returned nil page")
	}
	if page.Traces == nil {
		page.Traces = []model.TraceSummary{}
	}
	for index := range page.Traces {
		if page.Traces[index].Services == nil {
			page.Traces[index].Services = []string{}
		}
	}
	return &queryTracesOutput{Body: page}, nil
}

func (s *Server) humaQueryServiceGraph(ctx context.Context, input *queryServiceGraphInput) (*queryServiceGraphOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	for key := range input.values {
		switch key {
		case "project", "from", "to", "limit":
			if _, _, err := singleOptionalTraceParam(input.values, key, false); err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
		default:
			return nil, huma.Error400BadRequest("unsupported service graph parameter: " + key)
		}
	}
	from, to, err := parseQueryWindow(input.values.Get("from"), input.values.Get("to"))
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	limit, err := parseOptionalNonNegativeInt(input.values.Get("limit"), "limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	graph, err := s.store.QueryServiceGraph(ctx, model.ServiceGraphQuery{Project: input.values.Get("project"), From: from, To: to, Limit: limit})
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) || errors.Is(err, storage.ErrQueryBudgetExceeded) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError("service graph query failed")
	}
	return &queryServiceGraphOutput{Body: graph}, nil
}

func (s *Server) humaQueryTraceFacets(ctx context.Context, input *queryTraceFacetsInput) (*queryTraceFacetsOutput, error) {
	if s == nil || (s.store == nil && s.queryTraceFacetsFunc == nil) {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	query, err := parseTraceFacetQuery(input.values)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	queryFn := s.queryTraceFacetsFunc
	if queryFn == nil {
		queryFn = s.store.QueryTraceFacets
	}
	result, err := queryFn(ctx, query)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) || errors.Is(err, storage.ErrQueryBudgetExceeded) || errors.Is(err, storage.ErrResolutionUnavailable) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if result == nil {
		return nil, huma.Error500InternalServerError("trace facet query returned nil response")
	}
	if result.Fields == nil {
		result.Fields = []model.TraceFacetField{}
	}
	for index := range result.Fields {
		if result.Fields[index].Values == nil {
			result.Fields[index].Values = []model.TraceFacetValue{}
		}
	}
	return &queryTraceFacetsOutput{Body: result}, nil
}

func (s *Server) humaGetTrace(ctx context.Context, input *getTraceInput) (*getTraceOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	traceID := strings.TrimSpace(input.TraceID)
	if traceID == "" {
		return nil, huma.Error400BadRequest("trace_id is required")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if !fromTime.IsZero() && !toTime.IsZero() && toTime.Before(fromTime) {
		return nil, huma.Error400BadRequest(fmt.Sprintf(
			"invalid query window: 'from' (%s) must not be after 'to' (%s)",
			fromTime.Format(time.RFC3339Nano),
			toTime.Format(time.RFC3339Nano),
		))
	}

	rawLogLimit := strings.TrimSpace(input.LogLimit.Raw)
	logLimit, logLimitErr := parseOptionalNonNegativeInt(rawLogLimit, "log_limit")
	if logLimitErr != nil {
		return nil, huma.Error400BadRequest(logLimitErr.Error())
	}

	bundle, err := s.store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		From:        fromTime,
		To:          toTime,
		LogLimit:    logLimit,
		LogLimitSet: rawLogLimit != "",
	})
	if err != nil {
		if errors.Is(err, storage.ErrInvalidQuery) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("trace not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if bundle == nil || (len(bundle.Transactions) == 0 && len(bundle.Logs) == 0 && len(bundle.Events) == 0) {
		return nil, huma.Error404NotFound("trace not found")
	}
	if bundle.Transactions == nil {
		bundle.Transactions = []model.TransactionRecord{}
	}
	if bundle.Logs == nil {
		bundle.Logs = []model.LogRecord{}
	}
	if bundle.Events == nil {
		bundle.Events = []model.EventRecord{}
	}
	return &getTraceOutput{Body: bundle}, nil
}

func (s *Server) humaQuerySessions(ctx context.Context, input *querySessionsInput) (*sessionListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	fromTime, toTime, err := parseQueryWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	environment := strings.TrimSpace(input.Env)
	if environment == "" {
		environment = strings.TrimSpace(input.Environment)
	}

	query := model.SessionQuery{
		Project:     strings.TrimSpace(input.Project),
		From:        fromTime,
		To:          toTime,
		Release:     strings.TrimSpace(input.Release),
		Environment: environment,
	}

	rollups, err := s.store.QuerySessions(ctx, query)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if rollups == nil {
		rollups = []model.SessionRollup{}
	}
	return &sessionListOutput{
		Body: sessionListResponse{Sessions: rollups},
	}, nil
}

func (s *Server) humaGetAlerts(ctx context.Context, input *getAlertsInput) (*getAlertsOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	historyLimit, err := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	snapshot, err := s.store.GetAlerts(ctx, historyLimit)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if snapshot.States == nil {
		snapshot.States = []model.AlertState{}
	}
	if snapshot.History == nil {
		snapshot.History = []model.AlertTransition{}
	}
	return &getAlertsOutput{Body: snapshot}, nil
}

func isValidIssueStatus(status model.IssueStatus) bool {
	switch status {
	case model.IssueStatusUnresolved, model.IssueStatusResolved, model.IssueStatusIgnored:
		return true
	default:
		return false
	}
}

func parseQueryWindow(rawFrom, rawTo string) (time.Time, time.Time, error) {
	fromTime, err := parseQueryTime(rawFrom)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid 'from': %w", err)
	}
	toTime, err := parseQueryTime(rawTo)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid 'to': %w", err)
	}
	return fromTime, toTime, nil
}

func parseOptionalNonNegativeInt(raw, paramName string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid '%s': %q", paramName, trimmed)
	}
	return value, nil
}

func parseOptionalNonNegativeFloat(raw, paramName string) (float64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, fmt.Errorf("invalid '%s': %q", paramName, trimmed)
	}
	return value, nil
}
