// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetIssueDiagnosticBundle(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 1, 12, 30, 0, 0, time.UTC)
	includeLogs := false
	includeAttachments := true

	var capturedMethod, capturedPath, capturedAuth string
	var capturedQuery map[string][]string

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		capturedMethod = request.Method
		capturedPath = request.URL.EscapedPath()
		capturedAuth = request.Header.Get("Authorization")
		capturedQuery = request.URL.Query()

		writer.Header().Set("Content-Type", "application/json")
		response := IssueDiagnosticBundle{
			SuggestedTitle:    "[world-server] NullPointerException: missing entity",
			Markdown:          "## Issue Summary\n\nTest report\n",
			Truncated:         false,
			MarkdownLength:    30,
			MaxMarkdownLength: 60000,
			Sections: []DiagnosticBundleSection{
				{Key: "summary", Title: "Issue Summary", Included: true, ItemCount: 1},
				{Key: "exception", Title: "Exception & Stack Trace", Included: true, ItemCount: 3},
			},
			Bundle: DiagnosticBundleSummary{
				GeneratedAt:      now,
				ProjectSlug:      "uzir",
				EventSampleCount: 2,
				Issue: IssueGroup{
					GroupID:    "grp/special",
					ProjectID:  "1",
					Status:     IssueStatusUnresolved,
					Level:      "error",
					Title:      "NullPointerException: missing entity",
					Service:    "world-server",
					FirstSeen:  now.Add(-time.Hour),
					LastSeen:   now,
					EventCount: 14,
				},
				AdditionalNotes: "Reproduced during zone handoff",
				PrimaryEvent: &DiagnosticEventSummary{
					EventID:   "evt-1",
					Timestamp: now,
					Level:     "error",
					Title:     "NullPointerException: missing entity",
					Exceptions: []DiagnosticException{{
						Type:  "NullPointerException",
						Value: "missing entity",
						Frames: []DiagnosticStackFrame{{
							Filename:   "world/tick.go",
							Function:   "StepZone",
							LineNumber: 88,
							InApp:      true,
						}},
					}},
				},
				Trace: &DiagnosticTraceSummary{
					TraceID: "0123456789abcdef0123456789abcdef",
					Transactions: []DiagnosticTransactionSummary{{
						EventID:    "tx-1",
						Name:       "POST /zone/step",
						Op:         "http.server",
						Status:     "internal_error",
						DurationMs: 42.5,
					}},
				},
				FollowUpCommands: []string{"observe issues get grp/special"},
			},
		}
		require.NoError(t, json.NewEncoder(writer).Encode(response))
	}))
	defer server.Close()

	apiClient := New(server.URL, "query-secret-token")
	bundle, err := apiClient.GetIssueDiagnosticBundle(context.Background(), "grp/special", &DiagnosticBundleOptions{
		EventLimit:         15,
		IncludeLogs:        &includeLogs,
		IncludeAttachments: &includeAttachments,
		Note:               "Reproduced during zone handoff",
	})
	require.NoError(t, err)
	require.NotNil(t, bundle)

	assert.Equal(t, http.MethodGet, capturedMethod)
	assert.Equal(t, "/v1/issues/grp%2Fspecial/diagnostic-bundle", capturedPath)
	assert.Equal(t, "Bearer query-secret-token", capturedAuth)
	assert.Equal(t, []string{"15"}, capturedQuery["event_limit"])
	assert.Equal(t, []string{"false"}, capturedQuery["include_logs"])
	assert.Equal(t, []string{"true"}, capturedQuery["include_attachments"])
	assert.Equal(t, []string{"Reproduced during zone handoff"}, capturedQuery["note"])

	assert.Equal(t, "[world-server] NullPointerException: missing entity", bundle.SuggestedTitle)
	assert.Equal(t, 30, bundle.MarkdownLength)
	assert.Equal(t, 60000, bundle.MaxMarkdownLength)
	assert.Len(t, bundle.Sections, 2)
	assert.Equal(t, "uzir", bundle.Bundle.ProjectSlug)
	assert.NotNil(t, bundle.Bundle.AffectedServers)
	assert.NotNil(t, bundle.Bundle.CorrelatedLogs)
	assert.NotNil(t, bundle.Bundle.Feedback)
	assert.NotNil(t, bundle.Bundle.Attachments)
	require.NotNil(t, bundle.Bundle.PrimaryEvent)
	assert.NotNil(t, bundle.Bundle.PrimaryEvent.Breadcrumbs)
	require.NotNil(t, bundle.Bundle.Trace)
	assert.NotNil(t, bundle.Bundle.Trace.ErrorSpans)
}

func TestGetIssueDiagnosticBundleErrors(t *testing.T) {
	t.Parallel()

	t.Run("empty group id", func(t *testing.T) {
		t.Parallel()
		apiClient := New("http://127.0.0.1:8081", "token")
		_, err := apiClient.GetIssueDiagnosticBundle(context.Background(), "   ", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "group_id is required")
	})

	t.Run("404 not found", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Content-Type", "application/problem+json")
			writer.WriteHeader(http.StatusNotFound)
			_, _ = writer.Write([]byte(`{"title":"Not Found","status":404,"detail":"issue not found"}`))
		}))
		defer server.Close()

		apiClient := New(server.URL, "token")
		_, err := apiClient.GetIssueDiagnosticBundle(context.Background(), "missing-group", nil)
		require.Error(t, err)

		var apiErr *APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
		assert.Contains(t, apiErr.Message, "issue not found")
	})

	t.Run("401 unauthorized", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Content-Type", "application/problem+json")
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte(`{"title":"Unauthorized","status":401,"detail":"missing bearer token"}`))
		}))
		defer server.Close()

		apiClient := New(server.URL, "")
		_, err := apiClient.GetIssueDiagnosticBundle(context.Background(), "grp-1", nil)
		require.Error(t, err)

		var apiErr *APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
	})
}
