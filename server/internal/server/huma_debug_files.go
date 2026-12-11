// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	archiveUnconfiguredMessage              = "debug file archival is not configured: enable storage.archive.enabled with endpoint, bucket, and credentials"
	debugFileConflictCodeConflict           = "conflict"
	debugFileConflictCodeUnsupportedVersion = "unsupported_symcache_version"
)

type debugFileConflictProblem struct {
	huma.ErrorModel
	Code string `json:"code" enum:"conflict,unsupported_symcache_version" doc:"Machine-readable conflict discriminator distinguishing unsupported symcache format versions from other debug-file conflicts."`
}

func newDebugFileConflictProblem(code, detail string) *debugFileConflictProblem {
	return &debugFileConflictProblem{
		ErrorModel: huma.ErrorModel{
			Title:  http.StatusText(http.StatusConflict),
			Status: http.StatusConflict,
			Detail: detail,
		},
		Code: code,
	}
}

type streamRequestBody struct {
	reader        io.Reader
	contentLength int64
}

func (b *streamRequestBody) Resolve(ctx huma.Context) []error {
	b.reader = ctx.BodyReader()
	b.contentLength = -1
	if raw := strings.TrimSpace(ctx.Header("Content-Length")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
			b.contentLength = parsed
		}
	}
	return nil
}

type listDebugFilesInput struct {
	DebugID    string             `query:"debug_id" doc:"Exact canonical lowercase UUID debug identifier to filter by."`
	Project    string             `query:"project" doc:"Project ID or slug to filter by."`
	Release    string             `query:"release" doc:"Filter by associated release version."`
	ObjectKind string             `query:"object_kind" doc:"Filter by binary container format (e.g. macho, elf)."`
	Arch       string             `query:"arch" doc:"Filter by CPU architecture (e.g. arm64, amd64)."`
	Limit      rawQueryParam[int] `query:"limit" minimum:"0" doc:"Maximum debug files to return (<= 0 defaults to 100, capped at 1000)."`
}

type debugFileListResponse struct {
	DebugFiles []model.DebugFile `json:"debug_files" doc:"Indexed debug file symcaches."`
}

type debugFileListOutput struct {
	Body debugFileListResponse
}

type uploadDebugFileSymcacheInput struct {
	streamRequestBody
	DebugID        string               `path:"debug_id" minLength:"1" doc:"Canonical lowercase UUID debug identifier matching the symcache header."`
	Project        string               `query:"project" required:"true" minLength:"1" doc:"Project ID or slug uploading the symcache."`
	ObjectName     string               `query:"object_name" required:"true" minLength:"1" doc:"Original debug object filename."`
	OriginalSHA256 string               `query:"original_sha256" required:"true" minLength:"64" maxLength:"64" doc:"Lowercase hex SHA-256 digest of the original debug file."`
	OriginalSize   rawQueryParam[int64] `query:"original_size" required:"true" minimum:"0" doc:"Size in bytes of the original debug file."`
	CodeID         string               `query:"code_id" doc:"Optional platform code identifier."`
	ObjectKind     string               `query:"object_kind" doc:"Optional object kind verified against the symcache header when provided."`
	Arch           string               `query:"arch" doc:"Optional CPU architecture verified against the symcache header when provided."`
	Release        string               `query:"release" doc:"Optional release version associated with this debug file."`
}

type uploadDebugFileSymcacheResponse struct {
	DebugFile model.DebugFile `json:"debug_file" doc:"Stored debug file metadata."`
	Created   bool            `json:"created" doc:"True when a new debug_files row was inserted."`
	Replaced  bool            `json:"replaced" doc:"True when an older symcache_version was atomically replaced."`
}

type uploadDebugFileSymcacheOutput struct {
	Body uploadDebugFileSymcacheResponse
}

type presignDebugFileInput struct {
	DebugID          string             `path:"debug_id" minLength:"1" doc:"Canonical lowercase UUID debug identifier."`
	ExpiresInSeconds rawQueryParam[int] `query:"expires_in_seconds" minimum:"1" doc:"Optional presigned URL lifetime in seconds (defaults to 900, capped at 3600)."`
}

type presignDebugFileResponse struct {
	URL       string    `json:"url" doc:"SigV4 presigned object-storage URL."`
	Method    string    `json:"method" enum:"PUT,GET" doc:"HTTP method required when invoking the presigned URL."`
	ObjectKey string    `json:"object_key" doc:"Object-storage key targeted by the presigned URL."`
	ExpiresAt time.Time `json:"expires_at" doc:"UTC timestamp after which the presigned URL expires."`
}

type presignDebugFileOutput struct {
	Body presignDebugFileResponse
}

type confirmDebugFileArchiveRequest struct {
	ObjectKey string `json:"object_key" required:"true" minLength:"1" doc:"Object-storage key returned by presign-put."`
}

type confirmDebugFileArchiveInput struct {
	DebugID string `path:"debug_id" minLength:"1" doc:"Canonical lowercase UUID debug identifier."`
	Body    confirmDebugFileArchiveRequest
}

type confirmDebugFileArchiveResponse struct {
	DebugFile model.DebugFile `json:"debug_file" doc:"Updated debug file metadata with confirmed archive_key."`
}

type confirmDebugFileArchiveOutput struct {
	Body confirmDebugFileArchiveResponse
}

func (s *Server) registerDebugFileHumaOperations(api huma.API) {
	s.registerDebugFileQueryHumaOperations(api)
	s.registerDebugFileUploadHumaOperations(api, huma.Middlewares{
		s.humaDebugFileUploadAuth(api),
	})
}

func (s *Server) registerDebugFileQueryHumaOperations(api huma.API) {
	queryAuth := huma.Middlewares{s.humaQueryOrDeviceAuth(api, model.DeviceGrantQuery)}

	huma.Register(api, huma.Operation{
		OperationID:        "listDebugFiles",
		Method:             http.MethodGet,
		Path:               "/v1/debug-files",
		Summary:            "List indexed debug files",
		Description:        "Returns debug-file symcache metadata indexed in `meta.db`, ordered newest first.",
		Tags:               []string{"Debug Files"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
	}, s.humaListDebugFiles)

	huma.Register(api, huma.Operation{
		OperationID:        "presignGetDebugFile",
		Method:             http.MethodPost,
		Path:               "/v1/debug-files/{debug_id}/archive/presign-get",
		Summary:            "Issue presigned GET for archived original debug file",
		Description:        "Issues a time-bounded SigV4 presigned GET URL so `observe difs rebuild` can fetch an archived original debug file directly from object storage.",
		Tags:               []string{"Debug Files"},
		SkipValidateParams: true,
		Middlewares:        queryAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
			http.StatusBadGateway,
		},
	}, s.humaPresignGetDebugFile)
}

func (s *Server) registerDebugFileUploadHumaOperations(api huma.API, uploadAuth huma.Middlewares) {
	huma.Register(api, huma.Operation{
		OperationID:        "uploadDebugFileSymcache",
		Method:             http.MethodPut,
		Path:               "/v1/debug-files/{debug_id}/symcache",
		Summary:            "Upload a symcache",
		Description:        "Streams and validates a binary `symbolic/symcache` payload, verifies its header against the request metadata, and atomically stores the symcache and `debug_files` row.",
		Tags:               []string{"Debug Files"},
		MaxBodyBytes:       -1,
		BodyReadTimeout:    -1,
		SkipValidateParams: true,
		Middlewares:        uploadAuth,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Raw binary symcache bytes built by `symbolic/symcache`.",
			Content: map[string]*huma.MediaType{
				"application/octet-stream": {
					Schema: &huma.Schema{
						Type:   huma.TypeString,
						Format: "binary",
					},
				},
			},
		},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
		},
	}, s.humaUploadDebugFileSymcache)

	if pathItem := api.OpenAPI().Paths["/v1/debug-files/{debug_id}/symcache"]; pathItem != nil && pathItem.Put != nil {
		schemas := api.OpenAPI().Components.Schemas
		pathItem.Put.Responses["409"] = &huma.Response{
			Description: http.StatusText(http.StatusConflict),
			Content: map[string]*huma.MediaType{
				"application/problem+json": {
					Schema: schemas.Schema(reflect.TypeFor[debugFileConflictProblem](), true, ""),
				},
			},
		}
	}

	huma.Register(api, huma.Operation{
		OperationID:        "presignPutDebugFile",
		Method:             http.MethodPost,
		Path:               "/v1/debug-files/{debug_id}/archive/presign-put",
		Summary:            "Issue presigned PUT for original debug file",
		Description:        "Issues a time-bounded SigV4 presigned PUT URL so the client can archive the original debug file directly to object storage without routing its bytes through `observe-server`.",
		Tags:               []string{"Debug Files"},
		SkipValidateParams: true,
		Middlewares:        uploadAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
			http.StatusBadGateway,
		},
	}, s.humaPresignPutDebugFile)

	huma.Register(api, huma.Operation{
		OperationID: "confirmDebugFileArchive",
		Method:      http.MethodPost,
		Path:        "/v1/debug-files/{debug_id}/archive/confirm",
		Summary:     "Confirm original debug file archive upload",
		Description: "Records `archive_key` on an existing `debug_files` row after the client completes a direct PUT to object storage.",
		Tags:        []string{"Debug Files"},
		Middlewares: uploadAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
		},
	}, s.humaConfirmDebugFileArchive)
}

type debugFileUploadScopeContextKey struct{}

type debugFileUploadScope struct {
	projectIDs []string
}

func (s *Server) humaDebugFileUploadAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeDebugFilePublication(requestContext, authHeader, true)
		})
	}
}

func (s *Server) authorizeDebugFileUpload(ctx context.Context, authHeader string) authOutcome {
	return s.authorizeDebugFilePublication(ctx, authHeader, true)
}

func (s *Server) humaPublicDebugFileUploadAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeDebugFilePublication(requestContext, authHeader, false)
		})
	}
}

func (s *Server) authorizeDebugFilePublication(ctx context.Context, authHeader string, allowQueryToken bool) authOutcome {
	queryToken := s.trimmedQueryToken()
	adminToken := s.trimmedAdminToken()
	hasUploadKey := false
	if s != nil && s.cfg != nil {
		for _, project := range s.cfg.Projects {
			if len(project.UploadKeys) > 0 {
				hasUploadKey = true
			}
		}
	}
	if (!allowQueryToken || queryToken == "") && adminToken == "" && !hasUploadKey {
		return authOutcome{
			status:  http.StatusNotImplemented,
			message: "debug file upload path is disabled: configure server.admin_token, server.admin_token_env, or projects[].upload_keys_env",
		}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	if allowQueryToken && queryToken != "" && constantTimeTokenMatch(token, []byte(queryToken)) {
		return authOutcome{}
	}
	if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
		return authOutcome{}
	}

	var projectIDs []string
	if s != nil && s.cfg != nil {
		for _, project := range s.cfg.Projects {
			matched := false
			for _, uploadKey := range project.UploadKeys {
				if constantTimeTokenMatch(token, []byte(uploadKey)) {
					matched = true
				}
			}
			if matched {
				projectIDs = append(projectIDs, project.ID)
			}
		}
	}
	if len(projectIDs) > 0 {
		return authOutcome{
			updatedContext: context.WithValue(ctx, debugFileUploadScopeContextKey{}, debugFileUploadScope{projectIDs: projectIDs}),
		}
	}

	return authOutcome{
		status:  http.StatusForbidden,
		message: "forbidden: debug file upload credential required",
	}
}

func debugFileUploadProjectAllowed(ctx context.Context, projectID string) bool {
	scope, scoped := ctx.Value(debugFileUploadScopeContextKey{}).(debugFileUploadScope)
	if !scoped {
		return true
	}
	return slices.Contains(scope.projectIDs, projectID)
}

func hasScopedDebugFileUploadCredential(ctx context.Context) bool {
	_, scoped := ctx.Value(debugFileUploadScopeContextKey{}).(debugFileUploadScope)
	return scoped
}

func scopedDebugFileUploadProjectIDs(ctx context.Context) []string {
	scope, scoped := ctx.Value(debugFileUploadScopeContextKey{}).(debugFileUploadScope)
	if !scoped {
		return nil
	}
	return slices.Clone(scope.projectIDs)
}

func requireDebugFileUploadProject(ctx context.Context, projectID string) error {
	if debugFileUploadProjectAllowed(ctx, projectID) {
		return nil
	}
	return huma.Error403Forbidden(fmt.Sprintf("debug file upload credential is not authorized for project %q", projectID))
}

func requireDebugFileUploadOwnership(ctx context.Context, projectID string) error {
	if debugFileUploadProjectAllowed(ctx, projectID) {
		return nil
	}
	return huma.Error403Forbidden("debug file upload credential is not authorized for this debug file")
}

func (s *Server) humaListDebugFiles(ctx context.Context, input *listDebugFilesInput) (*debugFileListOutput, error) {
	if s == nil || s.difstore == nil {
		return nil, huma.Error500InternalServerError("debug file store is unavailable")
	}
	limit, err := parseOptionalNonNegativeInt(input.Limit.Raw, "limit")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	records, err := s.difstore.List(ctx, model.DebugFileQuery{
		DebugID:    strings.ToLower(strings.TrimSpace(input.DebugID)),
		Project:    strings.TrimSpace(input.Project),
		Release:    strings.TrimSpace(input.Release),
		ObjectKind: strings.TrimSpace(input.ObjectKind),
		Arch:       strings.TrimSpace(input.Arch),
		Limit:      limit,
	})
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if records == nil {
		records = []model.DebugFile{}
	}
	return &debugFileListOutput{
		Body: debugFileListResponse{DebugFiles: records},
	}, nil
}

func (s *Server) humaUploadDebugFileSymcache(ctx context.Context, input *uploadDebugFileSymcacheInput) (*uploadDebugFileSymcacheOutput, error) {
	if s == nil || s.difstore == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("debug file store is unavailable")
	}

	if input.contentLength > s.difstore.MaxSymcacheBytes() {
		return nil, huma.Error413RequestEntityTooLarge(
			fmt.Sprintf("symcache upload of %d bytes exceeds configured maximum %d bytes", input.contentLength, s.difstore.MaxSymcacheBytes()),
		)
	}

	projectInput := strings.TrimSpace(input.Project)
	if projectInput == "" {
		return nil, huma.Error400BadRequest("project query parameter is required")
	}
	project, ok := s.cfg.FindProject(projectInput)
	if !ok {
		return nil, huma.Error400BadRequest(fmt.Sprintf("unknown project %q", projectInput))
	}
	if err := requireDebugFileUploadProject(ctx, project.ID); err != nil {
		return nil, err
	}
	allowedExistingProjects := scopedDebugFileUploadProjectIDs(ctx)
	existing, err := s.difstore.GetMetadata(ctx, input.DebugID)
	switch {
	case err == nil && allowedExistingProjects != nil && !slices.Contains(allowedExistingProjects, existing.ProjectID):
		return nil, huma.Error403Forbidden("debug file upload credential is not authorized for this debug file")
	case err != nil && !errors.Is(err, difstore.ErrNotFound):
		return nil, huma.Error500InternalServerError(err.Error())
	}

	originalSize, err := parseRequiredNonNegativeInt64(input.OriginalSize.Raw, "original_size")
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	putRes, err := s.difstore.Put(ctx, difstore.PutRequest{
		ProjectID:                 project.ID,
		DebugID:                   input.DebugID,
		CodeID:                    strings.TrimSpace(input.CodeID),
		ObjectKind:                strings.TrimSpace(input.ObjectKind),
		Arch:                      strings.TrimSpace(input.Arch),
		ObjectName:                strings.TrimSpace(input.ObjectName),
		Release:                   strings.TrimSpace(input.Release),
		OriginalSize:              originalSize,
		OriginalSHA256:            strings.TrimSpace(input.OriginalSHA256),
		AllowedExistingProjectIDs: allowedExistingProjects,
	}, input.reader)
	if err != nil {
		return nil, mapDebugFilePutError(err)
	}

	return &uploadDebugFileSymcacheOutput{
		Body: uploadDebugFileSymcacheResponse{
			DebugFile: putRes.DebugFile,
			Created:   putRes.Created,
			Replaced:  putRes.Replaced,
		},
	}, nil
}

func mapDebugFilePutError(err error) error {
	switch {
	case errors.Is(err, difstore.ErrPayloadTooLarge):
		return huma.Error413RequestEntityTooLarge(err.Error())
	case errors.Is(err, difstore.ErrInvalidRequest),
		errors.Is(err, difstore.ErrInvalidSymcache),
		errors.Is(err, difstore.ErrDebugIDMismatch):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, difstore.ErrUnsupportedVersion):
		return newDebugFileConflictProblem(debugFileConflictCodeUnsupportedVersion, err.Error())
	case errors.Is(err, difstore.ErrConflict):
		return newDebugFileConflictProblem(debugFileConflictCodeConflict, err.Error())
	case errors.Is(err, difstore.ErrExistingProjectScope):
		return huma.Error403Forbidden("debug file upload credential is not authorized for this debug file")
	default:
		return huma.Error500InternalServerError(err.Error())
	}
}

func (s *Server) humaPresignPutDebugFile(ctx context.Context, input *presignDebugFileInput) (*presignDebugFileOutput, error) {
	if s == nil || s.difstore == nil {
		return nil, huma.Error500InternalServerError("debug file store is unavailable")
	}
	if s.archiver == nil && !hasScopedDebugFileUploadCredential(ctx) {
		return nil, huma.Error501NotImplemented(archiveUnconfiguredMessage)
	}

	expiry, err := parsePresignExpiry(input.ExpiresInSeconds.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	record, err := s.difstore.Get(ctx, input.DebugID)
	if err != nil {
		if errors.Is(err, difstore.ErrNotFound) {
			return nil, huma.Error404NotFound(fmt.Sprintf("debug file %q not found", input.DebugID))
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if err := requireDebugFileUploadOwnership(ctx, record.ProjectID); err != nil {
		return nil, err
	}
	if s.archiver == nil {
		return nil, huma.Error501NotImplemented(archiveUnconfiguredMessage)
	}

	presigned, err := s.archiver.PresignPutDebugFile(ctx, input.DebugID, expiry)
	if err != nil {
		return nil, huma.Error502BadGateway(fmt.Sprintf("presign debug file PUT failed: %v", err))
	}

	return &presignDebugFileOutput{
		Body: presignDebugFileResponse{
			URL:       presigned.URL,
			Method:    presigned.Method,
			ObjectKey: presigned.ObjectKey,
			ExpiresAt: presigned.ExpiresAt,
		},
	}, nil
}

func (s *Server) humaConfirmDebugFileArchive(ctx context.Context, input *confirmDebugFileArchiveInput) (*confirmDebugFileArchiveOutput, error) {
	if s == nil || s.difstore == nil {
		return nil, huma.Error500InternalServerError("debug file store is unavailable")
	}
	if s.archiver == nil && !hasScopedDebugFileUploadCredential(ctx) {
		return nil, huma.Error501NotImplemented(archiveUnconfiguredMessage)
	}
	record, err := s.difstore.Get(ctx, input.DebugID)
	if err != nil {
		if errors.Is(err, difstore.ErrNotFound) {
			return nil, huma.Error404NotFound(fmt.Sprintf("debug file %q not found", input.DebugID))
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if err := requireDebugFileUploadOwnership(ctx, record.ProjectID); err != nil {
		return nil, err
	}
	if s.archiver == nil {
		return nil, huma.Error501NotImplemented(archiveUnconfiguredMessage)
	}

	objectKey := strings.TrimSpace(input.Body.ObjectKey)
	if objectKey == "" || strings.HasPrefix(objectKey, "/") || strings.Contains(objectKey, "\\") || strings.Contains(objectKey, "..") {
		return nil, huma.Error400BadRequest("invalid object_key")
	}

	if s3Archiver, ok := s.archiver.(*archive.S3Archiver); ok {
		expectedKey, err := s3Archiver.DebugFileObjectKey(input.DebugID)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if objectKey != expectedKey {
			return nil, huma.Error400BadRequest(fmt.Sprintf("object_key %q does not match expected archive key %q", objectKey, expectedKey))
		}
	}

	updated, err := s.difstore.ConfirmArchive(ctx, input.DebugID, objectKey)
	if err != nil {
		if errors.Is(err, difstore.ErrNotFound) {
			return nil, huma.Error404NotFound(fmt.Sprintf("debug file %q not found", input.DebugID))
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &confirmDebugFileArchiveOutput{
		Body: confirmDebugFileArchiveResponse{DebugFile: *updated},
	}, nil
}

func (s *Server) humaPresignGetDebugFile(ctx context.Context, input *presignDebugFileInput) (*presignDebugFileOutput, error) {
	if s == nil || s.difstore == nil {
		return nil, huma.Error500InternalServerError("debug file store is unavailable")
	}
	if s.archiver == nil {
		return nil, huma.Error501NotImplemented(archiveUnconfiguredMessage)
	}

	expiry, err := parsePresignExpiry(input.ExpiresInSeconds.Raw)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	record, err := s.difstore.Get(ctx, input.DebugID)
	if err != nil {
		if errors.Is(err, difstore.ErrNotFound) {
			return nil, huma.Error404NotFound(fmt.Sprintf("debug file %q not found", input.DebugID))
		}
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if record.ArchiveKey == "" {
		return nil, huma.Error404NotFound(fmt.Sprintf("archived original debug file for %q is unavailable", input.DebugID))
	}

	presigned, err := s.archiver.PresignGetDebugFile(ctx, record.ArchiveKey, expiry)
	if err != nil {
		return nil, huma.Error502BadGateway(fmt.Sprintf("presign debug file GET failed: %v", err))
	}

	return &presignDebugFileOutput{
		Body: presignDebugFileResponse{
			URL:       presigned.URL,
			Method:    presigned.Method,
			ObjectKey: presigned.ObjectKey,
			ExpiresAt: presigned.ExpiresAt,
		},
	}, nil
}

func parseRequiredNonNegativeInt64(raw, paramName string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("%s query parameter is required", paramName)
	}
	value, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid %q: %q", paramName, trimmed)
	}
	return value, nil
}

func parsePresignExpiry(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	seconds, err := strconv.Atoi(trimmed)
	if err != nil || seconds <= 0 {
		return 0, fmt.Errorf("invalid expires_in_seconds %q: must be a positive integer", trimmed)
	}
	expiry := time.Duration(seconds) * time.Second
	if expiry > archive.MaxPresignExpiry {
		return 0, fmt.Errorf("expires_in_seconds %d exceeds maximum %d", seconds, int(archive.MaxPresignExpiry/time.Second))
	}
	return expiry, nil
}
