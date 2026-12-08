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
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/diagnostics"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type getIssueDiagnosticBundleInput struct {
	GroupID            string              `path:"group_id" minLength:"1" doc:"Fingerprinted issue group identifier."`
	EventLimit         rawQueryParam[int]  `query:"event_limit" minimum:"0" maximum:"100" doc:"Maximum recent events to inspect (<= 0 defaults to 20, capped at 100)."`
	IncludeLogs        rawQueryParam[bool] `query:"include_logs" doc:"Whether to include correlated logs (logs matching trace_id and surrounding service/server logs; defaults to true). Does not disable the correlated trace waterfall."`
	IncludeAttachments rawQueryParam[bool] `query:"include_attachments" doc:"Whether to include attachment metadata and bounded UTF-8 text excerpts (defaults to true)."`
	Note               string              `query:"note" maxLength:"8192" doc:"Optional human triage notes to prepend at the top of the rendered Markdown report."`
}

type getIssueDiagnosticBundleOutput struct {
	Body *model.IssueDiagnosticBundle
}

func (s *Server) registerDiagnosticHumaOperations(api huma.API, queryAuth huma.Middlewares) {
	huma.Register(api, huma.Operation{
		OperationID:        "getIssueDiagnosticBundle",
		Method:             http.MethodGet,
		Path:               "/v1/issues/{group_id}/diagnostic-bundle",
		Summary:            "Get agent-ready diagnostic bundle for an issue",
		Description:        "Assembles a scrubbed, size-budgeted diagnostic bundle and deterministic GitHub-flavored Markdown report for an issue group, combining stack traces, correlated traces, surrounding logs, feedback, attachment metadata/excerpts, release health, and follow-up CLI commands.",
		Tags:               []string{"Issues"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
		},
	}, s.humaGetIssueDiagnosticBundle)
}

func (s *Server) humaGetIssueDiagnosticBundle(
	ctx context.Context,
	input *getIssueDiagnosticBundleInput,
) (*getIssueDiagnosticBundleOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	groupID := strings.TrimSpace(input.GroupID)
	if groupID == "" {
		return nil, huma.Error400BadRequest("group_id is required")
	}

	eventLimit, err := parseOptionalNonNegativeInt(input.EventLimit.Raw, "event_limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	includeLogs, err := parseOptionalBool(input.IncludeLogs.Raw, "include_logs")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	includeAttachments, err := parseOptionalBool(input.IncludeAttachments.Raw, "include_attachments")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	if utf8.RuneCountInString(input.Note) > diagnostics.MaxQueryNoteChars {
		return nil, huma.Error400BadRequest(fmt.Sprintf("query parameter 'note' exceeds maximum length of %d characters", diagnostics.MaxQueryNoteChars))
	}

	bundle, err := diagnostics.Build(ctx, s.store, groupID, diagnostics.Options{
		EventLimit:         eventLimit,
		IncludeLogs:        includeLogs,
		IncludeAttachments: includeAttachments,
		AdditionalNotes:    input.Note,
	})
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &getIssueDiagnosticBundleOutput{Body: bundle}, nil
}

func parseOptionalBool(raw, paramName string) (*bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseBool(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid '%s': %q", paramName, trimmed)
	}
	return &parsed, nil
}
