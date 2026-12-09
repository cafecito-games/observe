// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultGitHubStateTTL     = 15 * time.Minute
	githubTokenRefreshSkew    = 2 * time.Minute
	maxProjectGitHubLabels    = 50
	maxProjectGitHubAssignees = 10
	maxGitHubLabelLength      = 50
)

var (
	// ErrGitHubNotConnected is returned when no GitHub App connection or headless PAT is available.
	ErrGitHubNotConnected = errors.New("github is not connected")

	// ErrGitHubTokenExpired is returned when a user-to-server OAuth token expired and cannot be refreshed.
	ErrGitHubTokenExpired = errors.New("github user token expired and requires re-authentication")

	// ErrGitHubRepoNotAccessible is returned when a requested target repository is not accessible to the active GitHub integration.
	ErrGitHubRepoNotAccessible = errors.New("github repository is not accessible to the active github integration")
)

type keyedMutex struct {
	mu   sync.Mutex
	refs int
}

type resolvedGitHubApp struct {
	AppID         int64
	Slug          string
	Name          string
	ClientID      string
	ClientSecret  string
	PrivateKeyPEM string
	PrivateKey    *rsa.PrivateKey
	HTMLURL       string
	Static        bool
}

func (s *Server) currentGitHubTime() time.Time {
	if s != nil && s.githubClock != nil {
		return s.githubClock().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) activeGitHubClient() *githubapp.Client {
	if s != nil && s.githubClient != nil {
		return s.githubClient
	}
	if s != nil && s.cfg != nil {
		return githubapp.NewClient(
			githubapp.WithAPIBaseURL(s.cfg.GitHub.EffectiveAPIBaseURL()),
			githubapp.WithWebBaseURL(s.cfg.GitHub.EffectiveWebBaseURL()),
		)
	}
	return githubapp.NewClient()
}

func (s *Server) trimmedGitHubPAT() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return strings.TrimSpace(s.cfg.GitHub.Token)
}

func (s *Server) reconcileActiveGitHubApp(ctx context.Context, app *resolvedGitHubApp) error {
	if s == nil || s.store == nil || app == nil {
		return nil
	}
	s.githubReconcileMu.Lock()
	defer s.githubReconcileMu.Unlock()
	if s.reconciledGitHubAppID == app.AppID && s.reconciledGitHubClientID == app.ClientID {
		return nil
	}
	if err := s.store.ReconcileGitHubAppIdentity(ctx, app.AppID, app.ClientID); err != nil {
		return err
	}
	s.reconciledGitHubAppID = app.AppID
	s.reconciledGitHubClientID = app.ClientID
	return nil
}

func (s *Server) resolveGitHubApp(ctx context.Context) (*resolvedGitHubApp, error) {
	if s == nil {
		return nil, nil
	}
	s.githubAppReplaceMu.Lock()
	defer s.githubAppReplaceMu.Unlock()
	return s.resolveGitHubAppLocked(ctx)
}

func (s *Server) resolveGitHubAppLocked(ctx context.Context) (*resolvedGitHubApp, error) {
	if s == nil {
		return nil, nil
	}
	if s.cfg != nil && s.cfg.GitHub.HasStaticApp() {
		settings, err := config.ResolveGitHubAppSettings(s.cfg.GitHub)
		if err != nil {
			return nil, fmt.Errorf("resolve static github app config: %w", err)
		}
		if settings != nil {
			resolved := &resolvedGitHubApp{
				AppID:         settings.AppID,
				Slug:          settings.Slug,
				Name:          settings.Name,
				ClientID:      settings.ClientID,
				ClientSecret:  settings.ClientSecret,
				PrivateKeyPEM: settings.PrivateKeyPEM,
				PrivateKey:    settings.PrivateKey,
				HTMLURL:       settings.HTMLURL,
				Static:        true,
			}
			if reconcileErr := s.reconcileActiveGitHubApp(ctx, resolved); reconcileErr != nil {
				return nil, fmt.Errorf("reconcile static github app state: %w", reconcileErr)
			}
			return resolved, nil
		}
	}
	if s.store == nil {
		return nil, nil
	}

	stored, found, err := s.store.GetGitHubAppConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	privateKey, err := config.ParseGitHubPrivateKey(stored.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("parse stored github app private key: %w", err)
	}
	htmlURL := strings.TrimSpace(stored.HTMLURL)
	if htmlURL == "" {
		htmlURL = s.activeGitHubClient().WebBaseURL() + "/apps/" + stored.Slug
	}
	resolved := &resolvedGitHubApp{
		AppID:         stored.AppID,
		Slug:          stored.Slug,
		Name:          stored.Name,
		ClientID:      stored.ClientID,
		ClientSecret:  stored.ClientSecret,
		PrivateKeyPEM: stored.PrivateKeyPEM,
		PrivateKey:    privateKey,
		HTMLURL:       htmlURL,
		Static:        false,
	}
	if reconcileErr := s.reconcileActiveGitHubApp(ctx, resolved); reconcileErr != nil {
		return nil, fmt.Errorf("reconcile stored github app state: %w", reconcileErr)
	}
	return resolved, nil
}

func (s *Server) actorRefreshMutex(actorKey string) *sync.Mutex {
	s.githubRefreshMu.Lock()
	defer s.githubRefreshMu.Unlock()
	if s.githubRefreshLocks == nil {
		s.githubRefreshLocks = make(map[string]*sync.Mutex)
	}
	lock, ok := s.githubRefreshLocks[actorKey]
	if !ok {
		lock = &sync.Mutex{}
		s.githubRefreshLocks[actorKey] = lock
	}
	return lock
}

func (s *Server) lockIssueFiling(groupID string) func() {
	s.githubFilingMu.Lock()
	if s.githubFilingLocks == nil {
		s.githubFilingLocks = make(map[string]*keyedMutex)
	}
	entry, ok := s.githubFilingLocks[groupID]
	if !ok {
		entry = &keyedMutex{}
		s.githubFilingLocks[groupID] = entry
	}
	entry.refs++
	s.githubFilingMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		s.githubFilingMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(s.githubFilingLocks, groupID)
		}
		s.githubFilingMu.Unlock()
	}
}

func connectionMatchesApp(conn model.GitHubConnection, app *resolvedGitHubApp) bool {
	if app == nil {
		return false
	}
	return conn.AppID == app.AppID && conn.ClientID == app.ClientID
}

func (s *Server) lookupGitHubConnectionWithFallback(ctx context.Context, actorKey string, app *resolvedGitHubApp) (model.GitHubConnection, bool, error) {
	if s == nil || s.store == nil || app == nil {
		return model.GitHubConnection{}, false, nil
	}
	trimmedActor := strings.TrimSpace(actorKey)
	if trimmedActor == "" {
		trimmedActor = model.GitHubActorServer
	}
	conn, found, err := s.store.GetGitHubConnection(ctx, trimmedActor)
	if err != nil {
		return model.GitHubConnection{}, false, err
	}
	if found && connectionMatchesApp(conn, app) {
		return conn, true, nil
	}
	if trimmedActor != model.GitHubActorServer {
		serverConn, serverFound, serverErr := s.store.GetGitHubConnection(ctx, model.GitHubActorServer)
		if serverErr != nil {
			return model.GitHubConnection{}, false, serverErr
		}
		if serverFound && connectionMatchesApp(serverConn, app) {
			return serverConn, true, nil
		}
	}
	return model.GitHubConnection{}, false, nil
}

func (s *Server) isGitHubTokenFresh(conn model.GitHubConnection, now time.Time) bool {
	if strings.TrimSpace(conn.AccessToken) == "" {
		return false
	}
	if conn.AccessTokenExpiresAt == nil || conn.AccessTokenExpiresAt.IsZero() {
		return true
	}
	return now.Add(githubTokenRefreshSkew).Before(conn.AccessTokenExpiresAt.UTC())
}

func (s *Server) ensureFreshGitHubConnection(
	ctx context.Context,
	actorKey string,
	app *resolvedGitHubApp,
) (model.GitHubConnection, bool, error) {
	if s == nil || s.store == nil {
		return model.GitHubConnection{}, false, nil
	}
	trimmedActor := strings.TrimSpace(actorKey)
	if trimmedActor == "" {
		trimmedActor = model.GitHubActorServer
	}

	conn, found, err := s.store.GetGitHubConnection(ctx, trimmedActor)
	if err != nil || !found {
		return conn, found, err
	}
	if !connectionMatchesApp(conn, app) {
		return model.GitHubConnection{}, false, nil
	}
	if s.isGitHubTokenFresh(conn, s.currentGitHubTime()) {
		return conn, true, nil
	}

	lock := s.actorRefreshMutex(trimmedActor)
	lock.Lock()
	defer lock.Unlock()

	// Re-read after acquiring the per-actor lock in case a concurrent caller already refreshed.
	conn, found, err = s.store.GetGitHubConnection(ctx, trimmedActor)
	if err != nil || !found {
		return conn, found, err
	}
	if !connectionMatchesApp(conn, app) {
		return model.GitHubConnection{}, false, nil
	}
	now := s.currentGitHubTime()
	if s.isGitHubTokenFresh(conn, now) {
		return conn, true, nil
	}
	if strings.TrimSpace(conn.RefreshToken) == "" {
		return conn, true, ErrGitHubTokenExpired
	}
	if conn.RefreshTokenExpiresAt != nil && !conn.RefreshTokenExpiresAt.IsZero() && !now.Before(conn.RefreshTokenExpiresAt.UTC()) {
		return conn, true, ErrGitHubTokenExpired
	}

	refreshed, err := s.activeGitHubClient().RefreshUserToken(ctx, app.ClientID, app.ClientSecret, conn.RefreshToken)
	if err != nil {
		return conn, true, fmt.Errorf("refresh github user token: %w", err)
	}

	conn.AccessToken = refreshed.AccessToken
	conn.AccessTokenExpiresAt = refreshed.AccessTokenExpiresAt
	if refreshed.RefreshToken != "" {
		conn.RefreshToken = refreshed.RefreshToken
	}
	if refreshed.RefreshTokenExpiresAt != nil {
		conn.RefreshTokenExpiresAt = refreshed.RefreshTokenExpiresAt
	}
	updated, err := s.store.UpdateGitHubConnectionTokens(ctx, conn)
	if err != nil {
		return conn, true, fmt.Errorf("persist refreshed github user token: %w", err)
	}
	if !updated {
		return model.GitHubConnection{}, false, nil
	}
	return conn, true, nil
}

// GetProjectGitHubLink returns the stored project-to-GitHub repository mapping for a project ID or slug.
func (s *Server) GetProjectGitHubLink(ctx context.Context, projectIDOrSlug string) (model.ProjectGitHubLink, bool, error) {
	if s == nil || s.store == nil {
		return model.ProjectGitHubLink{}, false, nil
	}
	canonicalProjectID := projectIDOrSlug
	if s.cfg != nil {
		canonicalProjectID = s.cfg.ResolveProjectID(projectIDOrSlug)
	}
	return s.store.GetProjectGitHubLink(ctx, canonicalProjectID)
}

// ResolveGitHubFilingAuth resolves outbound GitHub credentials for server-side issue filing (#153).
// Preference order:
//  1. Caller's user-to-server OAuth token (auto-refreshed when needed)
//  2. Shared server user-to-server OAuth token (auto-refreshed when needed)
//  3. Short-lived GitHub App installation access token (via App RS256 JWT)
//  4. Optional headless PAT fallback from observe.yaml (github.token / github.token_env)
func (s *Server) ResolveGitHubFilingAuth(ctx context.Context, actorKey, projectID string) (model.GitHubFilingAuth, error) {
	if s == nil {
		return model.GitHubFilingAuth{}, ErrGitHubNotConnected
	}

	client := s.activeGitHubClient()
	apiBaseURL := client.APIBaseURL()
	trimmedActor := strings.TrimSpace(actorKey)
	if trimmedActor == "" {
		trimmedActor = model.GitHubActorServer
	}

	var projectLink model.ProjectGitHubLink
	var hasProjectLink bool
	if strings.TrimSpace(projectID) != "" && s.store != nil {
		var err error
		projectLink, hasProjectLink, err = s.GetProjectGitHubLink(ctx, projectID)
		if err != nil {
			return model.GitHubFilingAuth{}, err
		}
	}

	app, err := s.resolveGitHubApp(ctx)
	if err != nil {
		return model.GitHubFilingAuth{}, err
	}

	var appFallbackErr error
	if app != nil {
		var fallbackInstallationID int64
		if hasProjectLink && projectLink.InstallationID > 0 && (projectLink.AppID == 0 || projectLink.AppID == app.AppID) {
			fallbackInstallationID = projectLink.InstallationID
		}

		candidateActors := []string{trimmedActor}
		if trimmedActor != model.GitHubActorServer {
			candidateActors = append(candidateActors, model.GitHubActorServer)
		}

		var refreshErr error
		for _, candidate := range candidateActors {
			conn, found, connErr := s.ensureFreshGitHubConnection(ctx, candidate, app)
			if found && conn.InstallationID > 0 && fallbackInstallationID == 0 {
				fallbackInstallationID = conn.InstallationID
			}
			if connErr == nil && found && strings.TrimSpace(conn.AccessToken) != "" {
				installationID := conn.InstallationID
				if hasProjectLink && projectLink.InstallationID > 0 {
					installationID = projectLink.InstallationID
				}
				return model.GitHubFilingAuth{
					Token:          conn.AccessToken,
					AuthKind:       model.GitHubFilingAuthUserOAuth,
					UserLogin:      conn.UserLogin,
					InstallationID: installationID,
					APIBaseURL:     apiBaseURL,
				}, nil
			}
			if connErr != nil {
				refreshErr = connErr
			}
		}

		if fallbackInstallationID > 0 {
			instToken, instErr := client.CreateInstallationToken(ctx, app.AppID, app.PrivateKey, fallbackInstallationID)
			if instErr == nil {
				return model.GitHubFilingAuth{
					Token:          instToken.Token,
					AuthKind:       model.GitHubFilingAuthInstallation,
					InstallationID: fallbackInstallationID,
					APIBaseURL:     apiBaseURL,
				}, nil
			}
			if refreshErr != nil {
				appFallbackErr = fmt.Errorf("github oauth refresh failed (%v) and installation token failed: %w", refreshErr, instErr)
			} else {
				appFallbackErr = fmt.Errorf("create github installation token: %w", instErr)
			}
		} else if refreshErr != nil {
			appFallbackErr = refreshErr
		}
	}

	if pat := s.trimmedGitHubPAT(); pat != "" {
		return model.GitHubFilingAuth{
			Token:      pat,
			AuthKind:   model.GitHubFilingAuthPAT,
			APIBaseURL: apiBaseURL,
		}, nil
	}

	if appFallbackErr != nil {
		return model.GitHubFilingAuth{}, appFallbackErr
	}

	return model.GitHubFilingAuth{}, ErrGitHubNotConnected
}

// listAccessibleRepositoriesForActor lists repositories accessible to the caller's active GitHub authority.
// When a user-to-server OAuth connection exists for the caller (or shared server actor), enumeration
// strictly uses user-scoped GitHub APIs and fails closed on expired/revoked OAuth tokens instead of
// escalating to an installation-wide token or PAT. PAT fallback is used only when no App OAuth
// connection exists.
func (s *Server) listAccessibleRepositoriesForActor(ctx context.Context, actorKey string) ([]model.GitHubRepository, error) {
	client := s.activeGitHubClient()
	app, err := s.resolveGitHubApp(ctx)
	if err != nil {
		return nil, err
	}

	if app != nil {
		trimmedActor := strings.TrimSpace(actorKey)
		if trimmedActor == "" {
			trimmedActor = model.GitHubActorServer
		}
		candidateActors := []string{trimmedActor}
		if trimmedActor != model.GitHubActorServer {
			candidateActors = append(candidateActors, model.GitHubActorServer)
		}

		for _, candidate := range candidateActors {
			conn, found, connErr := s.ensureFreshGitHubConnection(ctx, candidate, app)
			if !found {
				if connErr != nil {
					return nil, connErr
				}
				continue
			}
			if connErr != nil {
				return nil, fmt.Errorf("%w: %v", ErrGitHubTokenExpired, connErr)
			}
			if conn.InstallationID <= 0 {
				return nil, ErrGitHubNotConnected
			}
			repos, listErr := client.ListUserInstallationRepositories(ctx, conn.AccessToken, conn.InstallationID)
			if listErr != nil {
				var apiErr *githubapp.APIError
				if errors.As(listErr, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
					return nil, fmt.Errorf("%w: %v", ErrGitHubTokenExpired, listErr)
				}
				return nil, listErr
			}
			return convertGitHubRepositories(repos), nil
		}
	}

	if pat := s.trimmedGitHubPAT(); pat != "" {
		repos, listErr := client.ListPATRepositories(ctx, pat)
		if listErr != nil {
			return nil, listErr
		}
		return convertGitHubRepositories(repos), nil
	}

	return nil, ErrGitHubNotConnected
}

func convertGitHubRepositories(repos []githubapp.Repository) []model.GitHubRepository {
	result := make([]model.GitHubRepository, 0, len(repos))
	for _, repo := range repos {
		result = append(result, model.GitHubRepository{
			FullName:       repo.FullName,
			Owner:          repo.Owner,
			Name:           repo.Name,
			Private:        repo.Private,
			DefaultBranch:  repo.DefaultBranch,
			HTMLURL:        repo.HTMLURL,
			InstallationID: repo.InstallationID,
		})
	}
	return result
}

func (s *Server) resolveRequestBaseURL(request *http.Request) string {
	if s != nil && s.advertisedURL != "" {
		return s.advertisedURL
	}
	if request == nil {
		return ""
	}
	host := strings.TrimSpace(request.Host)
	if host == "" {
		return ""
	}
	scheme := "http"
	if request.TLS != nil || (s != nil && s.queryTLSConfig != nil) {
		scheme = "https"
	}
	normalized, err := config.NormalizeAdvertiseURL(scheme + "://" + host)
	if err != nil {
		return ""
	}
	return normalized
}

func (s *Server) humaGitHubAuth(api huma.API, requiredGrants ...string) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeGitHubActor(requestContext, authHeader, requiredGrants...)
		})
	}
}

func (s *Server) authorizeGitHubActor(ctx context.Context, authHeader string, requiredGrants ...string) authOutcome {
	queryToken := s.trimmedQueryToken()
	adminToken := s.trimmedAdminToken()

	isReadOnlyQueryGrant := len(requiredGrants) == 1 && requiredGrants[0] == model.DeviceGrantQuery
	if queryToken == "" && s.isQueryAuthNone() && isReadOnlyQueryGrant {
		if token, ok := parseBearerToken(authHeader); ok {
			if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
				return authOutcome{}
			}
			if s.deviceAuth != nil {
				if outcome := s.authorizeDeviceTokenGrants(ctx, token, requiredGrants...); outcome.status == 0 {
					return outcome
				}
			}
		}
		return authOutcome{}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	if queryToken != "" && constantTimeTokenMatch(token, []byte(queryToken)) {
		return authOutcome{}
	}
	if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
		return authOutcome{}
	}
	return s.authorizeDeviceTokenGrants(ctx, token, requiredGrants...)
}

func githubActorFromContext(ctx context.Context) string {
	if device := deviceFromContext(ctx); device != nil && strings.TrimSpace(device.ID) != "" {
		return device.ID
	}
	return model.GitHubActorServer
}

func normalizeGitHubLabels(raw []string) ([]string, error) {
	return normalizeGitHubLabelsField(raw, "default_labels")
}

func normalizeGitHubLabelsField(raw []string, fieldName string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	if len(raw) > maxProjectGitHubLabels {
		return nil, fmt.Errorf("%s exceeds maximum of %d items", fieldName, maxProjectGitHubLabels)
	}
	result := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return nil, fmt.Errorf("%s entries must not be empty", fieldName)
		}
		if len(trimmed) > maxGitHubLabelLength {
			return nil, fmt.Errorf("%s entry %q exceeds %d characters", fieldName, trimmed, maxGitHubLabelLength)
		}
		if strings.ContainsAny(trimmed, "\r\n\t\x00") {
			return nil, fmt.Errorf("%s entries must not contain control characters", fieldName)
		}
		lower := strings.ToLower(trimmed)
		if _, duplicate := seen[lower]; duplicate {
			continue
		}
		seen[lower] = struct{}{}
		result = append(result, trimmed)
	}
	return result, nil
}

func normalizeGitHubAssignees(raw []string) ([]string, error) {
	return normalizeGitHubAssigneesField(raw, "default_assignees")
}

func normalizeGitHubAssigneesField(raw []string, fieldName string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	if len(raw) > maxProjectGitHubAssignees {
		return nil, fmt.Errorf("%s exceeds maximum of %d items", fieldName, maxProjectGitHubAssignees)
	}
	result := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		validated, err := githubapp.ValidateGitHubLogin(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fieldName, err)
		}
		lower := strings.ToLower(validated)
		if _, duplicate := seen[lower]; duplicate {
			continue
		}
		seen[lower] = struct{}{}
		result = append(result, validated)
	}
	return result, nil
}

func (s *Server) verifyFilingRepoAccess(
	ctx context.Context,
	actorKey string,
	filingAuth model.GitHubFilingAuth,
	canonicalRepo string,
) (string, error) {
	client := s.activeGitHubClient()
	switch filingAuth.AuthKind {
	case model.GitHubFilingAuthUserOAuth:
		installationIDs := make([]int64, 0, 2)
		if filingAuth.InstallationID > 0 {
			installationIDs = append(installationIDs, filingAuth.InstallationID)
		}
		if app, appErr := s.resolveGitHubApp(ctx); appErr == nil && app != nil {
			if conn, found, connErr := s.lookupGitHubConnectionWithFallback(ctx, actorKey, app); connErr == nil && found && conn.InstallationID > 0 {
				if !slices.Contains(installationIDs, conn.InstallationID) {
					installationIDs = append(installationIDs, conn.InstallationID)
				}
			}
		}
		if len(installationIDs) == 0 {
			return "", ErrGitHubRepoNotAccessible
		}
		for _, installationID := range installationIDs {
			repos, err := client.ListUserInstallationRepositories(ctx, filingAuth.Token, installationID)
			if err != nil {
				var apiErr *githubapp.APIError
				if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
					return "", fmt.Errorf("%w: %v", ErrGitHubTokenExpired, err)
				}
				return "", err
			}
			for _, repo := range repos {
				if strings.EqualFold(repo.FullName, canonicalRepo) {
					return repo.FullName, nil
				}
			}
		}
		return "", ErrGitHubRepoNotAccessible
	case model.GitHubFilingAuthInstallation:
		if filingAuth.InstallationID <= 0 {
			return "", ErrGitHubRepoNotAccessible
		}
		repos, err := client.ListInstallationRepositories(ctx, filingAuth.Token, filingAuth.InstallationID)
		if err != nil {
			return "", err
		}
		for _, repo := range repos {
			if strings.EqualFold(repo.FullName, canonicalRepo) {
				return repo.FullName, nil
			}
		}
		return "", ErrGitHubRepoNotAccessible
	case model.GitHubFilingAuthPAT:
		repos, err := client.ListPATRepositories(ctx, filingAuth.Token)
		if err != nil {
			return "", err
		}
		for _, repo := range repos {
			if strings.EqualFold(repo.FullName, canonicalRepo) {
				return repo.FullName, nil
			}
		}
		return "", ErrGitHubRepoNotAccessible
	default:
		return "", ErrGitHubNotConnected
	}
}

func filterInstallationsForApp(installations []githubapp.Installation, app *resolvedGitHubApp) []githubapp.Installation {
	if app == nil {
		return nil
	}
	filtered := make([]githubapp.Installation, 0, len(installations))
	for _, inst := range installations {
		if inst.ID <= 0 {
			continue
		}
		if inst.AppID > 0 && inst.AppID != app.AppID {
			continue
		}
		if inst.AppID == 0 && inst.AppSlug != "" && !strings.EqualFold(inst.AppSlug, app.Slug) {
			continue
		}
		filtered = append(filtered, inst)
	}
	slices.SortFunc(filtered, func(a, b githubapp.Installation) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		default:
			return 0
		}
	})
	return filtered
}
