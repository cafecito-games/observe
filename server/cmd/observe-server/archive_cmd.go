// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func (app *cliApp) newArchiveCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "archive",
		Short: "Run partition maintenance/archival or download cold-archived daily partitions",
	}
	cmd.AddCommand(
		app.newArchiveRunCommand(),
		app.newArchiveDownloadCommand(),
	)
	return cmd
}

func (app *cliApp) newArchiveRunCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Seal past UTC partitions, upload to cold archive (if enabled), and prune expired local data",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}

			store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithLogger(app.logger), storage.WithoutProjectUsageWarmup())
			if err != nil {
				return runtimeError(fmt.Errorf("open storage: %w", err))
			}
			defer func() {
				if closeErr := store.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close storage failed", "error", closeErr)
				}
			}()

			var archiver archive.Archiver
			if cfg.Storage.Archive.Enabled {
				s3Archiver, archErr := archive.NewS3Archiver(cfg.Storage.Archive)
				if archErr != nil {
					return runtimeError(fmt.Errorf("initialize s3 archiver: %w", archErr))
				}
				archiver = s3Archiver
			}

			now := time.Now().UTC()
			if err := store.RunMaintenance(cmd.Context(), now, archiver); err != nil {
				return runtimeError(fmt.Errorf("run maintenance: %w", err))
			}

			stats, statsErr := store.Stats(cmd.Context())
			if statsErr != nil {
				return runtimeError(statsErr)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, map[string]any{
					"ok":              true,
					"archive_enabled": cfg.Storage.Archive.Enabled,
					"completed_at":    now.Format(time.RFC3339),
					"partitions":      stats.Partitions,
				})
			}

			_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Maintenance complete (archive_enabled=%t, local_partitions=%d)\n",
				cfg.Storage.Archive.Enabled, len(stats.Partitions))
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	return cmd
}

func (app *cliApp) newArchiveDownloadCommand() *cobra.Command {
	var (
		configPath string
		day        string
		outputPath string
	)

	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download a cold-archived daily partition from S3-compatible storage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}
			day = strings.TrimSpace(day)
			if _, err := time.Parse("2006-01-02", day); err != nil {
				return usageError("invalid --day %q: expected YYYY-MM-DD", day)
			}
			outputPath = strings.TrimSpace(outputPath)
			if outputPath == "" {
				return usageError("-o / --output is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}
			if !cfg.Storage.Archive.Enabled {
				return runtimeError(fmt.Errorf("storage.archive.enabled is false in %q", configPath))
			}

			archiver, err := archive.NewS3Archiver(cfg.Storage.Archive)
			if err != nil {
				return runtimeError(fmt.Errorf("initialize s3 archiver: %w", err))
			}

			if err := archiver.DownloadPartition(cmd.Context(), day, outputPath); err != nil {
				return runtimeError(err)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, map[string]any{
					"ok":          true,
					"day":         day,
					"output_path": outputPath,
				})
			}

			_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Downloaded partition %s to %s\n", day, outputPath)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	cmd.Flags().StringVar(&day, "day", "", "UTC partition date in YYYY-MM-DD format (required)")
	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "Destination file path (.db or .db.zst) (required)")
	return cmd
}
