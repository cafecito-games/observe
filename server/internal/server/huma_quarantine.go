// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type listQuarantineSamplesInput struct {
	Project string             `query:"project" doc:"Project ID or slug to filter quarantined samples by."`
	Limit   rawQueryParam[int] `query:"limit" minimum:"1" maximum:"500" doc:"Maximum quarantined samples to return (1..500; defaults to 50)."`
}

type quarantineListResponse struct {
	Samples            []model.QuarantineSample `json:"samples" doc:"Non-expired scrubbed quarantined telemetry samples ordered newest-first."`
	UsedBytesByProject map[string]int64         `json:"used_bytes_by_project" doc:"Current non-expired quarantined payload bytes stored per project ID."`
}

type listQuarantineSamplesOutput struct {
	Body quarantineListResponse
}

func (s *Server) registerQuarantineHumaOperations(api huma.API, queryAuth huma.Middlewares) {
	huma.Register(api, huma.Operation{
		OperationID:        "listQuarantineSamples",
		Method:             http.MethodGet,
		Path:               "/v1/quarantine",
		Summary:            "List quarantined suspect telemetry samples",
		Description:        "Returns non-expired scrubbed suspect telemetry samples isolated by per-project anomaly quarantine rules, ordered newest-first, along with per-project quarantine byte usage.",
		Tags:               []string{"System"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaListQuarantineSamples)
}

func (s *Server) humaListQuarantineSamples(
	ctx context.Context,
	input *listQuarantineSamplesInput,
) (*listQuarantineSamplesOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	limit := storage.DefaultQuarantineListLimit
	if rawLimit := strings.TrimSpace(input.Limit.Raw); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > storage.MaxQuarantineListLimit {
			return nil, huma.Error400BadRequest("query parameter 'limit' must be an integer between 1 and 500")
		}
		limit = parsed
	}

	projectFilter := strings.TrimSpace(input.Project)
	if projectFilter != "" && s.cfg != nil {
		projectFilter = s.cfg.ResolveProjectID(projectFilter)
	}

	now := s.anomalyQuarantineNow()
	samples, err := s.store.ListQuarantineSamples(ctx, projectFilter, limit, now)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if samples == nil {
		samples = []model.QuarantineSample{}
	}

	usedByProject, err := s.store.QuarantineUsedBytes(ctx, projectFilter, now)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if usedByProject == nil {
		usedByProject = map[string]int64{}
	}

	return &listQuarantineSamplesOutput{
		Body: quarantineListResponse{
			Samples:            samples,
			UsedBytesByProject: usedByProject,
		},
	}, nil
}
