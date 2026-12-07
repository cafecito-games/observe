// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/server"
	"github.com/cafecito-games/observe/internal/storage"
)

func TestParseSentryDSN(t *testing.T) {
	dsn, err := parseSentryDSN("http://pub123@100.90.242.117:8080/1")
	require.NoError(t, err)
	assert.Equal(t, "http://100.90.242.117:8080/api/1/envelope/", dsn.EnvelopeURL)
	assert.Equal(t, "pub123", dsn.PublicKey)
	assert.Equal(t, "1", dsn.ProjectID)

	dsnWithPrefix, err := parseSentryDSN("https://pub123:sec456@ingest.example.com/sentry/42")
	require.NoError(t, err)
	assert.Equal(t, "https://ingest.example.com/sentry/api/42/envelope/", dsnWithPrefix.EnvelopeURL)
	assert.Equal(t, "sec456", dsnWithPrefix.SecretKey)
	assert.Equal(t, "42", dsnWithPrefix.ProjectID)

	_, err = parseSentryDSN("ftp://pub@host/1")
	require.Error(t, err)
	_, err = parseSentryDSN("http://host/1")
	require.Error(t, err)
	_, err = parseSentryDSN("http://pub@host/")
	require.Error(t, err)
}

func TestSendCommands_EndToEndAgainstLiveServer(t *testing.T) {
	dataDir := t.TempDir()
	stripIP := true
	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         "send-test-token",
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          512,
		},
		Storage: config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       7,
			MaxSeriesPerProject: 10000,
			FlushInterval:       25 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{
			{
				ID:         "1",
				Slug:       "game-server",
				PublicKeys: []string{"testkey123"},
				StripIP:    &stripIP,
			},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	dsn := "http://testkey123@" + srv.IngestAddr() + "/1"
	queryURL := "http://" + srv.QueryAddr()
	token := "send-test-token"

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

	// 5. send demo (backfill 6 intervals)
	code, out, errOut = run(
		"--json", "send", "demo", "--dsn", dsn, "--points", "6", "--server", "node-2",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var demoRes demoSummary
	require.NoError(t, json.Unmarshal([]byte(out), &demoRes))
	assert.Equal(t, "node-2", demoRes.ServerID)
	assert.NotEmpty(t, demoRes.TraceID)
	assert.Positive(t, demoRes.MetricsSent)

	// Flush ingest pipeline & SQLite writer synchronously before querying.
	require.NoError(t, srv.Flush(context.Background()))

	// Verify metric query returns our sent metric.
	code, out, errOut = run(
		"--url", queryURL, "--token", token, "--json",
		"metrics", "query", "game.custom.latency_ms", "--project", "game-server", "--agg", "max", "--since", "10m",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var metricQueryRes model.MetricQueryResult
	require.NoError(t, json.Unmarshal([]byte(out), &metricQueryRes))
	require.NotEmpty(t, metricQueryRes.Series)
	assert.InDelta(t, 23.5, metricQueryRes.Series[0].Summary["max"], 0.01)

	// Verify log query returns our sent log.
	code, out, errOut = run(
		"--url", queryURL, "--token", token, "--json",
		"logs", "query", "--project", "game-server", "--q", "smoke test warning", "--since", "10m",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var logPage model.LogPage
	require.NoError(t, json.Unmarshal([]byte(out), &logPage))
	require.Len(t, logPage.Logs, 1)
	assert.Equal(t, "custom smoke test warning", logPage.Logs[0].Body)

	// Verify event attachment downloaded cleanly.
	code, out, errOut = run(
		"--url", queryURL, "--token", token,
		"events", "attachment", eventRes.EventID, "state.json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	assert.Equal(t, `{"ok":true}`, out)

	// Verify correlated demo trace has spans, logs, and error event.
	code, out, errOut = run(
		"--url", queryURL, "--token", token, "--json",
		"traces", "get", demoRes.TraceID,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", errOut)
	var trace model.TraceBundle
	require.NoError(t, json.Unmarshal([]byte(out), &trace))
	assert.Len(t, trace.Transactions, 1)
	assert.Len(t, trace.Logs, 2)
	assert.Len(t, trace.Events, 1)
}
