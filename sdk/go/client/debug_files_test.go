// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListDebugFiles(t *testing.T) {
	t.Parallel()

	uploadedAt := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/debug-files", r.URL.Path)
		assert.Equal(t, "Bearer query-token", r.Header.Get("Authorization"))
		assert.Equal(t, "11111111-2222-3333-4444-555555555555", r.URL.Query().Get("debug_id"))
		assert.Equal(t, "uzir-client", r.URL.Query().Get("project"))
		assert.Equal(t, "1.2.3", r.URL.Query().Get("release"))
		assert.Equal(t, "macho", r.URL.Query().Get("object_kind"))
		assert.Equal(t, "arm64", r.URL.Query().Get("arch"))
		assert.Equal(t, "25", r.URL.Query().Get("limit"))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"debug_files": []DebugFile{
				{
					DebugID:         "11111111-2222-3333-4444-555555555555",
					ProjectID:       "1",
					ObjectKind:      "macho",
					Arch:            "arm64",
					ObjectName:      "uzir.dSYM",
					Release:         "1.2.3",
					OriginalSize:    1048576,
					OriginalSHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					SymcacheBytes:   4096,
					SymcacheVersion: 1,
					ArchiveKey:      "prod/debug-files/11111111-2222-3333-4444-555555555555",
					UploadedAt:      uploadedAt,
				},
			},
		})
	}))
	defer srv.Close()

	c := New(srv.URL, "query-token", WithDebugFileUploadToken("upload-token"))
	files, err := c.ListDebugFiles(context.Background(), DebugFileQuery{
		DebugID:    "11111111-2222-3333-4444-555555555555",
		Project:    "uzir-client",
		Release:    "1.2.3",
		ObjectKind: "macho",
		Arch:       "arm64",
		Limit:      25,
	})
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "11111111-2222-3333-4444-555555555555", files[0].DebugID)
	assert.Equal(t, "uzir.dSYM", files[0].ObjectName)
	assert.Equal(t, uploadedAt, files[0].UploadedAt)
}

func TestUploadDebugFileSymcache(t *testing.T) {
	t.Parallel()

	payload := []byte("OBSVSYMC-mock-binary-payload")
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Equal(t, "/v1/debug-files/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/symcache", r.URL.Path)
		assert.Equal(t, "application/octet-stream", r.Header.Get("Content-Type"))
		assert.Equal(t, "Bearer upload-token", r.Header.Get("Authorization"))
		assert.Equal(t, "uzir-client", r.URL.Query().Get("project"))
		assert.Equal(t, "uzir.dSYM", r.URL.Query().Get("object_name"))
		assert.Equal(t, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", r.URL.Query().Get("original_sha256"))
		assert.Equal(t, "2048", r.URL.Query().Get("original_size"))
		assert.Equal(t, "1.5.0", r.URL.Query().Get("release"))
		assert.Equal(t, "macho", r.URL.Query().Get("object_kind"))
		assert.Equal(t, "arm64", r.URL.Query().Get("arch"))
		assert.Equal(t, "code-123", r.URL.Query().Get("code_id"))
		assert.Equal(t, int64(len(payload)), r.ContentLength)

		gotBody, readErr := io.ReadAll(r.Body)
		require.NoError(t, readErr)
		assert.Equal(t, payload, gotBody)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(UploadDebugFileSymcacheResult{
			DebugFile: DebugFile{
				DebugID:         "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
				ProjectID:       "1",
				ObjectKind:      "macho",
				Arch:            "arm64",
				ObjectName:      "uzir.dSYM",
				SymcacheBytes:   int64(len(payload)),
				SymcacheVersion: 1,
			},
			Created:  callCount == 1,
			Replaced: false,
		})
	}))
	defer srv.Close()

	c := New(srv.URL, "query-token", WithDebugFileUploadToken("upload-token"))
	req := UploadDebugFileSymcacheRequest{
		DebugID:        "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		Project:        "uzir-client",
		ObjectName:     "uzir.dSYM",
		OriginalSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		OriginalSize:   2048,
		CodeID:         "code-123",
		ObjectKind:     "macho",
		Arch:           "arm64",
		Release:        "1.5.0",
		ContentLength:  int64(len(payload)),
	}

	first, err := c.UploadDebugFileSymcache(context.Background(), req, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.True(t, first.Created)
	assert.False(t, first.Replaced)
	assert.False(t, first.AlreadyPresent())

	second, err := c.UploadDebugFileSymcache(context.Background(), req, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.False(t, second.Created)
	assert.False(t, second.Replaced)
	assert.True(t, second.AlreadyPresent())
}

func TestUploadDebugFileSymcacheValidation(t *testing.T) {
	t.Parallel()

	c := New("http://127.0.0.1:8081", "token")
	valid := UploadDebugFileSymcacheRequest{
		DebugID:        "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		Project:        "1",
		ObjectName:     "uzir.dSYM",
		OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		OriginalSize:   10,
	}

	_, err := c.UploadDebugFileSymcache(context.Background(), UploadDebugFileSymcacheRequest{}, bytes.NewReader(nil))
	require.Error(t, err)

	badSize := valid
	badSize.OriginalSize = -1
	_, err = c.UploadDebugFileSymcache(context.Background(), badSize, bytes.NewReader(nil))
	require.Error(t, err)

	_, err = c.UploadDebugFileSymcache(context.Background(), valid, nil)
	require.Error(t, err)
}

func TestUploadDebugFileSymcacheConflictCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		body     string
		wantCode string
		wantMsg  string
	}{
		{
			name:     "unsupported symcache version code",
			body:     `{"title":"Conflict","status":409,"detail":"unsupported symcache format version 2","code":"unsupported_symcache_version"}`,
			wantCode: DebugFileConflictCodeUnsupportedVersion,
			wantMsg:  "unsupported symcache format version 2",
		},
		{
			name:     "generic conflict code",
			body:     `{"title":"Conflict","status":409,"detail":"debug_id already exists with different metadata","code":"conflict"}`,
			wantCode: DebugFileConflictCodeConflict,
			wantMsg:  "debug_id already exists with different metadata",
		},
		{
			name:     "legacy 409 without code",
			body:     `{"title":"Conflict","status":409,"detail":"conflict from older server"}`,
			wantCode: "",
			wantMsg:  "conflict from older server",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := New(srv.URL, "query-token")
			_, err := c.UploadDebugFileSymcache(context.Background(), UploadDebugFileSymcacheRequest{
				DebugID:        "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
				Project:        "1",
				ObjectName:     "uzir.dSYM",
				OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				OriginalSize:   10,
			}, bytes.NewReader([]byte("symcache-bytes")))
			require.Error(t, err)

			var apiErr *APIError
			require.True(t, errors.As(err, &apiErr))
			assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
			assert.Equal(t, tc.wantCode, apiErr.Code)
			assert.Equal(t, tc.wantMsg, apiErr.Message)
			assert.Equal(t, tc.body, apiErr.Body)
		})
	}
}

func TestDebugFileUploadTokenPrecedence(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "query-token", New("https://observe.example", "query-token").selectedDebugFileUploadToken())
	assert.Equal(t, "admin-token", New(
		"https://observe.example",
		"query-token",
		WithAdminToken("admin-token"),
	).selectedDebugFileUploadToken())
	assert.Equal(t, "upload-token", New(
		"https://observe.example",
		"query-token",
		WithAdminToken("admin-token"),
		WithDebugFileUploadToken("upload-token"),
	).selectedDebugFileUploadToken())
}

func TestPresignAndConfirmDebugFileArchive(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
	const secretPresignedPut = "https://objects.example.com/bucket/debug-files/id?X-Amz-Signature=supersecretput"
	const secretPresignedGet = "https://objects.example.com/bucket/debug-files/id?X-Amz-Signature=supersecretget"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/v1/debug-files/11111111-2222-3333-4444-555555555555/archive/presign-put":
			assert.Equal(t, "Bearer upload-token", r.Header.Get("Authorization"))
			assert.Equal(t, "600", r.URL.Query().Get("expires_in_seconds"))
			_ = json.NewEncoder(w).Encode(PresignedDebugFileURL{
				URL:       secretPresignedPut,
				Method:    http.MethodPut,
				ObjectKey: "prod/debug-files/11111111-2222-3333-4444-555555555555",
				ExpiresAt: expiresAt,
			})
		case "/v1/debug-files/11111111-2222-3333-4444-555555555555/archive/confirm":
			assert.Equal(t, "Bearer upload-token", r.Header.Get("Authorization"))
			var body struct {
				ObjectKey string `json:"object_key"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "prod/debug-files/11111111-2222-3333-4444-555555555555", body.ObjectKey)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"debug_file": DebugFile{
					DebugID:    "11111111-2222-3333-4444-555555555555",
					ArchiveKey: body.ObjectKey,
				},
			})
		case "/v1/debug-files/11111111-2222-3333-4444-555555555555/archive/presign-get":
			assert.Equal(t, "Bearer query-token", r.Header.Get("Authorization"))
			assert.Empty(t, r.URL.Query().Get("expires_in_seconds"))
			_ = json.NewEncoder(w).Encode(PresignedDebugFileURL{
				URL:       secretPresignedGet,
				Method:    http.MethodGet,
				ObjectKey: "prod/debug-files/11111111-2222-3333-4444-555555555555",
				ExpiresAt: expiresAt,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "query-token", WithDebugFileUploadToken("upload-token"))
	const debugID = "11111111-2222-3333-4444-555555555555"

	putURL, err := c.PresignPutDebugFile(context.Background(), debugID, 10*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, secretPresignedPut, putURL.URL)
	assert.Equal(t, http.MethodPut, putURL.Method)
	assert.Equal(t, "prod/debug-files/"+debugID, putURL.ObjectKey)

	// PresignedDebugFileURL.String and LogValue must never leak the signed URL.
	assert.NotContains(t, putURL.String(), "supersecretput")
	assert.Contains(t, putURL.String(), "[redacted]")

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	logger.Info("presigned", "target", putURL)
	assert.NotContains(t, logBuf.String(), "supersecretput")
	assert.Contains(t, logBuf.String(), "[redacted]")

	confirmed, err := c.ConfirmDebugFileArchive(context.Background(), debugID, putURL.ObjectKey)
	require.NoError(t, err)
	assert.Equal(t, putURL.ObjectKey, confirmed.ArchiveKey)

	getURL, err := c.PresignGetDebugFile(context.Background(), debugID, 0)
	require.NoError(t, err)
	assert.Equal(t, secretPresignedGet, getURL.URL)
	assert.Equal(t, http.MethodGet, getURL.Method)

	// Validation errors.
	_, err = c.PresignPutDebugFile(context.Background(), "", 0)
	require.Error(t, err)
	_, err = c.PresignPutDebugFile(context.Background(), debugID, -1*time.Second)
	require.Error(t, err)
	_, err = c.PresignGetDebugFile(context.Background(), debugID, 500*time.Millisecond)
	require.Error(t, err)
	_, err = c.ConfirmDebugFileArchive(context.Background(), debugID, "")
	require.Error(t, err)
}

func TestResymbolicateEvents(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/events/resymbolicate", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "Bearer query-token", r.Header.Get("Authorization"))

		var req ResymbolicateEventsRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "uzir-client", req.Project)
		assert.Equal(t, "1.5.0", req.Release)
		assert.Equal(t, []SymbolicationStatus{SymbolicationStatusMissingSymbols, SymbolicationStatusFailed}, req.Statuses)
		assert.True(t, req.DryRun)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ResymbolicateEventsResult{
			EventsScanned:        4,
			EventsResymbolicated: 3,
			EventsMoved:          2,
			AbandonedGroups:      []string{"group-old-1"},
			Unchanged:            1,
			DryRun:               true,
		})
	}))
	defer srv.Close()

	c := New(srv.URL, "query-token")
	res, err := c.ResymbolicateEvents(context.Background(), ResymbolicateEventsRequest{
		Project:  "uzir-client",
		Release:  "1.5.0",
		Statuses: []SymbolicationStatus{SymbolicationStatusMissingSymbols, SymbolicationStatusFailed},
		DryRun:   true,
	})
	require.NoError(t, err)
	assert.Equal(t, 4, res.EventsScanned)
	assert.Equal(t, 3, res.EventsResymbolicated)
	assert.Equal(t, 2, res.EventsMoved)
	assert.Equal(t, []string{"group-old-1"}, res.AbandonedGroups)
	assert.Equal(t, 1, res.Unchanged)
	assert.True(t, res.DryRun)
}
