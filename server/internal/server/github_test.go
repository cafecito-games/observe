// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

var (
	serverTestRSAKeyOnce sync.Once
	serverTestRSAKey     *rsa.PrivateKey
	serverTestRSAKeyErr  error
)

func mustServerTestRSAKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	serverTestRSAKeyOnce.Do(func() {
		serverTestRSAKey, serverTestRSAKeyErr = rsa.GenerateKey(rand.Reader, 2048)
	})
	require.NoError(t, serverTestRSAKeyErr)
	pemText := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(serverTestRSAKey),
	}))
	return serverTestRSAKey, pemText
}

type fakeCreatedGitHubIssue struct {
	Repo      string
	Auth      string
	Title     string
	Body      string
	Labels    []string
	Assignees []string
	Number    int64
}

type fakeGitHubState struct {
	mu                     sync.Mutex
	appID                  int64
	appSlug                string
	appName                string
	clientID               string
	clientSecret           string
	privateKeyPEM          string
	userID                 int64
	userLogin              string
	installations          []map[string]any
	reposByInstallation    map[int64][]map[string]any
	patRepos               []map[string]any
	accessToken            string
	refreshToken           string
	accessExpiresIn        int64
	refreshCount           atomic.Int32
	refreshDelay           time.Duration
	failRefresh            bool
	failInstallationToken  bool
	failUserRepos          bool
	rateLimitUserRepos     bool
	lastCodeVerifier       string
	installationTokenCalls atomic.Int32
	nextIssueNumber        int64
	createdIssues          []fakeCreatedGitHubIssue
	createIssueDelay       time.Duration
	createIssueStatus      int
	createIssueHeaders     map[string]string
	createIssueErrorBody   map[string]any
}

func newFakeGitHubServer(t *testing.T) (*httptest.Server, *fakeGitHubState) {
	t.Helper()
	_, pemText := mustServerTestRSAKey(t)
	state := &fakeGitHubState{
		appID:           54321,
		appSlug:         "observe-test-app",
		appName:         "Observe Test App",
		clientID:        "Iv1.testclient",
		clientSecret:    "ghcs_test_client_secret_never_leak",
		privateKeyPEM:   pemText,
		userID:          101,
		userLogin:       "octocat",
		accessToken:     "ghu_initial_token_never_leak",
		refreshToken:    "ghr_initial_refresh_never_leak",
		accessExpiresIn: 28800,
		installations: []map[string]any{
			{
				"id":       888,
				"app_id":   54321,
				"app_slug": "observe-test-app",
				"account": map[string]any{
					"id":    500,
					"login": "cafecito-games",
					"type":  "Organization",
				},
				"repository_selection": "selected",
			},
		},
		reposByInstallation: map[int64][]map[string]any{
			888: {
				{
					"full_name":      "cafecito-games/observe",
					"name":           "observe",
					"private":        true,
					"default_branch": "main",
					"html_url":       "https://github.com/cafecito-games/observe",
					"owner":          map[string]any{"login": "cafecito-games"},
				},
				{
					"full_name":      "cafecito-games/uzir",
					"name":           "uzir",
					"private":        true,
					"default_branch": "main",
					"html_url":       "https://github.com/cafecito-games/uzir",
					"owner":          map[string]any{"login": "cafecito-games"},
				},
			},
		},
		patRepos: []map[string]any{
			{
				"full_name":      "cafecito-games/pat-repo",
				"name":           "pat-repo",
				"private":        false,
				"default_branch": "main",
				"html_url":       "https://github.com/cafecito-games/pat-repo",
				"owner":          map[string]any{"login": "cafecito-games"},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		appID := state.appID
		appSlug := state.appSlug
		appName := state.appName
		clientID := state.clientID
		clientSecret := state.clientSecret
		pemBody := state.privateKeyPEM
		userID := state.userID
		userLogin := state.userLogin
		installations := state.installations
		reposByInst := state.reposByInstallation
		patRepos := state.patRepos
		accessToken := state.accessToken
		refreshToken := state.refreshToken
		expiresIn := state.accessExpiresIn
		refreshDelay := state.refreshDelay
		failRefresh := state.failRefresh
		failInstallationToken := state.failInstallationToken
		failUserRepos := state.failUserRepos
		rateLimitUserRepos := state.rateLimitUserRepos
		state.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/app-manifests/") && strings.HasSuffix(r.URL.Path, "/conversions"):
			code := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/app-manifests/"), "/conversions")
			if code == "bad-manifest-code" {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            appID,
				"slug":          appSlug,
				"name":          appName,
				"client_id":     clientID,
				"client_secret": clientSecret,
				"pem":           pemBody,
				"html_url":      "https://github.com/apps/" + appSlug,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") == "refresh_token" {
				if refreshDelay > 0 {
					time.Sleep(refreshDelay)
				}
				count := state.refreshCount.Add(1)
				if failRefresh {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error":             "bad_refresh_token",
						"error_description": "refresh token revoked",
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":             "ghu_refreshed_token_" + githubapp.FormatInt64(int64(count)),
					"token_type":               "bearer",
					"expires_in":               28800,
					"refresh_token":            "ghr_refreshed_next_" + githubapp.FormatInt64(int64(count)),
					"refresh_token_expires_in": 15897600,
				})
				return
			}
			state.mu.Lock()
			state.lastCodeVerifier = r.Form.Get("code_verifier")
			state.mu.Unlock()
			if r.Form.Get("code") == "bad-oauth-code" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":             "bad_verification_code",
					"error_description": "bad code",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":             accessToken,
				"token_type":               "bearer",
				"expires_in":               expiresIn,
				"refresh_token":            refreshToken,
				"refresh_token_expires_in": 15897600,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    userID,
				"login": userLogin,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user/installations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count":   len(installations),
				"installations": installations,
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/user/installations/") && strings.HasSuffix(r.URL.Path, "/repositories"):
			if rateLimitUserRepos {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("Retry-After", "75")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "API rate limit exceeded"})
				return
			}
			if failUserRepos {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "Bad credentials"})
				return
			}
			idStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/user/installations/"), "/repositories")
			var instID int64
			for _, inst := range installations {
				if githubapp.FormatInt64(int64(inst["id"].(int))) == idStr {
					instID = int64(inst["id"].(int))
					break
				}
			}
			if instID == 0 {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
				return
			}
			repos := reposByInst[instID]
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count":  len(repos),
				"repositories": repos,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
			repos := reposByInst[888]
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count":  len(repos),
				"repositories": repos,
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/app/installations/") && strings.HasSuffix(r.URL.Path, "/access_tokens"):
			state.installationTokenCalls.Add(1)
			if failInstallationToken {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "installation suspended"})
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "ghs_installation_token_888",
				"expires_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode(patRepos)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/repos/") && strings.HasSuffix(r.URL.Path, "/issues"):
			state.mu.Lock()
			delay := state.createIssueDelay
			errStatus := state.createIssueStatus
			errHeaders := make(map[string]string, len(state.createIssueHeaders))
			maps.Copy(errHeaders, state.createIssueHeaders)
			errBody := state.createIssueErrorBody
			state.mu.Unlock()

			if delay > 0 {
				time.Sleep(delay)
			}
			if errStatus >= http.StatusBadRequest {
				for k, v := range errHeaders {
					w.Header().Set(k, v)
				}
				w.WriteHeader(errStatus)
				if errBody != nil {
					_ = json.NewEncoder(w).Encode(errBody)
				} else {
					_ = json.NewEncoder(w).Encode(map[string]string{"message": http.StatusText(errStatus)})
				}
				return
			}

			repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/issues")
			var reqPayload struct {
				Title     string   `json:"title"`
				Body      string   `json:"body"`
				Labels    []string `json:"labels"`
				Assignees []string `json:"assignees"`
			}
			if err := json.NewDecoder(r.Body).Decode(&reqPayload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "invalid json"})
				return
			}

			authHeader := r.Header.Get("Authorization")
			creatorLogin := userLogin
			switch {
			case strings.Contains(authHeader, "ghs_installation_token"):
				creatorLogin = appSlug + "[bot]"
			case strings.Contains(authHeader, "ghp_"):
				creatorLogin = "pat-bot"
			}

			state.mu.Lock()
			state.nextIssueNumber++
			issueNumber := state.nextIssueNumber
			state.createdIssues = append(state.createdIssues, fakeCreatedGitHubIssue{
				Repo:      repo,
				Auth:      authHeader,
				Title:     reqPayload.Title,
				Body:      reqPayload.Body,
				Labels:    reqPayload.Labels,
				Assignees: reqPayload.Assignees,
				Number:    issueNumber,
			})
			state.mu.Unlock()

			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":     issueNumber,
				"html_url":   "https://github.com/" + repo + "/issues/" + githubapp.FormatInt64(issueNumber),
				"title":      reqPayload.Title,
				"state":      "open",
				"created_at": time.Now().UTC().Format(time.RFC3339),
				"user":       map[string]any{"login": creatorLogin},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, state
}

func startGitHubTestServer(t *testing.T, mutateCfg func(*config.Config), opts ...Option) (*Server, *storage.Store, string, *config.Config) {
	t.Helper()
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "admin-secret-token"
	cfg.Projects = append(cfg.Projects, config.ProjectConfig{
		ID:         "2",
		Slug:       "game-client",
		PublicKeys: []string{"client-key"},
	})
	if mutateCfg != nil {
		mutateCfg(cfg)
	}
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})
	return srv, store, "http://" + srv.QueryAddr(), cfg
}

func doGitHubHTTP(t *testing.T, client *http.Client, method, rawURL, bearer string, body []byte) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, rawURL, reader)
	require.NoError(t, err)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, respBody
}

func TestGitHub_FullManifestOAuthAndProjectLinkFlow(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, _, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	noRedirectClient := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Initially unconfigured.
	resp, body := doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	var status model.GitHubStatus
	require.NoError(t, json.Unmarshal(body, &status))
	assert.Equal(t, model.GitHubAuthModeNone, status.Mode)
	assert.False(t, status.AppConfigured)
	assert.False(t, status.Connected)

	// Connect before app configured returns 409.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusConflict, resp.StatusCode)

	// 2. Manifest start requires admin auth.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	// Rejects open redirect return_uri and invalid organization name.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.AdminToken, []byte(`{"return_uri":"https://evil.example/steal"}`))
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.AdminToken, []byte(`{"organization":"bad/org"}`))
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Organization-scoped manifest start renders organization App registration URL.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.AdminToken, []byte(`{"app_name":"Observe Org","organization":"cafecito-games"}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var orgManifestStart model.GitHubManifestStartResponse
	require.NoError(t, json.Unmarshal(body, &orgManifestStart))
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, orgManifestStart.SetupURL, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), fakeGH.URL+"/organizations/cafecito-games/settings/apps/new?state=")

	// Valid manifest start with loopback return_uri.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.AdminToken, []byte(`{"app_name":"Observe Local","return_uri":"http://127.0.0.1:43210/done"}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	var manifestStart model.GitHubManifestStartResponse
	require.NoError(t, json.Unmarshal(body, &manifestStart))
	assert.NotEmpty(t, manifestStart.State)
	assert.Contains(t, manifestStart.SetupURL, "/v1/integrations/github/manifest/form?state=")

	// 3. Manifest HTML form renders manifest JSON and strict CSP with nonce.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, manifestStart.SetupURL, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "script-src 'nonce-")
	assert.Contains(t, string(body), fakeGH.URL+"/settings/apps/new?state=")
	assert.Contains(t, string(body), "Observe Local")
	assert.Contains(t, string(body), "issues")

	// 4. Manifest callback exchanges code, persists App, and redirects without secrets.
	callbackURL := baseURL + "/v1/integrations/github/manifest/callback?code=manifest-ok&state=" + url.QueryEscape(manifestStart.State)
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodGet, callbackURL, "", nil)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	loc := resp.Header.Get("Location")
	assert.True(t, strings.HasPrefix(loc, "http://127.0.0.1:43210/done?"))
	assert.Contains(t, loc, "status=ok")
	assert.Contains(t, loc, "app_slug=observe-test-app")
	assert.NotContains(t, loc, fakeState.clientSecret)

	// Replaying the same manifest state is rejected (CSRF/replay protection).
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodGet, callbackURL, "", nil)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Status now reports app_configured: true and NEVER leaks client_secret or PEM.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotContains(t, string(body), fakeState.clientSecret)
	assert.NotContains(t, string(body), "PRIVATE KEY")
	require.NoError(t, json.Unmarshal(body, &status))
	assert.Equal(t, model.GitHubAuthModeApp, status.Mode)
	assert.True(t, status.AppConfigured)
	assert.Equal(t, "observe-test-app", status.AppSlug)
	assert.False(t, status.Connected)

	// 5. OAuth connect (install mode) with observe:// return URI.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", cfg.Server.QueryToken, []byte(`{"return_uri":"observe://github/callback"}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var connectResp model.GitHubConnectResponse
	require.NoError(t, json.Unmarshal(body, &connectResp))
	assert.Equal(t, model.GitHubConnectModeInstall, connectResp.Mode)
	assert.Contains(t, connectResp.AuthorizeURL, fakeGH.URL+"/apps/observe-test-app/installations/new?state=")

	// 6. Confused-deputy test: forging an installation_id the user does not own must be rejected with 403/error redirect.
	forgedCallback := baseURL + "/v1/integrations/github/callback?code=oauth-ok&installation_id=999999&state=" + url.QueryEscape(connectResp.State)
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodGet, forgedCallback, "", nil)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Location"), "status=error")
	assert.Contains(t, resp.Header.Get("Location"), "error=installation_forbidden")

	// Status must still be disconnected after rejected confused-deputy callback.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.Unmarshal(body, &status))
	assert.False(t, status.Connected)

	// 7. Legitimate connect + callback (authorize mode with PKCE).
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", cfg.Server.QueryToken, []byte(`{"mode":"authorize","return_uri":"observe://github/callback"}`))
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.NoError(t, json.Unmarshal(body, &connectResp))
	assert.Equal(t, model.GitHubConnectModeAuthorize, connectResp.Mode)
	assert.Contains(t, connectResp.AuthorizeURL, "code_challenge_method=S256")

	goodCallback := baseURL + "/v1/integrations/github/callback?code=oauth-ok&installation_id=888&state=" + url.QueryEscape(connectResp.State)
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodGet, goodCallback, "", nil)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	loc = resp.Header.Get("Location")
	assert.True(t, strings.HasPrefix(loc, "observe://github/callback?"))
	assert.Contains(t, loc, "status=ok")
	assert.Contains(t, loc, "user_login=octocat")
	assert.Contains(t, loc, "installation_id=888")
	assert.NotContains(t, loc, fakeState.accessToken)
	assert.NotContains(t, loc, fakeState.refreshToken)

	// Confirm PKCE code_verifier was forwarded in authorize mode.
	fakeState.mu.Lock()
	assert.NotEmpty(t, fakeState.lastCodeVerifier)
	fakeState.mu.Unlock()

	// Replaying OAuth state fails.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodGet, goodCallback, "", nil)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Status now reports connected, zero secrets.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotContains(t, string(body), fakeState.accessToken)
	assert.NotContains(t, string(body), fakeState.refreshToken)
	require.NoError(t, json.Unmarshal(body, &status))
	assert.True(t, status.Connected)
	assert.Equal(t, "octocat", status.UserLogin)
	assert.Equal(t, int64(888), status.InstallationID)
	assert.Equal(t, "cafecito-games", status.AccountLogin)

	// 8. List repositories returns granted repos.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/repositories", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var repoList githubRepositoryListResponse
	require.NoError(t, json.Unmarshal(body, &repoList))
	require.Len(t, repoList.Repositories, 2)
	assert.Equal(t, "cafecito-games/observe", repoList.Repositories[0].FullName)
	assert.Equal(t, int64(888), repoList.Repositories[0].InstallationID)

	// 9. Project -> repo linking: inaccessible repo rejected with 422.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodPut, baseURL+"/v1/projects/game-server/github", cfg.Server.QueryToken, []byte(`{"repo":"someone-else/not-granted"}`))
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

	// Valid repo linked by slug; installation_id auto-populated.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodPut, baseURL+"/v1/projects/game-server/github", cfg.Server.QueryToken, []byte(`{"repo":"cafecito-games/observe","default_labels":["bug","observe"],"default_assignees":["octocat"]}`))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var link model.ProjectGitHubLink
	require.NoError(t, json.Unmarshal(body, &link))
	assert.Equal(t, "1", link.ProjectID)
	assert.Equal(t, "cafecito-games/observe", link.Repo)
	assert.Equal(t, int64(888), link.InstallationID)
	assert.Equal(t, []string{"bug", "observe"}, link.DefaultLabels)
	assert.Equal(t, []string{"octocat"}, link.DefaultAssignees)

	// GET /v1/projects/{project}/github works by both ID and slug.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/projects/1/github", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.Unmarshal(body, &link))
	assert.Equal(t, "cafecito-games/observe", link.Repo)

	// GET /v1/projects surfaces read-only github_repo and github_configured.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/projects", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var projectsResp projectListResponse
	require.NoError(t, json.Unmarshal(body, &projectsResp))
	require.Len(t, projectsResp.Projects, 2)
	assert.Equal(t, "cafecito-games/observe", projectsResp.Projects[0].GitHubRepo)
	assert.True(t, projectsResp.Projects[0].GitHubConfigured)
	assert.Empty(t, projectsResp.Projects[1].GitHubRepo)
	assert.False(t, projectsResp.Projects[1].GitHubConfigured)

	// DELETE /v1/projects/{project}/github unlinks cleanly.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodDelete, baseURL+"/v1/projects/game-server/github", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var delResp model.ProjectGitHubLinkDeleteResponse
	require.NoError(t, json.Unmarshal(body, &delResp))
	assert.Equal(t, "1", delResp.ProjectID)
	assert.True(t, delResp.Unlinked)

	// Second DELETE returns 404.
	resp, _ = doGitHubHTTP(t, noRedirectClient, http.MethodDelete, baseURL+"/v1/projects/game-server/github", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)

	// 10. Disconnect removes stored connection.
	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var discResp model.GitHubDisconnectResponse
	require.NoError(t, json.Unmarshal(body, &discResp))
	assert.True(t, discResp.Disconnected)

	resp, body = doGitHubHTTP(t, noRedirectClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.Unmarshal(body, &status))
	assert.True(t, status.AppConfigured)
	assert.False(t, status.Connected)
}

func TestGitHub_ConcurrentTokenRefreshAndFilingAuthFallback(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	fakeState.refreshDelay = 40 * time.Millisecond

	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	srv, store, _, _ := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	srv.githubClock = func() time.Time { return now }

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

	expiredAt := now.Add(-10 * time.Minute)
	refreshExp := now.Add(24 * time.Hour)
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:              model.GitHubActorServer,
		AppID:                 fakeState.appID,
		ClientID:              fakeState.clientID,
		UserID:                101,
		UserLogin:             "octocat",
		InstallationID:        888,
		AccountLogin:          "cafecito-games",
		AccountType:           "Organization",
		AccessToken:           "ghu_expired_token",
		AccessTokenExpiresAt:  &expiredAt,
		RefreshToken:          "ghr_valid_refresh",
		RefreshTokenExpiresAt: &refreshExp,
	}))

	// 8 concurrent callers resolve filing auth for an expired user token -> must only refresh ONCE!
	const workers = 8
	var wg sync.WaitGroup
	results := make([]model.GitHubFilingAuth, workers)
	errs := make([]error, workers)
	for index := range workers {
		i := index
		wg.Go(func() {
			results[i], errs[i] = srv.ResolveGitHubFilingAuth(ctx, model.GitHubActorServer, "1")
		})
	}
	wg.Wait()

	for index := range workers {
		require.NoError(t, errs[index])
		assert.Equal(t, model.GitHubFilingAuthUserOAuth, results[index].AuthKind)
		assert.Equal(t, "ghu_refreshed_token_1", results[index].Token)
		assert.Equal(t, "octocat", results[index].UserLogin)
	}
	assert.Equal(t, int32(1), fakeState.refreshCount.Load(), "concurrent callers must serialize refresh and call GitHub exactly once")

	// When refresh fails, ResolveGitHubFilingAuth falls back to GitHub App installation access token.
	fakeState.mu.Lock()
	fakeState.failRefresh = true
	fakeState.mu.Unlock()
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:              model.GitHubActorServer,
		AppID:                 fakeState.appID,
		ClientID:              fakeState.clientID,
		UserID:                101,
		UserLogin:             "octocat",
		InstallationID:        888,
		AccountLogin:          "cafecito-games",
		AccessToken:           "ghu_expired_again",
		AccessTokenExpiresAt:  &expiredAt,
		RefreshToken:          "ghr_revoked",
		RefreshTokenExpiresAt: &refreshExp,
	}))

	auth, err := srv.ResolveGitHubFilingAuth(ctx, model.GitHubActorServer, "1")
	require.NoError(t, err)
	assert.Equal(t, model.GitHubFilingAuthInstallation, auth.AuthKind)
	assert.Equal(t, "ghs_installation_token_888", auth.Token)
	assert.Equal(t, int64(888), auth.InstallationID)
	assert.Equal(t, int32(1), fakeState.installationTokenCalls.Load())
}

func TestGitHub_DisconnectConcurrentWithRefreshDoesNotResurrectConnection(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	fakeState.refreshDelay = 80 * time.Millisecond

	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	srv, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
		c.GitHub.APIBaseURL = fakeGH.URL
		c.GitHub.WebBaseURL = fakeGH.URL
	})
	srv.githubClock = func() time.Time { return now }

	ctx := context.Background()
	require.NoError(t, store.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
		AppID:         fakeState.appID,
		Slug:          fakeState.appSlug,
		Name:          fakeState.appName,
		ClientID:      fakeState.clientID,
		ClientSecret:  fakeState.clientSecret,
		PrivateKeyPEM: fakeState.privateKeyPEM,
	}))
	expiredAt := now.Add(-10 * time.Minute)
	refreshExp := now.Add(24 * time.Hour)
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:              model.GitHubActorServer,
		AppID:                 fakeState.appID,
		ClientID:              fakeState.clientID,
		UserID:                101,
		UserLogin:             "octocat",
		InstallationID:        888,
		AccountLogin:          "cafecito-games",
		AccessToken:           "ghu_expired",
		AccessTokenExpiresAt:  &expiredAt,
		RefreshToken:          "ghr_valid",
		RefreshTokenExpiresAt: &refreshExp,
	}))

	httpClient := &http.Client{Timeout: 5 * time.Second}
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = srv.ResolveGitHubFilingAuth(ctx, model.GitHubActorServer, "1")
	})
	time.Sleep(15 * time.Millisecond)

	resp, _ := doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	wg.Wait()

	resp, body := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var status model.GitHubStatus
	require.NoError(t, json.Unmarshal(body, &status))
	assert.False(t, status.Connected, "in-flight refresh must never resurrect a disconnected connection")

	// Pending OAuth state started before disconnect must also be cancelled by disconnect.
	resp, body = doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var pendingConnect model.GitHubConnectResponse
	require.NoError(t, json.Unmarshal(body, &pendingConnect))

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, _ = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/callback?code=ok&installation_id=888&state="+url.QueryEscape(pendingConnect.State), "", nil)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, "callback using an OAuth state cancelled by disconnect must be rejected")

	resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.Unmarshal(body, &status))
	assert.False(t, status.Connected, "cancelled OAuth flow must not reconnect a disconnected account")
}

func TestGitHub_StaticYAMLAndHeadlessPATModes(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)

	t.Run("static YAML GitHub App blocks manifest start and serves status", func(t *testing.T) {
		_, _, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.GitHub = config.GitHubConfig{
				AppID:        fakeState.appID,
				AppSlug:      fakeState.appSlug,
				AppName:      fakeState.appName,
				ClientID:     fakeState.clientID,
				ClientSecret: fakeState.clientSecret,
				PrivateKey:   fakeState.privateKeyPEM,
				APIBaseURL:   fakeGH.URL,
				WebBaseURL:   fakeGH.URL,
			}
		})
		httpClient := &http.Client{Timeout: 5 * time.Second}

		resp, _ := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/integrations/github/manifest/start", cfg.Server.AdminToken, nil)
		require.Equal(t, http.StatusConflict, resp.StatusCode)

		resp, body := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var status model.GitHubStatus
		require.NoError(t, json.Unmarshal(body, &status))
		assert.Equal(t, model.GitHubAuthModeApp, status.Mode)
		assert.True(t, status.AppConfigured)
		assert.Equal(t, fakeState.appSlug, status.AppSlug)
	})

	t.Run("headless PAT fallback lists repos and resolves filing auth", func(t *testing.T) {
		srv, _, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.GitHub = config.GitHubConfig{
				Token:      "ghp_headless_ci_token",
				APIBaseURL: fakeGH.URL,
				WebBaseURL: fakeGH.URL,
			}
		})
		httpClient := &http.Client{Timeout: 5 * time.Second}

		resp, body := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.NotContains(t, string(body), "ghp_headless_ci_token")
		var status model.GitHubStatus
		require.NoError(t, json.Unmarshal(body, &status))
		assert.Equal(t, model.GitHubAuthModePAT, status.Mode)
		assert.False(t, status.AppConfigured)
		assert.True(t, status.Connected)

		resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/repositories", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var repoList githubRepositoryListResponse
		require.NoError(t, json.Unmarshal(body, &repoList))
		require.Len(t, repoList.Repositories, 1)
		assert.Equal(t, "cafecito-games/pat-repo", repoList.Repositories[0].FullName)

		auth, err := srv.ResolveGitHubFilingAuth(context.Background(), model.GitHubActorServer, "1")
		require.NoError(t, err)
		assert.Equal(t, model.GitHubFilingAuthPAT, auth.AuthKind)
		assert.Equal(t, "ghp_headless_ci_token", auth.Token)
	})

	t.Run("expired or revoked user OAuth token fails closed without escalating to installation token or PAT", func(t *testing.T) {
		staleGH, staleState := newFakeGitHubServer(t)
		staleState.failRefresh = true
		now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

		srv, store, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.GitHub = config.GitHubConfig{
				Token:      "ghp_should_not_escalate",
				APIBaseURL: staleGH.URL,
				WebBaseURL: staleGH.URL,
			}
		})
		srv.githubClock = func() time.Time { return now }

		ctx := context.Background()
		require.NoError(t, store.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
			AppID:         staleState.appID,
			Slug:          staleState.appSlug,
			Name:          staleState.appName,
			ClientID:      staleState.clientID,
			ClientSecret:  staleState.clientSecret,
			PrivateKeyPEM: staleState.privateKeyPEM,
		}))
		expiredAt := now.Add(-time.Hour)
		require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
			ActorKey:              model.GitHubActorServer,
			AppID:                 staleState.appID,
			ClientID:              staleState.clientID,
			UserID:                101,
			UserLogin:             "octocat",
			InstallationID:        888,
			AccountLogin:          "cafecito-games",
			AccessToken:           "ghu_expired",
			AccessTokenExpiresAt:  &expiredAt,
			RefreshToken:          "ghr_revoked",
			RefreshTokenExpiresAt: &expiredAt,
		}))

		httpClient := &http.Client{Timeout: 5 * time.Second}
		resp, _ := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/repositories", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusConflict, resp.StatusCode, "expired OAuth connection must require reconnect instead of escalating to installation/PAT repos")
		assert.Equal(t, int32(0), staleState.installationTokenCalls.Load())

		// Also verify a nominally unexpired token rejected by GitHub as revoked fails closed.
		staleState.mu.Lock()
		staleState.failUserRepos = true
		staleState.mu.Unlock()
		futureExp := now.Add(4 * time.Hour)
		require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
			ActorKey:             model.GitHubActorServer,
			AppID:                staleState.appID,
			ClientID:             staleState.clientID,
			UserID:               101,
			UserLogin:            "octocat",
			InstallationID:       888,
			AccountLogin:         "cafecito-games",
			AccessToken:          "ghu_revoked_before_expiry",
			AccessTokenExpiresAt: &futureExp,
		}))

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/repositories", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusConflict, resp.StatusCode, "revoked OAuth connection must fail closed instead of escalating to installation/PAT repos")
		assert.Equal(t, int32(0), staleState.installationTokenCalls.Load())

		// Disconnecting the broken user connection restores PAT fallback when no OAuth connection exists.
		resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)

		resp, statusBody := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var hybridStatus model.GitHubStatus
		require.NoError(t, json.Unmarshal(statusBody, &hybridStatus))
		assert.Equal(t, model.GitHubAuthModeApp, hybridStatus.Mode)
		assert.True(t, hybridStatus.AppConfigured)
		assert.True(t, hybridStatus.Connected, "hybrid App+PAT with no OAuth connection must report connected via PAT fallback")

		resp, body := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/repositories", cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var repoList githubRepositoryListResponse
		require.NoError(t, json.Unmarshal(body, &repoList))
		require.Len(t, repoList.Repositories, 1)
		assert.Equal(t, "cafecito-games/pat-repo", repoList.Repositories[0].FullName)
	})

	t.Run("replacing static YAML GitHub App invalidates cross-App connections and project installation IDs", func(t *testing.T) {
		sharedDir := t.TempDir()
		_, pemText := mustServerTestRSAKey(t)
		ghA, _ := newFakeGitHubServer(t)

		// Start server with static App A and connect + link a project.
		cfgA := newTestConfig(t)
		cfgA.Storage.DataDir = sharedDir
		cfgA.Server.AdminToken = "admin-secret"
		cfgA.GitHub = config.GitHubConfig{
			AppID:        54321,
			AppSlug:      "observe-test-app",
			AppName:      "Observe App A",
			ClientID:     "Iv1.testclient",
			ClientSecret: "secret-a",
			PrivateKey:   pemText,
			APIBaseURL:   ghA.URL,
			WebBaseURL:   ghA.URL,
		}
		storeA, err := storage.Open(cfgA.Storage, cfgA.Projects)
		require.NoError(t, err)
		srvA, err := New(cfgA, storeA)
		require.NoError(t, err)
		require.NoError(t, srvA.Start(context.Background()))
		baseURLA := "http://" + srvA.QueryAddr()
		httpClient := &http.Client{Timeout: 5 * time.Second}

		resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, baseURLA+"/v1/integrations/github/connect", cfgA.Server.QueryToken, nil)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		var connectResp model.GitHubConnectResponse
		require.NoError(t, json.Unmarshal(body, &connectResp))

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodGet, baseURLA+"/v1/integrations/github/callback?code=ok&installation_id=888&state="+url.QueryEscape(connectResp.State), "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPut, baseURLA+"/v1/projects/1/github", cfgA.Server.QueryToken, []byte(`{"repo":"cafecito-games/observe"}`))
		require.Equal(t, http.StatusOK, resp.StatusCode)

		require.NoError(t, srvA.Shutdown(context.Background()))
		require.NoError(t, storeA.Close())

		// Restart server on the same data_dir with a DIFFERENT static App B.
		cfgB := newTestConfig(t)
		cfgB.Storage.DataDir = sharedDir
		cfgB.Server.AdminToken = "admin-secret"
		cfgB.GitHub = config.GitHubConfig{
			AppID:        77777,
			AppSlug:      "observe-app-b",
			AppName:      "Observe App B",
			ClientID:     "Iv1.client-b",
			ClientSecret: "secret-b",
			PrivateKey:   pemText,
			APIBaseURL:   ghA.URL,
			WebBaseURL:   ghA.URL,
		}
		storeB, err := storage.Open(cfgB.Storage, cfgB.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = storeB.Close() })
		srvB, err := New(cfgB, storeB)
		require.NoError(t, err)
		require.NoError(t, srvB.Start(context.Background()))
		t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
		baseURLB := "http://" + srvB.QueryAddr()

		// First request after restart is GET /v1/projects/1/github — must already reflect startup reconciliation.
		resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURLB+"/v1/projects/1/github", cfgB.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var linkB model.ProjectGitHubLink
		require.NoError(t, json.Unmarshal(body, &linkB))
		assert.Equal(t, "cafecito-games/observe", linkB.Repo)
		assert.Zero(t, linkB.InstallationID, "stale App A installation_id must be cleared at server startup")

		resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURLB+"/v1/integrations/github/status", cfgB.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var statusB model.GitHubStatus
		require.NoError(t, json.Unmarshal(body, &statusB))
		assert.Equal(t, int64(77777), statusB.AppID)
		assert.Equal(t, "observe-app-b", statusB.AppSlug)
		assert.False(t, statusB.Connected, "App A connection must not remain active under static App B")
		assert.Empty(t, statusB.UserLogin)
		assert.Zero(t, statusB.InstallationID)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodGet, baseURLB+"/v1/integrations/github/repositories", cfgB.Server.QueryToken, nil)
		require.Equal(t, http.StatusConflict, resp.StatusCode)

		_, err = srvB.ResolveGitHubFilingAuth(context.Background(), model.GitHubActorServer, "1")
		require.ErrorIs(t, err, ErrGitHubNotConnected)
	})

	t.Run("query_auth none keeps GitHub write endpoints authenticated", func(t *testing.T) {
		noAuthGH, _ := newFakeGitHubServer(t)
		_, _, baseURL, cfg := startGitHubTestServer(t, func(c *config.Config) {
			c.Server.QueryToken = ""
			c.Server.QueryAuth = config.QueryAuthNone
			c.Server.AdminToken = "admin-only-token"
			c.GitHub.APIBaseURL = noAuthGH.URL
			c.GitHub.WebBaseURL = noAuthGH.URL
		})
		httpClient := &http.Client{Timeout: 5 * time.Second}

		// Read endpoint works anonymously under query_auth: none.
		resp, _ := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)

		// Write endpoints still require authentication under query_auth: none.
		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", "", nil)
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", "", nil)
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPut, baseURL+"/v1/projects/1/github", "", []byte(`{"repo":"cafecito-games/observe"}`))
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/projects/1/github", "", nil)
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

		// Admin token is authorized for GitHub writes under query_auth: none.
		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPut, baseURL+"/v1/projects/1/github", cfg.Server.AdminToken, []byte(`{"repo":"cafecito-games/observe"}`))
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

func TestGitHub_DeviceScopingAndGrantEnforcement(t *testing.T) {
	fakeGH, fakeState := newFakeGitHubServer(t)
	_, store, baseURL, _ := startGitHubTestServer(t, func(c *config.Config) {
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

	// Enroll a query-only device, an issue-status-only device, and full-grant devices.
	queryOnlyCode, err := store.CreateCode(ctx, "read-only", []string{model.DeviceGrantQuery}, 10*time.Minute)
	require.NoError(t, err)
	queryOnlyDevice, err := store.ClaimCode(ctx, queryOnlyCode.Code, "Reader iPhone")
	require.NoError(t, err)

	issueOnlyCode, err := store.CreateCode(ctx, "issue-only", []string{model.DeviceGrantIssueStatus}, 10*time.Minute)
	require.NoError(t, err)
	issueOnlyDevice, err := store.ClaimCode(ctx, issueOnlyCode.Code, "Triage iPhone")
	require.NoError(t, err)

	fullCode1, err := store.CreateCode(ctx, "dev-1", model.DefaultDeviceGrants(), 10*time.Minute)
	require.NoError(t, err)
	dev1, err := store.ClaimCode(ctx, fullCode1.Code, "iPhone 1")
	require.NoError(t, err)

	fullCode2, err := store.CreateCode(ctx, "dev-2", model.DefaultDeviceGrants(), 10*time.Minute)
	require.NoError(t, err)
	dev2, err := store.ClaimCode(ctx, fullCode2.Code, "iPhone 2")
	require.NoError(t, err)

	httpClient := &http.Client{Timeout: 5 * time.Second}

	// Query-only device can read status, but gets 403 on write endpoints.
	resp, _ := doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", queryOnlyDevice.Token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	for _, deniedToken := range []string{queryOnlyDevice.Token, issueOnlyDevice.Token} {
		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", deniedToken, nil)
		require.Equal(t, http.StatusForbidden, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/integrations/github/connection", deniedToken, nil)
		require.Equal(t, http.StatusForbidden, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodPut, baseURL+"/v1/projects/1/github", deniedToken, []byte(`{"repo":"cafecito-games/observe"}`))
		require.Equal(t, http.StatusForbidden, resp.StatusCode)

		resp, _ = doGitHubHTTP(t, httpClient, http.MethodDelete, baseURL+"/v1/projects/1/github", deniedToken, nil)
		require.Equal(t, http.StatusForbidden, resp.StatusCode)
	}

	// Device 1 connects its own GitHub account; Device 2 must NOT inherit Device 1's personal connection.
	resp, body := doGitHubHTTP(t, httpClient, http.MethodPost, baseURL+"/v1/integrations/github/connect", dev1.Token, nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var connectResp model.GitHubConnectResponse
	require.NoError(t, json.Unmarshal(body, &connectResp))

	callbackURL := baseURL + "/v1/integrations/github/callback?code=oauth-ok&installation_id=888&state=" + url.QueryEscape(connectResp.State)
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodGet, callbackURL, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", dev1.Token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var status1 model.GitHubStatus
	require.NoError(t, json.Unmarshal(body, &status1))
	assert.True(t, status1.Connected)
	assert.Equal(t, "octocat", status1.UserLogin)

	resp, body = doGitHubHTTP(t, httpClient, http.MethodGet, baseURL+"/v1/integrations/github/status", dev2.Token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var status2 model.GitHubStatus
	require.NoError(t, json.Unmarshal(body, &status2))
	assert.False(t, status2.Connected, "device 2 must not inherit device 1 personal connection")

	// Unconnected device 2 cannot inject an unverified installation_id via PUT /v1/projects/{project}/github.
	resp, _ = doGitHubHTTP(t, httpClient, http.MethodPut, baseURL+"/v1/projects/1/github", dev2.Token, []byte(`{"repo":"victim/repo","installation_id":99999}`))
	require.Equal(t, http.StatusConflict, resp.StatusCode)
}
