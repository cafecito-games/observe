// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cafecito-games/observe/cli/internal/tui"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type cliBackend interface {
	tui.DataSource
	TestAlert(ctx context.Context, ruleID string) error
	ListAlertRuleSets(ctx context.Context) ([]client.AlertRuleSet, error)
	GetAlertRuleSet(ctx context.Context, name string) (client.AlertRuleSet, error)
	PutAlertRuleSet(ctx context.Context, name string, req client.AlertRuleSetSubmission) (client.AlertRuleSetDiff, error)
	DeleteAlertRuleSet(ctx context.Context, name string) error
	ListAlertNotifiers(ctx context.Context) ([]client.AlertNotifierInfo, error)
	ListDashboards(ctx context.Context) ([]client.DashboardSummary, error)
	GetDashboard(ctx context.Context, name string) (client.StoredDashboard, error)
	PutDashboard(ctx context.Context, name string, req client.DashboardSubmission) (client.DashboardPutResponse, error)
	DeleteDashboard(ctx context.Context, name string) (client.DashboardDeleteResponse, error)
	StartGitHubManifest(ctx context.Context, req client.GitHubManifestStartRequest) (client.GitHubManifestStartResponse, error)
	ConnectGitHub(ctx context.Context, req client.GitHubConnectRequest) (client.GitHubConnectResponse, error)
	GetGitHubStatus(ctx context.Context) (client.GitHubStatus, error)
	DisconnectGitHub(ctx context.Context) (client.GitHubDisconnectResponse, error)
	ListGitHubRepositories(ctx context.Context) ([]client.GitHubRepository, error)
	GetProjectGitHubLink(ctx context.Context, project string) (client.ProjectGitHubLink, error)
	PutProjectGitHubLink(ctx context.Context, project string, req client.ProjectGitHubLinkRequest) (client.ProjectGitHubLink, error)
	DeleteProjectGitHubLink(ctx context.Context, project string) (client.ProjectGitHubLinkDeleteResponse, error)
	GetIssueDiagnosticBundle(ctx context.Context, groupID string, options *client.DiagnosticBundleOptions) (*client.IssueDiagnosticBundle, error)
	ListDebugFiles(ctx context.Context, query client.DebugFileQuery) ([]client.DebugFile, error)
	UploadDebugFileSymcache(ctx context.Context, request client.UploadDebugFileSymcacheRequest, symcache io.Reader) (*client.UploadDebugFileSymcacheResult, error)
	PresignPutDebugFile(ctx context.Context, debugID string, expiresIn time.Duration) (*client.PresignedDebugFileURL, error)
	PresignGetDebugFile(ctx context.Context, debugID string, expiresIn time.Duration) (*client.PresignedDebugFileURL, error)
	ConfirmDebugFileArchive(ctx context.Context, debugID, objectKey string) (*client.DebugFile, error)
	ResymbolicateEvents(ctx context.Context, request client.ResymbolicateEventsRequest) (*client.ResymbolicateEventsResult, error)
	Offline() bool
	ArchiveDay() string
	Close() error
}

type clientBackend struct {
	*client.Client
	baseURL    string
	token      string
	httpClient *http.Client
}

func (b *clientBackend) QueryLogs(ctx context.Context, query client.LogQuery) (*client.LogPage, error) {
	page, err := doCLILogQuery(ctx, b.httpClient, b.baseURL, b.token, cliLogQuery{
		Project:     query.Project,
		From:        query.From,
		To:          query.To,
		Search:      query.Search,
		Levels:      query.Levels,
		Service:     query.Service,
		ServerID:    query.ServerID,
		Environment: query.Environment,
		Release:     query.Release,
		TraceID:     query.TraceID,
		Attributes:  query.Attributes,
		Limit:       query.Limit,
		Cursor:      query.Cursor,
	})
	if err != nil {
		return nil, err
	}
	return &client.LogPage{
		Logs:       page.Logs,
		NextCursor: page.NextCursor,
		HasMore:    page.HasMore,
	}, nil
}

func (b *clientBackend) Offline() bool      { return false }
func (b *clientBackend) ArchiveDay() string { return "" }
func (b *clientBackend) Close() error       { return nil }

func (app *cliApp) openBackend(allowAdminTokenFallback bool) (cliBackend, error) {
	return app.openBackendWithOptions(allowAdminTokenFallback, false, false)
}

func (app *cliApp) openAuthenticatedBackend() (cliBackend, error) {
	return app.openBackendWithOptions(false, true, false)
}

func (app *cliApp) openDifsUploadBackend() (cliBackend, error) {
	return app.openBackendWithOptions(false, false, true)
}

func (app *cliApp) openBackendWithOptions(allowAdminTokenFallback, requireAuth, requireDIFUploadAuth bool) (cliBackend, error) {
	if app.backendFactory != nil {
		return app.backendFactory(allowAdminTokenFallback)
	}
	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}

	targetURL := strings.TrimSpace(app.url)
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required", envObserveURL)
	}

	var opts []client.Option
	if app.httpClient != nil {
		opts = append(opts, client.WithHTTPClient(app.httpClient))
	}
	adminToken := strings.TrimSpace(app.adminToken)
	if adminToken != "" && !requireDIFUploadAuth {
		opts = append(opts, client.WithAdminToken(adminToken))
	}
	uploadToken := strings.TrimSpace(app.debugFileUploadToken)
	queryToken := strings.TrimSpace(app.token)
	if allowAdminTokenFallback && adminToken != "" && (!app.tokenOverride || queryToken == "") {
		queryToken = adminToken
	}
	if requireAuth && queryToken == "" {
		if strings.TrimSpace(os.Getenv(envObserveDIFUploadToken)) != "" {
			return nil, usageError(
				"%s is upload-only (`observe difs upload`) and cannot authenticate query, list, or rebuild commands: pass --token, set %s, or select a --profile",
				envObserveDIFUploadToken,
				envObserveToken,
			)
		}
		return nil, usageError("authentication token is required: pass --token, set %s, or run `observe configure`", envObserveToken)
	}
	if requireDIFUploadAuth && uploadToken == "" && adminToken == "" && queryToken == "" {
		return nil, usageError("debug-file upload token is required: pass --upload-token, set %s, or use --admin-token/--token as a compatibility credential", envObserveDIFUploadToken)
	}
	if requireDIFUploadAuth {
		switch {
		case uploadToken != "":
			queryToken = uploadToken
		case adminToken != "":
			queryToken = adminToken
		}
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}
	return &clientBackend{
		Client:     client.New(targetURL, queryToken, opts...),
		baseURL:    strings.TrimRight(targetURL, "/"),
		token:      queryToken,
		httpClient: app.httpClient,
	}, nil
}
