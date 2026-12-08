// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSentryDSN(t *testing.T) {
	parsed, err := parseSentryDSN("https://abc123@observe.example.com:8443/prefix/42")
	require.NoError(t, err)
	assert.Equal(t, "abc123", parsed.PublicKey)
	assert.Equal(t, "42", parsed.ProjectID)
	assert.Equal(t, "https://observe.example.com:8443/prefix/api/42/envelope/", parsed.EnvelopeURL)

	_, err = parseSentryDSN("http://127.0.0.1:8080/1")
	require.Error(t, err, "missing public key must fail")

	_, err = parseSentryDSN("http://key@127.0.0.1:8080/")
	require.Error(t, err, "missing project id must fail")

	_, err = parseSentryDSN("ftp://key@127.0.0.1/1")
	require.Error(t, err, "unsupported scheme must fail")
}

func TestSendCommands_EnvelopeEmission(t *testing.T) {
	var (
		mu       sync.Mutex
		received []string
		authHdrs []string
	)
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/1/envelope/", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		received = append(received, string(body))
		authHdrs = append(authHdrs, r.Header.Get("X-Sentry-Auth"))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer ingest.Close()

	dsn := "http://testkey123@" + strings.TrimPrefix(ingest.URL, "http://") + "/1"

	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), args, bytes.NewReader(nil), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// 1. send metric
	code, out, errOut := run(
		"--json", "send", "metric", "game.custom.latency_ms", "23.5",
		"--dsn", dsn, "--type", "distribution", "--unit", "millisecond",
		"--service", "gameserver", "--server", "node-1", "--attr", "zone=town_square",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var metricRes sendResult
	require.NoError(t, json.Unmarshal([]byte(out), &metricRes))
	assert.Equal(t, "metric", metricRes.Kind)
	assert.Equal(t, 1, metricRes.ItemsSent)

	// 2. send log
	code, out, errOut = run(
		"--json", "send", "log", "custom smoke test warning",
		"--dsn", dsn, "--level", "warn", "--service", "gameserver", "--server", "node-1", "--attr", "attempt=3",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var logRes sendResult
	require.NoError(t, json.Unmarshal([]byte(out), &logRes))
	assert.Equal(t, "log", logRes.Kind)

	// 3. send event with attachment
	attachPath := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(attachPath, []byte(`{"ok":true}`), 0o600))
	code, out, errOut = run(
		"--json", "send", "event", "boom on tick",
		"--dsn", dsn, "--exception-type", "*game.TickError", "--service", "gameserver", "--server", "node-1",
		"--attach", attachPath,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var eventRes sendResult
	require.NoError(t, json.Unmarshal([]byte(out), &eventRes))
	assert.Equal(t, "event", eventRes.Kind)
	assert.NotEmpty(t, eventRes.EventID)

	// 4. send feedback
	code, out, errOut = run(
		"--json", "send", "feedback", "door stuck in tavern",
		"--dsn", dsn, "--name", "Mira", "--event-id", eventRes.EventID,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var fbRes sendResult
	require.NoError(t, json.Unmarshal([]byte(out), &fbRes))
	assert.Equal(t, "feedback", fbRes.Kind)

	// 5. send demo
	code, out, errOut = run(
		"--json", "send", "demo", "--dsn", dsn, "--points", "6", "--server", "node-2",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var demoRes demoSummary
	require.NoError(t, json.Unmarshal([]byte(out), &demoRes))
	assert.Equal(t, "node-2", demoRes.ServerID)
	assert.NotEmpty(t, demoRes.TraceID)
	assert.Positive(t, demoRes.MetricsSent)

	mu.Lock()
	defer mu.Unlock()
	require.GreaterOrEqual(t, len(received), 5)
	for _, hdr := range authHdrs {
		assert.Contains(t, hdr, "sentry_key=testkey123")
	}
	joined := strings.Join(received, "\n")
	assert.Contains(t, joined, `"trace_metric"`)
	assert.Contains(t, joined, "game.custom.latency_ms")
	assert.Contains(t, joined, "custom smoke test warning")
	assert.Contains(t, joined, "boom on tick")
	assert.Contains(t, joined, `{"ok":true}`)
	assert.Contains(t, joined, "door stuck in tavern")
}
