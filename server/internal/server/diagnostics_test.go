// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/diagnostics"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestGetIssueDiagnosticBundleEndpoint(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, store := startTestServer(t, cfg)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	traceID := "11112222333344445555666677778888"
	groupID := "grp-http-diag"

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-http-1",
			GroupID:        groupID,
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "gateway",
			ServerID:       "gw-01",
			Environment:    "production",
			Release:        "gw@2.0.0",
			Title:          "GatewayError: bad upstream response",
			ExceptionType:  "GatewayError",
			ExceptionValue: "bad upstream response",
			TraceID:        traceID,
			Tags:           map[string]string{"service": "gateway"},
			RawPayload: json.RawMessage(`{
				"event_id": "evt-http-1",
				"exception": {"values": [{"type": "GatewayError", "value": "bad upstream response", "stacktrace": {"frames": [{"filename": "gateway/proxy.go", "function": "Forward", "lineno": 55, "in_app": true}]}}]}
			}`),
		}},
		Logs: []model.LogRecord{{
			Timestamp: now.Add(-10 * time.Second),
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "gateway",
			ServerID:  "gw-01",
			TraceID:   traceID,
			Body:      "upstream returned 502",
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-http-1",
			ProjectID:   "1",
			Timestamp:   now,
			Filename:    "notes.txt",
			ContentType: "text/plain",
			Data:        []byte("upstream body excerpt"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	queryBaseURL := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	doGet := func(t *testing.T, path string, token string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBaseURL+path, nil)
		require.NoError(t, err)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, body
	}

	t.Run("200 populated with note", func(t *testing.T) {
		statusCode, body := doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?event_limit=10&note="+url.QueryEscape("seen after deploy"), cfg.Server.QueryToken)
		require.Equal(t, http.StatusOK, statusCode, string(body))

		var bundle model.IssueDiagnosticBundle
		require.NoError(t, json.Unmarshal(body, &bundle))
		assert.Equal(t, "[gateway] GatewayError: bad upstream response", bundle.SuggestedTitle)
		assert.Equal(t, "seen after deploy", bundle.Bundle.AdditionalNotes)
		assert.Contains(t, bundle.Markdown, "## Triage Notes")
		assert.Contains(t, bundle.Markdown, "gateway/proxy.go:55")
		assert.Len(t, bundle.Bundle.CorrelatedLogs, 1)
		assert.Len(t, bundle.Bundle.Attachments, 1)
		assert.Equal(t, "upstream body excerpt", bundle.Bundle.Attachments[0].TextExcerpt)
	})

	t.Run("200 with include_logs=false and include_attachments=false", func(t *testing.T) {
		statusCode, body := doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?include_logs=false&include_attachments=false", cfg.Server.QueryToken)
		require.Equal(t, http.StatusOK, statusCode, string(body))

		var bundle model.IssueDiagnosticBundle
		require.NoError(t, json.Unmarshal(body, &bundle))
		assert.Empty(t, bundle.Bundle.CorrelatedLogs)
		assert.Empty(t, bundle.Bundle.Attachments)
	})

	t.Run("404 missing issue", func(t *testing.T) {
		statusCode, _ := doGet(t, "/v1/issues/nonexistent-group/diagnostic-bundle", cfg.Server.QueryToken)
		assert.Equal(t, http.StatusNotFound, statusCode)
	})

	t.Run("400 invalid query parameters", func(t *testing.T) {
		statusCode, _ := doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?event_limit=-5", cfg.Server.QueryToken)
		assert.Equal(t, http.StatusBadRequest, statusCode)

		statusCode, _ = doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?include_logs=maybe", cfg.Server.QueryToken)
		assert.Equal(t, http.StatusBadRequest, statusCode)

		statusCode, _ = doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?include_attachments=nope", cfg.Server.QueryToken)
		assert.Equal(t, http.StatusBadRequest, statusCode)

		multiByteNote := strings.Repeat("🔥", 3000)
		statusCode, _ = doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?note="+url.QueryEscape(multiByteNote), cfg.Server.QueryToken)
		assert.Equal(t, http.StatusOK, statusCode)

		oversizedNote := strings.Repeat("a", diagnostics.MaxQueryNoteChars+1)
		statusCode, _ = doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle?note="+oversizedNote, cfg.Server.QueryToken)
		assert.Equal(t, http.StatusBadRequest, statusCode)
	})

	t.Run("401 unauthorized", func(t *testing.T) {
		statusCode, _ := doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle", "")
		assert.Equal(t, http.StatusUnauthorized, statusCode)
	})

	t.Run("device auth grants enforced", func(t *testing.T) {
		queryCode, err := store.CreateCode(ctx, "reader", []string{model.DeviceGrantQuery}, time.Hour)
		require.NoError(t, err)
		queryDevice, err := store.ClaimCode(ctx, queryCode.Code, "Reader iPhone")
		require.NoError(t, err)

		statusCode, _ := doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle", queryDevice.Token)
		assert.Equal(t, http.StatusOK, statusCode)

		noQueryCode, err := store.CreateCode(ctx, "push-only", []string{model.DeviceGrantAlertPush}, time.Hour)
		require.NoError(t, err)
		pushOnlyDevice, err := store.ClaimCode(ctx, noQueryCode.Code, "Push Only")
		require.NoError(t, err)

		statusCode, _ = doGet(t, "/v1/issues/"+groupID+"/diagnostic-bundle", pushOnlyDevice.Token)
		assert.Equal(t, http.StatusForbidden, statusCode)
	})
}
