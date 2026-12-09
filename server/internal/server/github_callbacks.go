// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

var (
	githubManifestFormTemplate = template.Must(template.New("github-manifest-form").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Create Observe GitHub App</title>
</head>
<body>
<h1>Create Observe GitHub App</h1>
<p>Redirecting to GitHub to create your private Observe GitHub App&hellip;</p>
<form id="manifest-form" method="post" action="{{.ActionURL}}">
<input type="hidden" name="manifest" value="{{.ManifestJSON}}">
<noscript><button type="submit">Continue to GitHub</button></noscript>
<button type="submit">Continue to GitHub</button>
</form>
<script nonce="{{.Nonce}}">document.getElementById("manifest-form").submit();</script>
</body>
</html>
`))

	githubResultPageTemplate = template.Must(template.New("github-result-page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
</head>
<body>
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
{{- if .Detail}}
<p>{{.Detail}}</p>
{{- end}}
</body>
</html>
`))
)

func (s *Server) allowOAuthBrowserRequest(w http.ResponseWriter, r *http.Request) bool {
	if s == nil || s.oauthLimiter == nil {
		return true
	}
	if allowed, retryAfter := s.oauthLimiter.allow(remoteIPFromAddr(r.RemoteAddr)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(max(retryAfter, 1)))
		renderGitHubResultHTML(w, http.StatusTooManyRequests, "Too Many Requests", "Rate limit exceeded. Please wait and try again.", "")
		return false
	}
	return true
}

func (s *Server) handleGitHubManifestForm(w http.ResponseWriter, r *http.Request) {
	if !s.allowOAuthBrowserRequest(w, r) {
		return
	}
	if s == nil || s.store == nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Setup Unavailable", "Observe storage backend is unavailable.", "")
		return
	}

	stateToken := strings.TrimSpace(r.URL.Query().Get("state"))
	if stateToken == "" {
		renderGitHubResultHTML(w, http.StatusBadRequest, "Invalid Setup Link", "Missing setup state parameter.", "")
		return
	}

	stateRecord, err := s.store.LookupGitHubOAuthState(r.Context(), stateToken, model.GitHubStateKindManifest)
	if err != nil {
		status, message := classifyBrowserStateError(err)
		renderGitHubResultHTML(w, status, "Invalid Setup Link", message, "")
		return
	}

	baseURL := s.resolveRequestBaseURL(r)
	manifest, err := githubapp.BuildManifest(baseURL, stateRecord.AppName)
	if err != nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Setup Error", "Unable to build GitHub App manifest.", "")
		return
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Setup Error", "Unable to encode GitHub App manifest.", "")
		return
	}

	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Setup Error", "Unable to initialize form security token.", "")
		return
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes)

	actionURL := s.activeGitHubClient().ManifestNewURL(stateToken, stateRecord.Organization)
	setGitHubHTMLSecurityHeaders(w, fmt.Sprintf("default-src 'none'; script-src 'nonce-%s'; form-action %s; base-uri 'none'; frame-ancestors 'none'", nonce, s.activeGitHubClient().WebBaseURL()))
	w.WriteHeader(http.StatusOK)
	_ = githubManifestFormTemplate.Execute(w, struct {
		ActionURL    string
		ManifestJSON string
		Nonce        string
	}{
		ActionURL:    actionURL,
		ManifestJSON: string(manifestBytes),
		Nonce:        nonce,
	})
}

func (s *Server) handleGitHubManifestCallback(w http.ResponseWriter, r *http.Request) {
	if !s.allowOAuthBrowserRequest(w, r) {
		return
	}
	if s == nil || s.store == nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Setup Unavailable", "Observe storage backend is unavailable.", "")
		return
	}

	query := r.URL.Query()
	stateToken := strings.TrimSpace(query.Get("state"))
	code := strings.TrimSpace(query.Get("code"))
	if stateToken == "" {
		renderGitHubResultHTML(w, http.StatusBadRequest, "Manifest Setup Failed", "Missing state parameter.", "")
		return
	}

	stateRecord, err := s.store.ConsumeGitHubOAuthState(r.Context(), stateToken, model.GitHubStateKindManifest)
	if err != nil {
		status, message := classifyBrowserStateError(err)
		renderGitHubResultHTML(w, status, "Manifest Setup Failed", message, "")
		return
	}

	if code == "" {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadRequest, "missing_code", "Manifest Setup Failed", "GitHub did not return a manifest conversion code.")
		return
	}

	if s.cfg != nil && s.cfg.GitHub.HasStaticApp() {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusConflict, "static_app_configured", "Manifest Setup Failed", "GitHub App credentials are statically configured in observe.yaml.")
		return
	}

	conversion, err := s.activeGitHubClient().ConvertManifest(r.Context(), code)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("github manifest conversion failed", "error", err)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadGateway, "manifest_conversion_failed", "Manifest Setup Failed", "Failed to convert the GitHub App manifest with GitHub.")
		return
	}

	s.githubAppReplaceMu.Lock()
	saveAppErr := s.store.SaveGitHubAppConfig(r.Context(), model.GitHubAppConfig{
		AppID:         conversion.AppID,
		Slug:          conversion.Slug,
		Name:          conversion.Name,
		ClientID:      conversion.ClientID,
		ClientSecret:  conversion.ClientSecret,
		PrivateKeyPEM: conversion.PrivateKeyPEM,
		HTMLURL:       conversion.HTMLURL,
	})
	s.githubAppReplaceMu.Unlock()
	if saveAppErr != nil {
		if s.logger != nil {
			s.logger.Error("save github app config failed", "error", saveAppErr)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusInternalServerError, "storage_error", "Manifest Setup Failed", "Failed to save GitHub App credentials.")
		return
	}

	if stateRecord.ReturnURI != "" {
		redirectURL, redirectErr := githubapp.BuildReturnRedirectURL(stateRecord.ReturnURI, map[string]string{
			"status":   "ok",
			"app_slug": conversion.Slug,
			"app_id":   githubapp.FormatInt64(conversion.AppID),
		})
		if redirectErr == nil {
			setGitHubRedirectHeaders(w)
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}
	}

	renderGitHubResultHTML(
		w,
		http.StatusOK,
		"GitHub App Configured",
		fmt.Sprintf("Observe created and stored GitHub App %q (%s).", conversion.Name, conversion.Slug),
		"You can close this tab and connect your GitHub account with observe github connect.",
	)
}

func (s *Server) handleGitHubOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if !s.allowOAuthBrowserRequest(w, r) {
		return
	}
	if s == nil || s.store == nil {
		renderGitHubResultHTML(w, http.StatusInternalServerError, "Connection Unavailable", "Observe storage backend is unavailable.", "")
		return
	}

	query := r.URL.Query()
	stateToken := strings.TrimSpace(query.Get("state"))
	if stateToken == "" {
		renderGitHubResultHTML(w, http.StatusBadRequest, "GitHub Connection Failed", "Missing state parameter.", "")
		return
	}

	previewState, err := s.store.LookupGitHubOAuthState(r.Context(), stateToken, model.GitHubStateKindOAuth)
	if err != nil {
		status, message := classifyBrowserStateError(err)
		renderGitHubResultHTML(w, status, "GitHub Connection Failed", message, "")
		return
	}

	lock := s.actorRefreshMutex(previewState.ActorKey)
	lock.Lock()
	defer lock.Unlock()

	stateRecord, err := s.store.ConsumeGitHubOAuthState(r.Context(), stateToken, model.GitHubStateKindOAuth)
	if err != nil {
		status, message := classifyBrowserStateError(err)
		renderGitHubResultHTML(w, status, "GitHub Connection Failed", message, "")
		return
	}

	if oauthErr := strings.TrimSpace(query.Get("error")); oauthErr != "" {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadRequest, sanitizeOAuthErrorCode(oauthErr), "GitHub Connection Cancelled", "GitHub did not grant authorization.")
		return
	}

	setupAction := strings.TrimSpace(query.Get("setup_action"))
	if setupAction == "request" {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusAccepted, "installation_pending_approval", "Installation Approval Requested", "An organization administrator must approve the GitHub App installation before Observe can connect.")
		return
	}

	code := strings.TrimSpace(query.Get("code"))
	if code == "" {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadRequest, "missing_code", "GitHub Connection Failed", "GitHub did not return an authorization code.")
		return
	}

	var requestedInstallationID int64
	if rawInstID := strings.TrimSpace(query.Get("installation_id")); rawInstID != "" {
		parsedID, parseErr := strconv.ParseInt(rawInstID, 10, 64)
		if parseErr != nil || parsedID <= 0 {
			s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadRequest, "invalid_installation_id", "GitHub Connection Failed", "Invalid installation_id parameter.")
			return
		}
		requestedInstallationID = parsedID
	}

	app, err := s.resolveGitHubApp(r.Context())
	if err != nil || app == nil {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusConflict, "app_not_configured", "GitHub Connection Failed", "GitHub App is not configured on this Observe server.")
		return
	}
	if stateRecord.AppID != app.AppID || stateRecord.ClientID != app.ClientID {
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusConflict, "app_changed", "GitHub Connection Failed", "The configured GitHub App changed while authorization was in progress. Please start again.")
		return
	}

	redirectURI := ""
	if baseURL := s.resolveRequestBaseURL(r); baseURL != "" {
		redirectURI = baseURL + githubapp.OAuthCallbackPath
	}

	codeVerifier := ""
	if stateRecord.Mode == model.GitHubConnectModeAuthorize {
		codeVerifier = stateRecord.CodeVerifier
	}

	ghClient := s.activeGitHubClient()
	tokens, err := ghClient.ExchangeOAuthCode(r.Context(), app.ClientID, app.ClientSecret, code, redirectURI, codeVerifier)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("github oauth code exchange failed", "error", err)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadGateway, "oauth_exchange_failed", "GitHub Connection Failed", "Failed to exchange authorization code with GitHub.")
		return
	}

	user, err := ghClient.GetAuthenticatedUser(r.Context(), tokens.AccessToken)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("github user fetch failed", "error", err)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadGateway, "user_lookup_failed", "GitHub Connection Failed", "Failed to verify the authenticated GitHub account.")
		return
	}

	allInstallations, err := ghClient.ListUserInstallations(r.Context(), tokens.AccessToken)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("github user installations lookup failed", "error", err)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusBadGateway, "installation_lookup_failed", "GitHub Connection Failed", "Failed to verify GitHub App installations for this account.")
		return
	}

	verifiedInstallations := filterInstallationsForApp(allInstallations, app)
	var selectedInstallation *githubapp.Installation
	if requestedInstallationID > 0 {
		for index := range verifiedInstallations {
			if verifiedInstallations[index].ID == requestedInstallationID {
				selectedInstallation = &verifiedInstallations[index]
				break
			}
		}
		if selectedInstallation == nil {
			s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusForbidden, "installation_forbidden", "GitHub Connection Rejected", "The requested GitHub App installation is not accessible to the authenticated GitHub account.")
			return
		}
	} else {
		if existing, found, _ := s.store.GetGitHubConnection(r.Context(), stateRecord.ActorKey); found && connectionMatchesApp(existing, app) && existing.InstallationID > 0 {
			for index := range verifiedInstallations {
				if verifiedInstallations[index].ID == existing.InstallationID {
					selectedInstallation = &verifiedInstallations[index]
					break
				}
			}
		}
		if selectedInstallation == nil && len(verifiedInstallations) > 0 {
			selectedInstallation = &verifiedInstallations[0]
		}
		if selectedInstallation == nil {
			s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusForbidden, "no_installation", "GitHub App Not Installed", "Install the Observe GitHub App on at least one account or repository before connecting.")
			return
		}
	}

	s.githubAppReplaceMu.Lock()
	currentApp, currentAppErr := s.resolveGitHubAppLocked(r.Context())
	if currentAppErr != nil || currentApp == nil || currentApp.AppID != stateRecord.AppID || currentApp.ClientID != stateRecord.ClientID {
		s.githubAppReplaceMu.Unlock()
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusConflict, "app_changed", "GitHub Connection Failed", "The configured GitHub App changed while authorization was in progress. Please start again.")
		return
	}

	saveErr := s.store.SaveGitHubConnection(r.Context(), model.GitHubConnection{
		ActorKey:              stateRecord.ActorKey,
		AppID:                 currentApp.AppID,
		ClientID:              currentApp.ClientID,
		UserID:                user.ID,
		UserLogin:             user.Login,
		InstallationID:        selectedInstallation.ID,
		AccountLogin:          selectedInstallation.Account.Login,
		AccountType:           selectedInstallation.Account.Type,
		AccessToken:           tokens.AccessToken,
		AccessTokenExpiresAt:  tokens.AccessTokenExpiresAt,
		RefreshToken:          tokens.RefreshToken,
		RefreshTokenExpiresAt: tokens.RefreshTokenExpiresAt,
	})
	s.githubAppReplaceMu.Unlock()
	if saveErr != nil {
		if s.logger != nil {
			s.logger.Error("save github connection failed", "error", saveErr)
		}
		s.finishGitHubBrowserError(w, r, stateRecord.ReturnURI, http.StatusInternalServerError, "storage_error", "GitHub Connection Failed", "Failed to save the GitHub connection.")
		return
	}

	if stateRecord.ReturnURI != "" {
		redirectURL, redirectErr := githubapp.BuildReturnRedirectURL(stateRecord.ReturnURI, map[string]string{
			"status":          "ok",
			"user_login":      user.Login,
			"installation_id": githubapp.FormatInt64(selectedInstallation.ID),
			"account_login":   selectedInstallation.Account.Login,
		})
		if redirectErr == nil {
			setGitHubRedirectHeaders(w)
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}
	}

	renderGitHubResultHTML(
		w,
		http.StatusOK,
		"GitHub Connected",
		fmt.Sprintf("Connected as @%s (installation on %s).", user.Login, selectedInstallation.Account.Login),
		"You can close this tab and return to Observe.",
	)
}

func (s *Server) finishGitHubBrowserError(
	w http.ResponseWriter,
	r *http.Request,
	returnURI string,
	status int,
	errorCode string,
	title string,
	message string,
) {
	if returnURI != "" {
		redirectURL, err := githubapp.BuildReturnRedirectURL(returnURI, map[string]string{
			"status": "error",
			"error":  sanitizeOAuthErrorCode(errorCode),
		})
		if err == nil {
			setGitHubRedirectHeaders(w)
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}
	}
	renderGitHubResultHTML(w, status, title, message, "")
}

func classifyBrowserStateError(err error) (int, string) {
	switch {
	case errors.Is(err, storage.ErrGitHubStateExpired):
		return http.StatusBadRequest, "This setup or authorization link has expired. Please start again."
	case errors.Is(err, storage.ErrGitHubStateConsumed):
		return http.StatusBadRequest, "This setup or authorization link has already been used. Please start again."
	default:
		return http.StatusBadRequest, "Invalid or unrecognized state parameter. Please start again."
	}
}

func sanitizeOAuthErrorCode(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "unknown_error"
	}
	var builder strings.Builder
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			builder.WriteRune(r)
			if builder.Len() >= 64 {
				break
			}
		}
	}
	if builder.Len() == 0 {
		return "unknown_error"
	}
	return builder.String()
}

func setGitHubHTMLSecurityHeaders(w http.ResponseWriter, csp string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", csp)
}

func setGitHubRedirectHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func renderGitHubResultHTML(w http.ResponseWriter, status int, title, message, detail string) {
	setGitHubHTMLSecurityHeaders(w, "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = githubResultPageTemplate.Execute(w, struct {
		Title   string
		Message string
		Detail  string
	}{
		Title:   title,
		Message: message,
		Detail:  detail,
	})
}
