// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
	"github.com/cafecito-games/observe/internal/tui"
	"github.com/cafecito-games/observe/pkg/client"
)

type cliBackend interface {
	tui.DataSource
	TestAlert(ctx context.Context, ruleID string) error
	ListAlertRuleSets(ctx context.Context) ([]model.AlertRuleSet, error)
	GetAlertRuleSet(ctx context.Context, name string) (model.AlertRuleSet, error)
	PutAlertRuleSet(ctx context.Context, name string, req model.AlertRuleSetSubmission) (model.AlertRuleSetDiff, error)
	DeleteAlertRuleSet(ctx context.Context, name string) error
	ListAlertNotifiers(ctx context.Context) ([]model.AlertNotifierInfo, error)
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

type archiveBackend struct {
	*storage.Store
	day string
}

func (b *archiveBackend) TailLogs(context.Context, model.LogQuery) (<-chan model.LogRecord, <-chan error) {
	return nil, nil
}

func (b *archiveBackend) TestAlert(context.Context, string) error {
	return errors.New("testing alerts is not supported in offline --db mode")
}

func (b *archiveBackend) ListAlertRuleSets(context.Context) ([]model.AlertRuleSet, error) {
	return nil, errors.New("listing alert rule sets is not supported in offline --db mode")
}

func (b *archiveBackend) GetAlertRuleSet(context.Context, string) (model.AlertRuleSet, error) {
	return model.AlertRuleSet{}, errors.New("inspecting alert rule sets is not supported in offline --db mode")
}

func (b *archiveBackend) PutAlertRuleSet(context.Context, string, model.AlertRuleSetSubmission) (model.AlertRuleSetDiff, error) {
	return model.AlertRuleSetDiff{}, errors.New("submitting alert rule sets is not supported in offline --db mode")
}

func (b *archiveBackend) DeleteAlertRuleSet(context.Context, string) error {
	return errors.New("deleting alert rule sets is not supported in offline --db mode")
}

func (b *archiveBackend) ListAlertNotifiers(context.Context) ([]model.AlertNotifierInfo, error) {
	return nil, errors.New("listing alert notifiers is not supported in offline --db mode")
}

func (b *archiveBackend) Offline() bool      { return true }
func (b *archiveBackend) ArchiveDay() string { return b.day }

func (app *cliApp) openBackend(allowAdminTokenFallback bool) (cliBackend, error) {
	if trimmedDB := strings.TrimSpace(app.dbPath); trimmedDB != "" {
		if app.logger != nil {
			app.logger.Debug("opening offline archive", "path", trimmedDB)
		}
		store, err := storage.OpenArchive(trimmedDB)
		if err != nil {
			return nil, runtimeError(fmt.Errorf("open offline archive %q: %w", trimmedDB, err))
		}
		return &archiveBackend{
			Store: store,
			day:   inferArchiveDayFromPath(trimmedDB),
		}, nil
	}
	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}

	targetURL := strings.TrimSpace(app.url)
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required when --db is not set", envObserveURL)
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

func inferArchiveDayFromPath(path string) string {
	base := filepath.Base(path)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".zst") {
		base = base[:len(base)-4]
		lower = lower[:len(lower)-4]
	}
	if strings.HasSuffix(lower, ".db") {
		base = base[:len(base)-3]
	}
	if _, err := time.Parse("2006-01-02", base); err == nil {
		return base
	}
	return ""
}
