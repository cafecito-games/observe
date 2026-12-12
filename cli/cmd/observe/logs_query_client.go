// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

// cliLogQuery mirrors client.LogQuery with a string cursor so the CLI remains
// buildable with GOWORK=off before sdk/go cuts a new module tag containing
// string LogQuery.Cursor and LogPage.NextCursor.
type cliLogQuery struct {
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
	Limit       int
	Cursor      string
}

// cliLogPage mirrors client.LogPage with an opaque string continuation cursor
// and backward-compatible decoding of legacy integer cursors from older servers.
type cliLogPage struct {
	Logs       []client.LogRecord `json:"logs"`
	NextCursor string             `json:"next_cursor,omitempty"`
	HasMore    bool               `json:"has_more"`
}

func (p *cliLogPage) UnmarshalJSON(data []byte) error {
	type wireLogPage struct {
		Logs       []client.LogRecord `json:"logs"`
		NextCursor json.RawMessage    `json:"next_cursor,omitempty"`
		HasMore    bool               `json:"has_more"`
	}
	var wire wireLogPage
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	nextCursor, err := decodeCLILogCursor(wire.NextCursor)
	if err != nil {
		return err
	}
	p.Logs = wire.Logs
	p.NextCursor = nextCursor
	p.HasMore = wire.HasMore
	return nil
}

func decodeCLILogCursor(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var cursor string
		if err := json.Unmarshal(trimmed, &cursor); err != nil {
			return "", fmt.Errorf("invalid log next_cursor: %w", err)
		}
		return cursor, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return "", fmt.Errorf("invalid log next_cursor: expected string or non-negative integer")
	}
	parsed, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil || parsed < 0 {
		return "", fmt.Errorf("invalid numeric log next_cursor %q", num.String())
	}
	if parsed == 0 {
		return "", nil
	}
	return strconv.FormatInt(parsed, 10), nil
}

func encodeCLILogQuery(query cliLogQuery) url.Values {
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
		keys := make([]string, 0, len(query.Attributes))
		for key := range query.Attributes {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			params.Add("attr", key+"="+query.Attributes[key])
		}
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Cursor != "" {
		params.Set("cursor", query.Cursor)
	}
	return params
}

func (app *cliApp) queryLogsPage(ctx context.Context, query cliLogQuery) (*cliLogPage, error) {
	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}

	targetURL := strings.TrimRight(strings.TrimSpace(app.url), "/")
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required", envObserveURL)
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}

	page, err := doCLILogQuery(ctx, app.httpClient, targetURL, strings.TrimSpace(app.token), query)
	if err != nil {
		return nil, runtimeError(err)
	}
	return page, nil
}

func doCLILogQuery(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	token string,
	query cliLogQuery,
) (*cliLogPage, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/logs"
	if params := encodeCLILogQuery(query); len(params) > 0 {
		endpoint += "?" + params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build logs query request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request GET /v1/logs: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, client.DefaultMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read GET /v1/logs response: %w", err)
	}
	if int64(len(body)) > client.DefaultMaxResponseBytes {
		return nil, fmt.Errorf("GET /v1/logs response exceeds %d bytes", client.DefaultMaxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodeCLIAPIError(resp.StatusCode, body)
	}

	var page cliLogPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decode GET /v1/logs response: %w", err)
	}
	if page.Logs == nil {
		page.Logs = []client.LogRecord{}
	}
	return &page, nil
}
