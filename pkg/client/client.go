// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bufio"
	"bytes"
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

	"github.com/cafecito-games/observe/internal/model"
)

const (
	defaultHTTPTimeout    = 30 * time.Second
	maxErrorBodyBytes     = 64 << 10 // 64 KiB
	sseScannerInitialSize = 64 << 10 // 64 KiB
	sseScannerMaxSize     = 2 << 20  // 2 MiB
)

var _ model.QueryBackend = (*Client)(nil)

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

// APIError represents an HTTP error response returned by Observe's Query API.
type APIError struct {
	StatusCode int
	Message    string
	Body       string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("observe api error (status %d): %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("observe api error (status %d): %s", e.StatusCode, http.StatusText(e.StatusCode))
}

// Client talks to Observe's Query REST API and SSE live log tailing endpoint.
type Client struct {
	baseURL    string
	token      string
	adminToken string
	httpClient *http.Client
}

// New constructs a Client targeting baseURL and authenticating with a Bearer token.
func New(baseURL, token string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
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
func (c *Client) Stats(ctx context.Context) (*model.ServerStats, error) {
	var stats model.ServerStats
	if err := c.getJSON(ctx, "/v1/stats", nil, &stats); err != nil {
		return nil, err
	}
	return &stats, nil
}

// ListProjects lists configured projects from GET /v1/projects.
func (c *Client) ListProjects(ctx context.Context) ([]model.ProjectSummary, error) {
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/projects", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[model.ProjectSummary](body, "projects", "items")
}

// ListMetricNames lists ingested metric names and known attributes from GET /v1/metrics/names.
func (c *Client) ListMetricNames(ctx context.Context, project string) ([]model.MetricNameInfo, error) {
	params := url.Values{}
	if project != "" {
		params.Set("project", project)
	}
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/metrics/names", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[model.MetricNameInfo](body, "metrics", "names", "items")
}

// QueryMetrics executes a time-series metric query against GET /v1/metrics/query.
func (c *Client) QueryMetrics(ctx context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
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

	var result model.MetricQueryResult
	if err := c.getJSON(ctx, "/v1/metrics/query", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// QueryLogs searches structured logs via GET /v1/logs.
func (c *Client) QueryLogs(ctx context.Context, query model.LogQuery) (*model.LogPage, error) {
	params := encodeLogQuery(query)
	var page model.LogPage
	if err := c.getJSON(ctx, "/v1/logs", params, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

// TailLogs streams live structured logs over Server-Sent Events from GET /v1/logs/tail.
// Both returned channels are closed when the stream finishes or ctx is canceled.
func (c *Client) TailLogs(ctx context.Context, query model.LogQuery) (<-chan model.LogRecord, <-chan error) {
	records := make(chan model.LogRecord, 64)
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

func (c *Client) streamLogs(ctx context.Context, query model.LogQuery, records chan<- model.LogRecord) error {
	params := encodeLogQuery(query)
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

		var record model.LogRecord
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
func (c *Client) ListIssues(ctx context.Context, query model.IssueQuery) ([]model.IssueGroup, error) {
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
	return decodeSlice[model.IssueGroup](body, "issues", "items")
}

// GetIssue retrieves issue details and recent events from GET /v1/issues/{group_id}.
func (c *Client) GetIssue(ctx context.Context, groupID string, eventLimit int) (*model.IssueDetail, error) {
	params := url.Values{}
	if eventLimit > 0 {
		params.Set("limit", strconv.Itoa(eventLimit))
	}
	path := "/v1/issues/" + url.PathEscape(groupID)
	var detail model.IssueDetail
	if err := c.getJSON(ctx, path, params, &detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

// UpdateIssueStatus updates an issue's status via PATCH /v1/issues/{group_id}.
func (c *Client) UpdateIssueStatus(ctx context.Context, groupID string, status model.IssueStatus) (*model.IssueGroup, error) {
	payload, err := json.Marshal(struct {
		Status model.IssueStatus `json:"status"`
	}{Status: status})
	if err != nil {
		return nil, fmt.Errorf("encode issue status update: %w", err)
	}

	path := "/v1/issues/" + url.PathEscape(groupID)
	body, err := c.doReadAll(ctx, http.MethodPatch, path, nil, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	var issue model.IssueGroup
	if err := json.Unmarshal(body, &issue); err != nil {
		return nil, fmt.Errorf("decode updated issue: %w", err)
	}
	if issue.GroupID == "" {
		var wrapped struct {
			Issue model.IssueGroup `json:"issue"`
		}
		if err := json.Unmarshal(body, &wrapped); err == nil && wrapped.Issue.GroupID != "" {
			issue = wrapped.Issue
		}
	}
	return &issue, nil
}

// GetEvent retrieves a full event payload and attachment metadata from GET /v1/events/{event_id}.
func (c *Client) GetEvent(ctx context.Context, eventID string) (*model.EventRecord, error) {
	path := "/v1/events/" + url.PathEscape(eventID)
	var event model.EventRecord
	if err := c.getJSON(ctx, path, nil, &event); err != nil {
		return nil, err
	}
	return &event, nil
}

// GetAttachment downloads an attachment's raw bytes from GET /v1/events/{event_id}/attachments/{name}.
func (c *Client) GetAttachment(ctx context.Context, eventID, filename string) (*model.AttachmentMeta, []byte, error) {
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

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read attachment %q: %w", filename, err)
	}

	checksum := resp.Header.Get("X-Attachment-SHA256")
	if checksum == "" {
		sum := sha256.Sum256(data)
		checksum = hex.EncodeToString(sum[:])
	}

	meta := &model.AttachmentMeta{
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
func (c *Client) QueryFeedback(ctx context.Context, query model.FeedbackQuery) ([]model.FeedbackRecord, error) {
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
	return decodeSlice[model.FeedbackRecord](body, "feedback", "items")
}

// QueryTransactions retrieves performance transactions from GET /v1/transactions.
func (c *Client) QueryTransactions(ctx context.Context, query model.TransactionQuery) ([]model.TransactionRecord, error) {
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
	return decodeSlice[model.TransactionRecord](body, "transactions", "items")
}

// GetTrace retrieves correlated transactions, logs, and events from GET /v1/traces/{trace_id}.
func (c *Client) GetTrace(ctx context.Context, traceID string) (*model.TraceBundle, error) {
	path := "/v1/traces/" + url.PathEscape(traceID)
	var bundle model.TraceBundle
	if err := c.getJSON(ctx, path, nil, &bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}

// QuerySessions retrieves hourly release-health session rollups from GET /v1/sessions.
func (c *Client) QuerySessions(ctx context.Context, query model.SessionQuery) ([]model.SessionRollup, error) {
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
	return decodeSlice[model.SessionRollup](body, "sessions", "items")
}

// GetAlerts retrieves current alert rule states and transition history from GET /v1/alerts.
func (c *Client) GetAlerts(ctx context.Context, historyLimit int) (*model.AlertsSnapshot, error) {
	params := url.Values{}
	if historyLimit > 0 {
		params.Set("limit", strconv.Itoa(historyLimit))
	}
	var snapshot model.AlertsSnapshot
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
func (c *Client) CreateEnrollCode(ctx context.Context, label string) (model.EnrollResponse, error) {
	payload, err := json.Marshal(model.EnrollRequest{
		Label: strings.TrimSpace(label),
	})
	if err != nil {
		return model.EnrollResponse{}, fmt.Errorf("encode enroll code request: %w", err)
	}

	body, err := c.doAdminReadAll(ctx, http.MethodPost, "/v1/enroll", nil, bytes.NewReader(payload))
	if err != nil {
		return model.EnrollResponse{}, err
	}

	var response model.EnrollResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return model.EnrollResponse{}, fmt.Errorf("decode response /v1/enroll: %w", err)
	}
	if response.Grants == nil {
		response.Grants = []string{}
	}
	return response, nil
}

// ClaimEnrollCode redeems a single-use enrollment code via POST /v1/enroll/claim
// without Bearer authentication and returns the newly enrolled device and bearer token.
func (c *Client) ClaimEnrollCode(ctx context.Context, code, displayName string) (model.ClaimedDevice, error) {
	payload, err := json.Marshal(model.EnrollClaimRequest{
		Code:        code,
		DisplayName: displayName,
	})
	if err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("encode enroll claim request: %w", err)
	}

	body, err := c.doReadAllWithToken(ctx, http.MethodPost, "/v1/enroll/claim", nil, bytes.NewReader(payload), "")
	if err != nil {
		return model.ClaimedDevice{}, err
	}

	var wire model.EnrollClaimResponse
	if err := json.Unmarshal(body, &wire); err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("decode response /v1/enroll/claim: %w", err)
	}
	if wire.DeviceID == "" {
		var nested model.ClaimedDevice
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
	return model.ClaimedDevice{
		Device: model.Device{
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
func (c *Client) ListDevices(ctx context.Context) ([]model.Device, error) {
	body, err := c.doAdminReadAll(ctx, http.MethodGet, "/v1/devices", nil, nil)
	if err != nil {
		return nil, err
	}
	devices, err := decodeSlice[model.Device](body, "devices", "items")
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
func (c *Client) RegisterPushToken(ctx context.Context, pushToken, environment string) (model.DevicePushResponse, error) {
	if strings.TrimSpace(pushToken) == "" {
		return model.DevicePushResponse{}, errors.New("observe client: push token is required (use ClearPushToken to unregister)")
	}
	return c.postDevicePush(ctx, model.DevicePushRequest{
		PushToken:   pushToken,
		Environment: environment,
	})
}

// ClearPushToken clears the calling enrolled device's APNs push token registration
// via POST /v1/devices/push.
func (c *Client) ClearPushToken(ctx context.Context) error {
	_, err := c.postDevicePush(ctx, model.DevicePushRequest{
		PushToken: "",
	})
	return err
}

func (c *Client) postDevicePush(ctx context.Context, request model.DevicePushRequest) (model.DevicePushResponse, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return model.DevicePushResponse{}, fmt.Errorf("encode device push request: %w", err)
	}

	body, err := c.doReadAll(ctx, http.MethodPost, "/v1/devices/push", nil, bytes.NewReader(payload))
	if err != nil {
		return model.DevicePushResponse{}, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return model.DevicePushResponse{}, nil
	}

	var response model.DevicePushResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return model.DevicePushResponse{}, fmt.Errorf("decode response /v1/devices/push: %w", err)
	}
	return response, nil
}

func encodeLogQuery(query model.LogQuery) url.Values {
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
	if len(query.Levels) > 0 {
		params.Set("level", strings.Join(query.Levels, ","))
	}
	if query.Service != "" {
		params.Set("service", query.Service)
	}
	if query.ServerID != "" {
		params.Set("server_id", query.ServerID)
	}
	if query.Environment != "" {
		params.Set("env", query.Environment)
	}
	if query.Release != "" {
		params.Set("release", query.Release)
	}
	if query.TraceID != "" {
		params.Set("trace_id", query.TraceID)
	}
	if len(query.Attributes) > 0 {
		for _, key := range sortedMapKeys(query.Attributes) {
			params.Add("attr", key+"="+query.Attributes[key])
		}
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Cursor > 0 {
		params.Set("cursor", strconv.FormatInt(query.Cursor, 10))
	}
	return params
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

	data, err := io.ReadAll(resp.Body)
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
