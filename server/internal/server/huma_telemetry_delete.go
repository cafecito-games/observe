// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type deleteMetricsInput struct {
	Project     string                   `query:"project" required:"true" minLength:"1" doc:"Project ID or slug to scope the delete to (required)."`
	Name        string                   `query:"name" doc:"Exact metric name to delete."`
	Env         string                   `query:"env" doc:"Filter by environment name (returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions from the beginning."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions up to the latest."`
	DryRun      rawQueryParam[bool]      `query:"dry_run" doc:"Preview deletion counts without removing data (defaults to false)."`
}

type deleteMetricsOutput struct {
	Body *model.MetricDeleteResult
}

type deleteLogsInput struct {
	Project     string                   `query:"project" required:"true" minLength:"1" doc:"Project ID or slug to scope the delete to (required)."`
	Env         string                   `query:"env" doc:"Filter by environment name (returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string."`
	Service     string                   `query:"service" doc:"Filter by service name."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions from the beginning."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions up to the latest."`
	DryRun      rawQueryParam[bool]      `query:"dry_run" doc:"Preview deletion counts without removing data (defaults to false)."`
}

type deleteLogsOutput struct {
	Body *model.LogDeleteResult
}

type deleteEventsInput struct {
	Project     string                   `query:"project" required:"true" minLength:"1" doc:"Project ID or slug to scope the delete to (required)."`
	Env         string                   `query:"env" doc:"Filter by environment name (returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string."`
	Service     string                   `query:"service" doc:"Filter by service name."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions from the beginning."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions up to the latest."`
	DryRun      rawQueryParam[bool]      `query:"dry_run" doc:"Preview deletion counts without removing data (defaults to false)."`
}

type deleteEventsOutput struct {
	Body *model.EventDeleteResult
}

type deleteTracesInput struct {
	Project     string                   `query:"project" required:"true" minLength:"1" doc:"Project ID or slug to scope the delete to (required)."`
	Env         string                   `query:"env" doc:"Filter by environment name (returns 400 if both env and environment are supplied with different values)."`
	Environment string                   `query:"environment" doc:"Alias for env (returns 400 if both env and environment are supplied with different values)."`
	Release     string                   `query:"release" doc:"Filter by release version string."`
	Service     string                   `query:"service" doc:"Filter by service name."`
	From        rawQueryParam[time.Time] `query:"from" format:"date-time" doc:"Inclusive start timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions from the beginning."`
	To          rawQueryParam[time.Time] `query:"to" format:"date-time" doc:"Inclusive end timestamp (RFC 3339 with optional nanoseconds, or Unix epoch seconds). Omit to include all partitions up to the latest."`
	DryRun      rawQueryParam[bool]      `query:"dry_run" doc:"Preview deletion counts without removing data (defaults to false)."`
}

type deleteTracesOutput struct {
	Body *model.TraceDeleteResult
}

type deleteIssueInput struct {
	GroupID string              `path:"group_id" minLength:"1" doc:"Fingerprinted issue group identifier."`
	Project string              `query:"project" doc:"Optional project ID or slug guard; returns 404 if the issue belongs to a different project."`
	DryRun  rawQueryParam[bool] `query:"dry_run" doc:"Preview deletion counts without removing data (defaults to false)."`
}

type deleteIssueOutput struct {
	Body *model.IssueDeleteResult
}

func (s *Server) registerTelemetryDeleteHumaOperations(api huma.API) {
	adminAuth := huma.Middlewares{s.humaAdminAuth(api)}
	adminDeleteErrors := []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotImplemented,
	}

	huma.Register(api, huma.Operation{
		OperationID:        "deleteMetrics",
		Method:             http.MethodDelete,
		Path:               "/v1/metrics",
		Summary:            "Delete ingested metrics",
		Description:        "Deletes ingested metric buckets matching a project and at least one selector (name, environment, or release), optionally bounded by a time range. Matched series with zero remaining points across all partitions are pruned from metric_series. Requires admin_token.",
		Tags:               []string{"Metrics"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors:             adminDeleteErrors,
	}, s.humaDeleteMetrics)

	huma.Register(api, huma.Operation{
		OperationID:        "deleteLogs",
		Method:             http.MethodDelete,
		Path:               "/v1/logs",
		Summary:            "Delete ingested logs",
		Description:        "Deletes ingested log records matching a project and at least one selector (environment, release, or service), optionally bounded by a time range, keeping the FTS5 search index synchronized. Requires admin_token.",
		Tags:               []string{"Logs"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors:             adminDeleteErrors,
	}, s.humaDeleteLogs)

	huma.Register(api, huma.Operation{
		OperationID:        "deleteEvents",
		Method:             http.MethodDelete,
		Path:               "/v1/events",
		Summary:            "Delete ingested error events",
		Description:        "Deletes ingested error events and their attachments matching a project and at least one selector (environment, release, or service), optionally bounded by a time range, and removes or recomputes affected issue groups. Requires admin_token.",
		Tags:               []string{"Issues"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors:             adminDeleteErrors,
	}, s.humaDeleteEvents)

	huma.Register(api, huma.Operation{
		OperationID:        "deleteTraces",
		Method:             http.MethodDelete,
		Path:               "/v1/traces",
		Summary:            "Delete ingested traces",
		Description:        "Deletes ingested performance transactions matching a project and at least one selector (environment, release, or service), optionally bounded by a time range. Requires admin_token.",
		Tags:               []string{"Traces"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors:             adminDeleteErrors,
	}, s.humaDeleteTraces)

	huma.Register(api, huma.Operation{
		OperationID:        "deleteIssue",
		Method:             http.MethodDelete,
		Path:               "/v1/issues/{group_id}",
		Summary:            "Delete an issue group and its events",
		Description:        "Permanently deletes an issue group, its GitHub links, and all of its events and attachments across all daily partitions. Requires admin_token.",
		Tags:               []string{"Issues"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
		},
	}, s.humaDeleteIssue)
}

func (s *Server) humaDeleteMetrics(ctx context.Context, input *deleteMetricsInput) (*deleteMetricsOutput, error) {
	project := strings.TrimSpace(input.Project)
	if project == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	environment, err := resolveEnvAliasParam(input.Env, input.Environment)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	name := strings.TrimSpace(input.Name)
	release := strings.TrimSpace(input.Release)
	if name == "" && environment == "" && release == "" {
		return nil, huma.Error400BadRequest("at least one of name, environment, or release is required")
	}
	fromTime, toTime, err := parseDeleteTimeWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	dryRun, err := parseOptionalBoolParam(input.DryRun.Raw, "dry_run")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project:     project,
		Name:        name,
		Environment: environment,
		Release:     release,
		From:        fromTime,
		To:          toTime,
		DryRun:      dryRun,
	})
	if err != nil {
		return nil, mapTelemetryDeleteError(err)
	}
	return &deleteMetricsOutput{Body: result}, nil
}

func (s *Server) humaDeleteLogs(ctx context.Context, input *deleteLogsInput) (*deleteLogsOutput, error) {
	project := strings.TrimSpace(input.Project)
	if project == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	environment, err := resolveEnvAliasParam(input.Env, input.Environment)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	release := strings.TrimSpace(input.Release)
	service := strings.TrimSpace(input.Service)
	if environment == "" && release == "" && service == "" {
		return nil, huma.Error400BadRequest("at least one of environment, release, or service is required")
	}
	fromTime, toTime, err := parseDeleteTimeWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	dryRun, err := parseOptionalBoolParam(input.DryRun.Raw, "dry_run")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.DeleteLogs(ctx, model.LogDeleteFilter{
		Project:     project,
		Environment: environment,
		Release:     release,
		Service:     service,
		From:        fromTime,
		To:          toTime,
		DryRun:      dryRun,
	})
	if err != nil {
		return nil, mapTelemetryDeleteError(err)
	}
	return &deleteLogsOutput{Body: result}, nil
}

func (s *Server) humaDeleteEvents(ctx context.Context, input *deleteEventsInput) (*deleteEventsOutput, error) {
	project := strings.TrimSpace(input.Project)
	if project == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	environment, err := resolveEnvAliasParam(input.Env, input.Environment)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	release := strings.TrimSpace(input.Release)
	service := strings.TrimSpace(input.Service)
	if environment == "" && release == "" && service == "" {
		return nil, huma.Error400BadRequest("at least one of environment, release, or service is required")
	}
	fromTime, toTime, err := parseDeleteTimeWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	dryRun, err := parseOptionalBoolParam(input.DryRun.Raw, "dry_run")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     project,
		Environment: environment,
		Release:     release,
		Service:     service,
		From:        fromTime,
		To:          toTime,
		DryRun:      dryRun,
	})
	if err != nil {
		return nil, mapTelemetryDeleteError(err)
	}
	return &deleteEventsOutput{Body: result}, nil
}

func (s *Server) humaDeleteTraces(ctx context.Context, input *deleteTracesInput) (*deleteTracesOutput, error) {
	project := strings.TrimSpace(input.Project)
	if project == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	environment, err := resolveEnvAliasParam(input.Env, input.Environment)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	release := strings.TrimSpace(input.Release)
	service := strings.TrimSpace(input.Service)
	if environment == "" && release == "" && service == "" {
		return nil, huma.Error400BadRequest("at least one of environment, release, or service is required")
	}
	fromTime, toTime, err := parseDeleteTimeWindow(input.From.Raw, input.To.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	dryRun, err := parseOptionalBoolParam(input.DryRun.Raw, "dry_run")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.DeleteTraces(ctx, model.TraceDeleteFilter{
		Project:     project,
		Environment: environment,
		Release:     release,
		Service:     service,
		From:        fromTime,
		To:          toTime,
		DryRun:      dryRun,
	})
	if err != nil {
		return nil, mapTelemetryDeleteError(err)
	}
	return &deleteTracesOutput{Body: result}, nil
}

func (s *Server) humaDeleteIssue(ctx context.Context, input *deleteIssueInput) (*deleteIssueOutput, error) {
	groupID := strings.TrimSpace(input.GroupID)
	if groupID == "" {
		return nil, huma.Error400BadRequest("group_id is required")
	}
	dryRun, err := parseOptionalBoolParam(input.DryRun.Raw, "dry_run")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	result, err := s.store.DeleteIssue(ctx, groupID, model.IssueDeleteOptions{
		Project: strings.TrimSpace(input.Project),
		DryRun:  dryRun,
	})
	if err != nil {
		return nil, mapTelemetryDeleteError(err)
	}
	return &deleteIssueOutput{Body: result}, nil
}

func resolveEnvAliasParam(rawEnv, rawEnvironment string) (string, error) {
	envVal := strings.TrimSpace(rawEnv)
	environmentVal := strings.TrimSpace(rawEnvironment)
	if envVal != "" && environmentVal != "" && envVal != environmentVal {
		return "", errors.New("conflicting 'env' and 'environment' query parameters")
	}
	if environmentVal != "" {
		return environmentVal, nil
	}
	return envVal, nil
}

func parseDeleteTimeWindow(rawFrom, rawTo string) (time.Time, time.Time, error) {
	var fromTime, toTime time.Time
	if strings.TrimSpace(rawFrom) != "" {
		parsed, err := parseQueryTime(rawFrom)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid 'from': %w", err)
		}
		fromTime = parsed
	}
	if strings.TrimSpace(rawTo) != "" {
		parsed, err := parseQueryTime(rawTo)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid 'to': %w", err)
		}
		toTime = parsed
	}
	if !fromTime.IsZero() && !toTime.IsZero() && toTime.Before(fromTime) {
		return time.Time{}, time.Time{}, errors.New("'to' must not be before 'from'")
	}
	return fromTime, toTime, nil
}

func parseOptionalBoolParam(raw, name string) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(trimmed)
	if err != nil {
		return false, fmt.Errorf("invalid %q: expected boolean", name)
	}
	return parsed, nil
}

func mapTelemetryDeleteError(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return huma.Error404NotFound("issue not found")
	}
	if errors.Is(err, storage.ErrReadOnly) {
		return huma.Error403Forbidden("storage is read-only")
	}
	return huma.Error500InternalServerError(err.Error())
}
