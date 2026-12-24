// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	defaultHTTPTimeout    = 30 * time.Second
	maxErrorBodyBytes     = 64 << 10 // 64 KiB
	sseScannerInitialSize = 64 << 10 // 64 KiB
	sseScannerMaxSize     = 2 << 20  // 2 MiB

	// DefaultMaxResponseBytes bounds a single JSON API response. A broad,
	// high-cardinality query can produce a very large body, and a client that
	// reads it whole into memory is as exposed as the server that produced it.
	DefaultMaxResponseBytes = 64 << 20 // 64 MiB

	// DefaultMaxAttachmentBytes bounds a single attachment download.
	DefaultMaxAttachmentBytes = 64 << 20 // 64 MiB
)

// ErrResponseTooLarge is returned when a response body exceeds the client's
// configured limit.
var ErrResponseTooLarge = errors.New("response exceeds the configured maximum size")

// ErrNotFound matches HTTP 404 Not Found responses returned as *APIError.
var ErrNotFound = errors.New("not found")

var _ QueryBackend = (*Client)(nil)

// Option configures a Client during construction.
type Option func(*Client)

// WithHTTPClient overrides the underlying HTTP client used for API requests.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.httpClient = httpClient
		}
	}
}

// WithAdminToken configures the Bearer token used to authenticate administrative write requests.
func WithAdminToken(token string) Option {
	return func(c *Client) {
		c.adminToken = strings.TrimSpace(token)
	}
}

// WithDebugFileUploadToken configures the project-scoped Bearer token used by
// debug-file publication requests. It takes precedence over the admin and
// query tokens for symcache upload, presigned PUT, and archive confirmation,
// and is never sent on debug-file read requests or other API operations.
func WithDebugFileUploadToken(token string) Option {
	return func(c *Client) {
		c.debugFileUploadToken = strings.TrimSpace(token)
	}
}

// WithMaxResponseBytes overrides the maximum JSON API response the client will
// read. A non-positive value disables the limit.
func WithMaxResponseBytes(maxBytes int64) Option {
	return func(c *Client) {
		c.maxResponseBytes = maxBytes
	}
}

// WithMaxAttachmentBytes overrides the maximum attachment download the client
// will read. A non-positive value disables the limit.
func WithMaxAttachmentBytes(maxBytes int64) Option {
	return func(c *Client) {
		c.maxAttachmentBytes = maxBytes
	}
}

// readBoundedResponse reads an HTTP response body, refusing one that exceeds
// maxBytes. A Content-Length above the limit is refused before the body is read
// at all; the streaming limit covers absent and dishonest lengths.
func readBoundedResponse(resp *http.Response, maxBytes int64, what string) ([]byte, error) {
	if maxBytes <= 0 {
		return io.ReadAll(resp.Body)
	}
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("%w: %s declares %d bytes, limit is %d", ErrResponseTooLarge, what, resp.ContentLength, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s exceeds the limit of %d bytes", ErrResponseTooLarge, what, maxBytes)
	}
	return data, nil
}

// APIError represents an HTTP error response returned by Observe's Query API.
type APIError struct {
	StatusCode int
	// Code is the optional machine-readable error discriminator returned in
	// structured problem+json error payloads (for example,
	// DebugFileConflictCodeUnsupportedVersion).
	Code    string
	Message string
	Body    string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("observe api error (status %d): %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("observe api error (status %d): %s", e.StatusCode, http.StatusText(e.StatusCode))
}

// Is reports whether target matches this APIError (for example, ErrNotFound
// for HTTP 404 responses).
func (e *APIError) Is(target error) bool {
	return e != nil && target == ErrNotFound && e.StatusCode == http.StatusNotFound
}

// IsNotFound reports whether err represents an HTTP 404 Not Found API response.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// Client talks to Observe's Query REST API and SSE live log tailing endpoint.
type Client struct {
	baseURL              string
	token                string
	adminToken           string
	debugFileUploadToken string
	httpClient           *http.Client
	maxResponseBytes     int64
	maxAttachmentBytes   int64
}

// New constructs a Client targeting baseURL and authenticating with a Bearer token.
func New(baseURL, token string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
		maxResponseBytes:   DefaultMaxResponseBytes,
		maxAttachmentBytes: DefaultMaxAttachmentBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Health checks the Query API liveness endpoint (/v1/healthz).
func (c *Client) Health(ctx context.Context) error {
	return c.doEmpty(ctx, http.MethodGet, "/v1/healthz", nil)
}

// Ready checks the Query API readiness endpoint (/v1/readyz).
func (c *Client) Ready(ctx context.Context) error {
	return c.doEmpty(ctx, http.MethodGet, "/v1/readyz", nil)
}

// Stats retrieves Observe self-observability telemetry from GET /v1/stats.
func (c *Client) Stats(ctx context.Context) (*ServerStats, error) {
	var stats ServerStats
	if err := c.getJSON(ctx, "/v1/stats", nil, &stats); err != nil {
		return nil, err
	}
	return &stats, nil
}

// ListProjects lists configured projects from GET /v1/projects.
func (c *Client) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/projects", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[ProjectSummary](body, "projects", "items")
}

// ListMetricNames lists ingested metric names and known attributes from GET /v1/metrics/names.
func (c *Client) ListMetricNames(ctx context.Context, project string) ([]MetricNameInfo, error) {
	params := url.Values{}
	if project != "" {
		params.Set("project", project)
	}
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/metrics/names", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[MetricNameInfo](body, "metrics", "names", "items")
}

// QueryMetrics executes a time-series metric query against GET /v1/metrics/query.
func (c *Client) QueryMetrics(ctx context.Context, query MetricQuery) (*MetricQueryResult, error) {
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
	if query.Step > 0 {
		params.Set("step", query.Step.String())
	}
	if len(query.Aggregations) > 0 {
		params.Set("agg", strings.Join(query.Aggregations, ","))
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
	if query.Top > 0 {
		params.Set("top", strconv.Itoa(query.Top))
	}

	var result MetricQueryResult
	if err := c.getJSON(ctx, "/v1/metrics/query", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// QueryLogs searches structured logs via GET /v1/logs.
func (c *Client) QueryLogs(ctx context.Context, query LogQuery) (*LogPage, error) {
	params, err := encodeLogQuery(query)
	if err != nil {
		return nil, err
	}
	var page LogPage
	if err := c.getJSON(ctx, "/v1/logs", params, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

// QueryLogFacets discovers contextual promoted and attribute log facets via
// GET /v1/logs/facets for the logs matching query.
func (c *Client) QueryLogFacets(ctx context.Context, query LogFacetQuery) (*LogFacetsResponse, error) {
	params, err := encodeLogFacetQuery(query)
	if err != nil {
		return nil, err
	}
	var response LogFacetsResponse
	if err := c.getJSON(ctx, "/v1/logs/facets", params, &response); err != nil {
		return nil, err
	}
	if response.Fields == nil {
		response.Fields = []LogFacetField{}
	}
	for index := range response.Fields {
		if response.Fields[index].Values == nil {
			response.Fields[index].Values = []LogFacetValue{}
		}
	}
	return &response, nil
}

// TailLogs streams live structured logs over Server-Sent Events from GET /v1/logs/tail.
// Both returned channels are closed when the stream finishes or ctx is canceled.
func (c *Client) TailLogs(ctx context.Context, query LogQuery) (<-chan LogRecord, <-chan error) {
	records := make(chan LogRecord, 64)
	errCh := make(chan error, 1)

	go func() {
		defer close(records)
		defer close(errCh)

		if err := c.streamLogs(ctx, query, records); err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			errCh <- err
		}
	}()

	return records, errCh
}

func (c *Client) streamLogs(ctx context.Context, query LogQuery, records chan<- LogRecord) error {
	params, err := encodeLogQuery(query)
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/logs/tail", params, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	streamClient := c.streamingHTTPClient()
	resp, err := streamClient.Do(req)
	if err != nil {
		return fmt.Errorf("connect log tail: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= http.StatusBadRequest {
		return decodeAPIError(resp)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, sseScannerInitialSize), sseScannerMaxSize)

	var dataLines []string
	flushEvent := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]

		var record LogRecord
		if err := json.Unmarshal([]byte(payload), &record); err != nil {
			return fmt.Errorf("decode sse log record: %w", err)
		}
		select {
		case records <- record:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if err := flushEvent(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		if field == "data" {
			dataLines = append(dataLines, value)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read sse log stream: %w", err)
	}
	return flushEvent()
}

// ListIssues retrieves grouped issues matching query from GET /v1/issues.
func (c *Client) ListIssues(ctx context.Context, query IssueQuery) ([]IssueGroup, error) {
	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if query.Status != "" {
		params.Set("status", string(query.Status))
	}
	if query.Level != "" {
		params.Set("level", query.Level)
	}
	if query.Service != "" {
		params.Set("service", query.Service)
	}
	if query.Search != "" {
		params.Set("q", query.Search)
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}

	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/issues", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[IssueGroup](body, "issues", "items")
}

// GetIssue retrieves issue details and recent events from GET /v1/issues/{group_id}.
func (c *Client) GetIssue(ctx context.Context, groupID string, eventLimit int) (*IssueDetail, error) {
	params := url.Values{}
	if eventLimit > 0 {
		params.Set("limit", strconv.Itoa(eventLimit))
	}
	path := "/v1/issues/" + url.PathEscape(groupID)
	var detail IssueDetail
	if err := c.getJSON(ctx, path, params, &detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

// UpdateIssueStatus updates an issue's status via PATCH /v1/issues/{group_id}.
func (c *Client) UpdateIssueStatus(ctx context.Context, groupID string, status IssueStatus) (*IssueGroup, error) {
	payload, err := json.Marshal(struct {
		Status IssueStatus `json:"status"`
	}{Status: status})
	if err != nil {
		return nil, fmt.Errorf("encode issue status update: %w", err)
	}

	path := "/v1/issues/" + url.PathEscape(groupID)
	body, err := c.doReadAll(ctx, http.MethodPatch, path, nil, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	var issue IssueGroup
	if err := json.Unmarshal(body, &issue); err != nil {
		return nil, fmt.Errorf("decode updated issue: %w", err)
	}
	if issue.GroupID == "" {
		var wrapped struct {
			Issue IssueGroup `json:"issue"`
		}
		if err := json.Unmarshal(body, &wrapped); err == nil && wrapped.Issue.GroupID != "" {
			issue = wrapped.Issue
		}
	}
	return &issue, nil
}

// GetEvent retrieves a full event payload and attachment metadata from GET /v1/events/{event_id}.
func (c *Client) GetEvent(ctx context.Context, eventID string) (*EventRecord, error) {
	path := "/v1/events/" + url.PathEscape(eventID)
	var event EventRecord
	if err := c.getJSON(ctx, path, nil, &event); err != nil {
		return nil, err
	}
	return &event, nil
}

// GetAttachment downloads an attachment's raw bytes from GET /v1/events/{event_id}/attachments/{name}.
func (c *Client) GetAttachment(ctx context.Context, eventID, filename string) (*AttachmentMeta, []byte, error) {
	path := "/v1/events/" + url.PathEscape(eventID) + "/attachments/" + url.PathEscape(filename)
	req, err := c.newRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("request %s: %w", path, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= http.StatusBadRequest {
		return nil, nil, decodeAPIError(resp)
	}

	data, err := readBoundedResponse(resp, c.maxAttachmentBytes, "attachment "+filename)
	if err != nil {
		return nil, nil, fmt.Errorf("read attachment %q: %w", filename, err)
	}

	checksum := resp.Header.Get("X-Attachment-SHA256")
	if checksum == "" {
		sum := sha256.Sum256(data)
		checksum = hex.EncodeToString(sum[:])
	}

	meta := &AttachmentMeta{
		EventID:        eventID,
		Filename:       filename,
		ContentType:    resp.Header.Get("Content-Type"),
		AttachmentType: resp.Header.Get("X-Attachment-Type"),
		SizeBytes:      int64(len(data)),
		SHA256:         checksum,
	}
	return meta, data, nil
}

// QueryFeedback retrieves player feedback entries from GET /v1/feedback.
func (c *Client) QueryFeedback(ctx context.Context, query FeedbackQuery) ([]FeedbackRecord, error) {
	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if query.Search != "" {
		params.Set("q", query.Search)
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}

	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/feedback", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[FeedbackRecord](body, "feedback", "items")
}

// QueryTransactions retrieves performance transactions from GET /v1/transactions.
func (c *Client) QueryTransactions(ctx context.Context, query TransactionQuery) ([]TransactionRecord, error) {
	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if query.Op != "" {
		params.Set("op", query.Op)
	}
	if query.Name != "" {
		params.Set("name", query.Name)
	}
	if query.Service != "" {
		params.Set("service", query.Service)
	}
	if query.ServerID != "" {
		params.Set("server_id", query.ServerID)
	}
	if query.MinDurationMs > 0 {
		params.Set("min_ms", strconv.FormatFloat(query.MinDurationMs, 'f', -1, 64))
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}

	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/transactions", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[TransactionRecord](body, "transactions", "items")
}

// GetTrace retrieves correlated transactions, logs, and events from GET /v1/traces/{trace_id}.
// It returns an *APIError matching ErrNotFound (HTTP 404) when no retained partition holds
// any transaction, log, or event for traceID.
func (c *Client) GetTrace(ctx context.Context, traceID string) (*TraceBundle, error) {
	return c.GetTraceWithOptions(ctx, traceID, GetTraceOptions{})
}

// GetTraceWithOptions retrieves correlated transactions, logs, and events from
// GET /v1/traces/{trace_id} with optional time-window scoping and log limits.
func (c *Client) GetTraceWithOptions(ctx context.Context, traceID string, opts GetTraceOptions) (*TraceBundle, error) {
	if !opts.From.IsZero() && !opts.To.IsZero() && opts.To.Before(opts.From) {
		return nil, fmt.Errorf(
			"observe client: invalid query window: from (%s) must not be after to (%s)",
			opts.From.UTC().Format(time.RFC3339Nano),
			opts.To.UTC().Format(time.RFC3339Nano),
		)
	}
	params := url.Values{}
	if !opts.From.IsZero() {
		params.Set("from", opts.From.UTC().Format(time.RFC3339Nano))
	}
	if !opts.To.IsZero() {
		params.Set("to", opts.To.UTC().Format(time.RFC3339Nano))
	}
	if opts.LogLimit != nil {
		if *opts.LogLimit < 0 {
			return nil, fmt.Errorf("observe client: log_limit must be non-negative (got %d)", *opts.LogLimit)
		}
		params.Set("log_limit", strconv.Itoa(*opts.LogLimit))
	}

	path := "/v1/traces/" + url.PathEscape(traceID)
	var bundle TraceBundle
	if err := c.getJSON(ctx, path, params, &bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}

// QuerySessions retrieves hourly release-health session rollups from GET /v1/sessions.
func (c *Client) QuerySessions(ctx context.Context, query SessionQuery) ([]SessionRollup, error) {
	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if query.Release != "" {
		params.Set("release", query.Release)
	}
	if query.Environment != "" {
		params.Set("env", query.Environment)
	}

	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/sessions", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[SessionRollup](body, "sessions", "items")
}

// GetAlerts retrieves current alert rule states and transition history from GET /v1/alerts.
func (c *Client) GetAlerts(ctx context.Context, historyLimit int) (*AlertsSnapshot, error) {
	params := url.Values{}
	if historyLimit > 0 {
		params.Set("limit", strconv.Itoa(historyLimit))
	}
	var snapshot AlertsSnapshot
	if err := c.getJSON(ctx, "/v1/alerts", params, &snapshot); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

// TestAlert triggers a synthetic test notification for ruleID via POST /v1/alerts/{rule_id}/test.
func (c *Client) TestAlert(ctx context.Context, ruleID string) error {
	path := "/v1/alerts/" + url.PathEscape(ruleID) + "/test"
	return c.doEmpty(ctx, http.MethodPost, path, nil)
}

// CreateEnrollCode mints a single-use device enrollment code via POST /v1/enroll
// authenticated with the configured admin token.
func (c *Client) CreateEnrollCode(ctx context.Context, label string) (EnrollResponse, error) {
	payload, err := json.Marshal(EnrollRequest{
		Label: strings.TrimSpace(label),
	})
	if err != nil {
		return EnrollResponse{}, fmt.Errorf("encode enroll code request: %w", err)
	}

	body, err := c.doAdminReadAll(ctx, http.MethodPost, "/v1/enroll", nil, bytes.NewReader(payload))
	if err != nil {
		return EnrollResponse{}, err
	}

	var response EnrollResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return EnrollResponse{}, fmt.Errorf("decode response /v1/enroll: %w", err)
	}
	if response.Grants == nil {
		response.Grants = []string{}
	}
	return response, nil
}

// ClaimEnrollCode redeems a single-use enrollment code via POST /v1/enroll/claim
// without Bearer authentication and returns the newly enrolled device and bearer token.
func (c *Client) ClaimEnrollCode(ctx context.Context, code, displayName string) (ClaimedDevice, error) {
	payload, err := json.Marshal(EnrollClaimRequest{
		Code:        code,
		DisplayName: displayName,
	})
	if err != nil {
		return ClaimedDevice{}, fmt.Errorf("encode enroll claim request: %w", err)
	}

	body, err := c.doReadAllWithToken(ctx, http.MethodPost, "/v1/enroll/claim", nil, bytes.NewReader(payload), "")
	if err != nil {
		return ClaimedDevice{}, err
	}

	var wire EnrollClaimResponse
	if err := json.Unmarshal(body, &wire); err != nil {
		return ClaimedDevice{}, fmt.Errorf("decode response /v1/enroll/claim: %w", err)
	}
	if wire.DeviceID == "" {
		var nested ClaimedDevice
		if err := json.Unmarshal(body, &nested); err == nil && nested.Device.ID != "" {
			if nested.Device.Grants == nil {
				nested.Device.Grants = []string{}
			}
			return nested, nil
		}
	}

	grants := wire.Grants
	if grants == nil {
		grants = []string{}
	}
	return ClaimedDevice{
		Device: Device{
			ID:          wire.DeviceID,
			DisplayName: wire.DisplayName,
			Grants:      grants,
			CreatedAt:   wire.CreatedAt,
		},
		Token: wire.Token,
	}, nil
}

// ListDevices lists enrolled client devices from GET /v1/devices
// authenticated with the configured admin token.
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	body, err := c.doAdminReadAll(ctx, http.MethodGet, "/v1/devices", nil, nil)
	if err != nil {
		return nil, err
	}
	devices, err := decodeSlice[Device](body, "devices", "items")
	if err != nil {
		return nil, err
	}
	for index := range devices {
		if devices[index].Grants == nil {
			devices[index].Grants = []string{}
		}
	}
	return devices, nil
}

// RevokeDevice revokes an enrolled device by ID via DELETE /v1/devices/{id}
// authenticated with the configured admin token.
func (c *Client) RevokeDevice(ctx context.Context, deviceID string) error {
	if c.adminToken == "" {
		return ErrAdminTokenRequired
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return errors.New("observe client: device id is required")
	}
	path := "/v1/devices/" + url.PathEscape(trimmedID)
	_, err := c.doAdminReadAll(ctx, http.MethodDelete, path, nil, nil)
	return err
}

// RegisterPushToken registers or updates the calling enrolled device's APNs push token
// and environment ("sandbox" or "production") via POST /v1/devices/push.
// Existing callers that omit platform default server-side to PushPlatformIOS.
func (c *Client) RegisterPushToken(ctx context.Context, pushToken, environment string) (DevicePushResponse, error) {
	return c.RegisterPushTokenWithPlatform(ctx, pushToken, environment, "")
}

// RegisterPushTokenWithPlatform registers or updates the calling enrolled device's APNs
// push token, environment ("sandbox" or "production"), and platform ("ios" or "macos")
// via POST /v1/devices/push.
func (c *Client) RegisterPushTokenWithPlatform(ctx context.Context, pushToken, environment, platform string) (DevicePushResponse, error) {
	if strings.TrimSpace(pushToken) == "" {
		return DevicePushResponse{}, errors.New("observe client: push token is required (use ClearPushToken to unregister)")
	}
	return c.postDevicePush(ctx, DevicePushRequest{
		PushToken:   pushToken,
		Environment: environment,
		Platform:    platform,
	})
}

// ClearPushToken clears the calling enrolled device's APNs push token registration
// via POST /v1/devices/push.
func (c *Client) ClearPushToken(ctx context.Context) error {
	_, err := c.postDevicePush(ctx, DevicePushRequest{
		PushToken: "",
	})
	return err
}

func (c *Client) postDevicePush(ctx context.Context, request DevicePushRequest) (DevicePushResponse, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return DevicePushResponse{}, fmt.Errorf("encode device push request: %w", err)
	}

	body, err := c.doReadAll(ctx, http.MethodPost, "/v1/devices/push", nil, bytes.NewReader(payload))
	if err != nil {
		return DevicePushResponse{}, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return DevicePushResponse{}, nil
	}

	var response DevicePushResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return DevicePushResponse{}, fmt.Errorf("decode response /v1/devices/push: %w", err)
	}
	return response, nil
}

const logAttributeFieldPrefix = "attr."

var promotedLogFieldOrder = map[string]int{
	"service":     0,
	"environment": 1,
	"server_id":   2,
	"release":     3,
	"trace_id":    4,
}

type logFilterInput struct {
	Project     string
	From        time.Time
	To          time.Time
	Search      string
	Levels      []string
	Service     string
	ServerID    string
	Environment string
	Release     string
	TraceID     string
	Attributes  map[string]string
	Predicates  []LogPredicate
}

type normalizedLogPredicate struct {
	Field        string
	Kind         LogPredicateFieldKind
	AttributeKey string
	Operator     LogPredicateOperator
	Value        string
}

func encodeLogQuery(query LogQuery) (url.Values, error) {
	params, err := encodeLogFilterParams(logFilterInput{
		Project:     query.Project,
		From:        query.From,
		To:          query.To,
		Search:      query.Search,
		Levels:      query.Levels,
		Service:     query.Service,
		ServerID:    query.ServerID,
		Environment: query.Environment,
		Release:     query.Release,
		TraceID:     query.TraceID,
		Attributes:  query.Attributes,
		Predicates:  query.Predicates,
	})
	if err != nil {
		return nil, err
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Cursor != "" {
		params.Set("cursor", query.Cursor)
	}
	return params, nil
}

func encodeLogFacetQuery(query LogFacetQuery) (url.Values, error) {
	if query.FieldLimit < 0 {
		return nil, fmt.Errorf("observe client: field_limit must be non-negative (got %d)", query.FieldLimit)
	}
	if query.ValueLimit < 0 {
		return nil, fmt.Errorf("observe client: value_limit must be non-negative (got %d)", query.ValueLimit)
	}
	params, err := encodeLogFilterParams(logFilterInput{
		Project:     query.Project,
		From:        query.From,
		To:          query.To,
		Search:      query.Search,
		Levels:      query.Levels,
		Service:     query.Service,
		ServerID:    query.ServerID,
		Environment: query.Environment,
		Release:     query.Release,
		TraceID:     query.TraceID,
		Attributes:  query.Attributes,
		Predicates:  query.Predicates,
	})
	if err != nil {
		return nil, err
	}
	if query.FieldLimit > 0 {
		params.Set("field_limit", strconv.Itoa(query.FieldLimit))
	}
	if query.ValueLimit > 0 {
		params.Set("value_limit", strconv.Itoa(query.ValueLimit))
	}
	return params, nil
}

func encodeLogFilterParams(input logFilterInput) (url.Values, error) {
	params := url.Values{}
	if input.Project != "" {
		params.Set("project", input.Project)
	}
	if !input.From.IsZero() {
		params.Set("from", input.From.UTC().Format(time.RFC3339Nano))
	}
	if !input.To.IsZero() {
		params.Set("to", input.To.UTC().Format(time.RFC3339Nano))
	}
	if input.Search != "" {
		params.Set("q", input.Search)
	}
	if len(input.Levels) > 0 {
		params.Set("level", strings.Join(input.Levels, ","))
	}

	predicates, err := normalizeLogPredicates(input)
	if err != nil {
		return nil, err
	}
	for _, predicate := range predicates {
		switch predicate.Operator {
		case LogPredicateOperatorMatch:
			if predicate.Kind == LogPredicateFieldPromoted {
				params.Set(promotedLogWireParam(predicate.Field), predicate.Value)
			} else {
				params.Add("attr", predicate.AttributeKey+"="+predicate.Value)
			}
		case LogPredicateOperatorNotMatch:
			params.Add("not", predicate.Field+"="+predicate.Value)
		case LogPredicateOperatorExists:
			params.Add("exists", predicate.Field)
		}
	}
	return params, nil
}

func normalizeLogPredicates(input logFilterInput) ([]normalizedLogPredicate, error) {
	totalCapacity := len(input.Predicates) + len(input.Attributes) + 5
	normalized := make([]normalizedLogPredicate, 0, totalCapacity)
	seenFields := make(map[string]struct{}, totalCapacity)

	addLegacyPromoted := func(field, value string) {
		if value == "" {
			return
		}
		seenFields[field] = struct{}{}
		normalized = append(normalized, normalizedLogPredicate{
			Field:    field,
			Kind:     LogPredicateFieldPromoted,
			Operator: LogPredicateOperatorMatch,
			Value:    value,
		})
	}

	addLegacyPromoted("service", input.Service)
	addLegacyPromoted("environment", input.Environment)
	addLegacyPromoted("server_id", input.ServerID)
	addLegacyPromoted("release", input.Release)
	addLegacyPromoted("trace_id", input.TraceID)

	for _, key := range sortedMapKeys(input.Attributes) {
		if key != "" {
			if err := validateLogAttributeKey(key); err != nil {
				return nil, err
			}
		}
		field := logAttributeFieldPrefix + key
		seenFields[field] = struct{}{}
		normalized = append(normalized, normalizedLogPredicate{
			Field:        field,
			Kind:         LogPredicateFieldAttribute,
			AttributeKey: key,
			Operator:     LogPredicateOperatorMatch,
			Value:        input.Attributes[key],
		})
	}

	for _, raw := range input.Predicates {
		kind, attrKey, err := parseLogPredicateField(raw.Field)
		if err != nil {
			return nil, err
		}
		if raw.Kind != "" && raw.Kind != kind {
			return nil, fmt.Errorf("observe client: predicate field %q kind %q does not match expected kind %q", raw.Field, raw.Kind, kind)
		}
		if _, duplicate := seenFields[raw.Field]; duplicate {
			return nil, fmt.Errorf("observe client: duplicate or conflicting log predicate for field %q", raw.Field)
		}
		seenFields[raw.Field] = struct{}{}

		switch raw.Operator {
		case LogPredicateOperatorMatch, LogPredicateOperatorNotMatch:
			if raw.Value == "" {
				return nil, fmt.Errorf("observe client: log predicate %q with operator %q requires a non-empty value", raw.Field, raw.Operator)
			}
		case LogPredicateOperatorExists:
			if raw.Value != "" {
				return nil, fmt.Errorf("observe client: log predicate %q with operator %q must not include a value", raw.Field, raw.Operator)
			}
		default:
			return nil, fmt.Errorf("observe client: unsupported log predicate operator %q for field %q", raw.Operator, raw.Field)
		}

		normalized = append(normalized, normalizedLogPredicate{
			Field:        raw.Field,
			Kind:         kind,
			AttributeKey: attrKey,
			Operator:     raw.Operator,
			Value:        raw.Value,
		})
	}

	if len(normalized) == 0 {
		return nil, nil
	}

	slices.SortFunc(normalized, compareNormalizedLogPredicates)
	return normalized, nil
}

func parseLogPredicateField(field string) (LogPredicateFieldKind, string, error) {
	if field == "" {
		return "", "", errors.New("observe client: log predicate field must not be empty")
	}
	if !utf8.ValidString(field) {
		return "", "", errors.New("observe client: log predicate field must be valid UTF-8")
	}
	if strings.TrimSpace(field) != field {
		return "", "", fmt.Errorf("observe client: log predicate field %q must not have leading or trailing whitespace", field)
	}
	for _, r := range field {
		if unicode.IsControl(r) {
			return "", "", fmt.Errorf("observe client: log predicate field %q must not contain control characters", field)
		}
	}

	if _, isPromoted := promotedLogFieldOrder[field]; isPromoted {
		return LogPredicateFieldPromoted, "", nil
	}
	if attrKey, isAttr := strings.CutPrefix(field, logAttributeFieldPrefix); isAttr {
		if err := validateLogAttributeKey(attrKey); err != nil {
			return "", "", err
		}
		return LogPredicateFieldAttribute, attrKey, nil
	}
	return "", "", fmt.Errorf("observe client: unknown log predicate field %q; expected one of service, server_id, environment, release, trace_id, or attr.<key>", field)
}

func validateLogAttributeKey(key string) error {
	if key == "" {
		return errors.New("observe client: log attribute key must not be empty")
	}
	if !utf8.ValidString(key) {
		return errors.New("observe client: log attribute key must be valid UTF-8")
	}
	if strings.TrimSpace(key) != key {
		return fmt.Errorf("observe client: log attribute key %q must not have leading or trailing whitespace", key)
	}
	if strings.ContainsRune(key, '=') {
		return fmt.Errorf("observe client: log attribute key %q must not contain '='", key)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return fmt.Errorf("observe client: log attribute key %q must not contain control characters", key)
		}
	}
	return nil
}

func promotedLogWireParam(field string) string {
	if field == "environment" {
		return "env"
	}
	return field
}

func compareNormalizedLogPredicates(left, right normalizedLogPredicate) int {
	leftPromoted := left.Kind == LogPredicateFieldPromoted
	rightPromoted := right.Kind == LogPredicateFieldPromoted
	if leftPromoted != rightPromoted {
		if leftPromoted {
			return -1
		}
		return 1
	}
	if leftPromoted {
		return cmp.Compare(promotedLogFieldOrder[left.Field], promotedLogFieldOrder[right.Field])
	}
	return cmp.Compare(left.Field, right.Field)
}

func (c *Client) newRequest(ctx context.Context, method, path string, params url.Values, body io.Reader) (*http.Request, error) {
	return c.newRequestWithToken(ctx, method, path, params, body, c.token)
}

func (c *Client) newRequestWithToken(ctx context.Context, method, path string, params url.Values, body io.Reader, token string) (*http.Request, error) {
	if c.baseURL == "" {
		return nil, errors.New("observe client: base URL is required")
	}
	fullURL := c.baseURL + path
	if len(params) > 0 {
		fullURL += "?" + params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("create request %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

func (c *Client) doReadAll(ctx context.Context, method, path string, params url.Values, body io.Reader) ([]byte, error) {
	return c.doReadAllWithToken(ctx, method, path, params, body, c.token)
}

func (c *Client) doAdminReadAll(ctx context.Context, method, path string, params url.Values, body io.Reader) ([]byte, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	data, err := c.doReadAllWithToken(ctx, method, path, params, body, c.adminToken)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented {
			return nil, &WritePathDisabledError{
				Message:  apiErr.Message,
				APIError: apiErr,
			}
		}
		return nil, err
	}
	return data, nil
}

func (c *Client) doReadAllWithToken(ctx context.Context, method, path string, params url.Values, body io.Reader, token string) ([]byte, error) {
	req, err := c.newRequestWithToken(ctx, method, path, params, body, token)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s %s: %w", method, path, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= http.StatusBadRequest {
		return nil, decodeAPIError(resp)
	}

	data, err := readBoundedResponse(resp, c.maxResponseBytes, method+" "+path)
	if err != nil {
		return nil, fmt.Errorf("read response %s %s: %w", method, path, err)
	}
	return data, nil
}

func (c *Client) doEmpty(ctx context.Context, method, path string, params url.Values) error {
	_, err := c.doReadAll(ctx, method, path, params, nil)
	return err
}

func (c *Client) getJSON(ctx context.Context, path string, params url.Values, out any) error {
	body, err := c.doReadAll(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode response %s: %w", path, err)
	}
	return nil
}

func (c *Client) streamingHTTPClient() *http.Client {
	return &http.Client{
		Transport:     c.httpClient.Transport,
		CheckRedirect: c.httpClient.CheckRedirect,
		Jar:           c.httpClient.Jar,
		Timeout:       0,
	}
}

type apiErrorDetail struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

type apiErrorEnvelope struct {
	Error   string           `json:"error"`
	Code    string           `json:"code"`
	Message string           `json:"message"`
	Title   string           `json:"title"`
	Detail  string           `json:"detail"`
	Errors  []apiErrorDetail `json:"errors"`
}

func decodeAPIError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return parseAPIError(resp.StatusCode, raw)
}

func parseAPIError(statusCode int, raw []byte) *APIError {
	trimmed := strings.TrimSpace(string(raw))
	apiErr := &APIError{
		StatusCode: statusCode,
		Body:       trimmed,
	}

	var envelope apiErrorEnvelope
	if err := json.Unmarshal(raw, &envelope); err == nil {
		apiErr.Code = strings.TrimSpace(envelope.Code)
		apiErr.Message = extractAPIErrorMessage(envelope)
	}
	if apiErr.Message == "" && trimmed != "" {
		apiErr.Message = trimmed
	}
	return apiErr
}

func extractAPIErrorMessage(envelope apiErrorEnvelope) string {
	if strings.TrimSpace(envelope.Error) != "" {
		return envelope.Error
	}

	detail := strings.TrimSpace(envelope.Detail)
	problemErrors := formatProblemErrors(envelope.Errors)
	if detail != "" {
		if len(problemErrors) == 0 || (len(problemErrors) == 1 && problemErrors[0] == detail) {
			return detail
		}
		return detail + ": " + strings.Join(problemErrors, "; ")
	}
	if len(problemErrors) > 0 {
		return strings.Join(problemErrors, "; ")
	}
	if strings.TrimSpace(envelope.Message) != "" {
		return envelope.Message
	}
	if title := strings.TrimSpace(envelope.Title); title != "" {
		return title
	}
	return ""
}

func formatProblemErrors(details []apiErrorDetail) []string {
	if len(details) == 0 {
		return nil
	}
	formatted := make([]string, 0, len(details))
	for _, entry := range details {
		location := strings.TrimSpace(entry.Location)
		message := strings.TrimSpace(entry.Message)
		switch {
		case location != "" && message != "":
			formatted = append(formatted, location+": "+message)
		case message != "":
			formatted = append(formatted, message)
		case location != "":
			formatted = append(formatted, location)
		}
	}
	return formatted
}

func decodeSlice[T any](data []byte, wrapperKeys ...string) ([]T, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []T{}, nil
	}
	if trimmed[0] == '[' {
		var items []T
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("decode list response: %w", err)
		}
		if items == nil {
			return []T{}, nil
		}
		return items, nil
	}

	var wrapped map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return nil, fmt.Errorf("decode wrapped list response: %w", err)
	}
	for _, key := range wrapperKeys {
		raw, ok := wrapped[key]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return []T{}, nil
		}
		var items []T
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("decode list field %q: %w", key, err)
		}
		if items == nil {
			return []T{}, nil
		}
		return items, nil
	}
	return nil, fmt.Errorf("decode list response: none of fields %v present", wrapperKeys)
}

func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
