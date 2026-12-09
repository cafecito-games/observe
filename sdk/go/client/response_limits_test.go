// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientRefusesOversizedDeclaredResponse(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A declared Content-Length above the limit is refused before the body
		// is read, so the oversized body below is never transferred.
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(4096))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 4096))
	}))
	defer srv.Close()

	c := New(srv.URL, "token", WithMaxResponseBytes(1024))
	_, err := c.Stats(context.Background())
	require.ErrorIs(t, err, ErrResponseTooLarge)
}

func TestClientRefusesOversizedUndeclaredResponse(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Chunked response: no Content-Length to check, so only the streaming
		// limit stands between the client and an unbounded read.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		for range 64 {
			_, _ = w.Write(bytes.Repeat([]byte("a"), 1024))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "token", WithMaxResponseBytes(4096))
	_, err := c.Stats(context.Background())
	require.ErrorIs(t, err, ErrResponseTooLarge)
}

func TestClientRefusesOversizedAttachment(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		for range 16 {
			_, _ = w.Write(bytes.Repeat([]byte("b"), 1024))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "token", WithMaxAttachmentBytes(2048))
	_, _, err := c.GetAttachment(context.Background(), "event-1", "core.dmp")
	require.ErrorIs(t, err, ErrResponseTooLarge)
}

func TestClientServesResponsesInsideTheLimit(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"uptime_seconds":42}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "token", WithMaxResponseBytes(1<<20))
	stats, err := c.Stats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(42), stats.UptimeSeconds)
}

func TestClientDisablesLimitWithNonPositiveValue(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"uptime_seconds":7}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "token", WithMaxResponseBytes(0))
	stats, err := c.Stats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(7), stats.UptimeSeconds)
}

// TestDefaultMaxResponseBytes pins the client's default read bound because the
// server sizes its own default metric-query point budget against it: at the
// widest aggregation set a point serializes to roughly 167 bytes, so the
// server's budget is chosen so a maximal response stays under this number.
// Raising or lowering this requires revisiting config.DefaultMaxQueryPoints in
// the server module, whose test mirrors this constant.
func TestDefaultMaxResponseBytes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(64<<20), int64(DefaultMaxResponseBytes),
		"server config.DefaultMaxQueryPoints is sized against this bound; change both together")
	assert.Equal(t, int64(64<<20), int64(DefaultMaxAttachmentBytes))
}
