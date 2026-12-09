// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"strings"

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
	StartGitHubManifest(ctx context.Context, req client.GitHubManifestStartRequest) (client.GitHubManifestStartResponse, error)
	ConnectGitHub(ctx context.Context, req client.GitHubConnectRequest) (client.GitHubConnectResponse, error)
	GetGitHubStatus(ctx context.Context) (client.GitHubStatus, error)
	DisconnectGitHub(ctx context.Context) (client.GitHubDisconnectResponse, error)
	ListGitHubRepositories(ctx context.Context) ([]client.GitHubRepository, error)
	GetProjectGitHubLink(ctx context.Context, project string) (client.ProjectGitHubLink, error)
	PutProjectGitHubLink(ctx context.Context, project string, req client.ProjectGitHubLinkRequest) (client.ProjectGitHubLink, error)
	DeleteProjectGitHubLink(ctx context.Context, project string) (client.ProjectGitHubLinkDeleteResponse, error)
	GetIssueDiagnosticBundle(ctx context.Context, groupID string, options *client.DiagnosticBundleOptions) (*client.IssueDiagnosticBundle, error)
	Offline() bool
	ArchiveDay() string
	Close() error
}

type clientBackend struct {
	*client.Client
}

func (b *clientBackend) Offline() bool      { return false }
func (b *clientBackend) ArchiveDay() string { return "" }
func (b *clientBackend) Close() error       { return nil }

func (app *cliApp) openBackend(allowAdminTokenFallback bool) (cliBackend, error) {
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
	if adminToken != "" {
		opts = append(opts, client.WithAdminToken(adminToken))
	}
	queryToken := strings.TrimSpace(app.token)
	if allowAdminTokenFallback && adminToken != "" && (!app.tokenOverride || queryToken == "") {
		queryToken = adminToken
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}
	return &clientBackend{
		Client: client.New(targetURL, queryToken, opts...),
	}, nil
}
