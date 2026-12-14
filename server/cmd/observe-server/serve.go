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

			// Installed before any filesystem or database work so a signal can
			// interrupt startup itself, not only a running server.
			sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			phase := newStartupPhaseLogger(app.logger)

			phase.begin("load config", "path", configPath)
			cfg, err := config.Load(configPath)
			if err != nil {
				phase.fail(err)
				return runtimeError(fmt.Errorf("load config: %w", err))
			}
			phase.end("projects", len(cfg.Projects), "alert_rules", len(cfg.Alerts.Rules))

			phase.begin("open storage",
				"data_dir", cfg.Storage.DataDir,
				"retention_days", cfg.Storage.RetentionDays,
			)
			store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithLogger(app.logger))
			if err != nil {
				phase.fail(err)
				return runtimeError(fmt.Errorf("open storage: %w", err))
			}
			phase.end()
			defer func() {
				if closeErr := store.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close storage failed", "error", closeErr)
				}
			}()

			opts := []server.Option{
				server.WithLogger(app.logger),
			}

			if cfg.Storage.Archive.Enabled {
				phase.begin("initialize s3 archiver", "bucket", cfg.Storage.Archive.Bucket)
				archiver, archErr := archive.NewS3Archiver(cfg.Storage.Archive)
				if archErr != nil {
					phase.fail(archErr)
					return runtimeError(fmt.Errorf("initialize s3 archiver: %w", archErr))
				}
				phase.end()
				opts = append(opts, server.WithArchiver(archiver))
			}

			phase.begin("initialize alert notifiers")
			notifiers, err := alerts.NewNotifierRegistry(cfg.Alerts)
			if err != nil {
				phase.fail(err)
				return runtimeError(fmt.Errorf("initialize alert notifiers: %w", err))
			}
			evaluator := alerts.NewEvaluator(
				cfg.Alerts,
				store,
				store,
				notifiers,
				alerts.WithLogger(app.logger),
			)
			phase.end()
			opts = append(opts, server.WithEvaluator(evaluator))

			phase.begin("initialize server")
			srv, err := server.New(cfg, store, opts...)
			if err != nil {
				phase.fail(err)
				return runtimeError(fmt.Errorf("initialize server: %w", err))
			}
			phase.end()

			if err := sigCtx.Err(); err != nil {
				if app.logger != nil {
					app.logger.Info("shutdown signalled during startup, not binding listeners")
				}
				return nil
			}

			if app.logger != nil {
				app.logger.Info("starting observe server",
					"ingest_addr", cfg.Server.IngestAddr,
					"query_addr", cfg.Server.QueryAddr,
					"projects", len(cfg.Projects),
					"alert_rules", len(cfg.Alerts.Rules),
					"archive_enabled", cfg.Storage.Archive.Enabled,
					"startup_duration", phase.total().String(),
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
