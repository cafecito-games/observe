// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DebugFileConflictCodeUnsupportedVersion is the machine-readable APIError.Code
	// returned when a symcache upload uses a format version unsupported by the server.
	DebugFileConflictCodeUnsupportedVersion = "unsupported_symcache_version"

	// DebugFileConflictCodeConflict is the machine-readable APIError.Code returned
	// when a symcache upload conflicts with an existing debug file.
	DebugFileConflictCodeConflict = "conflict"
)

// DebugFile describes an indexed debug-file symcache stored by Observe.
type DebugFile struct {
	DebugID         string    `json:"debug_id"`
	ProjectID       string    `json:"project_id"`
	CodeID          string    `json:"code_id,omitempty"`
	ObjectKind      string    `json:"object_kind"`
	Arch            string    `json:"arch"`
	ObjectName      string    `json:"object_name"`
	Release         string    `json:"release,omitempty"`
	OriginalSize    int64     `json:"original_size"`
	OriginalSHA256  string    `json:"original_sha256"`
	SymcacheBytes   int64     `json:"symcache_bytes"`
	SymcacheVersion int       `json:"symcache_version"`
	ArchiveKey      string    `json:"archive_key,omitempty"`
	UploadedAt      time.Time `json:"uploaded_at"`
}

// DebugFileQuery filters indexed debug files returned by ListDebugFiles.
type DebugFileQuery struct {
	DebugID    string
	Project    string
	Release    string
	ObjectKind string
	Arch       string
	Limit      int
}

// UploadDebugFileSymcacheRequest carries metadata for PUT /v1/debug-files/{debug_id}/symcache.
type UploadDebugFileSymcacheRequest struct {
	DebugID        string
	Project        string
	ObjectName     string
	OriginalSHA256 string
	OriginalSize   int64
	CodeID         string
	ObjectKind     string
	Arch           string
	Release        string
	// ContentLength optionally sets the HTTP Content-Length header when the symcache byte length is known.
	ContentLength int64
}

// UploadDebugFileSymcacheResult reports the outcome of uploading a debug-file symcache.
type UploadDebugFileSymcacheResult struct {
	DebugFile DebugFile `json:"debug_file"`
	Created   bool      `json:"created"`
	Replaced  bool      `json:"replaced"`
}

// AlreadyPresent reports whether the upload was an idempotent no-op because an
// identical debug file and symcache format version already existed on the server.
func (r UploadDebugFileSymcacheResult) AlreadyPresent() bool {
	return !r.Created && !r.Replaced
}

// PresignedDebugFileURL holds a time-bounded SigV4 presigned object-storage URL
// issued by Observe for direct client-to-object-storage transfer of an original debug file.
// Its String and LogValue methods redact URL so credentials are never leaked to logs.
type PresignedDebugFileURL struct {
	URL       string    `json:"url"`
	Method    string    `json:"method"`
	ObjectKey string    `json:"object_key"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (c *Client) selectedDebugFileUploadToken() string {
	if c.debugFileUploadToken != "" {
		return c.debugFileUploadToken
	}
	if c.adminToken != "" {
		return c.adminToken
	}
	return c.token
}

// String formats PresignedDebugFileURL with its signed URL redacted.
func (p PresignedDebugFileURL) String() string {
	return fmt.Sprintf("PresignedDebugFileURL{Method:%s ObjectKey:%s ExpiresAt:%s URL:[redacted]}",
		p.Method, p.ObjectKey, p.ExpiresAt.UTC().Format(time.RFC3339))
}

// LogValue implements slog.LogValuer while redacting the signed URL.
func (p PresignedDebugFileURL) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("method", p.Method),
		slog.String("object_key", p.ObjectKey),
		slog.Time("expires_at", p.ExpiresAt),
		slog.String("url", "[redacted]"),
	)
}

// ResymbolicateEventsRequest configures a server-side repair symbolication run
// via POST /v1/events/resymbolicate.
type ResymbolicateEventsRequest struct {
	Project  string                `json:"project,omitempty"`
	Release  string                `json:"release,omitempty"`
	Statuses []SymbolicationStatus `json:"statuses,omitempty"`
	DryRun   bool                  `json:"dry_run,omitempty"`
}

// ResymbolicateEventsResult summarizes a server-side repair symbolication run.
type ResymbolicateEventsResult struct {
	EventsScanned        int      `json:"events_scanned"`
	EventsResymbolicated int      `json:"events_resymbolicated"`
	EventsMoved          int      `json:"events_moved"`
	AbandonedGroups      []string `json:"abandoned_groups"`
	Unchanged            int      `json:"unchanged"`
	DryRun               bool     `json:"dry_run"`
}

// ListDebugFiles lists indexed debug-file symcaches from GET /v1/debug-files.
func (c *Client) ListDebugFiles(ctx context.Context, query DebugFileQuery) ([]DebugFile, error) {
	params := url.Values{}
	if debugID := strings.TrimSpace(query.DebugID); debugID != "" {
		params.Set("debug_id", debugID)
	}
	if project := strings.TrimSpace(query.Project); project != "" {
		params.Set("project", project)
	}
	if release := strings.TrimSpace(query.Release); release != "" {
		params.Set("release", release)
	}
	if objectKind := strings.TrimSpace(query.ObjectKind); objectKind != "" {
		params.Set("object_kind", objectKind)
	}
	if arch := strings.TrimSpace(query.Arch); arch != "" {
		params.Set("arch", arch)
	}
	if query.Limit > 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}

	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/debug-files", params, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[DebugFile](body, "debug_files", "items")
}

// UploadDebugFileSymcache streams a binary symcache to PUT /v1/debug-files/{debug_id}/symcache.
func (c *Client) UploadDebugFileSymcache(
	ctx context.Context,
	request UploadDebugFileSymcacheRequest,
	symcache io.Reader,
) (*UploadDebugFileSymcacheResult, error) {
	debugID := strings.TrimSpace(request.DebugID)
	if debugID == "" {
		return nil, errors.New("observe client: debug id is required")
	}
	project := strings.TrimSpace(request.Project)
	if project == "" {
		return nil, errors.New("observe client: project is required")
	}
	objectName := strings.TrimSpace(request.ObjectName)
	if objectName == "" {
		return nil, errors.New("observe client: object_name is required")
	}
	originalSHA256 := strings.TrimSpace(request.OriginalSHA256)
	if originalSHA256 == "" {
		return nil, errors.New("observe client: original_sha256 is required")
	}
	if request.OriginalSize < 0 {
		return nil, errors.New("observe client: original_size must be non-negative")
	}
	if symcache == nil {
		return nil, errors.New("observe client: symcache reader is required")
	}

	params := url.Values{}
	params.Set("project", project)
	params.Set("object_name", objectName)
	params.Set("original_sha256", originalSHA256)
	params.Set("original_size", strconv.FormatInt(request.OriginalSize, 10))
	if codeID := strings.TrimSpace(request.CodeID); codeID != "" {
		params.Set("code_id", codeID)
	}
	if objectKind := strings.TrimSpace(request.ObjectKind); objectKind != "" {
		params.Set("object_kind", objectKind)
	}
	if arch := strings.TrimSpace(request.Arch); arch != "" {
		params.Set("arch", arch)
	}
	if release := strings.TrimSpace(request.Release); release != "" {
		params.Set("release", release)
	}

	path := "/v1/debug-files/" + url.PathEscape(debugID) + "/symcache"
	req, err := c.newRequestWithToken(ctx, http.MethodPut, path, params, symcache, c.selectedDebugFileUploadToken())
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if request.ContentLength > 0 {
		req.ContentLength = request.ContentLength
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s %s: %w", http.MethodPut, path, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= http.StatusBadRequest {
		return nil, decodeAPIError(resp)
	}

	data, err := readBoundedResponse(resp, c.maxResponseBytes, http.MethodPut+" "+path)
	if err != nil {
		return nil, fmt.Errorf("read response %s %s: %w", http.MethodPut, path, err)
	}

	var result UploadDebugFileSymcacheResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode response %s: %w", path, err)
	}
	return &result, nil
}

// PresignPutDebugFile requests a SigV4 presigned PUT URL for archiving an original
// debug file via POST /v1/debug-files/{debug_id}/archive/presign-put.
func (c *Client) PresignPutDebugFile(ctx context.Context, debugID string, expiresIn time.Duration) (*PresignedDebugFileURL, error) {
	return c.presignDebugFile(ctx, debugID, "presign-put", expiresIn)
}

// PresignGetDebugFile requests a SigV4 presigned GET URL for downloading an archived
// original debug file via POST /v1/debug-files/{debug_id}/archive/presign-get.
func (c *Client) PresignGetDebugFile(ctx context.Context, debugID string, expiresIn time.Duration) (*PresignedDebugFileURL, error) {
	return c.presignDebugFile(ctx, debugID, "presign-get", expiresIn)
}

func (c *Client) presignDebugFile(ctx context.Context, debugID, action string, expiresIn time.Duration) (*PresignedDebugFileURL, error) {
	trimmedID := strings.TrimSpace(debugID)
	if trimmedID == "" {
		return nil, errors.New("observe client: debug id is required")
	}

	params := url.Values{}
	if expiresIn < 0 {
		return nil, errors.New("observe client: expires_in must be non-negative")
	}
	if expiresIn > 0 {
		seconds := int(expiresIn / time.Second)
		if seconds <= 0 {
			return nil, errors.New("observe client: expires_in must be at least 1 second")
		}
		params.Set("expires_in_seconds", strconv.Itoa(seconds))
	}

	path := "/v1/debug-files/" + url.PathEscape(trimmedID) + "/archive/" + action
	token := c.token
	if action == "presign-put" {
		token = c.selectedDebugFileUploadToken()
	}
	body, err := c.doReadAllWithToken(ctx, http.MethodPost, path, params, nil, token)
	if err != nil {
		return nil, err
	}

	var presigned PresignedDebugFileURL
	if err := json.Unmarshal(body, &presigned); err != nil {
		return nil, fmt.Errorf("decode response %s: %w", path, err)
	}
	return &presigned, nil
}

// ConfirmDebugFileArchive records archive_key on an existing debug file via
// POST /v1/debug-files/{debug_id}/archive/confirm after direct object-storage upload.
func (c *Client) ConfirmDebugFileArchive(ctx context.Context, debugID, objectKey string) (*DebugFile, error) {
	trimmedID := strings.TrimSpace(debugID)
	if trimmedID == "" {
		return nil, errors.New("observe client: debug id is required")
	}
	trimmedKey := strings.TrimSpace(objectKey)
	if trimmedKey == "" {
		return nil, errors.New("observe client: object_key is required")
	}

	payload, err := json.Marshal(struct {
		ObjectKey string `json:"object_key"`
	}{
		ObjectKey: trimmedKey,
	})
	if err != nil {
		return nil, fmt.Errorf("encode confirm archive request: %w", err)
	}

	path := "/v1/debug-files/" + url.PathEscape(trimmedID) + "/archive/confirm"
	body, err := c.doReadAllWithToken(ctx, http.MethodPost, path, nil, bytes.NewReader(payload), c.selectedDebugFileUploadToken())
	if err != nil {
		return nil, err
	}

	var wrapped struct {
		DebugFile DebugFile `json:"debug_file"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return nil, fmt.Errorf("decode response %s: %w", path, err)
	}
	return &wrapped.DebugFile, nil
}

// ResymbolicateEvents triggers server-side repair symbolication and re-fingerprinting
// of stored events via POST /v1/events/resymbolicate.
func (c *Client) ResymbolicateEvents(ctx context.Context, request ResymbolicateEventsRequest) (*ResymbolicateEventsResult, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode resymbolicate request: %w", err)
	}

	body, err := c.doReadAll(ctx, http.MethodPost, "/v1/events/resymbolicate", nil, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}

	var result ResymbolicateEventsResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode response /v1/events/resymbolicate: %w", err)
	}
	if result.AbandonedGroups == nil {
		result.AbandonedGroups = []string{}
	}
	return &result, nil
}
