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
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DashboardSummary describes a stored dashboard returned by ListDashboards
// without transferring the full document body.
type DashboardSummary struct {
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	Project     string    `json:"project,omitempty"`
	Revision    int64     `json:"revision"`
	UpdatedAt   time.Time `json:"updated_at"`
	UpdatedBy   string    `json:"updated_by"`
	WidgetCount int       `json:"widget_count"`
}

// StoredDashboard holds a persisted dashboard document together with its
// server-managed revision and provenance metadata.
type StoredDashboard struct {
	Name      string          `json:"name"`
	Revision  int64           `json:"revision"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	UpdatedBy string          `json:"updated_by"`
	Document  json.RawMessage `json:"document"`
}

// DashboardSubmission carries the payload and options for PutDashboard.
type DashboardSubmission struct {
	// Revision is the optimistic concurrency revision returned by GetDashboard.
	// Leave nil when creating a new dashboard; set to the current revision when updating.
	Revision *int64 `json:"revision,omitempty"`
	// Document is the declarative JSON dashboard document to migrate, validate, and store.
	Document json.RawMessage `json:"document"`
	// DryRun previews validation and the structural diff without persisting changes.
	DryRun bool `json:"-"`
}

// DashboardWidgetChange identifies a widget added, removed, or modified within a section.
type DashboardWidgetChange struct {
	Section string `json:"section"`
	Row     int    `json:"row"`
	Widget  int    `json:"widget"`
	Type    string `json:"type,omitempty"`
	Title   string `json:"title,omitempty"`
}

// DashboardDiff summarizes structural section and widget changes for a dashboard write.
type DashboardDiff struct {
	SectionsAdded   []string                `json:"sections_added"`
	SectionsRemoved []string                `json:"sections_removed"`
	WidgetsAdded    []DashboardWidgetChange `json:"widgets_added"`
	WidgetsRemoved  []DashboardWidgetChange `json:"widgets_removed"`
	WidgetsChanged  []DashboardWidgetChange `json:"widgets_changed"`
}

// DashboardPutResponse reports the outcome of PutDashboard (persisted or dry-run preview).
type DashboardPutResponse struct {
	Name      string        `json:"name"`
	Revision  int64         `json:"revision"`
	DryRun    bool          `json:"dry_run"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	UpdatedBy string        `json:"updated_by"`
	Diff      DashboardDiff `json:"diff"`
}

// DashboardDeleteResponse confirms deletion of a stored dashboard.
type DashboardDeleteResponse struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// DashboardValidationIssue describes one validation failure returned by the server on HTTP 422.
type DashboardValidationIssue struct {
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
}

// String formats the validation issue with its section, row, widget, and field context.
func (i DashboardValidationIssue) String() string {
	var location []string
	if i.SectionID != "" {
		location = append(location, fmt.Sprintf("section %q", i.SectionID))
	}
	if i.RowIndex != nil {
		location = append(location, fmt.Sprintf("row %d", *i.RowIndex))
	}
	if i.WidgetIndex != nil {
		location = append(location, fmt.Sprintf("widget %d", *i.WidgetIndex))
	}
	prefix := strings.Join(location, " ")
	switch {
	case prefix != "" && i.Field != "":
		return fmt.Sprintf("%s (%s): %s", prefix, i.Field, i.Message)
	case prefix != "":
		return fmt.Sprintf("%s: %s", prefix, i.Message)
	case i.Field != "":
		return fmt.Sprintf("%s: %s", i.Field, i.Message)
	default:
		return i.Message
	}
}

// DashboardConflictError is returned when PutDashboard fails with HTTP 409 because
// the board already exists and the submitted revision is absent or stale.
type DashboardConflictError struct {
	Message   string
	Revision  int64
	UpdatedAt *time.Time
	UpdatedBy string
	APIError  *APIError
}

// Error implements the error interface.
func (e *DashboardConflictError) Error() string {
	msg := e.Message
	if msg == "" && e.APIError != nil {
		msg = e.APIError.Message
	}
	if msg == "" {
		msg = http.StatusText(http.StatusConflict)
	}
	return fmt.Sprintf("dashboard conflict (current revision %d): %s", e.Revision, msg)
}

// Unwrap returns the underlying APIError.
func (e *DashboardConflictError) Unwrap() error {
	return e.APIError
}

// DashboardValidationError is returned when PutDashboard fails with HTTP 422
// because the submitted dashboard document failed server-side validation.
type DashboardValidationError struct {
	Message  string
	Errors   []DashboardValidationIssue
	APIError *APIError
}

// Error implements the error interface.
func (e *DashboardValidationError) Error() string {
	if len(e.Errors) > 0 {
		parts := make([]string, len(e.Errors))
		for index, issue := range e.Errors {
			parts[index] = issue.String()
		}
		return fmt.Sprintf("dashboard validation failed: %s", strings.Join(parts, "; "))
	}
	msg := e.Message
	if msg == "" && e.APIError != nil {
		msg = e.APIError.Message
	}
	if msg == "" {
		msg = http.StatusText(http.StatusUnprocessableEntity)
	}
	return fmt.Sprintf("dashboard validation failed: %s", msg)
}

// Unwrap returns the underlying APIError.
func (e *DashboardValidationError) Unwrap() error {
	return e.APIError
}

// ListDashboards lists stored dashboard summaries from GET /v1/dashboards.
func (c *Client) ListDashboards(ctx context.Context) ([]DashboardSummary, error) {
	body, err := c.doDashboardReadAll(ctx, http.MethodGet, "/v1/dashboards", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[DashboardSummary](body, "dashboards", "items")
}

// GetDashboard retrieves a single stored dashboard and its revision from GET /v1/dashboards/{name}.
func (c *Client) GetDashboard(ctx context.Context, name string) (StoredDashboard, error) {
	if strings.TrimSpace(name) == "" {
		return StoredDashboard{}, errors.New("observe client: dashboard name is required")
	}
	path := "/v1/dashboards/" + url.PathEscape(name)
	body, err := c.doDashboardReadAll(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return StoredDashboard{}, err
	}
	var record StoredDashboard
	if err := json.Unmarshal(body, &record); err != nil {
		return StoredDashboard{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return record, nil
}

// PutDashboard creates or replaces a named dashboard via PUT /v1/dashboards/{name}.
// Optimistic concurrency conflicts are returned as *DashboardConflictError and
// validation failures are returned as *DashboardValidationError.
func (c *Client) PutDashboard(ctx context.Context, name string, req DashboardSubmission) (DashboardPutResponse, error) {
	if strings.TrimSpace(name) == "" {
		return DashboardPutResponse{}, errors.New("observe client: dashboard name is required")
	}
	trimmedDoc := bytes.TrimSpace(req.Document)
	if len(trimmedDoc) == 0 || bytes.Equal(trimmedDoc, []byte("null")) {
		return DashboardPutResponse{}, errors.New("observe client: dashboard document is required")
	}

	payload, err := json.Marshal(struct {
		Revision *int64          `json:"revision,omitempty"`
		Document json.RawMessage `json:"document"`
	}{
		Revision: req.Revision,
		Document: trimmedDoc,
	})
	if err != nil {
		return DashboardPutResponse{}, fmt.Errorf("encode dashboard submission: %w", err)
	}

	params := url.Values{}
	if req.DryRun {
		params.Set("dry_run", "true")
	}

	path := "/v1/dashboards/" + url.PathEscape(name)
	body, err := c.doDashboardWriteAll(ctx, http.MethodPut, path, params, bytes.NewReader(payload))
	if err != nil {
		return DashboardPutResponse{}, classifyDashboardPutError(err)
	}

	var response DashboardPutResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return DashboardPutResponse{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return response, nil
}

// DeleteDashboard removes a stored dashboard via DELETE /v1/dashboards/{name}.
func (c *Client) DeleteDashboard(ctx context.Context, name string) (DashboardDeleteResponse, error) {
	if strings.TrimSpace(name) == "" {
		return DashboardDeleteResponse{}, errors.New("observe client: dashboard name is required")
	}
	path := "/v1/dashboards/" + url.PathEscape(name)
	body, err := c.doDashboardWriteAll(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return DashboardDeleteResponse{}, err
	}

	var response DashboardDeleteResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return DashboardDeleteResponse{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return response, nil
}

func (c *Client) doDashboardReadAll(ctx context.Context, method, path string, params url.Values, body io.Reader) ([]byte, error) {
	token := c.token
	if token == "" {
		token = c.adminToken
	}
	return c.doReadAllWithToken(ctx, method, path, params, body, token)
}

func (c *Client) doDashboardWriteAll(ctx context.Context, method, path string, params url.Values, body io.Reader) ([]byte, error) {
	token := c.adminToken
	if token == "" {
		token = c.token
	}
	return c.doReadAllWithToken(ctx, method, path, params, body, token)
}

func classifyDashboardPutError(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}

	switch apiErr.StatusCode {
	case http.StatusConflict:
		var detail struct {
			Revision  int64      `json:"revision"`
			UpdatedAt *time.Time `json:"updated_at"`
			UpdatedBy string     `json:"updated_by"`
		}
		if apiErr.Body != "" {
			_ = json.Unmarshal([]byte(apiErr.Body), &detail)
		}
		return &DashboardConflictError{
			Message:   apiErr.Message,
			Revision:  detail.Revision,
			UpdatedAt: detail.UpdatedAt,
			UpdatedBy: detail.UpdatedBy,
			APIError:  apiErr,
		}
	case http.StatusUnprocessableEntity:
		var detail struct {
			ValidationErrors []DashboardValidationIssue `json:"validation_errors"`
			Errors           []apiErrorDetail           `json:"errors"`
		}
		if apiErr.Body != "" {
			_ = json.Unmarshal([]byte(apiErr.Body), &detail)
		}
		issues := detail.ValidationErrors
		if len(issues) == 0 && len(detail.Errors) > 0 {
			issues = make([]DashboardValidationIssue, 0, len(detail.Errors))
			for _, item := range detail.Errors {
				issues = append(issues, DashboardValidationIssue{
					Field:   item.Location,
					Message: item.Message,
				})
			}
		}
		return &DashboardValidationError{
			Message:  apiErr.Message,
			Errors:   issues,
			APIError: apiErr,
		}
	default:
		return err
	}
}
