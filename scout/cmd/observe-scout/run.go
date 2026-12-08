// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/collect/promscrape"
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

			var stderrMu sync.Mutex
			logErr := func(format string, args ...any) {
				stderrMu.Lock()
				defer stderrMu.Unlock()
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), format+"\n", args...)
			}

			clients := make([]sdkClient, 0, 1+len(cfg.Metrics.Scrape))
			serviceAdapters := make(map[string]*publish.Adapter, 1+len(cfg.Metrics.Scrape))

			shutdownAll := func() error {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				var errs []error
				for _, client := range clients {
					if shutdownErr := client.Shutdown(shutdownCtx); shutdownErr != nil {
						errs = append(errs, shutdownErr)
					}
				}
				return errors.Join(errs...)
			}

			adapterForService := func(service string) (*publish.Adapter, error) {
				if existing, ok := serviceAdapters[service]; ok {
					return existing, nil
				}
				sdkCfg := cfg.SDKConfig()
				sdkCfg.Service = service
				client, clientErr := app.newClient(sdkCfg)
				if clientErr != nil {
					return nil, clientErr
				}
				clients = append(clients, client)
				adapter, adapterErr := publish.NewAdapter(client, publish.WithErrorHandler(func(publishErr error) {
					logErr("publish error: %v", publishErr)
				}))
				if adapterErr != nil {
					return nil, adapterErr
				}
				serviceAdapters[service] = adapter
				return adapter, nil
			}

			hostAdapter, err := adapterForService(cfg.Observe.Service)
			if err != nil {
				_ = shutdownAll()
				return runtimeError(err)
			}

			var afterTick func()
			if tracker != nil {
				afterTick = func() {
					tracker.Tick()
				}
			}

			runners := make([]*collect.Runner, 0, 1+len(cfg.Metrics.Scrape))
			if len(collectors) > 0 || len(cfg.Metrics.Scrape) == 0 {
				hostRunner, runnerErr := collect.NewRunner(collect.RunnerConfig{
					Interval:   cfg.Metrics.Interval,
					Collectors: collectors,
					Sink:       hostAdapter,
					OnError: func(collectorName string, collectErr error) {
						logErr("collector %s error: %v", collectorName, collectErr)
					},
					AfterTick: afterTick,
				})
				if runnerErr != nil {
					_ = shutdownAll()
					return runtimeError(runnerErr)
				}
				runners = append(runners, hostRunner)
			}

			scrapeTracker := delta.New()
			for _, target := range cfg.Metrics.Scrape {
				targetService := strings.TrimSpace(target.Service)
				if targetService == "" {
					targetService = cfg.Observe.Service
				}
				targetAdapter, adapterErr := adapterForService(targetService)
				if adapterErr != nil {
					_ = shutdownAll()
					return runtimeError(adapterErr)
				}

				targetTimeout := min(target.Interval, promscrape.DefaultTimeout)
				scrapeCollector, scrapeErr := promscrape.New(promscrape.Config{
					Name:       target.Name,
					URL:        target.URL,
					Allow:      target.Allow,
					KeepLabels: target.KeepLabels,
					Timeout:    targetTimeout,
					Tracker:    scrapeTracker,
				})
				if scrapeErr != nil {
					_ = shutdownAll()
					return runtimeError(scrapeErr)
				}

				scrapeRunner, runnerErr := collect.NewRunner(collect.RunnerConfig{
					Interval:         target.Interval,
					CollectorTimeout: target.Interval,
					Collectors:       []collect.Collector{scrapeCollector},
					Sink:             targetAdapter,
					OnError: func(collectorName string, collectErr error) {
						logErr("collector %s error: %v", collectorName, collectErr)
					},
				})
				if runnerErr != nil {
					_ = shutdownAll()
					return runtimeError(runnerErr)
				}
				runners = append(runners, scrapeRunner)
			}

			var wg sync.WaitGroup
			for _, runner := range runners {
				r := runner
				wg.Go(func() {
					r.Run(cmd.Context())
				})
			}
			wg.Wait()

			if err := shutdownAll(); err != nil {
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
