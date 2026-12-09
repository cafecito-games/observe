// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

func TestClient_CreateIssueGitHubIssueAndLinkSurfacing(t *testing.T) {
	createdAt := time.Date(2026, 7, 1, 15, 30, 0, 0, time.UTC)

	var (
		gotBodies []string
		callCount int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer query-tok", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/issues/grp-1/github-issue":
			callCount++
			var rawBody []byte
			if r.Body != nil {
				rawBody, _ = io.ReadAll(r.Body)
			}
			gotBodies = append(gotBodies, string(rawBody))
			if callCount == 3 {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"title":  "Conflict",
					"status": http.StatusConflict,
					"detail": "github issue already linked for grp-1: cafecito-games/observe#42 (https://github.com/cafecito-games/observe/issues/42)",
				})
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(CreateIssueGitHubIssueResponse{
				IssueGitHubLink: IssueGitHubLink{
					ID:             int64(callCount),
					GroupID:        "grp-1",
					Repo:           "cafecito-games/observe",
					IssueNumber:    41 + int64(callCount),
					HTMLURL:        "https://github.com/cafecito-games/observe/issues/42",
					Title:          "[api] panic in handler",
					CreatedByLogin: "octocat",
					CreatedAt:      createdAt,
				},
				AuthKind:          GitHubFilingAuthUserOAuth,
				Truncated:         false,
				MarkdownLength:    2048,
				RedactionsApplied: 2,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/issues":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issues": []IssueGroup{
					{
						GroupID:     "grp-1",
						ProjectID:   "1",
						Status:      IssueStatusUnresolved,
						Level:       "error",
						Title:       "panic in handler",
						FirstSeen:   createdAt,
						LastSeen:    createdAt,
						EventCount:  5,
						LastEventID: "evt-1",
						GitHubIssues: []IssueGitHubLink{
							{
								ID:             1,
								GroupID:        "grp-1",
								Repo:           "cafecito-games/observe",
								IssueNumber:    42,
								HTMLURL:        "https://github.com/cafecito-games/observe/issues/42",
								Title:          "[api] panic in handler",
								CreatedByLogin: "octocat",
								CreatedAt:      createdAt,
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New(srv.URL, "query-tok")
	ctx := context.Background()

	// Validation: empty groupID fails locally.
	_, err := client.CreateIssueGitHubIssue(ctx, "   ", CreateIssueGitHubIssueRequest{})
	require.Error(t, err)

	// 1. Default empty request sends no body.
	resp1, err := client.CreateIssueGitHubIssue(ctx, "grp-1", CreateIssueGitHubIssueRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(42), resp1.IssueNumber)
	assert.Equal(t, "cafecito-games/observe", resp1.Repo)
	assert.Equal(t, "octocat", resp1.CreatedByLogin)
	assert.Equal(t, GitHubFilingAuthUserOAuth, resp1.AuthKind)
	assert.Equal(t, 2048, resp1.MarkdownLength)
	assert.Equal(t, 2, resp1.RedactionsApplied)
	assert.Empty(t, gotBodies[0])

	// 2. Explicit empty slices marshal as [] while nil omits the field.
	_, err = client.CreateIssueGitHubIssue(ctx, "grp-1", CreateIssueGitHubIssueRequest{
		Repo:            "cafecito-games/observe",
		Title:           "Custom title",
		Labels:          []string{},
		AdditionalNotes: "Triaged by on-call",
		AllowDuplicate:  true,
	})
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.Unmarshal([]byte(gotBodies[1]), &sent))
	assert.Equal(t, "cafecito-games/observe", sent["repo"])
	assert.Equal(t, "Custom title", sent["title"])
	assert.Equal(t, "Triaged by on-call", sent["additional_notes"])
	assert.Equal(t, true, sent["allow_duplicate"])
	_, hasLabels := sent["labels"]
	assert.True(t, hasLabels, "explicit empty Labels slice should serialize as []")
	assert.Empty(t, sent["labels"])
	_, hasAssignees := sent["assignees"]
	assert.False(t, hasAssignees, "nil Assignees slice should be omitted")

	// 3. 409 Conflict surfaces as *APIError.
	_, err = client.CreateIssueGitHubIssue(ctx, "grp-1", CreateIssueGitHubIssueRequest{})
	require.Error(t, err)
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	assert.Contains(t, apiErr.Body, "cafecito-games/observe#42")

	// 4. ListIssues decodes GitHubIssues on IssueGroup.
	issues, err := client.ListIssues(ctx, IssueQuery{})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	require.Len(t, issues[0].GitHubIssues, 1)
	assert.Equal(t, int64(42), issues[0].GitHubIssues[0].IssueNumber)
	assert.Equal(t, "https://github.com/cafecito-games/observe/issues/42", issues[0].GitHubIssues[0].HTMLURL)
}
