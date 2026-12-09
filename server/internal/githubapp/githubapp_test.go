// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package githubapp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
	testKeyErr  error
)

func mustTestRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		testKey, testKeyErr = rsa.GenerateKey(rand.Reader, 2048)
	})
	require.NoError(t, testKeyErr)
	return testKey
}

func mustTestRSAPEM(t *testing.T) string {
	t.Helper()
	key := mustTestRSAKey(t)
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func TestSignAppJWT_VerifiesRS256SignatureAndClaims(t *testing.T) {
	key := mustTestRSAKey(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	token, err := SignAppJWT(987654, key, now)
	require.NoError(t, err)

	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	var header jwtHeader
	require.NoError(t, json.Unmarshal(headerJSON, &header))
	assert.Equal(t, "RS256", header.Algorithm)
	assert.Equal(t, "JWT", header.Type)

	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims jwtClaims
	require.NoError(t, json.Unmarshal(claimsJSON, &claims))
	assert.Equal(t, "987654", claims.Issuer)
	assert.Equal(t, now.Add(-60*time.Second).Unix(), claims.IssuedAt)
	assert.Equal(t, now.Add(9*time.Minute).Unix(), claims.ExpiresAt)

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require.NoError(t, rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], signature))
}

func TestGeneratePKCE(t *testing.T) {
	verifier, challenge, err := GeneratePKCE()
	require.NoError(t, err)
	assert.NotEmpty(t, verifier)
	assert.Equal(t, ComputePKCEChallenge(verifier), challenge)
	assert.NotEqual(t, verifier, challenge)
}

func TestValidateReturnURI(t *testing.T) {
	validCases := []string{
		"",
		"observe://github/callback",
		"OBSERVE://oauth/complete?step=1",
		"http://127.0.0.1:41234/callback",
		"http://[::1]:55123/cb?x=1",
	}
	for _, raw := range validCases {
		validated, err := ValidateReturnURI(raw)
		require.NoError(t, err, "expected valid return_uri %q", raw)
		if raw != "" {
			assert.NotEmpty(t, validated)
		}
	}

	invalidCases := []string{
		"https://evil.example/steal",
		"http://evil.example:8080/steal",
		"http://localhost:8080/callback",
		"http://127.0.0.1/no-port",
		"http://127.0.0.1:0/bad-port",
		"http://127.0.0.1:99999/bad-port",
		"http://user:pass@127.0.0.1:8080/cb",
		"http://127.0.0.1:8080/cb#frag",
		"javascript:alert(1)",
		"//evil.example/path",
		"observe://",
		"observe://cb\nInjected: yes",
	}
	for _, raw := range invalidCases {
		_, err := ValidateReturnURI(raw)
		require.Error(t, err, "expected invalid return_uri %q to be rejected", raw)
	}
}

func TestBuildReturnRedirectURL(t *testing.T) {
	redirectURL, err := BuildReturnRedirectURL("observe://github/callback?existing=1", map[string]string{
		"status":          "ok",
		"user_login":      "octocat",
		"installation_id": "77",
	})
	require.NoError(t, err)
	parsed, err := url.Parse(redirectURL)
	require.NoError(t, err)
	assert.Equal(t, "observe", parsed.Scheme)
	assert.Equal(t, "1", parsed.Query().Get("existing"))
	assert.Equal(t, "ok", parsed.Query().Get("status"))
	assert.Equal(t, "octocat", parsed.Query().Get("user_login"))
	assert.Equal(t, "77", parsed.Query().Get("installation_id"))
}

func TestValidateRepoFullName(t *testing.T) {
	owner, name, canonical, err := ValidateRepoFullName("cafecito-games/observe.server")
	require.NoError(t, err)
	assert.Equal(t, "cafecito-games", owner)
	assert.Equal(t, "observe.server", name)
	assert.Equal(t, "cafecito-games/observe.server", canonical)

	for _, bad := range []string{
		"",
		"noslash",
		"a/b/c",
		"-badowner/repo",
		"owner/..",
		"owner/.",
		"owner/repo?x=1",
		"https://github.com/owner/repo",
	} {
		_, _, _, err := ValidateRepoFullName(bad)
		require.Error(t, err, "expected %q to fail validation", bad)
	}
}

func TestBuildManifest(t *testing.T) {
	manifest, err := BuildManifest("https://observe.example.com/", "")
	require.NoError(t, err)
	assert.Equal(t, DefaultAppName, manifest.Name)
	assert.Equal(t, "https://observe.example.com", manifest.URL)
	assert.Equal(t, "https://observe.example.com/v1/integrations/github/manifest/callback", manifest.RedirectURL)
	assert.Equal(t, []string{"https://observe.example.com/v1/integrations/github/callback"}, manifest.CallbackURLs)
	assert.Equal(t, "https://observe.example.com/v1/integrations/github/callback", manifest.SetupURL)
	assert.True(t, manifest.SetupOnUpdate)
	assert.True(t, manifest.RequestOAuthOnInstall)
	assert.False(t, manifest.Public)
	assert.Equal(t, map[string]string{"issues": "write", "metadata": "read"}, manifest.DefaultPermissions)
}

func TestClient_ManifestOAuthAndRepositories(t *testing.T) {
	key := mustTestRSAKey(t)
	pemText := mustTestRSAPEM(t)
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app-manifests/manifest-code-123/conversions":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            12345,
				"slug":          "observe-selfhosted",
				"name":          "Observe Selfhosted",
				"client_id":     "Iv1.client123",
				"client_secret": "client-secret-xyz",
				"pem":           pemText,
				"html_url":      "https://github.com/apps/observe-selfhosted",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
			assert.NoError(t, r.ParseForm())
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Form.Get("code") == "bad-code":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":             "bad_verification_code",
					"error_description": "The code passed is incorrect or expired.",
				})
			case r.Form.Get("grant_type") == "refresh_token":
				assert.Equal(t, "ghr_old_refresh", r.Form.Get("refresh_token"))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":             "ghu_refreshed_access",
					"token_type":               "bearer",
					"expires_in":               28800,
					"refresh_token":            "ghr_new_refresh",
					"refresh_token_expires_in": 15897600,
				})
			default:
				assert.Equal(t, "oauth-code-1", r.Form.Get("code"))
				assert.Equal(t, "pkce-verifier-1", r.Form.Get("code_verifier"))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":             "ghu_initial_access",
					"token_type":               "bearer",
					"expires_in":               28800,
					"refresh_token":            "ghr_old_refresh",
					"refresh_token_expires_in": 15897600,
				})
			}
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/777/access_tokens":
			auth := r.Header.Get("Authorization")
			assert.True(t, strings.HasPrefix(auth, "Bearer "))
			jwtParts := strings.Split(strings.TrimPrefix(auth, "Bearer "), ".")
			assert.Len(t, jwtParts, 3)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "ghs_inst_token_777",
				"expires_at": now.Add(time.Hour).Format(time.RFC3339),
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			assert.Equal(t, "Bearer ghu_initial_access", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    55,
				"login": "christian",
				"name":  "Christian",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user/installations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 1,
				"installations": []map[string]any{
					{
						"id":       777,
						"app_id":   12345,
						"app_slug": "observe-selfhosted",
						"account": map[string]any{
							"id":    999,
							"login": "cafecito-games",
							"type":  "Organization",
						},
						"repository_selection": "selected",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user/installations/777/repositories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 1,
				"repositories": []map[string]any{
					{
						"full_name":      "cafecito-games/observe",
						"name":           "observe",
						"private":        true,
						"default_branch": "main",
						"html_url":       "https://github.com/cafecito-games/observe",
						"owner":          map[string]any{"login": "cafecito-games"},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
			assert.Equal(t, "Bearer ghp_pat_token", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"full_name":      "cafecito-games/uzir",
					"name":           "uzir",
					"private":        true,
					"default_branch": "main",
					"html_url":       "https://github.com/cafecito-games/uzir",
					"owner":          map[string]any{"login": "cafecito-games"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeGitHub.Close()

	client := NewClient(
		WithAPIBaseURL(fakeGitHub.URL),
		WithWebBaseURL(fakeGitHub.URL),
		WithClock(func() time.Time { return now }),
	)

	ctx := context.Background()

	conv, err := client.ConvertManifest(ctx, "manifest-code-123")
	require.NoError(t, err)
	assert.Equal(t, int64(12345), conv.AppID)
	assert.Equal(t, "observe-selfhosted", conv.Slug)
	assert.Equal(t, "Iv1.client123", conv.ClientID)
	assert.Equal(t, "client-secret-xyz", conv.ClientSecret)

	_, err = client.ExchangeOAuthCode(ctx, conv.ClientID, conv.ClientSecret, "bad-code", "", "")
	require.Error(t, err)
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "bad_verification_code", apiErr.OAuthError)

	tok, err := client.ExchangeOAuthCode(ctx, conv.ClientID, conv.ClientSecret, "oauth-code-1", "https://observe.example.com/v1/integrations/github/callback", "pkce-verifier-1")
	require.NoError(t, err)
	assert.Equal(t, "ghu_initial_access", tok.AccessToken)
	assert.Equal(t, "ghr_old_refresh", tok.RefreshToken)
	require.NotNil(t, tok.AccessTokenExpiresAt)
	assert.Equal(t, now.Add(28800*time.Second), *tok.AccessTokenExpiresAt)

	refreshed, err := client.RefreshUserToken(ctx, conv.ClientID, conv.ClientSecret, tok.RefreshToken)
	require.NoError(t, err)
	assert.Equal(t, "ghu_refreshed_access", refreshed.AccessToken)
	assert.Equal(t, "ghr_new_refresh", refreshed.RefreshToken)

	instTok, err := client.CreateInstallationToken(ctx, conv.AppID, key, 777)
	require.NoError(t, err)
	assert.Equal(t, "ghs_inst_token_777", instTok.Token)
	assert.Equal(t, now.Add(time.Hour), instTok.ExpiresAt)

	user, err := client.GetAuthenticatedUser(ctx, tok.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, int64(55), user.ID)
	assert.Equal(t, "christian", user.Login)

	installations, err := client.ListUserInstallations(ctx, tok.AccessToken)
	require.NoError(t, err)
	require.Len(t, installations, 1)
	assert.Equal(t, int64(777), installations[0].ID)
	assert.Equal(t, "cafecito-games", installations[0].Account.Login)

	repos, err := client.ListUserInstallationRepositories(ctx, tok.AccessToken, 777)
	require.NoError(t, err)
	require.Len(t, repos, 1)
	assert.Equal(t, "cafecito-games/observe", repos[0].FullName)
	assert.Equal(t, int64(777), repos[0].InstallationID)

	patRepos, err := client.ListPATRepositories(ctx, "ghp_pat_token")
	require.NoError(t, err)
	require.Len(t, patRepos, 1)
	assert.Equal(t, "cafecito-games/uzir", patRepos[0].FullName)
}

func TestClient_PaginatesBeyond1000Repositories(t *testing.T) {
	const totalRepos = 1150

	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if perPage <= 0 {
			perPage = defaultPaginationSize
		}
		start := (page - 1) * perPage
		end := min(start+perPage, totalRepos)

		items := make([]map[string]any, 0, max(end-start, 0))
		for index := start; index < end; index++ {
			name := fmt.Sprintf("repo-%04d", index+1)
			items = append(items, map[string]any{
				"full_name": "cafecito-games/" + name,
				"name":      name,
				"owner":     map[string]any{"login": "cafecito-games"},
			})
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/user/installations/777/repositories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count":  totalRepos,
				"repositories": items,
			})
		case "/user/repos":
			if end < totalRepos {
				w.Header().Set("Link", fmt.Sprintf(`<http://%s/user/repos?per_page=%d&page=%d>; rel="next"`, r.Host, perPage, page+1))
			}
			_ = json.NewEncoder(w).Encode(items)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeGitHub.Close()

	client := NewClient(WithAPIBaseURL(fakeGitHub.URL), WithWebBaseURL(fakeGitHub.URL))
	ctx := context.Background()

	instRepos, err := client.ListUserInstallationRepositories(ctx, "ghu_token", 777)
	require.NoError(t, err)
	require.Len(t, instRepos, totalRepos)
	assert.Equal(t, "cafecito-games/repo-0001", instRepos[0].FullName)
	assert.Equal(t, "cafecito-games/repo-1150", instRepos[totalRepos-1].FullName)

	patRepos, err := client.ListPATRepositories(ctx, "ghp_token")
	require.NoError(t, err)
	require.Len(t, patRepos, totalRepos)
	assert.Equal(t, "cafecito-games/repo-1150", patRepos[totalRepos-1].FullName)
}

func TestClient_TransportErrorRedactsManifestConversionCode(t *testing.T) {
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	client := NewClient(WithAPIBaseURL(closedURL), WithWebBaseURL(closedURL))
	secretCode := "secret-one-time-manifest-code-xyz"
	_, err := client.ConvertManifest(context.Background(), secretCode)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secretCode, "transport error must not expose manifest conversion code")
}

func TestClient_CreateIssue(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	t.Run("creates issue and parses metadata", func(t *testing.T) {
		var (
			gotAuth   string
			gotPath   string
			gotMethod string
			gotBody   CreateIssueRequest
		)
		fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			gotMethod = r.Method
			assert.Equal(t, "application/vnd.github+json", r.Header.Get("Accept"))
			assert.Equal(t, githubAPIVersion, r.Header.Get("X-GitHub-Api-Version"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":     42,
				"html_url":   "https://github.com/cafecito-games/observe/issues/42",
				"title":      gotBody.Title,
				"state":      "open",
				"created_at": now.Format(time.RFC3339),
				"user":       map[string]any{"login": "octocat"},
			})
		}))
		defer fakeGitHub.Close()

		client := NewClient(WithAPIBaseURL(fakeGitHub.URL), WithClock(func() time.Time { return now }))
		created, err := client.CreateIssue(context.Background(), "ghu_secret_token", "cafecito-games/observe", CreateIssueRequest{
			Title:     "[api] nil pointer dereference",
			Body:      "## Summary\nStack trace here",
			Labels:    []string{"bug", "observe"},
			Assignees: []string{"octocat"},
		})
		require.NoError(t, err)
		assert.Equal(t, http.MethodPost, gotMethod)
		assert.Equal(t, "/repos/cafecito-games/observe/issues", gotPath)
		assert.Equal(t, "Bearer ghu_secret_token", gotAuth)
		assert.Equal(t, "[api] nil pointer dereference", gotBody.Title)
		assert.Equal(t, []string{"bug", "observe"}, gotBody.Labels)
		assert.Equal(t, []string{"octocat"}, gotBody.Assignees)

		assert.Equal(t, int64(42), created.Number)
		assert.Equal(t, "https://github.com/cafecito-games/observe/issues/42", created.HTMLURL)
		assert.Equal(t, "[api] nil pointer dereference", created.Title)
		assert.Equal(t, "open", created.State)
		assert.Equal(t, "octocat", created.UserLogin)
		assert.Equal(t, now, created.CreatedAt)
	})

	t.Run("validates arguments before network call", func(t *testing.T) {
		client := NewClient(WithAPIBaseURL("http://127.0.0.1:1"))
		_, err := client.CreateIssue(context.Background(), "", "cafecito-games/observe", CreateIssueRequest{Title: "ok"})
		require.Error(t, err)
		_, err = client.CreateIssue(context.Background(), "tok", "invalid-repo", CreateIssueRequest{Title: "ok"})
		require.Error(t, err)
		_, err = client.CreateIssue(context.Background(), "tok", "cafecito-games/observe", CreateIssueRequest{Title: "   "})
		require.Error(t, err)
		_, err = client.CreateIssue(context.Background(), "tok", "cafecito-games/observe", CreateIssueRequest{Title: "line1\nline2"})
		require.Error(t, err)
		_, err = client.CreateIssue(context.Background(), "tok", "cafecito-games/observe", CreateIssueRequest{Title: strings.Repeat("a", 257)})
		require.Error(t, err)
	})

	t.Run("handles 401 403 rate-limit 404 422 without leaking tokens or URLs", func(t *testing.T) {
		cases := []struct {
			name        string
			status      int
			headers     map[string]string
			body        map[string]any
			rateLimited bool
			retryAfter  int
			wantSubstr  string
		}{
			{
				name:       "401 unauthorized",
				status:     http.StatusUnauthorized,
				body:       map[string]any{"message": "Bad credentials", "documentation_url": "https://docs.github.com/rest"},
				wantSubstr: "Bad credentials",
			},
			{
				name:        "403 permission denied with normal rate-limit headers is not rate limited",
				status:      http.StatusForbidden,
				headers:     map[string]string{"X-RateLimit-Remaining": "4999", "X-RateLimit-Reset": strconv.FormatInt(now.Add(time.Hour).Unix(), 10)},
				body:        map[string]any{"message": "Resource not accessible by integration"},
				rateLimited: false,
				retryAfter:  0,
				wantSubstr:  "Resource not accessible by integration",
			},
			{
				name:        "403 rate limited via reset header",
				status:      http.StatusForbidden,
				headers:     map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(now.Add(45*time.Second).Unix(), 10)},
				body:        map[string]any{"message": "API rate limit exceeded"},
				rateLimited: true,
				retryAfter:  45,
				wantSubstr:  "rate limit",
			},
			{
				name:        "429 rate limited via Retry-After",
				status:      http.StatusTooManyRequests,
				headers:     map[string]string{"Retry-After": "120"},
				body:        map[string]any{"message": "Secondary rate limit"},
				rateLimited: true,
				retryAfter:  120,
				wantSubstr:  "Secondary rate limit",
			},
			{
				name:       "404 not found",
				status:     http.StatusNotFound,
				body:       map[string]any{"message": "Not Found"},
				wantSubstr: "Not Found",
			},
			{
				name:   "422 validation error strips URLs",
				status: http.StatusUnprocessableEntity,
				body: map[string]any{
					"message":           "Validation Failed see https://api.github.com/secret-path",
					"documentation_url": "https://docs.github.com/rest/issues",
					"errors": []map[string]any{
						{"resource": "Issue", "field": "assignees", "code": "invalid"},
					},
				},
				wantSubstr: "assignees (invalid)",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				secretToken := "ghu_super_secret_token_never_leak"
				fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					for k, v := range tc.headers {
						w.Header().Set(k, v)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_ = json.NewEncoder(w).Encode(tc.body)
				}))
				defer fakeGitHub.Close()

				client := NewClient(WithAPIBaseURL(fakeGitHub.URL), WithClock(func() time.Time { return now }))
				_, err := client.CreateIssue(context.Background(), secretToken, "cafecito-games/observe", CreateIssueRequest{Title: "Bug"})
				require.Error(t, err)
				var apiErr *APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, tc.status, apiErr.StatusCode)
				assert.Equal(t, tc.rateLimited, apiErr.RateLimited)
				assert.Equal(t, tc.retryAfter, apiErr.RetryAfter)
				assert.Contains(t, apiErr.Error(), tc.wantSubstr)
				assert.NotContains(t, apiErr.Error(), secretToken)
				assert.NotContains(t, apiErr.Error(), "https://")
				assert.NotContains(t, apiErr.Error(), "http://")
			})
		}
	})

	t.Run("rejects invalid issue response payloads", func(t *testing.T) {
		fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   10,
				"html_url": "javascript:alert(1)",
				"title":    "Bad URL",
			})
		}))
		defer fakeGitHub.Close()

		client := NewClient(WithAPIBaseURL(fakeGitHub.URL))
		_, err := client.CreateIssue(context.Background(), "ghu_tok", "cafecito-games/observe", CreateIssueRequest{Title: "Bug"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "html_url")
	})
}
