// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MetricDeleteFilter selects ingested metric buckets to delete within a project.
type MetricDeleteFilter struct {
	Project     string
	Name        string
	Environment string
	Release     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// MetricDeleteResult reports the impact of a metric deletion or dry-run preview.
type MetricDeleteResult struct {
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

// LogDeleteFilter selects ingested log records to delete within a project.
type LogDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// LogDeleteResult reports the impact of a log deletion or dry-run preview.
type LogDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	ProjectID          string `json:"project_id"`
	LogsDeleted        int64  `json:"logs_deleted"`
	PartitionsAffected int    `json:"partitions_affected"`
}

// EventDeleteFilter selects ingested error events to delete within a project.
type EventDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// EventDeleteResult reports the impact of an event deletion or dry-run preview.
type EventDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	ProjectID          string `json:"project_id"`
	EventsDeleted      int64  `json:"events_deleted"`
	AttachmentsDeleted int64  `json:"attachments_deleted"`
	IssueGroupsDeleted int    `json:"issue_groups_deleted"`
	IssueGroupsUpdated int    `json:"issue_groups_updated"`
	PartitionsAffected int    `json:"partitions_affected"`
}

// TraceDeleteFilter selects ingested performance transactions to delete within a project.
type TraceDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// TraceDeleteResult reports the impact of a trace deletion or dry-run preview.
type TraceDeleteResult struct {
	DryRun              bool   `json:"dry_run"`
	ProjectID           string `json:"project_id"`
	TransactionsDeleted int64  `json:"transactions_deleted"`
	PartitionsAffected  int    `json:"partitions_affected"`
}

// IssueDeleteOptions configures deletion of a single issue group and its events.
type IssueDeleteOptions struct {
	Project string
	DryRun  bool
}

// IssueDeleteResult reports the impact of deleting an issue group or a dry-run preview.
type IssueDeleteResult struct {
	DryRun             bool   `json:"dry_run"`
	GroupID            string `json:"group_id"`
	ProjectID          string `json:"project_id"`
	Deleted            bool   `json:"deleted"`
	EventsDeleted      int64  `json:"events_deleted"`
	AttachmentsDeleted int64  `json:"attachments_deleted"`
	PartitionsAffected int    `json:"partitions_affected"`
}

// DeleteMetrics deletes ingested metric buckets matching filter via DELETE /v1/metrics
// authenticated with the configured admin token.
func (c *Client) DeleteMetrics(ctx context.Context, filter MetricDeleteFilter) (*MetricDeleteResult, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	project := strings.TrimSpace(filter.Project)
	if project == "" {
		return nil, errors.New("observe client: project is required")
	}
	name := strings.TrimSpace(filter.Name)
	environment := strings.TrimSpace(filter.Environment)
	release := strings.TrimSpace(filter.Release)
	if name == "" && environment == "" && release == "" {
		return nil, errors.New("observe client: at least one of name, environment, or release is required")
	}

	params := url.Values{}
	params.Set("project", project)
	if name != "" {
		params.Set("name", name)
	}
	if environment != "" {
		params.Set("environment", environment)
	}
	if release != "" {
		params.Set("release", release)
	}
	setDeleteTimeAndDryRunParams(params, filter.From, filter.To, filter.DryRun)

	body, err := c.doAdminReadAll(ctx, http.MethodDelete, "/v1/metrics", params, nil)
	if err != nil {
		return nil, err
	}
	var result MetricDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode metric delete response: %w", err)
	}
	return &result, nil
}

// DeleteLogs deletes ingested log records matching filter via DELETE /v1/logs
// authenticated with the configured admin token.
func (c *Client) DeleteLogs(ctx context.Context, filter LogDeleteFilter) (*LogDeleteResult, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	params, err := buildScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	if err != nil {
		return nil, err
	}

	body, err := c.doAdminReadAll(ctx, http.MethodDelete, "/v1/logs", params, nil)
	if err != nil {
		return nil, err
	}
	var result LogDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode log delete response: %w", err)
	}
	return &result, nil
}

// DeleteEvents deletes ingested error events matching filter via DELETE /v1/events
// authenticated with the configured admin token.
func (c *Client) DeleteEvents(ctx context.Context, filter EventDeleteFilter) (*EventDeleteResult, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	params, err := buildScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	if err != nil {
		return nil, err
	}

	body, err := c.doAdminReadAll(ctx, http.MethodDelete, "/v1/events", params, nil)
	if err != nil {
		return nil, err
	}
	var result EventDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode event delete response: %w", err)
	}
	return &result, nil
}

// DeleteTraces deletes ingested performance transactions matching filter via DELETE /v1/traces
// authenticated with the configured admin token.
func (c *Client) DeleteTraces(ctx context.Context, filter TraceDeleteFilter) (*TraceDeleteResult, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	params, err := buildScopedDeleteParams(filter.Project, filter.Environment, filter.Release, filter.Service, filter.From, filter.To, filter.DryRun)
	if err != nil {
		return nil, err
	}

	body, err := c.doAdminReadAll(ctx, http.MethodDelete, "/v1/traces", params, nil)
	if err != nil {
		return nil, err
	}
	var result TraceDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode trace delete response: %w", err)
	}
	return &result, nil
}

// DeleteIssue deletes an issue group and all of its events via DELETE /v1/issues/{group_id}
// authenticated with the configured admin token.
func (c *Client) DeleteIssue(ctx context.Context, groupID string, options IssueDeleteOptions) (*IssueDeleteResult, error) {
	if c.adminToken == "" {
		return nil, ErrAdminTokenRequired
	}
	trimmedID := strings.TrimSpace(groupID)
	if trimmedID == "" {
		return nil, errors.New("observe client: group_id is required")
	}

	params := url.Values{}
	if project := strings.TrimSpace(options.Project); project != "" {
		params.Set("project", project)
	}
	if options.DryRun {
		params.Set("dry_run", "true")
	}

	path := "/v1/issues/" + url.PathEscape(trimmedID)
	body, err := c.doAdminReadAll(ctx, http.MethodDelete, path, params, nil)
	if err != nil {
		return nil, err
	}
	var result IssueDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode issue delete response: %w", err)
	}
	return &result, nil
}

func buildScopedDeleteParams(
	rawProject, rawEnvironment, rawRelease, rawService string,
	from, to time.Time,
	dryRun bool,
) (url.Values, error) {
	project := strings.TrimSpace(rawProject)
	if project == "" {
		return nil, errors.New("observe client: project is required")
	}
	environment := strings.TrimSpace(rawEnvironment)
	release := strings.TrimSpace(rawRelease)
	service := strings.TrimSpace(rawService)
	if environment == "" && release == "" && service == "" {
		return nil, errors.New("observe client: at least one of environment, release, or service is required")
	}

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
	setDeleteTimeAndDryRunParams(params, from, to, dryRun)
	return params, nil
}

func setDeleteTimeAndDryRunParams(params url.Values, from, to time.Time, dryRun bool) {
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
