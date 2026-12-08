// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/config"
	"github.com/cafecito-games/observe/scout/publish"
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

			var tracker *delta.Tracker
			registry := app.registry
			if registry == nil {
				tracker = delta.New()
				registry, err = buildCollectorRegistry(cfg, tracker)
				if err != nil {
					return runtimeError(err)
				}
			}
			collectors, err := registry.Build(cfg.Metrics.Collectors)
			if err != nil {
				return runtimeError(err)
			}

			client, err := app.newClient(cfg.SDKConfig())
			if err != nil {
				return runtimeError(err)
			}

			var stderrMu sync.Mutex
			logErr := func(format string, args ...any) {
				stderrMu.Lock()
				defer stderrMu.Unlock()
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), format+"\n", args...)
			}

			adapter, err := publish.NewAdapter(client, publish.WithErrorHandler(func(publishErr error) {
				logErr("publish error: %v", publishErr)
			}))
			if err != nil {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				_ = client.Shutdown(shutdownCtx)
				cancel()
				return runtimeError(err)
			}

			var afterTick func()
			if tracker != nil {
				afterTick = func() {
					tracker.Tick()
				}
			}

			runner, err := collect.NewRunner(collect.RunnerConfig{
				Interval:   cfg.Metrics.Interval,
				Collectors: collectors,
				Sink:       adapter,
				OnError: func(collectorName string, collectErr error) {
					logErr("collector %s error: %v", collectorName, collectErr)
				},
				AfterTick: afterTick,
			})
			if err != nil {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				_ = client.Shutdown(shutdownCtx)
				cancel()
				return runtimeError(err)
			}

			runner.Run(cmd.Context())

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

func buildCollectorRegistry(cfg *config.Config, tracker *delta.Tracker) (*collect.Registry, error) {
	registry := collect.DefaultRegistry()

	diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker:       tracker,
		IgnoreFSTypes: cfg.Metrics.Disk.IgnoreFSTypes,
	})
	if err != nil {
		return nil, err
	}
	if err := registry.Register(diskCollector); err != nil {
		return nil, err
	}

	networkCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker:          tracker,
		IgnoreInterfaces: cfg.Metrics.Network.IgnoreInterfaces,
	})
	if err != nil {
		return nil, err
	}
	if err := registry.Register(networkCollector); err != nil {
		return nil, err
	}

	return registry, nil
}
