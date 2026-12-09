// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/dashboardstore"
	"github.com/cafecito-games/observe/server/internal/model"
)

type dashboardActorContextKey struct{}

type dashboardSummary struct {
	Name        string    `json:"name" doc:"Unique dashboard identifier."`
	Title       string    `json:"title" doc:"Dashboard display title."`
	Project     string    `json:"project,omitempty" doc:"Optional default project ID or slug."`
	Revision    int64     `json:"revision" doc:"Current monotonic integer revision."`
	UpdatedAt   time.Time `json:"updated_at" doc:"UTC timestamp when the dashboard was last updated."`
	UpdatedBy   string    `json:"updated_by" doc:"Device or token identity that performed the last write."`
	WidgetCount int       `json:"widget_count" doc:"Total number of widgets across all sections and rows."`
}

type dashboardListResponse struct {
	Dashboards []dashboardSummary `json:"dashboards" doc:"Stored dashboard summaries ordered by name."`
}

type dashboardListOutput struct {
	Body dashboardListResponse
}

type getDashboardInput struct {
	Name string `path:"name" minLength:"1" doc:"Dashboard name matching ^[a-z0-9][a-z0-9_-]{0,63}$."`
}

type dashboardRecord struct {
	Name      string              `json:"name" doc:"Unique dashboard identifier."`
	Revision  int64               `json:"revision" doc:"Monotonic integer revision incremented on every persisted write."`
	CreatedAt time.Time           `json:"created_at" doc:"UTC timestamp when the dashboard was first created."`
	UpdatedAt time.Time           `json:"updated_at" doc:"UTC timestamp when the dashboard was last updated."`
	UpdatedBy string              `json:"updated_by" doc:"Device or token identity that performed the last write."`
	Document  dashboard.Dashboard `json:"document" doc:"Migrated, validated dashboard document."`
}

type getDashboardOutput struct {
	Body *dashboardRecord
}

type putDashboardRequest struct {
	Revision *int64              `json:"revision,omitempty" minimum:"1" doc:"Expected current revision of the dashboard. Omit when creating a new board; echo the revision returned by getDashboard when updating."`
	Document dashboard.Dashboard `json:"document" doc:"Declarative dashboard document."`
}

type rawPutDashboardRequest struct {
	Revision *int64          `json:"revision,omitempty"`
	Document json.RawMessage `json:"document"`
}

type putDashboardInput struct {
	Name        string              `path:"name" minLength:"1" doc:"Dashboard name matching ^[a-z0-9][a-z0-9_-]{0,63}$."`
	DryRun      rawQueryParam[bool] `query:"dry_run" doc:"Preview validation and diff without persisting changes (defaults to false)."`
	ContentType string              `header:"Content-Type" hidden:"true"`
	RawBody     []byte
}

type dashboardWidgetChange struct {
	Section string               `json:"section" doc:"Section ID containing the widget."`
	Row     int                  `json:"row" doc:"Zero-based row index within the section."`
	Widget  int                  `json:"widget" doc:"Zero-based widget index within the row."`
	Type    dashboard.WidgetType `json:"type,omitempty" doc:"Widget visualization type."`
	Title   string               `json:"title,omitempty" doc:"Optional widget display title."`
}

type dashboardDiff struct {
	SectionsAdded   []string                `json:"sections_added" doc:"Section IDs added by this submission."`
	SectionsRemoved []string                `json:"sections_removed" doc:"Section IDs removed by this submission."`
	WidgetsAdded    []dashboardWidgetChange `json:"widgets_added" doc:"Widgets added by this submission."`
	WidgetsRemoved  []dashboardWidgetChange `json:"widgets_removed" doc:"Widgets removed by this submission."`
	WidgetsChanged  []dashboardWidgetChange `json:"widgets_changed" doc:"Widgets modified at an existing section, row, and widget position."`
}

type dashboardPutResponse struct {
	Name      string        `json:"name" doc:"Unique dashboard identifier."`
	Revision  int64         `json:"revision" doc:"Persisted revision (or projected next revision on dry run)."`
	DryRun    bool          `json:"dry_run" doc:"Whether this request was evaluated without persisting changes."`
	CreatedAt time.Time     `json:"created_at" doc:"UTC timestamp when the dashboard was created."`
	UpdatedAt time.Time     `json:"updated_at" doc:"UTC timestamp of this write (or preview timestamp on dry run)."`
	UpdatedBy string        `json:"updated_by" doc:"Device or token identity recorded for this write."`
	Diff      dashboardDiff `json:"diff" doc:"Structural diff of sections and widgets added, removed, and changed."`
}

type putDashboardOutput struct {
	Body dashboardPutResponse
}

type deleteDashboardInput struct {
	Name string `path:"name" minLength:"1" doc:"Dashboard name matching ^[a-z0-9][a-z0-9_-]{0,63}$."`
}

type dashboardDeleteResponse struct {
	Name    string `json:"name" doc:"Deleted dashboard name."`
	Deleted bool   `json:"deleted" doc:"Whether the dashboard was deleted."`
}

type deleteDashboardOutput struct {
	Body dashboardDeleteResponse
}

type dashboardConflictProblem struct {
	huma.ErrorModel
	Revision  int64      `json:"revision" doc:"Current stored revision of the dashboard (0 when absent)."`
	UpdatedAt *time.Time `json:"updated_at,omitempty" doc:"UTC timestamp when the current revision was last updated."`
	UpdatedBy string     `json:"updated_by,omitempty" doc:"Device or token identity that wrote the current revision."`
}

func newDashboardConflictProblem(conflict *dashboardstore.ConflictError) *dashboardConflictProblem {
	return &dashboardConflictProblem{
		ErrorModel: huma.ErrorModel{
			Title:  http.StatusText(http.StatusConflict),
			Status: http.StatusConflict,
			Detail: conflict.Error(),
		},
		Revision:  conflict.CurrentRevision,
		UpdatedAt: conflict.UpdatedAt,
		UpdatedBy: conflict.UpdatedBy,
	}
}

type dashboardValidationError struct {
	SectionID   string `json:"section_id,omitempty" doc:"Section ID where the validation error occurred."`
	RowIndex    *int   `json:"row_index,omitempty" doc:"Zero-based row index within the section."`
	WidgetIndex *int   `json:"widget_index,omitempty" doc:"Zero-based widget index within the row."`
	Field       string `json:"field,omitempty" doc:"Field name associated with the validation error."`
	Message     string `json:"message" doc:"Human-readable validation failure description."`
}

type dashboardValidationProblem struct {
	huma.ErrorModel
	ValidationErrors []dashboardValidationError `json:"validation_errors" doc:"Full list of dashboard validation errors."`
}

func newDashboardValidationProblem(errs dashboard.ValidationErrors) *dashboardValidationProblem {
	details := make([]*huma.ErrorDetail, 0, len(errs))
	structured := make([]dashboardValidationError, 0, len(errs))
	for _, item := range errs {
		details = append(details, &huma.ErrorDetail{
			Message:  item.Message,
			Location: formatDashboardValidationLocation(item),
		})
		structured = append(structured, dashboardValidationError{
			SectionID:   item.SectionID,
			RowIndex:    item.RowIndex,
			WidgetIndex: item.WidgetIndex,
			Field:       item.Field,
			Message:     item.Message,
		})
	}
	return &dashboardValidationProblem{
		ErrorModel: huma.ErrorModel{
			Title:  http.StatusText(http.StatusUnprocessableEntity),
			Status: http.StatusUnprocessableEntity,
			Detail: fmt.Sprintf("dashboard validation failed with %d error(s)", len(errs)),
			Errors: details,
		},
		ValidationErrors: structured,
	}
}

func formatDashboardValidationLocation(err dashboard.ValidationError) string {
	var parts []string
	if err.SectionID != "" {
		parts = append(parts, fmt.Sprintf("section %q", err.SectionID))
	}
	if err.RowIndex != nil {
		parts = append(parts, fmt.Sprintf("row %d", *err.RowIndex))
	}
	if err.WidgetIndex != nil {
		parts = append(parts, fmt.Sprintf("widget %d", *err.WidgetIndex))
	}
	if err.Field != "" {
		parts = append(parts, err.Field)
	}
	return strings.Join(parts, " ")
}

func toDashboardDiff(d dashboard.Diff) dashboardDiff {
	convertChanges := func(in []dashboard.WidgetChange) []dashboardWidgetChange {
		out := make([]dashboardWidgetChange, len(in))
		for i, item := range in {
			out[i] = dashboardWidgetChange(item)
		}
		return out
	}
	sectionsAdded := d.SectionsAdded
	if sectionsAdded == nil {
		sectionsAdded = []string{}
	}
	sectionsRemoved := d.SectionsRemoved
	if sectionsRemoved == nil {
		sectionsRemoved = []string{}
	}
	return dashboardDiff{
		SectionsAdded:   sectionsAdded,
		SectionsRemoved: sectionsRemoved,
		WidgetsAdded:    convertChanges(d.WidgetsAdded),
		WidgetsRemoved:  convertChanges(d.WidgetsRemoved),
		WidgetsChanged:  convertChanges(d.WidgetsChanged),
	}
}

func (s *Server) registerDashboardHumaOperations(api huma.API) {
	dashboardAuth := huma.Middlewares{s.humaDashboardAuth(api)}

	huma.Register(api, huma.Operation{
		OperationID: "listDashboards",
		Method:      http.MethodGet,
		Path:        "/v1/dashboards",
		Summary:     "List dashboards",
		Description: "Lists stored dashboard summaries from meta.db ordered by name without returning full dashboard documents.",
		Tags:        []string{"Dashboards"},
		Middlewares: dashboardAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
		},
	}, s.humaListDashboards)

	huma.Register(api, huma.Operation{
		OperationID:        "getDashboard",
		Method:             http.MethodGet,
		Path:               "/v1/dashboards/{name}",
		Summary:            "Get dashboard",
		Description:        "Returns a single stored dashboard document together with its current revision and update metadata from meta.db.",
		Tags:               []string{"Dashboards"},
		SkipValidateParams: true,
		Middlewares:        dashboardAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
		},
	}, s.humaGetDashboard)

	huma.Register(api, huma.Operation{
		OperationID:        "putDashboard",
		Method:             http.MethodPut,
		Path:               "/v1/dashboards/{name}",
		Summary:            "Create or replace dashboard",
		Description:        "Migrates, validates, and atomically creates or replaces a named dashboard in meta.db using optimistic concurrency control, returning the computed section/widget diff.",
		Tags:               []string{"Dashboards"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        dashboardAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusUnprocessableEntity,
		},
	}, s.humaPutDashboard)

	if pathItem := api.OpenAPI().Paths["/v1/dashboards/{name}"]; pathItem != nil && pathItem.Put != nil {
		schemas := api.OpenAPI().Components.Schemas
		pathItem.Put.RequestBody = &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Schema: schemas.Schema(reflect.TypeFor[putDashboardRequest](), true, ""),
				},
			},
		}
		pathItem.Put.Responses["409"] = &huma.Response{
			Description: http.StatusText(http.StatusConflict),
			Content: map[string]*huma.MediaType{
				"application/problem+json": {
					Schema: schemas.Schema(reflect.TypeFor[dashboardConflictProblem](), true, ""),
				},
			},
		}
		pathItem.Put.Responses["422"] = &huma.Response{
			Description: http.StatusText(http.StatusUnprocessableEntity),
			Content: map[string]*huma.MediaType{
				"application/problem+json": {
					Schema: schemas.Schema(reflect.TypeFor[dashboardValidationProblem](), true, ""),
				},
			},
		}
	}

	huma.Register(api, huma.Operation{
		OperationID:        "deleteDashboard",
		Method:             http.MethodDelete,
		Path:               "/v1/dashboards/{name}",
		Summary:            "Delete dashboard",
		Description:        "Deletes a stored dashboard from meta.db without requiring a revision.",
		Tags:               []string{"Dashboards"},
		SkipValidateParams: true,
		Middlewares:        dashboardAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
		},
	}, s.humaDeleteDashboard)
}

func (s *Server) humaDashboardAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeDashboardActor(requestContext, authHeader)
		})
	}
}

func (s *Server) authorizeDashboardActor(ctx context.Context, authHeader string) authOutcome {
	queryToken := s.trimmedQueryToken()
	adminToken := s.trimmedAdminToken()

	if queryToken == "" && s.isQueryAuthNone() {
		if token, ok := parseBearerToken(authHeader); ok {
			if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
				return authOutcome{updatedContext: contextWithDashboardActor(ctx, "admin")}
			}
			if s.deviceAuth != nil {
				if outcome := s.authorizeDeviceToken(ctx, token, model.DeviceGrantQuery); outcome.status == 0 {
					actorCtx := outcome.updatedContext
					if device := deviceFromContext(actorCtx); device != nil && strings.TrimSpace(device.ID) != "" {
						outcome.updatedContext = contextWithDashboardActor(actorCtx, "device:"+device.ID)
					}
					return outcome
				}
			}
		}
		return authOutcome{updatedContext: contextWithDashboardActor(ctx, "anonymous")}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
		return authOutcome{updatedContext: contextWithDashboardActor(ctx, "admin")}
	}
	if queryToken != "" && constantTimeTokenMatch(token, []byte(queryToken)) {
		return authOutcome{updatedContext: contextWithDashboardActor(ctx, "query")}
	}

	outcome := s.authorizeDeviceToken(ctx, token, model.DeviceGrantQuery)
	if outcome.status == 0 {
		actorCtx := outcome.updatedContext
		if actorCtx == nil {
			actorCtx = ctx
		}
		if device := deviceFromContext(actorCtx); device != nil && strings.TrimSpace(device.ID) != "" {
			outcome.updatedContext = contextWithDashboardActor(actorCtx, "device:"+device.ID)
		}
	}
	return outcome
}

func contextWithDashboardActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, dashboardActorContextKey{}, actor)
}

func dashboardActorFromContext(ctx context.Context) string {
	if ctx != nil {
		if actor, ok := ctx.Value(dashboardActorContextKey{}).(string); ok && strings.TrimSpace(actor) != "" {
			return actor
		}
		if device := deviceFromContext(ctx); device != nil && strings.TrimSpace(device.ID) != "" {
			return "device:" + device.ID
		}
	}
	return "unknown"
}

func (s *Server) dashboardStore() *dashboardstore.Store {
	if s == nil {
		return nil
	}
	if s.dashboards != nil {
		return s.dashboards
	}
	if s.store != nil {
		return dashboardstore.NewStore(s.store)
	}
	return nil
}

func (s *Server) humaListDashboards(ctx context.Context, _ *struct{}) (*dashboardListOutput, error) {
	store := s.dashboardStore()
	if store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	summaries, err := store.List(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	out := make([]dashboardSummary, len(summaries))
	for i, item := range summaries {
		out[i] = dashboardSummary(item)
	}
	return &dashboardListOutput{
		Body: dashboardListResponse{Dashboards: out},
	}, nil
}

func (s *Server) humaGetDashboard(ctx context.Context, input *getDashboardInput) (*getDashboardOutput, error) {
	// Validate dashboard name pattern before any storage access.
	if !dashboard.IsValidDashboardName(input.Name) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid dashboard name %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)", input.Name))
	}

	store := s.dashboardStore()
	if store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	record, err := store.Get(ctx, input.Name)
	if err != nil {
		if errors.Is(err, dashboardstore.ErrNotFound) {
			return nil, huma.Error404NotFound("dashboard not found")
		}
		if errors.Is(err, dashboardstore.ErrInvalidName) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	out := dashboardRecord(record)
	return &getDashboardOutput{Body: &out}, nil
}

func (s *Server) humaPutDashboard(ctx context.Context, input *putDashboardInput) (*putDashboardOutput, error) {
	// Validate dashboard name pattern before any storage access.
	if !dashboard.IsValidDashboardName(input.Name) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid dashboard name %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)", input.Name))
	}

	dryRun := false
	if rawDryRun := strings.TrimSpace(input.DryRun.Raw); rawDryRun != "" {
		parsed, err := strconv.ParseBool(rawDryRun)
		if err != nil {
			return nil, huma.Error400BadRequest(fmt.Sprintf("invalid 'dry_run': %q", rawDryRun))
		}
		dryRun = parsed
	}

	if err := validateJSONContentType(input.ContentType); err != nil {
		return nil, huma.Error415UnsupportedMediaType(err.Error())
	}

	payload, err := decodePutDashboardPayload(input.RawBody)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	store := s.dashboardStore()
	if store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	result, err := store.PutRaw(ctx, input.Name, payload.Document, dashboardstore.PutOptions{
		ExpectedRevision: payload.Revision,
		UpdatedBy:        dashboardActorFromContext(ctx),
		DryRun:           dryRun,
	})
	if err != nil {
		return nil, mapDashboardWriteError(err)
	}

	return &putDashboardOutput{
		Body: dashboardPutResponse{
			Name:      result.Name,
			Revision:  result.Revision,
			DryRun:    result.DryRun,
			CreatedAt: result.CreatedAt,
			UpdatedAt: result.UpdatedAt,
			UpdatedBy: result.UpdatedBy,
			Diff:      toDashboardDiff(result.Diff),
		},
	}, nil
}

func (s *Server) humaDeleteDashboard(ctx context.Context, input *deleteDashboardInput) (*deleteDashboardOutput, error) {
	// Validate dashboard name pattern before any storage access.
	if !dashboard.IsValidDashboardName(input.Name) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid dashboard name %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)", input.Name))
	}

	store := s.dashboardStore()
	if store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	if err := store.Delete(ctx, input.Name); err != nil {
		if errors.Is(err, dashboardstore.ErrNotFound) {
			return nil, huma.Error404NotFound("dashboard not found")
		}
		if errors.Is(err, dashboardstore.ErrInvalidName) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &deleteDashboardOutput{
		Body: dashboardDeleteResponse{
			Name:    input.Name,
			Deleted: true,
		},
	}, nil
}

func decodePutDashboardPayload(rawBody []byte) (rawPutDashboardRequest, error) {
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 {
		return rawPutDashboardRequest{}, errors.New("invalid json payload: request body is empty")
	}

	var payload rawPutDashboardRequest
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return rawPutDashboardRequest{}, fmt.Errorf("invalid json payload: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return rawPutDashboardRequest{}, errors.New("invalid json payload: unexpected trailing data")
	}
	if len(bytes.TrimSpace(payload.Document)) == 0 || bytes.Equal(bytes.TrimSpace(payload.Document), []byte("null")) {
		return rawPutDashboardRequest{}, errors.New("invalid json payload: document is required")
	}
	if payload.Revision != nil && *payload.Revision < 0 {
		return rawPutDashboardRequest{}, errors.New("invalid json payload: revision must be non-negative")
	}
	return payload, nil
}

func mapDashboardWriteError(err error) error {
	var unsupported *dashboard.UnsupportedVersionError
	if errors.As(err, &unsupported) {
		return huma.Error400BadRequest(unsupported.Error())
	}

	var validationErrs dashboard.ValidationErrors
	if errors.As(err, &validationErrs) {
		return newDashboardValidationProblem(validationErrs)
	}

	var conflictErr *dashboardstore.ConflictError
	if errors.As(err, &conflictErr) {
		return newDashboardConflictProblem(conflictErr)
	}

	var payloadErr *dashboardstore.InvalidPayloadError
	if errors.As(err, &payloadErr) {
		return huma.Error400BadRequest(payloadErr.Error())
	}

	if errors.Is(err, dashboardstore.ErrInvalidName) || errors.Is(err, dashboardstore.ErrNameMismatch) {
		return huma.Error400BadRequest(err.Error())
	}

	return huma.Error500InternalServerError(err.Error())
}
