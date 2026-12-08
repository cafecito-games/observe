// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/config"
)

type runResult struct {
	Status string `json:"status"`
}

func (app *cliApp) newRunCommand() *cobra.Command {
	var (
		configPath      string
		shutdownTimeout time.Duration
	)

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the observe-scout telemetry agent",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config path is required")
			}
			if shutdownTimeout <= 0 {
				return usageError("--shutdown-timeout must be greater than 0")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(err)
			}

			if err := cfg.CheckCheckpointDir(); err != nil {
				return runtimeError(err)
			}

			for _, w := range cfg.CheckLogGlobs() {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
			}

			client, err := app.newClient(cfg.SDKConfig())
			if err != nil {
				return runtimeError(err)
			}

			<-cmd.Context().Done()

			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()

			if err := client.Shutdown(shutdownCtx); err != nil {
				return runtimeError(fmt.Errorf("shutdown sdk client: %w", err))
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, runResult{Status: "stopped"})
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe-scout YAML configuration file")
	cmd.Flags().DurationVar(&shutdownTimeout, "shutdown-timeout", config.DefaultShutdownTimeout, "Maximum time to wait for graceful SDK shutdown")
	return cmd
}
