// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
)

type requestOriginResolver struct {
	request *http.Request
}

func (r *requestOriginResolver) Resolve(ctx huma.Context) []error {
	if unwrapper, ok := ctx.(httpRequestUnwrapper); ok {
		req, _ := unwrapper.Unwrap()
		r.request = req
	}
	return nil
}

type startGitHubManifestInput struct {
	requestOriginResolver
	Body *model.GitHubManifestStartRequest
}

type startGitHubManifestOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of manifest setup state responses (no-store)."`
	Body         model.GitHubManifestStartResponse
}

type connectGitHubInput struct {
	requestOriginResolver
	Body *model.GitHubConnectRequest
}

type connectGitHubOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of OAuth state responses (no-store)."`
	Body         model.GitHubConnectResponse
}

type githubStatusOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of integration status responses (no-store)."`
	Body         model.GitHubStatus
}

type disconnectGitHubOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of integration disconnect responses (no-store)."`
	Body         model.GitHubDisconnectResponse
}

type githubRepositoryListResponse struct {
	Repositories []model.GitHubRepository `json:"repositories" doc:"GitHub repositories accessible to the connected integration."`
}

type listGitHubRepositoriesOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of repository inventory responses (no-store)."`
	Body         githubRepositoryListResponse
}

type projectGitHubPathInput struct {
	Project string `path:"project" minLength:"1" doc:"Observe project ID or slug."`
}

type projectGitHubLinkOutput struct {
	Body model.ProjectGitHubLink
}

type putProjectGitHubLinkInput struct {
	Project string `path:"project" minLength:"1" doc:"Observe project ID or slug."`
	Body    model.ProjectGitHubLinkRequest
	RawBody []byte
}

func (i *putProjectGitHubLinkInput) Resolve(ctx huma.Context) []error {
	var payload model.ProjectGitHubLinkRequest
	return resolveStrictJSONObjectBody(ctx, i.RawBody, &payload)
}

type deleteProjectGitHubLinkOutput struct {
	Body model.ProjectGitHubLinkDeleteResponse
}

func (s *Server) registerGitHubHumaOperations(api huma.API) {
	githubReadAuth := huma.Middlewares{s.humaGitHubAuth(api, model.DeviceGrantQuery)}
	githubWriteAuth := huma.Middlewares{s.humaGitHubAuth(api, model.DeviceGrantGitHub)}

	huma.Register(api, huma.Operation{
		OperationID:      "startGitHubManifest",
		Method:           http.MethodPost,
		Path:             "/v1/integrations/github/manifest/start",
		Summary:          "Start GitHub App Manifest setup",
		Description:      "Mints a single-use manifest setup state and returns the Observe setup URL that posts a minimal-permission private GitHub App manifest to GitHub.",
		Tags:             []string{"GitHub"},
		DefaultStatus:    http.StatusCreated,
		MaxBodyBytes:     maxQueryPatchBodyBytes,
		SkipValidateBody: true,
		Middlewares: huma.Middlewares{
			s.humaAdminAuth(api),
			s.humaOptionalStrictJSONBody(api, func() any { return &model.GitHubManifestStartRequest{} }),
		},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusNotImplemented,
		},
	}, s.humaStartGitHubManifest)

	huma.Register(api, huma.Operation{
		OperationID:      "connectGitHub",
		Method:           http.MethodPost,
		Path:             "/v1/integrations/github/connect",
		Summary:          "Start GitHub OAuth and installation linking",
		Description:      "Mints a single-use CSRF state token (with server-side PKCE for authorize mode) and returns the GitHub installation or OAuth authorization URL.",
		Tags:             []string{"GitHub"},
		DefaultStatus:    http.StatusCreated,
		MaxBodyBytes:     maxQueryPatchBodyBytes,
		SkipValidateBody: true,
		Middlewares: huma.Middlewares{
			s.humaGitHubAuth(api, model.DeviceGrantGitHub),
			s.humaOptionalStrictJSONBody(api, func() any { return &model.GitHubConnectRequest{} }),
		},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
		},
	}, s.humaConnectGitHub)

	huma.Register(api, huma.Operation{
		OperationID: "getGitHubStatus",
		Method:      http.MethodGet,
		Path:        "/v1/integrations/github/status",
		Summary:     "Get GitHub integration status",
		Description: "Reports whether a GitHub App or headless PAT is configured and whether the caller or server has an active GitHub connection without exposing any secrets.",
		Tags:        []string{"GitHub"},
		Middlewares: githubReadAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
		},
	}, s.humaGetGitHubStatus)

	huma.Register(api, huma.Operation{
		OperationID: "disconnectGitHub",
		Method:      http.MethodDelete,
		Path:        "/v1/integrations/github/connection",
		Summary:     "Disconnect GitHub account",
		Description: "Idempotently removes the stored GitHub OAuth connection for the authenticated caller or server.",
		Tags:        []string{"GitHub"},
		Middlewares: githubWriteAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
		},
	}, s.humaDisconnectGitHub)

	huma.Register(api, huma.Operation{
		OperationID: "listGitHubRepositories",
		Method:      http.MethodGet,
		Path:        "/v1/integrations/github/repositories",
		Summary:     "List accessible GitHub repositories",
		Description: "Lists GitHub repositories accessible to the connected GitHub App installation (or headless PAT fallback).",
		Tags:        []string{"GitHub"},
		Middlewares: githubReadAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusBadGateway,
		},
	}, s.humaListGitHubRepositories)

	huma.Register(api, huma.Operation{
		OperationID:        "getProjectGitHubLink",
		Method:             http.MethodGet,
		Path:               "/v1/projects/{project}/github",
		Summary:            "Get project GitHub repository link",
		Description:        "Returns the dynamically mapped GitHub repository, installation ID, default labels, and default assignees for an Observe project.",
		Tags:               []string{"GitHub"},
		SkipValidateParams: true,
		Middlewares:        githubReadAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
		},
	}, s.humaGetProjectGitHubLink)

	huma.Register(api, huma.Operation{
		OperationID:        "putProjectGitHubLink",
		Method:             http.MethodPut,
		Path:               "/v1/projects/{project}/github",
		Summary:            "Set project GitHub repository link",
		Description:        "Binds an Observe project to a GitHub owner/name repository with optional installation ID, default labels, and default assignees in meta.db.",
		Tags:               []string{"GitHub"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        githubWriteAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusUnprocessableEntity,
			http.StatusBadGateway,
		},
	}, s.humaPutProjectGitHubLink)

	huma.Register(api, huma.Operation{
		OperationID:        "deleteProjectGitHubLink",
		Method:             http.MethodDelete,
		Path:               "/v1/projects/{project}/github",
		Summary:            "Remove project GitHub repository link",
		Description:        "Removes the stored GitHub repository link for an Observe project from meta.db.",
		Tags:               []string{"GitHub"},
		SkipValidateParams: true,
		Middlewares:        githubWriteAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
		},
	}, s.humaDeleteProjectGitHubLink)
}

func (s *Server) humaStartGitHubManifest(ctx context.Context, input *startGitHubManifestInput) (*startGitHubManifestOutput, error) {
	if s == nil || s.store == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	if s.cfg.GitHub.HasStaticApp() {
		return nil, huma.Error409Conflict("github app is statically configured in observe.yaml")
	}

	var rawAppName, rawOrganization, rawReturnURI string
	if input != nil && input.Body != nil {
		rawAppName = input.Body.AppName
		rawOrganization = input.Body.Organization
		rawReturnURI = input.Body.ReturnURI
	}

	appName, err := githubapp.ValidateAppName(rawAppName)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	organization := ""
	if strings.TrimSpace(rawOrganization) != "" {
		validatedOrg, orgErr := githubapp.ValidateGitHubLogin(rawOrganization)
		if orgErr != nil {
			return nil, huma.Error400BadRequest(fmt.Sprintf("invalid organization: %v", orgErr))
		}
		organization = validatedOrg
	}
	returnURI, err := githubapp.ValidateReturnURI(rawReturnURI)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	baseURL := s.resolveRequestBaseURL(input.request)
	if baseURL == "" {
		return nil, huma.Error400BadRequest("unable to determine server base URL; configure server.advertise_url")
	}

	issued, err := s.store.CreateGitHubOAuthState(ctx, model.GitHubOAuthStateCreate{
		Kind:         model.GitHubStateKindManifest,
		ActorKey:     model.GitHubActorAdmin,
		ReturnURI:    returnURI,
		AppName:      appName,
		Organization: organization,
		TTL:          defaultGitHubStateTTL,
	})
	if err != nil {
		if s.logger != nil {
			s.logger.Error("create github manifest state failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to start github app manifest setup")
	}

	setupURL := baseURL + githubapp.ManifestFormPath + "?state=" + url.QueryEscape(issued.State)
	return &startGitHubManifestOutput{
		CacheControl: "no-store",
		Body: model.GitHubManifestStartResponse{
			SetupURL:  setupURL,
			State:     issued.State,
			ExpiresAt: issued.ExpiresAt,
		},
	}, nil
}

func (s *Server) humaConnectGitHub(ctx context.Context, input *connectGitHubInput) (*connectGitHubOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	app, err := s.resolveGitHubApp(ctx)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("resolve github app failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load github app configuration")
	}
	if app == nil {
		return nil, huma.Error409Conflict("github app is not configured; complete manifest setup first")
	}

	var rawReturnURI, rawMode string
	if input != nil && input.Body != nil {
		rawReturnURI = input.Body.ReturnURI
		rawMode = input.Body.Mode
	}

	returnURI, err := githubapp.ValidateReturnURI(rawReturnURI)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	mode := strings.ToLower(strings.TrimSpace(rawMode))
	if mode == "" {
		mode = model.GitHubConnectModeInstall
	}
	if mode != model.GitHubConnectModeInstall && mode != model.GitHubConnectModeAuthorize {
		return nil, huma.Error400BadRequest("mode must be install or authorize")
	}

	var codeVerifier, codeChallenge string
	if mode == model.GitHubConnectModeAuthorize {
		codeVerifier, codeChallenge, err = githubapp.GeneratePKCE()
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to initialize oauth pkce state")
		}
	}

	actorKey := githubActorFromContext(ctx)
	lock := s.actorRefreshMutex(actorKey)
	lock.Lock()
	s.githubAppReplaceMu.Lock()
	currentApp, currentAppErr := s.resolveGitHubAppLocked(ctx)
	if currentAppErr != nil {
		s.githubAppReplaceMu.Unlock()
		lock.Unlock()
		if s.logger != nil {
			s.logger.Error("resolve github app for connect failed", "error", currentAppErr)
		}
		return nil, huma.Error500InternalServerError("failed to load github app configuration")
	}
	if currentApp == nil || currentApp.AppID != app.AppID || currentApp.ClientID != app.ClientID {
		s.githubAppReplaceMu.Unlock()
		lock.Unlock()
		return nil, huma.Error409Conflict("github app configuration changed; retry connecting")
	}
	issued, err := s.store.CreateGitHubOAuthState(ctx, model.GitHubOAuthStateCreate{
		Kind:         model.GitHubStateKindOAuth,
		ActorKey:     actorKey,
		AppID:        currentApp.AppID,
		ClientID:     currentApp.ClientID,
		ReturnURI:    returnURI,
		CodeVerifier: codeVerifier,
		Mode:         mode,
		TTL:          defaultGitHubStateTTL,
	})
	s.githubAppReplaceMu.Unlock()
	lock.Unlock()
	if err != nil {
		if s.logger != nil {
			s.logger.Error("create github oauth state failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to initialize github oauth state")
	}

	ghClient := s.activeGitHubClient()
	var authorizeURL string
	if mode == model.GitHubConnectModeAuthorize {
		redirectURI := ""
		if baseURL := s.resolveRequestBaseURL(input.request); baseURL != "" {
			redirectURI = baseURL + githubapp.OAuthCallbackPath
		}
		authorizeURL = ghClient.AuthorizeURL(app.ClientID, redirectURI, issued.State, codeChallenge)
	} else {
		authorizeURL = ghClient.InstallURL(app.Slug, issued.State)
	}

	return &connectGitHubOutput{
		CacheControl: "no-store",
		Body: model.GitHubConnectResponse{
			AuthorizeURL: authorizeURL,
			State:        issued.State,
			Mode:         mode,
			ExpiresAt:    issued.ExpiresAt,
		},
	}, nil
}

func (s *Server) humaGetGitHubStatus(ctx context.Context, _ *struct{}) (*githubStatusOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	app, err := s.resolveGitHubApp(ctx)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("resolve github app for status failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load github app configuration")
	}

	actorKey := githubActorFromContext(ctx)
	conn, hasConn, err := s.lookupGitHubConnectionWithFallback(ctx, actorKey, app)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("lookup github connection failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load github connection")
	}

	status := model.GitHubStatus{
		Mode: model.GitHubAuthModeNone,
	}
	if app != nil {
		status.Mode = model.GitHubAuthModeApp
		status.AppConfigured = true
		status.AppID = app.AppID
		status.AppSlug = app.Slug
		status.AppName = app.Name
		status.AppHTMLURL = app.HTMLURL
		if hasConn {
			updatedAt := conn.UpdatedAt
			status.Connected = true
			status.UserLogin = conn.UserLogin
			status.InstallationID = conn.InstallationID
			status.AccountLogin = conn.AccountLogin
			status.AccountType = conn.AccountType
			status.UpdatedAt = &updatedAt
		} else if s.trimmedGitHubPAT() != "" {
			status.Connected = true
		}
	} else if s.trimmedGitHubPAT() != "" {
		status.Mode = model.GitHubAuthModePAT
		status.Connected = true
	}

	return &githubStatusOutput{
		CacheControl: "no-store",
		Body:         status,
	}, nil
}

func (s *Server) humaDisconnectGitHub(ctx context.Context, _ *struct{}) (*disconnectGitHubOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	actorKey := githubActorFromContext(ctx)
	lock := s.actorRefreshMutex(actorKey)
	lock.Lock()
	_, err := s.store.DeleteGitHubConnection(ctx, actorKey)
	lock.Unlock()
	if err != nil {
		if s.logger != nil {
			s.logger.Error("delete github connection failed", "actor_key", actorKey, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to disconnect github account")
	}

	return &disconnectGitHubOutput{
		CacheControl: "no-store",
		Body: model.GitHubDisconnectResponse{
			Disconnected: true,
		},
	}, nil
}

func (s *Server) humaListGitHubRepositories(ctx context.Context, _ *struct{}) (*listGitHubRepositoriesOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	actorKey := githubActorFromContext(ctx)
	repos, err := s.listAccessibleRepositoriesForActor(ctx, actorKey)
	if err != nil {
		switch {
		case errors.Is(err, ErrGitHubNotConnected):
			return nil, huma.Error409Conflict("github is not connected; connect a github account first")
		case errors.Is(err, ErrGitHubTokenExpired):
			return nil, huma.Error409Conflict("github connection expired; reconnect your github account")
		default:
			if s.logger != nil {
				s.logger.Error("list github repositories failed", "error", err)
			}
			return nil, huma.Error502BadGateway("failed to list accessible github repositories")
		}
	}
	if repos == nil {
		repos = []model.GitHubRepository{}
	}

	return &listGitHubRepositoriesOutput{
		CacheControl: "no-store",
		Body: githubRepositoryListResponse{
			Repositories: repos,
		},
	}, nil
}

func (s *Server) humaGetProjectGitHubLink(ctx context.Context, input *projectGitHubPathInput) (*projectGitHubLinkOutput, error) {
	if s == nil || s.store == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	projectRef := strings.TrimSpace(input.Project)
	if projectRef == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	project, found := s.cfg.FindProject(projectRef)
	if !found {
		return nil, huma.Error404NotFound("project not found")
	}

	link, linked, err := s.store.GetProjectGitHubLink(ctx, project.ID)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("get project github link failed", "project_id", project.ID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load project github link")
	}
	if !linked {
		return nil, huma.Error404NotFound("project has no github repository link")
	}
	return &projectGitHubLinkOutput{Body: link}, nil
}

func (s *Server) humaPutProjectGitHubLink(ctx context.Context, input *putProjectGitHubLinkInput) (*projectGitHubLinkOutput, error) {
	if s == nil || s.store == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	projectRef := strings.TrimSpace(input.Project)
	if projectRef == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	project, found := s.cfg.FindProject(projectRef)
	if !found {
		return nil, huma.Error404NotFound("project not found")
	}

	var payload model.ProjectGitHubLinkRequest
	if err := decodeStrictJSONObject(input.RawBody, &payload); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	_, _, canonicalRepo, err := githubapp.ValidateRepoFullName(payload.Repo)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if payload.InstallationID < 0 {
		return nil, huma.Error400BadRequest("installation_id must not be negative")
	}

	labels, err := normalizeGitHubLabels(payload.DefaultLabels)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	assignees, err := normalizeGitHubAssignees(payload.DefaultAssignees)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	installationID := payload.InstallationID
	actorKey := githubActorFromContext(ctx)
	isDeviceCaller := deviceFromContext(ctx) != nil

	// Verify repository access and installation ownership against active OAuth authority.
	// Never persist an unverified installation_id or silently ignore expired/revoked OAuth tokens.
	app, appErr := s.resolveGitHubApp(ctx)
	if appErr != nil {
		if s.logger != nil {
			s.logger.Error("resolve github app for project link failed", "error", appErr)
		}
		return nil, huma.Error500InternalServerError("failed to load github app configuration")
	}

	var (
		verifiedAppID int64
		hasConn       bool
	)
	if app != nil {
		candidateActors := []string{actorKey}
		if actorKey != model.GitHubActorServer {
			candidateActors = append(candidateActors, model.GitHubActorServer)
		}
		var activeConn model.GitHubConnection
		for _, candidate := range candidateActors {
			conn, ok, connErr := s.ensureFreshGitHubConnection(ctx, candidate, app)
			if !ok {
				if connErr != nil {
					return nil, huma.Error500InternalServerError("failed to load github connection")
				}
				continue
			}
			if connErr != nil {
				return nil, huma.Error409Conflict("github connection expired; reconnect your github account")
			}
			if conn.InstallationID > 0 {
				activeConn = conn
				hasConn = true
				break
			}
		}

		if hasConn {
			targetInstallationID := activeConn.InstallationID
			if installationID > 0 && installationID != activeConn.InstallationID {
				installations, instErr := s.activeGitHubClient().ListUserInstallations(ctx, activeConn.AccessToken)
				if instErr != nil {
					var apiErr *githubapp.APIError
					if errors.As(instErr, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
						return nil, huma.Error409Conflict("github connection expired; reconnect your github account")
					}
					if s.logger != nil {
						s.logger.Error("verify user installations for project link failed", "error", instErr)
					}
					return nil, huma.Error502BadGateway("failed to verify github installation access")
				}
				verified := filterInstallationsForApp(installations, app)
				allowed := false
				for _, inst := range verified {
					if inst.ID == installationID {
						allowed = true
						break
					}
				}
				if !allowed {
					return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("installation %d is not accessible to the connected github account", installationID))
				}
				targetInstallationID = installationID
			}

			repos, repoErr := s.activeGitHubClient().ListUserInstallationRepositories(ctx, activeConn.AccessToken, targetInstallationID)
			if repoErr != nil {
				var apiErr *githubapp.APIError
				if errors.As(repoErr, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
					return nil, huma.Error409Conflict("github connection expired; reconnect your github account")
				}
				if s.logger != nil {
					s.logger.Error("verify repository access for project link failed", "error", repoErr)
				}
				return nil, huma.Error502BadGateway("failed to verify github repository access")
			}
			matched := false
			for _, repo := range repos {
				if strings.EqualFold(repo.FullName, canonicalRepo) {
					canonicalRepo = repo.FullName
					installationID = targetInstallationID
					verifiedAppID = app.AppID
					matched = true
					break
				}
			}
			if !matched {
				return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("repository %q is not accessible to github installation %d", canonicalRepo, targetInstallationID))
			}
		} else if isDeviceCaller {
			return nil, huma.Error409Conflict("connect a github account before linking a project repository")
		}
	}

	if !hasConn && installationID > 0 {
		return nil, huma.Error422UnprocessableEntity("installation_id cannot be set without an active verified github connection")
	}

	s.githubAppReplaceMu.Lock()
	if verifiedAppID > 0 {
		currentApp, currentAppErr := s.resolveGitHubAppLocked(ctx)
		if currentAppErr != nil {
			s.githubAppReplaceMu.Unlock()
			if s.logger != nil {
				s.logger.Error("re-verify github app for project link failed", "error", currentAppErr)
			}
			return nil, huma.Error500InternalServerError("failed to load github app configuration")
		}
		if currentApp == nil || app == nil || currentApp.AppID != app.AppID || currentApp.ClientID != app.ClientID {
			s.githubAppReplaceMu.Unlock()
			return nil, huma.Error409Conflict("github app configuration changed during repository verification; retry linking")
		}
	}

	saved, err := s.store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:        project.ID,
		Repo:             canonicalRepo,
		AppID:            verifiedAppID,
		InstallationID:   installationID,
		DefaultLabels:    labels,
		DefaultAssignees: assignees,
	})
	s.githubAppReplaceMu.Unlock()
	if err != nil {
		if s.logger != nil {
			s.logger.Error("put project github link failed", "project_id", project.ID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to save project github link")
	}

	return &projectGitHubLinkOutput{Body: saved}, nil
}

func (s *Server) humaDeleteProjectGitHubLink(ctx context.Context, input *projectGitHubPathInput) (*deleteProjectGitHubLinkOutput, error) {
	if s == nil || s.store == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}
	projectRef := strings.TrimSpace(input.Project)
	if projectRef == "" {
		return nil, huma.Error400BadRequest("project is required")
	}
	project, found := s.cfg.FindProject(projectRef)
	if !found {
		return nil, huma.Error404NotFound("project not found")
	}

	deleted, err := s.store.DeleteProjectGitHubLink(ctx, project.ID)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("delete project github link failed", "project_id", project.ID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to remove project github link")
	}
	if !deleted {
		return nil, huma.Error404NotFound("project has no github repository link")
	}

	return &deleteProjectGitHubLinkOutput{
		Body: model.ProjectGitHubLinkDeleteResponse{
			ProjectID: project.ID,
			Unlinked:  true,
		},
	}, nil
}
