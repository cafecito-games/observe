// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func (app *cliApp) newServeCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Observe Sentry ingest and query HTTP servers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}

			store, err := storage.Open(cfg.Storage, cfg.Projects)
			if err != nil {
				return runtimeError(fmt.Errorf("open storage: %w", err))
			}
			defer func() {
				if closeErr := store.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close storage failed", "error", closeErr)
				}
			}()

			opts := []server.Option{
				server.WithLogger(app.logger),
			}

			if cfg.Storage.Archive.Enabled {
				archiver, archErr := archive.NewS3Archiver(cfg.Storage.Archive)
				if archErr != nil {
					return runtimeError(fmt.Errorf("initialize s3 archiver: %w", archErr))
				}
				opts = append(opts, server.WithArchiver(archiver))
			}

			notifiers, err := alerts.NewNotifierRegistry(cfg.Alerts)
			if err != nil {
				return runtimeError(fmt.Errorf("initialize alert notifiers: %w", err))
			}
			evaluator := alerts.NewEvaluator(
				cfg.Alerts,
				store,
				store,
				notifiers,
				alerts.WithLogger(app.logger),
			)
			opts = append(opts, server.WithEvaluator(evaluator))

			srv, err := server.New(cfg, store, opts...)
			if err != nil {
				return runtimeError(fmt.Errorf("initialize server: %w", err))
			}

			sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			if app.logger != nil {
				app.logger.Info("starting observe server",
					"ingest_addr", cfg.Server.IngestAddr,
					"query_addr", cfg.Server.QueryAddr,
					"projects", len(cfg.Projects),
					"alert_rules", len(cfg.Alerts.Rules),
					"archive_enabled", cfg.Storage.Archive.Enabled,
				)
			}

			if err := srv.Run(sigCtx); err != nil {
				return runtimeError(fmt.Errorf("run server: %w", err))
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	return cmd
}
