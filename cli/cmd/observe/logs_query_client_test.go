// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestLogsQueryOpaqueAndLegacyCursorContinuation(t *testing.T) {
	t.Parallel()

	const (
		opaqueToken  = "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0"
		legacyCursor = "1796743514202888000"
	)

	var seenCursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/logs", r.URL.Path)

		cursor := r.URL.Query().Get("cursor")
		seenCursors = append(seenCursors, cursor)

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Query().Get("q") == "legacy" && cursor == "":
			_, _ = w.Write([]byte(`{"logs":[{"id":2,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","level":"info","severity":9,"body":"legacy-page-1"}],"next_cursor":1796743514202888000,"has_more":true}`))
		case r.URL.Query().Get("q") == "legacy" && cursor == legacyCursor:
			_, _ = w.Write([]byte(`{"logs":[{"id":1,"timestamp":"2026-12-08T15:25:13.000000Z","project_id":"1","level":"info","severity":9,"body":"legacy-page-2"}],"has_more":false}`))
		case cursor == "":
			_, _ = w.Write([]byte(`{"logs":[{"id":2,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","level":"error","severity":17,"body":"opaque-page-1"}],"next_cursor":"` + opaqueToken + `","has_more":true}`))
		case cursor == opaqueToken:
			_, _ = w.Write([]byte(`{"logs":[{"id":1,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","level":"error","severity":17,"body":"opaque-page-2"}],"has_more":false}`))
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":400,"title":"Bad Request","detail":"invalid 'cursor': malformed log cursor"}`))
		}
	}))
	defer srv.Close()

	baseArgs := []string{"--url", srv.URL, "--token", "test-token"}

	// Opaque page 1 -> page 2.
	code, stdout, stderr := execCLI(t, append(baseArgs, "logs", "query", "--limit", "1", "--json")...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	var page1 cliLogPage
	require.NoError(t, json.Unmarshal([]byte(stdout), &page1))
	assert.True(t, page1.HasMore)
	assert.Equal(t, opaqueToken, page1.NextCursor)

	code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "query", "--limit", "1", "--cursor", page1.NextCursor)...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "opaque-page-2")
	assert.NotContains(t, stdout, "Next cursor:")

	// Legacy numeric server response -> CLI continuation.
	code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "query", "--q", "legacy", "--limit", "1")...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "legacy-page-1")
	assert.Contains(t, stdout, "Next cursor: "+legacyCursor)

	code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "query", "--q", "legacy", "--limit", "1", "--cursor", legacyCursor, "--json")...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	var legacyPage2 cliLogPage
	require.NoError(t, json.Unmarshal([]byte(stdout), &legacyPage2))
	assert.False(t, legacyPage2.HasMore)
	assert.Empty(t, legacyPage2.NextCursor)
	require.Len(t, legacyPage2.Logs, 1)
	assert.Equal(t, "legacy-page-2", legacyPage2.Logs[0].Body)

	// Malformed cursor surfaces server 400 error.
	code, _, stderr = execCLI(t, append(baseArgs, "logs", "query", "--cursor", "bad-token")...)
	assert.NotEqual(t, exitCodeOK, code)
	assert.Contains(t, stderr, "cursor")

	assert.Equal(t, []string{"", opaqueToken, "", legacyCursor, "bad-token"}, seenCursors)
}

func TestClientBackendQueryLogsHandlesOpaqueStringCursor(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/logs", r.URL.Path)
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		assert.Equal(t, "6", r.URL.Query().Get("limit"))
		assert.Equal(t, "warn,error", r.URL.Query().Get("level"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"logs":[{"id":10,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","level":"warn","severity":13,"body":"tui-row"}],"next_cursor":"eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MTB9","has_more":true}`))
	}))
	defer srv.Close()

	app := &cliApp{
		url:        srv.URL,
		token:      "test-token",
		httpClient: srv.Client(),
	}
	backend, err := app.openBackend(false)
	require.NoError(t, err)

	page, err := backend.QueryLogs(context.Background(), client.LogQuery{
		Levels: []string{"warn", "error"},
		Limit:  6,
		Cursor: "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MjB9",
	})
	require.NoError(t, err)
	require.Len(t, page.Logs, 1)
	assert.Equal(t, "tui-row", page.Logs[0].Body)
	assert.True(t, page.HasMore)
	assert.Equal(t, "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MTB9", page.NextCursor)
}

func TestLogsQueryEmptyPartialPageTextAndJSON(t *testing.T) {
	t.Parallel()

	const partialCursor = "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MTB9"

	var seenCursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/logs", r.URL.Path)
		seenCursors = append(seenCursors, r.URL.Query().Get("cursor"))
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"logs":[],"next_cursor":"` + partialCursor + `","has_more":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"logs":[],"has_more":false}`))
	}))
	defer srv.Close()

	baseArgs := []string{"--url", srv.URL, "--token", "test-token"}

	// Text output for an empty partial page must not claim "No logs found." and must print the cursor.
	code, stdout, stderr := execCLI(t, append(baseArgs, "logs", "query", "--q", "rare")...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.NotContains(t, stdout, "No logs found.")
	assert.Contains(t, stdout, "No matching logs found in the portion searched so far.")
	assert.Contains(t, stdout, "Next cursor: "+partialCursor)

	// --json output preserves the exact wire payload.
	code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "query", "--q", "rare", "--json")...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	var page cliLogPage
	require.NoError(t, json.Unmarshal([]byte(stdout), &page))
	assert.Empty(t, page.Logs)
	assert.True(t, page.HasMore)
	assert.Equal(t, partialCursor, page.NextCursor)

	// Empty final page after following cursor still reports "No logs found.".
	code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "query", "--q", "rare", "--cursor", partialCursor)...)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "No logs found.")
	assert.NotContains(t, stdout, "Next cursor:")

	// Verify clientBackend passes incoming Cursor on the wire and preserves response NextCursor.
	app := &cliApp{
		url:        srv.URL,
		token:      "test-token",
		httpClient: srv.Client(),
	}
	backend, err := app.openBackend(false)
	require.NoError(t, err)
	partial, err := backend.QueryLogs(context.Background(), client.LogQuery{Search: "rare"})
	require.NoError(t, err)
	assert.Empty(t, partial.Logs)
	assert.True(t, partial.HasMore)
	assert.Equal(t, partialCursor, partial.NextCursor)

	finalPage, err := backend.QueryLogs(context.Background(), client.LogQuery{Search: "rare", Cursor: partialCursor})
	require.NoError(t, err)
	assert.Empty(t, finalPage.Logs)
	assert.False(t, finalPage.HasMore)
	assert.Empty(t, finalPage.NextCursor)

	assert.Equal(t, []string{"", "", partialCursor, "", partialCursor}, seenCursors)
}
