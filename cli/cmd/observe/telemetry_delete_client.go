// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type cliMetricDeleteFilter struct {
	Project     string
	Name        string
	Environment string
	Release     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

type cliMetricDeleteResult struct {
	DryRun                              bool             `json:"dry_run"`
	ProjectID                           string           `json:"project_id"`
	SeriesMatched                       int              `json:"series_matched"`
	SeriesPruned                        int              `json:"series_pruned"`
	Buckets10sDeleted                   int64            `json:"buckets_10s_deleted"`
	Buckets1mDeleted                    int64            `json:"buckets_1m_deleted"`
	PartitionsAffected                  int              `json:"partitions_affected"`
	CoarseBucketsDeleted                map[string]int64 `json:"coarse_buckets_deleted,omitempty"`
	CoarseBucketsRebuilt                map[string]int64 `json:"coarse_buckets_rebuilt,omitempty"`
	CoarseBucketsDestroyedUnrebuildable map[string]int64 `json:"coarse_buckets_destroyed_unrebuildable,omitempty"`
	RollupPeriodsAffected               int              `json:"rollup_periods_affected"`
}

type cliLogDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

type cliLogDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	ProjectID          string `json:"project_id"`
	LogsDeleted        int64  `json:"logs_deleted"`
	PartitionsAffected int    `json:"partitions_affected"`
}

type cliEventDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

type cliEventDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	ProjectID          string `json:"project_id"`
	EventsDeleted      int64  `json:"events_deleted"`
	AttachmentsDeleted int64  `json:"attachments_deleted"`
	IssueGroupsDeleted int    `json:"issue_groups_deleted"`
	IssueGroupsUpdated int    `json:"issue_groups_updated"`
	PartitionsAffected int    `json:"partitions_affected"`
}

type cliTraceDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

type cliTraceDeleteResult struct {
	DryRun              bool   `json:"dry_run"`
	ProjectID           string `json:"project_id"`
	TransactionsDeleted int64  `json:"transactions_deleted"`
	PartitionsAffected  int    `json:"partitions_affected"`
}

type cliIssueDeleteOptions struct {
	Project string
	DryRun  bool
}

type cliIssueDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	GroupID            string `json:"group_id"`
	ProjectID          string `json:"project_id"`
	Deleted            bool   `json:"deleted"`
	EventsDeleted      int64  `json:"events_deleted"`
	AttachmentsDeleted int64  `json:"attachments_deleted"`
	PartitionsAffected int    `json:"partitions_affected"`
}

type telemetryDeleteClient struct {
	baseURL    string
	adminToken string
	httpClient *http.Client
}

func (app *cliApp) newTelemetryDeleteClient() (*telemetryDeleteClient, error) {
	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}
	adminToken := strings.TrimSpace(app.adminToken)
	if adminToken == "" {
		return nil, usageError("admin token is required: pass --admin-token or set %s", envObserveAdminToken)
	}
	targetURL := strings.TrimRight(strings.TrimSpace(app.url), "/")
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required when --db is not set", envObserveURL)
	}
	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &telemetryDeleteClient{
		baseURL:    targetURL,
		adminToken: adminToken,
		httpClient: httpClient,
	}, nil
}

func (c *telemetryDeleteClient) doDelete(ctx context.Context, path string, params url.Values, out any) error {
	endpoint := c.baseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build delete request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.adminToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w", http.MethodDelete, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	const maxResponseBytes = 4 << 20 // 4 MiB
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}
	if int64(len(body)) > maxResponseBytes {
		return errors.New("delete response exceeded maximum size")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeCLIAPIError(resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode delete response: %w", err)
	}
	return nil
}

func decodeCLIAPIError(statusCode int, body []byte) error {
	var problem struct {
		Detail string `json:"detail"`
		Title  string `json:"title"`
		Error  string `json:"error"`
	}
	message := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &problem) == nil {
		switch {
		case strings.TrimSpace(problem.Detail) != "":
			message = strings.TrimSpace(problem.Detail)
		case strings.TrimSpace(problem.Error) != "":
			message = strings.TrimSpace(problem.Error)
		case strings.TrimSpace(problem.Title) != "":
			message = strings.TrimSpace(problem.Title)
		}
	}
	return &client.APIError{
		StatusCode: statusCode,
		Message:    message,
		Body:       string(body),
	}
}

func (c *telemetryDeleteClient) deleteMetrics(ctx context.Context, filter cliMetricDeleteFilter) (*cliMetricDeleteResult, error) {
	params := url.Values{}
	params.Set("project", filter.Project)
	if filter.Name != "" {
		params.Set("name", filter.Name)
	}
	if filter.Environment != "" {
		params.Set("environment", filter.Environment)
	}
	if filter.Release != "" {
		params.Set("release", filter.Release)
	}
	setCLIDeleteTimeAndDryRun(params, filter.From, filter.To, filter.DryRun)

	var result cliMetricDeleteResult
	if err := c.doDelete(ctx, "/v1/metrics", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *telemetryDeleteClient) deleteLogs(ctx context.Context, filter cliLogDeleteFilter) (*cliLogDeleteResult, error) {
	params := buildCLIScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	var result cliLogDeleteResult
	if err := c.doDelete(ctx, "/v1/logs", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *telemetryDeleteClient) deleteEvents(ctx context.Context, filter cliEventDeleteFilter) (*cliEventDeleteResult, error) {
	params := buildCLIScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	var result cliEventDeleteResult
	if err := c.doDelete(ctx, "/v1/events", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *telemetryDeleteClient) deleteTraces(ctx context.Context, filter cliTraceDeleteFilter) (*cliTraceDeleteResult, error) {
	params := buildCLIScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	var result cliTraceDeleteResult
	if err := c.doDelete(ctx, "/v1/traces", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *telemetryDeleteClient) deleteIssue(ctx context.Context, groupID string, options cliIssueDeleteOptions) (*cliIssueDeleteResult, error) {
	params := url.Values{}
	if options.Project != "" {
		params.Set("project", options.Project)
	}
	if options.DryRun {
		params.Set("dry_run", "true")
	}
	path := "/v1/issues/" + url.PathEscape(groupID)
	var result cliIssueDeleteResult
	if err := c.doDelete(ctx, path, params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func buildCLIScopedDeleteParams(
	project, environment, release, service string,
	from, to time.Time,
	dryRun bool,
) url.Values {
	params := url.Values{}
	params.Set("project", project)
	if environment != "" {
		params.Set("environment", environment)
	}
	if release != "" {
		params.Set("release", release)
	}
	if service != "" {
		params.Set("service", service)
	}
	setCLIDeleteTimeAndDryRun(params, from, to, dryRun)
	return params
}

func setCLIDeleteTimeAndDryRun(params url.Values, from, to time.Time, dryRun bool) {
	if !from.IsZero() {
		params.Set("from", from.UTC().Format(time.RFC3339Nano))
	}
	if !to.IsZero() {
		params.Set("to", to.UTC().Format(time.RFC3339Nano))
	}
	if dryRun {
		params.Set("dry_run", "true")
	}
}
