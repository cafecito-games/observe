// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func seedFilingTestIssue(t *testing.T, store *storage.Store, projectID, groupID, title string) {
	t.Helper()
	now := time.Now().UTC().Add(-2 * time.Minute)
	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		SentAt:    now,
		Events: []model.EventRecord{
			{
				EventID:        "evt-" + groupID,
				GroupID:        groupID,
				Timestamp:      now,
				ProjectID:      projectID,
				Level:          "error",
				Service:        "game-api",
				ServerID:       "srv-01",
				Environment:    "production",
				Release:        "v1.4.2",
				Title:          title,
				Culprit:        "combat/resolver.go:resolveHit",
				ExceptionType:  "NullReferenceError",
				ExceptionValue: "player state was nil",
				RawPayload: []byte(`{
					"message": "player state was nil",
					"exception": {
						"values": [{
							"type": "NullReferenceError",
							"value": "player state was nil",
							"stacktrace": {
								"frames": [
									{"filename": "combat/resolver.go", "function": "resolveHit", "lineno": 88, "in_app": true}
								]
							}
						}]
					}
				}`),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))
}

func seedGitHubAppAndServerConnection(t *testing.T, store *storage.Store, fakeState *fakeGitHubState) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
		AppID:         fakeState.appID,
		Slug:          fakeState.appSlug,
		Name:          fakeState.appName,
		ClientID:      fakeState.clientID,
		ClientSecret:  fakeState.clientSecret,
		PrivateKeyPEM: fakeState.privateKeyPEM,
		HTMLURL:       "https://github.com/apps/" + fakeState.appSlug,
	}))
	expiresAt := time.Now().UTC().Add(4 * time.Hour)
	refreshExp := time.Now().UTC().Add(30 * 24 * time.Hour)
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:              model.GitHubActorServer,
		AppID:                 fakeState.appID,
		ClientID:              fakeState.clientID,
		UserID:                fakeState.userID,
		UserLogin:             fakeState.userLogin,
		InstallationID:        888,
		AccountLogin:          "cafecito-games",
		AccountType:           "Organization",
		AccessToken:           fakeState.accessToken,
		AccessTokenExpiresAt:  &expiresAt,
		RefreshToken:          fakeState.refreshToken,
		RefreshTokenExpiresAt: &refreshExp,
	}))
}

func TestGitHubIssueFiling_EndToEndOAuthDuplicatesAndOverrides(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	ctx := context.Background()
	seedGitHubAppAndServerConnection(t, store, fakeState)
	seedFilingTestIssue(t, store, "1", "grp-filing-1", "NullReferenceError: player state was nil")
	seedFilingTestIssue(t, store, "1", "grp-filing-2", "TimeoutError: db pool exhausted")
	seedFilingTestIssue(t, store, "2", "grp-unlinked-project", "Shader compile error")

	_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:        "1",
		Repo:             "cafecito-games/observe",
		AppID:            fakeState.appID,
		InstallationID:   888,
		DefaultLabels:    []string{"bug", "observe"},
		DefaultAssignees: []string{"octocat"},
	})
	require.NoError(t, err)

	httpClient := &http.Client{Timeout: 10 * time.Second}

	// 1. File with user-to-server OAuth token, defaults from project link, and scrubbed additional_notes.
	secretNote := "Reproduced by QA; ignore token ghp_1234567890abcdef1234567890abcdef1234"
	reqPayload, err := json.Marshal(map[string]any{
		"additional_notes": secretNote,
	})
	require.NoError(t, err)

	resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-filing-1/github-issue", cfg.Server.QueryToken, reqPayload)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	var filed model.CreateIssueGitHubIssueResponse
	require.NoError(t, json.Unmarshal(body, &filed))
	assert.Positive(t, filed.ID)
	assert.Equal(t, "grp-filing-1", filed.GroupID)
	assert.Equal(t, "cafecito-games/observe", filed.Repo)
	assert.Equal(t, int64(1), filed.IssueNumber)
	assert.Equal(t, "https://github.com/cafecito-games/observe/issues/1", filed.HTMLURL)
	assert.Equal(t, "octocat", filed.CreatedByLogin)
	assert.Equal(t, model.GitHubFilingAuthUserOAuth, filed.AuthKind)
	assert.False(t, filed.Truncated)
	assert.Positive(t, filed.MarkdownLength)
	assert.Positive(t, filed.RedactionsApplied)
	assert.Contains(t, filed.Title, "NullReferenceError")

	fakeState.mu.Lock()
	require.Len(t, fakeState.createdIssues, 1)
	firstCreated := fakeState.createdIssues[0]
	fakeState.mu.Unlock()
	assert.Equal(t, "cafecito-games/observe", firstCreated.Repo)
	assert.Equal(t, "Bearer "+fakeState.accessToken, firstCreated.Auth)
	assert.Equal(t, []string{"bug", "observe"}, firstCreated.Labels)
	assert.Equal(t, []string{"octocat"}, firstCreated.Assignees)
	assert.Contains(t, firstCreated.Body, "Reproduced by QA")
	assert.NotContains(t, firstCreated.Body, "ghp_1234567890abcdef1234567890abcdef1234", "secrets in additional_notes must be scrubbed before filing")

	// 2. Duplicate prevention returns 409 referencing existing link without calling GitHub again.
	dupResp, dupBody := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-filing-1/github-issue", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusConflict, dupResp.StatusCode, string(dupBody))
	assert.Contains(t, string(dupBody), "cafecito-games/observe#1")
	assert.Contains(t, string(dupBody), "https://github.com/cafecito-games/observe/issues/1")

	fakeState.mu.Lock()
	assert.Len(t, fakeState.createdIssues, 1, "409 duplicate check must not call GitHub")
	fakeState.mu.Unlock()

	// 3. allow_duplicate=true with custom title, explicit empty labels/assignees, and allowed repo override.
	overrideReq := []byte(`{
		"repo": "cafecito-games/uzir",
		"title": "Custom triage title",
		"labels": [],
		"assignees": [],
		"allow_duplicate": true
	}`)
	dupAllowResp, dupAllowBody := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-filing-1/github-issue", cfg.Server.QueryToken, overrideReq)
	require.Equal(t, http.StatusCreated, dupAllowResp.StatusCode, string(dupAllowBody))

	var filedSecond model.CreateIssueGitHubIssueResponse
	require.NoError(t, json.Unmarshal(dupAllowBody, &filedSecond))
	assert.Equal(t, "cafecito-games/uzir", filedSecond.Repo)
	assert.Equal(t, int64(2), filedSecond.IssueNumber)
	assert.Equal(t, "Custom triage title", filedSecond.Title)

	fakeState.mu.Lock()
	require.Len(t, fakeState.createdIssues, 2)
	assert.Empty(t, fakeState.createdIssues[1].Labels)
	assert.Empty(t, fakeState.createdIssues[1].Assignees)
	fakeState.mu.Unlock()

	// 4. Persisted links surface on GET /v1/issues, GET /v1/issues/{group_id}, and PATCH /v1/issues/{group_id}.
	listResp, listBody := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/issues?project=1", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, listResp.StatusCode)
	var listDecoded issueListResponse
	require.NoError(t, json.Unmarshal(listBody, &listDecoded))
	byID := map[string]model.IssueGroup{}
	for _, issue := range listDecoded.Issues {
		byID[issue.GroupID] = issue
	}
	require.Len(t, byID["grp-filing-1"].GitHubIssues, 2)
	assert.Equal(t, int64(1), byID["grp-filing-1"].GitHubIssues[0].IssueNumber)
	assert.Equal(t, int64(2), byID["grp-filing-1"].GitHubIssues[1].IssueNumber)
	assert.Nil(t, byID["grp-filing-2"].GitHubIssues)

	detailResp, detailBody := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/issues/grp-filing-1", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, detailResp.StatusCode)
	var detailDecoded model.IssueDetail
	require.NoError(t, json.Unmarshal(detailBody, &detailDecoded))
	require.Len(t, detailDecoded.Issue.GitHubIssues, 2)
	assert.Equal(t, "https://github.com/cafecito-games/observe/issues/1", detailDecoded.Issue.GitHubIssues[0].HTMLURL)

	patchResp, patchBody := doGitHubHTTP(t, httpClient, http.MethodPatch, baseURL+"/v1/issues/grp-filing-1", cfg.Server.QueryToken, []byte(`{"status":"resolved"}`))
	require.Equal(t, http.StatusOK, patchResp.StatusCode)
	var patchedDecoded model.IssueGroup
	require.NoError(t, json.Unmarshal(patchBody, &patchedDecoded))
	require.Len(t, patchedDecoded.GitHubIssues, 2)

	// 5. Disallowed repo override is rejected with 422 before calling GitHub CreateIssue.
	badRepoResp, badRepoBody := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-filing-2/github-issue", cfg.Server.QueryToken, []byte(`{"repo":"evil/ungranted-repo"}`))
	require.Equal(t, http.StatusUnprocessableEntity, badRepoResp.StatusCode, string(badRepoBody))
	assert.Contains(t, string(badRepoBody), "not accessible")

	// 6. Unlinked project without repo override fails with 422; with accessible repo override succeeds.
	unlinkedResp, unlinkedBody := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-unlinked-project/github-issue", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusUnprocessableEntity, unlinkedResp.StatusCode, string(unlinkedBody))
	assert.Contains(t, string(unlinkedBody), "no linked github repository")

	linkedOverrideResp, linkedOverrideBody := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-unlinked-project/github-issue", cfg.Server.QueryToken, []byte(`{"repo":"cafecito-games/uzir"}`))
	require.Equal(t, http.StatusCreated, linkedOverrideResp.StatusCode, string(linkedOverrideBody))
}

func TestGitHubIssueFiling_ConcurrentRequestsPreventDuplicateGitHubIssues(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	fakeState.createIssueDelay = 80 * time.Millisecond

	_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	ctx := context.Background()
	seedGitHubAppAndServerConnection(t, store, fakeState)
	seedFilingTestIssue(t, store, "1", "grp-concurrent", "Race condition panic")
	_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:      "1",
		Repo:           "cafecito-games/observe",
		AppID:          fakeState.appID,
		InstallationID: 888,
	})
	require.NoError(t, err)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	const callers = 6
	type callResult struct {
		status int
		body   string
		err    error
	}
	results := make([]callResult, callers)
	var wg sync.WaitGroup

	for idx := range callers {
		wg.Go(func() {
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/issues/grp-concurrent/github-issue", http.NoBody)
			if reqErr != nil {
				results[idx] = callResult{err: reqErr}
				return
			}
			req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				results[idx] = callResult{err: doErr}
				return
			}
			rawBody, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				results[idx] = callResult{err: readErr}
				return
			}
			results[idx] = callResult{status: resp.StatusCode, body: string(rawBody)}
		})
	}
	wg.Wait()

	created := 0
	conflicts := 0
	for _, res := range results {
		require.NoError(t, res.err)
		switch res.status {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflicts++
			assert.Contains(t, res.body, "https://github.com/cafecito-games/observe/issues/1")
		default:
			t.Errorf("unexpected status %d: %s", res.status, res.body)
		}
	}

	assert.Equal(t, 1, created, "exactly one concurrent caller should create the GitHub issue")
	assert.Equal(t, callers-1, conflicts, "all other concurrent callers should receive 409 Conflict")

	fakeState.mu.Lock()
	assert.Len(t, fakeState.createdIssues, 1, "GitHub CreateIssue must only be called once under concurrency")
	fakeState.mu.Unlock()
}

func TestGitHubIssueFiling_InstallationTokenAndPATFallbacks(t *testing.T) {
	t.Run("installation token fallback when no user OAuth token is connected", func(t *testing.T) {
		fakeGH, fakeState := newFakeGitHubServer(t)
		_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.GitHub.APIBaseURL = fakeGH.URL
			c.GitHub.WebBaseURL = fakeGH.URL
		})
		ctx := context.Background()
		require.NoError(t, store.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
			AppID:         fakeState.appID,
			Slug:          fakeState.appSlug,
			Name:          fakeState.appName,
			ClientID:      fakeState.clientID,
			ClientSecret:  fakeState.clientSecret,
			PrivateKeyPEM: fakeState.privateKeyPEM,
		}))
		_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
			ProjectID:      "1",
			Repo:           "cafecito-games/observe",
			AppID:          fakeState.appID,
			InstallationID: 888,
		})
		require.NoError(t, err)
		seedFilingTestIssue(t, store, "1", "grp-inst-fallback", "Disk full error")

		httpClient := &http.Client{Timeout: 10 * time.Second}
		resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-inst-fallback/github-issue", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

		var filed model.CreateIssueGitHubIssueResponse
		require.NoError(t, json.Unmarshal(body, &filed))
		assert.Equal(t, model.GitHubFilingAuthInstallation, filed.AuthKind)
		assert.Equal(t, fakeState.appSlug+"[bot]", filed.CreatedByLogin)
		assert.GreaterOrEqual(t, fakeState.installationTokenCalls.Load(), int32(1))
	})

	t.Run("headless PAT fallback files issue and validates repo override", func(t *testing.T) {
		fakeGH, _ := newFakeGitHubServer(t)
		_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.GitHub.APIBaseURL = fakeGH.URL
			c.GitHub.WebBaseURL = fakeGH.URL
			c.GitHub.Token = "ghp_headless_pat_token"
		})
		ctx := context.Background()
		_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
			ProjectID: "1",
			Repo:      "cafecito-games/pat-repo",
		})
		require.NoError(t, err)
		seedFilingTestIssue(t, store, "1", "grp-pat-fallback", "PAT fallback error")

		httpClient := &http.Client{Timeout: 10 * time.Second}
		resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-pat-fallback/github-issue", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

		var filed model.CreateIssueGitHubIssueResponse
		require.NoError(t, json.Unmarshal(body, &filed))
		assert.Equal(t, model.GitHubFilingAuthPAT, filed.AuthKind)
		assert.Equal(t, "pat-bot", filed.CreatedByLogin)

		// Disallowed repo override under PAT fails with 422.
		badResp, _ := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/grp-pat-fallback/github-issue", cfg.Server.QueryToken, []byte(`{"repo":"other/ungranted","allow_duplicate":true}`))
		require.Equal(t, http.StatusUnprocessableEntity, badResp.StatusCode)
	})
}

func TestGitHubIssueFiling_AuthGrantsAndErrorHandling(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	ctx := context.Background()
	seedGitHubAppAndServerConnection(t, store, fakeState)
	seedFilingTestIssue(t, store, "1", "grp-auth", "Auth matrix issue")
	_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:      "1",
		Repo:           "cafecito-games/observe",
		AppID:          fakeState.appID,
		InstallationID: 888,
	})
	require.NoError(t, err)

	enroll := func(grants []string, name string) model.ClaimedDevice {
		code, codeErr := store.CreateCode(ctx, name, grants, 10*time.Minute)
		require.NoError(t, codeErr)
		claimed, claimErr := store.ClaimCode(ctx, code.Code, name)
		require.NoError(t, claimErr)
		return claimed
	}

	queryOnly := enroll([]string{model.DeviceGrantQuery}, "query-only")
	issueOnly := enroll([]string{model.DeviceGrantIssueStatus}, "issue-only")
	githubOnly := enroll([]string{model.DeviceGrantGitHub}, "github-only")
	fullDevice := enroll(model.DefaultDeviceGrants(), "full-device")

	// Give fullDevice its own distinct GitHub connection to verify device-scoped attribution.
	devExpires := time.Now().UTC().Add(4 * time.Hour)
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:             fullDevice.Device.ID,
		AppID:                fakeState.appID,
		ClientID:             fakeState.clientID,
		UserID:               202,
		UserLogin:            "device-owner",
		InstallationID:       888,
		AccountLogin:         "cafecito-games",
		AccessToken:          "ghu_device_personal_token",
		AccessTokenExpiresAt: &devExpires,
	}))

	httpClient := &http.Client{Timeout: 10 * time.Second}
	endpoint := baseURL + "/v1/issues/grp-auth/github-issue"

	// Unauthenticated -> 401.
	resp, _ := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// Missing required issue-status grant -> 403.
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, queryOnly.Token, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, githubOnly.Token, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// Device with DeviceGrantIssueStatus (matching PATCH /v1/issues/{group_id}) is authorized to file.
	resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, issueOnly.Token, nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	// Full-grant enrolled device succeeds using its own OAuth token.
	resp, body = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, fullDevice.Token, []byte(`{"allow_duplicate":true}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	fakeState.mu.Lock()
	require.Len(t, fakeState.createdIssues, 2)
	assert.Equal(t, "Bearer ghu_device_personal_token", fakeState.createdIssues[1].Auth)
	fakeState.mu.Unlock()

	// Admin token succeeds with allow_duplicate=true.
	resp, body = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.AdminToken, []byte(`{"allow_duplicate":true}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	// Validation & HTTP contract errors.
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/issues/does-not-exist/github-issue", cfg.Server.QueryToken, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"repo":"bad-repo"}`))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"title":"line1\nline2"}`))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"title":"`+strings.Repeat("x", 257)+`"}`))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"unknown_field":true}`))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Non-JSON content type -> 415.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"allow_duplicate":true}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	req.Header.Set("Content-Type", "text/plain")
	plainResp, err := httpClient.Do(req)
	require.NoError(t, err)
	_ = plainResp.Body.Close()
	assert.Equal(t, http.StatusUnsupportedMediaType, plainResp.StatusCode)

	// Oversized body -> 413.
	oversized := bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+16)
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, oversized)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)

	// Upstream GitHub error mappings.
	upstreamCases := []struct {
		name           string
		ghStatus       int
		ghHeaders      map[string]string
		ghBody         map[string]any
		wantStatus     int
		wantRetryAfter string
	}{
		{
			name:       "401 on user oauth maps to 409 without escalating",
			ghStatus:   http.StatusUnauthorized,
			ghBody:     map[string]any{"message": "Bad credentials"},
			wantStatus: http.StatusConflict,
		},
		{
			name:       "403 non-rate-limit with standard rate-limit headers maps to 403",
			ghStatus:   http.StatusForbidden,
			ghHeaders:  map[string]string{"X-RateLimit-Remaining": "4999", "X-RateLimit-Reset": "4102444800"},
			ghBody:     map[string]any{"message": "Resource not accessible by integration"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:           "429 rate-limit maps to 429 with Retry-After",
			ghStatus:       http.StatusTooManyRequests,
			ghHeaders:      map[string]string{"Retry-After": "90"},
			ghBody:         map[string]any{"message": "You have exceeded a secondary rate limit"},
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: "90",
		},
		{
			name:       "404 maps to 422",
			ghStatus:   http.StatusNotFound,
			ghBody:     map[string]any{"message": "Not Found"},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "410 issues disabled maps to 422",
			ghStatus:   http.StatusGone,
			ghBody:     map[string]any{"message": "Issues are disabled for this repo"},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "422 validation failed maps to 422",
			ghStatus:   http.StatusUnprocessableEntity,
			ghBody:     map[string]any{"message": "Validation Failed", "errors": []map[string]any{{"field": "assignees", "code": "invalid"}}},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "500 maps to 502",
			ghStatus:   http.StatusInternalServerError,
			ghBody:     map[string]any{"message": "Internal error"},
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, tc := range upstreamCases {
		t.Run(tc.name, func(t *testing.T) {
			fakeState.mu.Lock()
			fakeState.createIssueStatus = tc.ghStatus
			fakeState.createIssueHeaders = tc.ghHeaders
			fakeState.createIssueErrorBody = tc.ghBody
			fakeState.mu.Unlock()
			t.Cleanup(func() {
				fakeState.mu.Lock()
				fakeState.createIssueStatus = 0
				fakeState.createIssueHeaders = nil
				fakeState.createIssueErrorBody = nil
				fakeState.mu.Unlock()
			})

			errResp, errBody := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"allow_duplicate":true}`))
			assert.Equal(t, tc.wantStatus, errResp.StatusCode, string(errBody))
			assert.NotContains(t, string(errBody), fakeState.accessToken)
			if tc.wantRetryAfter != "" {
				assert.Equal(t, tc.wantRetryAfter, errResp.Header.Get("Retry-After"))
			}
		})
	}
}

func TestGitHubIssueFiling_QueryAuthNoneStillRequiresAuth(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.Server.QueryToken = ""
		c.Server.QueryAuth = config.QueryAuthNone
		c.Server.AdminToken = "admin-only-token"
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	seedGitHubAppAndServerConnection(t, store, fakeState)
	seedFilingTestIssue(t, store, "1", "grp-noauth", "No-auth test")
	_, err := store.PutProjectGitHubLink(context.Background(), model.ProjectGitHubLink{
		ProjectID:      "1",
		Repo:           "cafecito-games/observe",
		AppID:          fakeState.appID,
		InstallationID: 888,
	})
	require.NoError(t, err)

	httpClient := &http.Client{Timeout: 5 * time.Second}
	endpoint := baseURL + "/v1/issues/grp-noauth/github-issue"

	resp, _ := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.AdminToken, nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
}

func TestGitHubIssueFiling_MultiInstallationOverrideValidation(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	ctx := context.Background()
	seedGitHubAppAndServerConnection(t, store, fakeState)
	seedFilingTestIssue(t, store, "1", "grp-multi-inst", "Multi installation issue")

	// Project link records installation 999 (which returns 404 for the caller's OAuth token),
	// while the caller's own OAuth connection belongs to installation 888 which has cafecito-games/uzir.
	_, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:      "1",
		Repo:           "other-org/project-repo",
		AppID:          fakeState.appID,
		InstallationID: 999,
	})
	require.NoError(t, err)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	endpoint := baseURL + "/v1/issues/grp-multi-inst/github-issue"

	// Override to a repository accessible through caller's installation 888 succeeds.
	resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"repo":"cafecito-games/uzir"}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	var filed model.CreateIssueGitHubIssueResponse
	require.NoError(t, json.Unmarshal(body, &filed))
	assert.Equal(t, "cafecito-games/uzir", filed.Repo)

	// Override to a repository inaccessible across both installations returns 422 (not 502).
	resp, body = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"repo":"evil/ungranted","allow_duplicate":true}`))
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, string(body))

	// Rate limit during repo-override verification propagates 429 with Retry-After (not 409 or 502).
	fakeState.mu.Lock()
	fakeState.rateLimitUserRepos = true
	fakeState.mu.Unlock()
	t.Cleanup(func() {
		fakeState.mu.Lock()
		fakeState.rateLimitUserRepos = false
		fakeState.mu.Unlock()
	})
	resp, body = doGitHubHTTP(t, httpClient, http.MethodPost, endpoint, cfg.Server.QueryToken, []byte(`{"repo":"cafecito-games/uzir","allow_duplicate":true}`))
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, string(body))
	assert.Equal(t, "75", resp.Header.Get("Retry-After"))
}
