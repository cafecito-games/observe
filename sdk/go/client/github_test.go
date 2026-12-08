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

func TestClient_GitHubEndpoints(t *testing.T) {
	now := time.Date(2026, 9, 1, 15, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/integrations/github/manifest/start":
			assert.Equal(t, "Bearer admin-tok", r.Header.Get("Authorization"))
			var req GitHubManifestStartRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			assert.Equal(t, "Observe CLI", req.AppName)
			assert.Equal(t, "http://127.0.0.1:41234/cb", req.ReturnURI)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(GitHubManifestStartResponse{
				SetupURL:  "https://observe.example.com/v1/integrations/github/manifest/form?state=st1",
				State:     "st1",
				ExpiresAt: now.Add(15 * time.Minute),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/integrations/github/connect":
			assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
			var req GitHubConnectRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			assert.Equal(t, GitHubConnectModeInstall, req.Mode)
			assert.Equal(t, "observe://github/callback", req.ReturnURI)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(GitHubConnectResponse{
				AuthorizeURL: "https://github.com/apps/observe/installations/new?state=st2",
				State:        "st2",
				Mode:         GitHubConnectModeInstall,
				ExpiresAt:    now.Add(15 * time.Minute),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/integrations/github/status":
			assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(GitHubStatus{
				Mode:           GitHubAuthModeApp,
				AppConfigured:  true,
				AppID:          42,
				AppSlug:        "observe-app",
				AppName:        "Observe",
				AppHTMLURL:     "https://github.com/apps/observe-app",
				Connected:      true,
				UserLogin:      "octocat",
				InstallationID: 888,
				AccountLogin:   "cafecito-games",
				AccountType:    "Organization",
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/integrations/github/connection":
			assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(GitHubDisconnectResponse{Disconnected: true})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/integrations/github/repositories":
			assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"repositories": []GitHubRepository{
					{
						FullName:       "cafecito-games/observe",
						Owner:          "cafecito-games",
						Name:           "observe",
						Private:        true,
						DefaultBranch:  "main",
						HTMLURL:        "https://github.com/cafecito-games/observe",
						InstallationID: 888,
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/projects/game-server/github":
			assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
			var req ProjectGitHubLinkRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			assert.Equal(t, "cafecito-games/observe", req.Repo)
			_ = json.NewEncoder(w).Encode(ProjectGitHubLink{
				ProjectID:        "1",
				Repo:             req.Repo,
				InstallationID:   888,
				DefaultLabels:    req.DefaultLabels,
				DefaultAssignees: req.DefaultAssignees,
				UpdatedAt:        now,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/game-server/github":
			_ = json.NewEncoder(w).Encode(ProjectGitHubLink{
				ProjectID:        "1",
				Repo:             "cafecito-games/observe",
				InstallationID:   888,
				DefaultLabels:    []string{"bug"},
				DefaultAssignees: []string{"octocat"},
				UpdatedAt:        now,
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/projects/game-server/github":
			_ = json.NewEncoder(w).Encode(ProjectGitHubLinkDeleteResponse{
				ProjectID: "1",
				Unlinked:  true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()

	// Without admin token, StartGitHubManifest fails locally with ErrAdminTokenRequired.
	noAdminClient := New(srv.URL, "query-tok")
	_, err := noAdminClient.StartGitHubManifest(ctx, GitHubManifestStartRequest{})
	require.ErrorIs(t, err, ErrAdminTokenRequired)

	c := New(srv.URL, "query-tok", WithAdminToken("admin-tok"))

	manifestResp, err := c.StartGitHubManifest(ctx, GitHubManifestStartRequest{
		AppName:   "Observe CLI",
		ReturnURI: "http://127.0.0.1:41234/cb",
	})
	require.NoError(t, err)
	assert.Equal(t, "st1", manifestResp.State)
	assert.Contains(t, manifestResp.SetupURL, "/manifest/form?state=st1")

	connectResp, err := c.ConnectGitHub(ctx, GitHubConnectRequest{
		Mode:      GitHubConnectModeInstall,
		ReturnURI: "observe://github/callback",
	})
	require.NoError(t, err)
	assert.Equal(t, "st2", connectResp.State)
	assert.Contains(t, connectResp.AuthorizeURL, "/installations/new?state=st2")

	status, err := c.GetGitHubStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, GitHubAuthModeApp, status.Mode)
	assert.True(t, status.AppConfigured)
	assert.True(t, status.Connected)
	assert.Equal(t, "octocat", status.UserLogin)

	repos, err := c.ListGitHubRepositories(ctx)
	require.NoError(t, err)
	require.Len(t, repos, 1)
	assert.Equal(t, "cafecito-games/observe", repos[0].FullName)

	linked, err := c.PutProjectGitHubLink(ctx, "game-server", ProjectGitHubLinkRequest{
		Repo:             "cafecito-games/observe",
		DefaultLabels:    []string{"bug"},
		DefaultAssignees: []string{"octocat"},
	})
	require.NoError(t, err)
	assert.Equal(t, "1", linked.ProjectID)
	assert.Equal(t, "cafecito-games/observe", linked.Repo)

	fetched, err := c.GetProjectGitHubLink(ctx, "game-server")
	require.NoError(t, err)
	assert.Equal(t, "cafecito-games/observe", fetched.Repo)

	deleted, err := c.DeleteProjectGitHubLink(ctx, "game-server")
	require.NoError(t, err)
	assert.True(t, deleted.Unlinked)

	disconnected, err := c.DisconnectGitHub(ctx)
	require.NoError(t, err)
	assert.True(t, disconnected.Disconnected)

	// Input validation errors.
	_, err = c.GetProjectGitHubLink(ctx, " ")
	require.Error(t, err)
	_, err = c.PutProjectGitHubLink(ctx, " ", ProjectGitHubLinkRequest{Repo: "a/b"})
	require.Error(t, err)
	_, err = c.PutProjectGitHubLink(ctx, "1", ProjectGitHubLinkRequest{})
	require.Error(t, err)
	_, err = c.DeleteProjectGitHubLink(ctx, "")
	require.Error(t, err)

	// Verify 501 on manifest start maps to WritePathDisabledError.
	disabledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]string{"detail": "write path disabled"})
	}))
	defer disabledSrv.Close()
	disabledClient := New(disabledSrv.URL, "query-tok", WithAdminToken("admin-tok"))
	_, err = disabledClient.StartGitHubManifest(ctx, GitHubManifestStartRequest{})
	var disabledErr *WritePathDisabledError
	require.True(t, errors.As(err, &disabledErr))

	// Under query_auth:none (empty query token), WithAdminToken authenticates GitHub operations.
	adminOnlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer admin-only-tok", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/integrations/github/connect":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(GitHubConnectResponse{State: "st-admin", Mode: GitHubConnectModeInstall})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/integrations/github/connection":
			_ = json.NewEncoder(w).Encode(GitHubDisconnectResponse{Disconnected: true})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/projects/1/github":
			_ = json.NewEncoder(w).Encode(ProjectGitHubLink{ProjectID: "1", Repo: "cafecito-games/observe"})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/projects/1/github":
			_ = json.NewEncoder(w).Encode(ProjectGitHubLinkDeleteResponse{ProjectID: "1", Unlinked: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer adminOnlySrv.Close()

	adminOnlyClient := New(adminOnlySrv.URL, "", WithAdminToken("admin-only-tok"))
	connResp, err := adminOnlyClient.ConnectGitHub(ctx, GitHubConnectRequest{})
	require.NoError(t, err)
	assert.Equal(t, "st-admin", connResp.State)

	linkResp, err := adminOnlyClient.PutProjectGitHubLink(ctx, "1", ProjectGitHubLinkRequest{Repo: "cafecito-games/observe"})
	require.NoError(t, err)
	assert.Equal(t, "cafecito-games/observe", linkResp.Repo)

	delLinkResp, err := adminOnlyClient.DeleteProjectGitHubLink(ctx, "1")
	require.NoError(t, err)
	assert.True(t, delLinkResp.Unlinked)

	discResp, err := adminOnlyClient.DisconnectGitHub(ctx)
	require.NoError(t, err)
	assert.True(t, discResp.Disconnected)
}
