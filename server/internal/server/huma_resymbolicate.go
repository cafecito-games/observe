// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type resymbolicateEventsRequest struct {
	Project  string                      `json:"project,omitempty" doc:"Optional project ID or slug to filter by."`
	Release  string                      `json:"release,omitempty" doc:"Optional release version to filter by."`
	Statuses []model.SymbolicationStatus `json:"statuses,omitempty" enum:"missing_symbols,partial,failed" doc:"Optional symbolication statuses to repair (defaults to missing_symbols, partial, failed). Already-symbolicated events are never modified."`
	DryRun   bool                        `json:"dry_run,omitempty" doc:"When true, previews resymbolication without modifying stored events or issue groups."`
}

type resymbolicateEventsInput struct {
	Body resymbolicateEventsRequest
}

type resymbolicateEventsOutput struct {
	Body model.ResymbolicateEventsResult
}

func (s *Server) registerResymbolicateHumaOperations(api huma.API) {
	queryAuth := huma.Middlewares{s.humaQueryOrDeviceAuth(api, model.DeviceGrantQuery)}

	huma.Register(api, huma.Operation{
		OperationID: "resymbolicateEvents",
		Method:      http.MethodPost,
		Path:        "/v1/events/resymbolicate",
		Summary:     "Resymbolicate stored native events",
		Description: "Re-runs the server's native symbolication and fingerprinting enrichment stage on stored events with repairable symbolication statuses (`missing_symbols`, `partial`, `failed`), updates resolved frames and issue group assignments, and reports moved events and abandoned issue groups. Already-`symbolicated` events are never modified.",
		Tags:        []string{"Events"},
		Middlewares: queryAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
		},
	}, s.humaResymbolicateEvents)
}

func (s *Server) humaResymbolicateEvents(ctx context.Context, input *resymbolicateEventsInput) (*resymbolicateEventsOutput, error) {
	if s == nil || s.store == nil || s.symbolicator == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("resymbolication service is unavailable")
	}

	var projectID string
	if projectInput := strings.TrimSpace(input.Body.Project); projectInput != "" {
		project, ok := s.cfg.FindProject(projectInput)
		if !ok {
			return nil, huma.Error400BadRequest(fmt.Sprintf("unknown project %q", projectInput))
		}
		projectID = project.ID
	}

	for _, status := range input.Body.Statuses {
		normalized := model.SymbolicationStatus(strings.TrimSpace(string(status)))
		if !storage.IsRepairableSymbolicationStatus(normalized) {
			return nil, huma.Error400BadRequest(
				fmt.Sprintf("invalid resymbolicate status %q: must be one of missing_symbols, partial, failed", status),
			)
		}
	}

	result, err := s.store.ResymbolicateEvents(
		ctx,
		storage.ResymbolicateFilter{
			ProjectID: projectID,
			Release:   strings.TrimSpace(input.Body.Release),
			Statuses:  input.Body.Statuses,
			DryRun:    input.Body.DryRun,
		},
		func(enrichCtx context.Context, event *model.EventRecord) {
			s.symbolicator.EnrichEvent(enrichCtx, event)
		},
	)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &resymbolicateEventsOutput{Body: result}, nil
}
