// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type spanMetricsProbeConfig struct {
	IngestURL   string `json:"ingest_url"`
	QueryURL    string `json:"query_url"`
	ProjectID   string `json:"project_id"`
	ProjectSlug string `json:"project_slug"`
	ProjectKey  string `json:"project_key"`
	QueryToken  string `json:"query_token"`
}

func TestGoSDKObserveHTTPSpanMetricsEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK observehttp span metrics round trip", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-span-metrics-project"
		projectKey  = "1234567890abcdef1234567890abcdef"
		queryToken  = "sdk-span-metrics-token"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       projectSlug,
			PublicKeys: []string{projectKey},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	runSpanMetricsProbe(t, spanMetricsProbeConfig{
		IngestURL:   "http://" + srv.IngestAddr(),
		QueryURL:    "http://" + srv.QueryAddr(),
		ProjectID:   projectID,
		ProjectSlug: projectSlug,
		ProjectKey:  projectKey,
		QueryToken:  queryToken,
	})
}

func runSpanMetricsProbe(t *testing.T, probeCfg spanMetricsProbeConfig) {
	t.Helper()

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	encodedCfg, err := json.Marshal(probeCfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "run", "./internal/tools", "span-metrics")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_SPAN_METRICS_PROBE_CONFIG="+string(encodedCfg),
	)

	var stderr []byte
	stdout, err := command.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "sdk tools span-metrics failed:\nstdout: %s\nstderr: %s", stdout, stderr)
}
