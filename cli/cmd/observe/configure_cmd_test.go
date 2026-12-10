// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestConfigureDefaultProfileAndUseIt(t *testing.T) {
	const token = "profile-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
		assert.Equal(t, "/v1/stats", r.URL.Path)
		writeJSONResp(w, client.ServerStats{EnvelopesAccepted: 42})
	}))
	defer srv.Close()

	configPath := filepath.Join(t.TempDir(), "observe", "config.yaml")
	t.Setenv(envObserveConfigFile, configPath)

	code, stdout, stderr := execCLI(t, "configure", "--url", srv.URL, "--token", token, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.NotContains(t, stdout, token)

	var summary connectionProfileSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
	assert.Equal(t, defaultProfileName, summary.Name)
	assert.Equal(t, srv.URL, summary.URL)
	assert.True(t, summary.TokenConfigured)
	assert.True(t, summary.Default)

	info, err := os.Stat(configPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	code, stdout, stderr = execCLI(t, "stats", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"envelopes_accepted": 42`)
}

func TestNamedProfilesListAndSelection(t *testing.T) {
	const token = "named-profile-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
		writeJSONResp(w, map[string]any{"projects": []client.ProjectSummary{{ID: "1", Slug: "staging"}}})
	}))
	defer srv.Close()

	t.Setenv(envObserveConfigFile, filepath.Join(t.TempDir(), "config.yaml"))
	code, _, stderr := execCLI(t, "configure", "--profile", "staging", "--default", "--url", srv.URL, "--token", token)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	code, stdout, stderr := execCLI(t, "configure", "list", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"name": "staging"`)
	assert.Contains(t, stdout, `"token_configured": true`)
	assert.NotContains(t, stdout, token)

	code, stdout, stderr = execCLI(t, "projects", "--profile", "staging", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"slug": "staging"`)

	t.Setenv(envObserveProfile, "staging")
	code, stdout, stderr = execCLI(t, "projects", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"slug": "staging"`)
}

func TestConnectionProfilePrecedenceAndErrors(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, configPath)
	require.NoError(t, os.WriteFile(configPath, []byte(`default_profile: default
profiles:
  default:
    url: https://profile.invalid
    token: profile-token
`), 0o600))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer explicit-token", r.Header.Get("Authorization"))
		writeJSONResp(w, client.ServerStats{})
	}))
	defer srv.Close()

	code, stdout, stderr := execCLI(t, "stats", "--url", srv.URL, "--token", "explicit-token", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.NotEmpty(t, stdout)
	assert.Empty(t, stderr)

	code, stdout, stderr = execCLI(t, "stats", "--profile", "missing", "--json")
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, `profile "missing" is not configured`)

	code, stdout, stderr = execCLI(t, "stats", "--profile=", "--json")
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "profile name must not be empty")

	code, stdout, stderr = execCLI(t, "configure", "--profile", "bad name", "--url", srv.URL)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "invalid profile name")
}

func TestExplicitURLDoesNotInheritDefaultProfileToken(t *testing.T) {
	t.Setenv(envObserveURL, "")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")
	t.Setenv(envObserveProfile, "")
	t.Setenv(envObserveDIFUploadToken, "")

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, configPath)
	require.NoError(t, writeConnectionConfig(configPath, connectionConfig{
		DefaultProfile: "prod",
		Profiles: map[string]connectionProfile{
			"prod": {
				URL:   "https://prod.observe.invalid",
				Token: "prod-secret-query-token",
			},
			"staging": {
				URL:   "https://staging.observe.invalid",
				Token: "staging-secret-query-token",
			},
		},
	}))

	var (
		lastAuthHeader string
		requestCount   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		lastAuthHeader = r.Header.Get("Authorization")
		if lastAuthHeader == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		writeJSONResp(w, client.ServerStats{EnvelopesAccepted: 7})
	}))
	defer srv.Close()

	// Passing --url without --profile must never silently attach default_profile.Token.
	code, stdout, stderr := execCLI(t, "stats", "--url", srv.URL, "--json")
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "401")
	assert.Equal(t, 1, requestCount)
	assert.Empty(t, lastAuthHeader, "explicit --url without --profile must not send default profile token")

	// Passing OBSERVE_URL without --profile must likewise not attach default_profile.Token.
	lastAuthHeader = "sentinel"
	t.Setenv(envObserveURL, srv.URL)
	code, stdout, stderr = execCLI(t, "stats", "--json")
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "401")
	assert.Equal(t, 2, requestCount)
	assert.Empty(t, lastAuthHeader, "OBSERVE_URL without --profile must not send default profile token")

	// Explicit --profile combined with --url still uses that named profile's token.
	t.Setenv(envObserveURL, "")
	code, stdout, stderr = execCLI(t, "stats", "--profile", "staging", "--url", srv.URL, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"envelopes_accepted": 7`)
	assert.Equal(t, "Bearer staging-secret-query-token", lastAuthHeader)
}
