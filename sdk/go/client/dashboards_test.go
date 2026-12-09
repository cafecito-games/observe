// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientDashboardsCRUDAndDryRun(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var (
		gotAuthHeaders []string
		gotDryRun      string
		gotPutBody     map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthHeaders = append(gotAuthHeaders, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/dashboards":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dashboards": []DashboardSummary{
					{
						Name:        "checkout-health",
						Title:       "Checkout Health",
						Project:     "checkout-api",
						Revision:    2,
						UpdatedAt:   now,
						UpdatedBy:   "admin",
						WidgetCount: 5,
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/dashboards/checkout-health":
			_ = json.NewEncoder(w).Encode(StoredDashboard{
				Name:      "checkout-health",
				Revision:  2,
				CreatedAt: now,
				UpdatedAt: now,
				UpdatedBy: "admin",
				Document:  json.RawMessage(`{"version":1,"dashboard":"checkout-health","title":"Checkout Health","sections":[]}`),
			})

		case r.Method == http.MethodPut && r.URL.Path == "/v1/dashboards/checkout-health":
			gotDryRun = r.URL.Query().Get("dry_run")
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &gotPutBody))
			_ = json.NewEncoder(w).Encode(DashboardPutResponse{
				Name:      "checkout-health",
				Revision:  3,
				DryRun:    gotDryRun == "true",
				CreatedAt: now,
				UpdatedAt: now,
				UpdatedBy: "admin",
				Diff: DashboardDiff{
					SectionsAdded:   []string{"payments"},
					SectionsRemoved: []string{},
					WidgetsAdded: []DashboardWidgetChange{
						{Section: "payments", Row: 0, Widget: 0, Type: "note", Title: "Runbook"},
					},
					WidgetsRemoved: []DashboardWidgetChange{},
					WidgetsChanged: []DashboardWidgetChange{},
				},
			})

		case r.Method == http.MethodDelete && r.URL.Path == "/v1/dashboards/checkout-health":
			_ = json.NewEncoder(w).Encode(DashboardDeleteResponse{
				Name:    "checkout-health",
				Deleted: true,
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "query-tok", WithAdminToken("admin-tok"))
	ctx := context.Background()

	list, err := c.ListDashboards(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "checkout-health", list[0].Name)
	assert.Equal(t, 5, list[0].WidgetCount)

	got, err := c.GetDashboard(ctx, "checkout-health")
	require.NoError(t, err)
	assert.Equal(t, int64(2), got.Revision)
	assert.JSONEq(t, `{"version":1,"dashboard":"checkout-health","title":"Checkout Health","sections":[]}`, string(got.Document))

	rev2 := int64(2)
	putResp, err := c.PutDashboard(ctx, "checkout-health", DashboardSubmission{
		Revision: &rev2,
		Document: json.RawMessage(`{"version":1,"dashboard":"checkout-health","title":"Updated","sections":[]}`),
		DryRun:   true,
	})
	require.NoError(t, err)
	assert.True(t, putResp.DryRun)
	assert.Equal(t, "true", gotDryRun)
	assert.Equal(t, float64(2), gotPutBody["revision"])
	assert.Equal(t, []string{"payments"}, putResp.Diff.SectionsAdded)

	delResp, err := c.DeleteDashboard(ctx, "checkout-health")
	require.NoError(t, err)
	assert.Equal(t, "checkout-health", delResp.Name)
	assert.True(t, delResp.Deleted)

	// Reads use query token; writes prefer admin token when configured.
	assert.Equal(t, []string{
		"Bearer query-tok",
		"Bearer query-tok",
		"Bearer admin-tok",
		"Bearer admin-tok",
	}, gotAuthHeaders)
}

func TestClientDashboardsWriteFallsBackToQueryToken(t *testing.T) {
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DashboardPutResponse{
			Name:     "device-board",
			Revision: 1,
		})
	}))
	defer srv.Close()

	c := New(srv.URL, "device-tok")
	resp, err := c.PutDashboard(context.Background(), "device-board", DashboardSubmission{
		Document: json.RawMessage(`{"version":1,"dashboard":"device-board"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.Revision)
	assert.Equal(t, "Bearer device-tok", seenAuth)
}

func TestClientDashboardsErrorClassification(t *testing.T) {
	conflictTime := time.Date(2026, 12, 9, 13, 15, 0, 0, time.UTC)

	t.Run("409 conflict decodes revision updated_at and updated_by", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":      "Conflict",
				"status":     409,
				"detail":     `dashboard "checkout" revision conflict: current revision is 4`,
				"revision":   4,
				"updated_at": conflictTime.Format(time.RFC3339Nano),
				"updated_by": "device:ipad-wall",
			})
		}))
		defer srv.Close()

		c := New(srv.URL, "tok")
		_, err := c.PutDashboard(context.Background(), "checkout", DashboardSubmission{
			Document: json.RawMessage(`{"version":1,"dashboard":"checkout"}`),
		})
		var conflictErr *DashboardConflictError
		require.ErrorAs(t, err, &conflictErr)
		assert.Equal(t, int64(4), conflictErr.Revision)
		assert.Equal(t, "device:ipad-wall", conflictErr.UpdatedBy)
		require.NotNil(t, conflictErr.UpdatedAt)
		assert.True(t, conflictTime.Equal(*conflictErr.UpdatedAt))
		assert.Contains(t, conflictErr.Error(), "current revision 4")

		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	})

	t.Run("422 validation decodes full structured error list", func(t *testing.T) {
		row0 := 0
		widget1 := 1
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":  "Unprocessable Entity",
				"status": 422,
				"detail": "dashboard validation failed with 2 error(s)",
				"validation_errors": []DashboardValidationIssue{
					{Field: "title", Message: "title is required"},
					{SectionID: "overview", RowIndex: &row0, WidgetIndex: &widget1, Field: "type", Message: "unsupported widget type"},
				},
			})
		}))
		defer srv.Close()

		c := New(srv.URL, "tok")
		_, err := c.PutDashboard(context.Background(), "checkout", DashboardSubmission{
			Document: json.RawMessage(`{"version":1,"dashboard":"checkout"}`),
		})
		var valErr *DashboardValidationError
		require.ErrorAs(t, err, &valErr)
		require.Len(t, valErr.Errors, 2)
		assert.Equal(t, "title", valErr.Errors[0].Field)
		assert.Equal(t, "overview", valErr.Errors[1].SectionID)
		assert.Contains(t, valErr.Error(), `section "overview" row 0 widget 1 (type): unsupported widget type`)

		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	})

	t.Run("404 and 400 remain APIError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"dashboard not found"}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","status":400,"detail":"dashboard version 9 exceeds the highest supported version 1"}`))
		}))
		defer srv.Close()

		c := New(srv.URL, "tok")
		_, err := c.GetDashboard(context.Background(), "missing")
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)

		_, err = c.PutDashboard(context.Background(), "future", DashboardSubmission{
			Document: json.RawMessage(`{"version":9,"dashboard":"future"}`),
		})
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Contains(t, apiErr.Message, "highest supported version 1")
	})

	t.Run("client-side argument validation", func(t *testing.T) {
		c := New("http://127.0.0.1:1", "tok")
		_, err := c.GetDashboard(context.Background(), " ")
		require.Error(t, err)
		_, err = c.PutDashboard(context.Background(), "", DashboardSubmission{Document: json.RawMessage(`{}`)})
		require.Error(t, err)
		_, err = c.PutDashboard(context.Background(), "board", DashboardSubmission{})
		require.Error(t, err)
		_, err = c.DeleteDashboard(context.Background(), "")
		require.Error(t, err)

		var apiErr *APIError
		assert.False(t, errors.As(err, &apiErr))
	})
}
