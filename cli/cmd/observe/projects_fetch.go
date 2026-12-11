// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

// cliProjectSummary mirrors model.ProjectSummary including the additive system
// flag so the CLI remains buildable with GOWORK=off before sdk/go cuts a new
// module tag containing client.ProjectSummary.System.
type cliProjectSummary struct {
	ID               string   `json:"id"`
	Slug             string   `json:"slug"`
	System           bool     `json:"system,omitempty"`
	StripIP          bool     `json:"strip_ip"`
	AllowedOrigins   []string `json:"allowed_origins,omitempty"`
	GitHubRepo       string   `json:"github_repo,omitempty"`
	GitHubConfigured bool     `json:"github_configured"`
}

func (app *cliApp) fetchProjects(ctx context.Context) ([]cliProjectSummary, error) {
	if app.backendFactory != nil {
		backend, err := app.backendFactory(false)
		if err != nil {
			return nil, err
		}
		defer func() { _ = backend.Close() }()

		rawProjects, err := backend.ListProjects(ctx)
		if err != nil {
			return nil, runtimeError(err)
		}
		projects := make([]cliProjectSummary, 0, len(rawProjects))
		for _, project := range rawProjects {
			projects = append(projects, cliProjectSummary{
				ID:               project.ID,
				Slug:             project.Slug,
				System:           project.ID == "0" && project.Slug == "observe",
				StripIP:          project.StripIP,
				AllowedOrigins:   project.AllowedOrigins,
				GitHubRepo:       project.GitHubRepo,
				GitHubConfigured: project.GitHubConfigured,
			})
		}
		return projects, nil
	}

	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}

	targetURL := strings.TrimRight(strings.TrimSpace(app.url), "/")
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required", envObserveURL)
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL+"/v1/projects", nil)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("build projects request: %w", err))
	}
	req.Header.Set("Accept", "application/json")
	if token := strings.TrimSpace(app.token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("request GET /v1/projects: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, client.DefaultMaxResponseBytes+1))
	if err != nil {
		return nil, runtimeError(fmt.Errorf("read GET /v1/projects response: %w", err))
	}
	if int64(len(body)) > client.DefaultMaxResponseBytes {
		return nil, runtimeError(fmt.Errorf("GET /v1/projects response exceeds %d bytes", client.DefaultMaxResponseBytes))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, runtimeError(decodeCLIAPIError(resp.StatusCode, body))
	}

	var payload struct {
		Projects []cliProjectSummary `json:"projects"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, runtimeError(fmt.Errorf("decode GET /v1/projects response: %w", err))
	}
	if payload.Projects == nil {
		payload.Projects = []cliProjectSummary{}
	}
	return payload.Projects, nil
}
