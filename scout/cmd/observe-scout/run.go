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

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/collect/promscrape"
	"github.com/cafecito-games/observe/scout/config"
	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail"
	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

type runResult struct {
	Status string                       `json:"status"`
	Health *collect.ScoutHealthSnapshot `json:"health,omitempty"`
}

// managedClient wraps a per-service sdkClient so metrics and logs can share
// one SDK queue and LogPublisher can replace a client instance after a
// permanent delivery failure without leaking worker goroutines.
type managedClient struct {
	mu      sync.RWMutex
	client  sdkClient
	retired []sdkClient
	factory func() (sdkClient, error)
}

func newManagedClient(factory func() (sdkClient, error)) (*managedClient, error) {
	client, err := factory()
	if err != nil {
		return nil, err
	}
	return &managedClient{
		client:  client,
		factory: factory,
	}, nil
}

func (m *managedClient) current() sdkClient {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.client
}

func (m *managedClient) RecordGauge(ctx context.Context, name string, value float64, unit string, attributes observe.Attributes) error {
	return m.current().RecordGauge(ctx, name, value, unit, attributes)
}

func (m *managedClient) RecordCounter(ctx context.Context, name string, value int64, attributes observe.Attributes) error {
	return m.current().RecordCounter(ctx, name, value, attributes)
}

func (m *managedClient) Log(ctx context.Context, record observe.LogRecord) error {
	return m.current().Log(ctx, record)
}

func (m *managedClient) Flush(ctx context.Context) error {
	return m.current().Flush(ctx)
}

func (m *managedClient) Stats() observe.Stats {
	return m.current().Stats()
}

func sdkQueueDepth(stats observe.Stats) uint64 {
	if stats.Enqueued <= stats.Sent {
		return 0
	}
	remaining := stats.Enqueued - stats.Sent
	if remaining <= stats.Failed {
		return 0
	}
	return remaining - stats.Failed
}

func (m *managedClient) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	active := m.client
	retired := append([]sdkClient(nil), m.retired...)
	m.retired = nil
	m.mu.Unlock()

	var errs []error
	if active != nil {
		if err := active.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	var stillPending []sdkClient
	for _, old := range retired {
		if err := old.Shutdown(ctx); err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				stillPending = append(stillPending, old)
			}
		}
	}
	if len(stillPending) > 0 {
		m.mu.Lock()
		m.retired = append(m.retired, stillPending...)
		m.mu.Unlock()
	}
	return errors.Join(errs...)
}

func (m *managedClient) Reset(ctx context.Context) (publish.LogClient, error) {
	replacement, err := m.factory()
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	previous := m.client
	m.client = replacement
	m.mu.Unlock()

	if previous != nil {
		if err := previous.Shutdown(ctx); err != nil && ctx.Err() != nil {
			// Shutdown was interrupted by ctx cancellation before the worker
			// could stop; retain previous so managedClient.Shutdown retries it.
			m.mu.Lock()
			m.retired = append(m.retired, previous)
			m.mu.Unlock()
		}
	}

	return m, nil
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

			clients := make([]*managedClient, 0, 1+len(cfg.Metrics.Scrape)+len(cfg.Logs.Sources))
			serviceClients := make(map[string]*managedClient, 1+len(cfg.Metrics.Scrape)+len(cfg.Logs.Sources))
			serviceAdapters := make(map[string]*publish.Adapter, 1+len(cfg.Metrics.Scrape))
			logPublishers := make(map[string]*publish.LogPublisher, len(cfg.Logs.Sources))

			shutdownClients := func(shutdownCtx context.Context) error {
				var errs []error
				for _, client := range clients {
					if shutdownErr := client.Shutdown(shutdownCtx); shutdownErr != nil {
						errs = append(errs, shutdownErr)
					}
				}
				return errors.Join(errs...)
			}

			shutdownStartup := func() {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				_ = shutdownClients(shutdownCtx)
			}

			clientForService := func(service string) (*managedClient, error) {
				if existing, ok := serviceClients[service]; ok {
					return existing, nil
				}
				sdkCfg := cfg.SDKConfig()
				sdkCfg.Service = service
				client, clientErr := newManagedClient(func() (sdkClient, error) {
					return app.newClient(sdkCfg)
				})
				if clientErr != nil {
					return nil, clientErr
				}
				clients = append(clients, client)
				serviceClients[service] = client
				return client, nil
			}

			adapterForService := func(service string) (*publish.Adapter, error) {
				if existing, ok := serviceAdapters[service]; ok {
					return existing, nil
				}
				client, clientErr := clientForService(service)
				if clientErr != nil {
					return nil, clientErr
				}
				adapter, adapterErr := publish.NewAdapter(client, publish.WithErrorHandler(func(publishErr error) {
					logErr("publish error: %v", publishErr)
				}))
				if adapterErr != nil {
					return nil, adapterErr
				}
				serviceAdapters[service] = adapter
				return adapter, nil
			}

			startTime := time.Now()

			hostAdapter, err := adapterForService(cfg.Observe.Service)
			if err != nil {
				shutdownStartup()
				return runtimeError(err)
			}

			var afterTick func()
			trackers := make([]*delta.Tracker, 0, 1+len(cfg.Metrics.Scrape))
			if tracker != nil {
				trackers = append(trackers, tracker)
				afterTick = func() {
					tracker.Tick()
				}
			}

			runners := make([]*collect.Runner, 0, 1+len(cfg.Metrics.Scrape))
			scrapeCollectors := make([]*promscrape.Collector, 0, len(cfg.Metrics.Scrape))

			for _, target := range cfg.Metrics.Scrape {
				targetService := strings.TrimSpace(target.Service)
				if targetService == "" {
					targetService = cfg.Observe.Service
				}
				targetAdapter, adapterErr := adapterForService(targetService)
				if adapterErr != nil {
					shutdownStartup()
					return runtimeError(adapterErr)
				}

				targetTimeout := min(target.Interval, promscrape.DefaultTimeout)
				scrapeCollector, scrapeErr := promscrape.New(promscrape.Config{
					Name:       target.Name,
					URL:        target.URL,
					Allow:      target.Allow,
					KeepLabels: target.KeepLabels,
					Timeout:    targetTimeout,
				})
				if scrapeErr != nil {
					shutdownStartup()
					return runtimeError(scrapeErr)
				}
				scrapeCollectors = append(scrapeCollectors, scrapeCollector)
				trackers = append(trackers, scrapeCollector.Tracker())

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
					shutdownStartup()
					return runtimeError(runnerErr)
				}
				runners = append(runners, scrapeRunner)
			}

			var logWatcher *tail.Watcher
			if len(cfg.Logs.Sources) > 0 {
				checkpointStore, storeErr := checkpoint.Open(
					cfg.Logs.CheckpointPath,
					cfg.Logs.FingerprintBytes,
					checkpoint.WithWarnFunc(func(message string) {
						logErr("warning: checkpoint: %s", message)
					}),
				)
				if storeErr != nil {
					shutdownStartup()
					return runtimeError(storeErr)
				}

				tailSources := make([]tail.SourceConfig, 0, len(cfg.Logs.Sources))
				for _, src := range cfg.Logs.Sources {
					sourceService := strings.TrimSpace(src.Service)
					if sourceService == "" {
						sourceService = cfg.Observe.Service
					}
					if _, exists := logPublishers[sourceService]; !exists {
						client, clientErr := clientForService(sourceService)
						if clientErr != nil {
							shutdownStartup()
							return runtimeError(clientErr)
						}
						publisher, pubErr := publish.NewLogPublisher(publish.LogPublisherConfig{
							Client:           client,
							Store:            checkpointStore,
							BatchSize:        cfg.Logs.BatchSize,
							FlushInterval:    cfg.Logs.FlushInterval,
							BackoffInitial:   cfg.Logs.BackoffInitial,
							BackoffMax:       cfg.Logs.BackoffMax,
							FingerprintBytes: cfg.Logs.FingerprintBytes,
							WarnFunc: func(message string) {
								logErr("warning: log delivery: %s", message)
							},
							ResetClient: client.Reset,
						})
						if pubErr != nil {
							shutdownStartup()
							return runtimeError(pubErr)
						}
						logPublishers[sourceService] = publisher
					}

					tailSources = append(tailSources, tail.SourceConfig{
						Name:                  src.Name,
						Paths:                 src.Paths,
						Service:               sourceService,
						Format:                src.Format,
						DefaultSeverity:       src.DefaultSeverity,
						MultilineStartPattern: src.MultilineStartPattern,
					})
				}

				logHandler := func(ctx context.Context, record tail.Record) error {
					targetService := strings.TrimSpace(record.Service)
					if targetService == "" {
						targetService = cfg.Observe.Service
					}
					publisher, ok := logPublishers[targetService]
					if !ok {
						return fmt.Errorf("no log publisher configured for service %q", targetService)
					}
					return publisher.Handle(ctx, record)
				}

				var watcherErr error
				logWatcher, watcherErr = tail.NewWatcher(tail.WatcherConfig{
					Sources:          tailSources,
					Store:            checkpointStore,
					FingerprintBytes: cfg.Logs.FingerprintBytes,
					WarnFunc: func(message string) {
						logErr("warning: tail: %s", message)
					},
				}, logHandler)
				if watcherErr != nil {
					shutdownStartup()
					return runtimeError(watcherErr)
				}
			}

			var hostRunner *collect.Runner
			selfCollector := collect.NewScoutCollector(collect.ScoutConfig{
				StartTime: startTime,
				SourcesMatched: func() map[string]int {
					if logWatcher == nil {
						return nil
					}
					return logWatcher.Stats().SourcesMatched
				},
				UnreadableFiles: func() map[string]int {
					if logWatcher == nil {
						return nil
					}
					return logWatcher.Stats().UnreadableFilesBySource
				},
				CollectorErrors: func() map[string]int64 {
					if hostRunner == nil {
						return nil
					}
					return hostRunner.AllCollectorErrors()
				},
				CounterResets: func() uint64 {
					var total uint64
					for _, t := range trackers {
						total += t.Resets()
					}
					return total
				},
				LogsShipped: func() int64 {
					var total int64
					for _, publisher := range logPublishers {
						total += publisher.Stats().LogsShipped
					}
					return total
				},
				LinesDropped: func() map[collect.DropReason]int64 {
					var overLength int64
					if logWatcher != nil {
						overLength = logWatcher.Stats().LinesDropped
					}
					var validation, rotatedWhilePaused int64
					for _, publisher := range logPublishers {
						stats := publisher.Stats()
						validation += stats.LinesDropped
						rotatedWhilePaused += stats.RotatedWhilePaused
					}
					return map[collect.DropReason]int64{
						collect.DropReasonOverLength:         overLength,
						collect.DropReasonValidation:         validation,
						collect.DropReasonRotatedWhilePaused: rotatedWhilePaused,
					}
				},
				QueueDepth: func() uint64 {
					var depth uint64
					for _, client := range clients {
						depth += sdkQueueDepth(client.Stats())
					}
					return depth
				},
				ScrapeErrors: func() map[string]int64 {
					if len(scrapeCollectors) == 0 {
						return nil
					}
					result := make(map[string]int64, len(scrapeCollectors))
					for _, sc := range scrapeCollectors {
						result[sc.TargetName()] = sc.Stats().ScrapeErrors
					}
					return result
				},
				FlushFailures: func() int64 {
					var total int64
					for _, publisher := range logPublishers {
						total += publisher.Stats().FlushFailures
					}
					return total
				},
			})

			var runnerErr error
			hostRunner, runnerErr = collect.NewRunner(collect.RunnerConfig{
				Interval:       cfg.Metrics.Interval,
				Collectors:     collectors,
				PostCollectors: []collect.Collector{selfCollector},
				Sink:           hostAdapter,
				OnError: func(collectorName string, collectErr error) {
					logErr("collector %s error: %v", collectorName, collectErr)
				},
				AfterTick: afterTick,
			})
			if runnerErr != nil {
				shutdownStartup()
				return runtimeError(runnerErr)
			}
			runners = append(runners, hostRunner)

			// Announce that startup finished and collection has begun. Until
			// this line, observe-scout emits nothing, so a misconfigured or
			// slow start is indistinguishable from a healthy quiet one; it also
			// gives supervisors and tests a readiness signal to wait on. The
			// project key is read from the environment and never printed.
			logErr("observe-scout running: endpoint=%s project=%s collectors=%d interval=%s",
				cfg.Observe.Endpoint, cfg.Observe.ProjectID, len(collectors), cfg.Metrics.Interval)

			var wg sync.WaitGroup
			for _, runner := range runners {
				r := runner
				wg.Go(func() {
					r.Run(cmd.Context())
				})
			}
			for _, publisher := range logPublishers {
				p := publisher
				wg.Go(func() {
					p.Run(cmd.Context())
				})
			}
			if logWatcher != nil {
				wg.Go(func() {
					if watchErr := logWatcher.Run(cmd.Context()); watchErr != nil {
						logErr("warning: tail watcher stopped with error: %v", watchErr)
					}
				})
			}
			wg.Wait()

			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()

			var pubWg sync.WaitGroup
			for _, publisher := range logPublishers {
				p := publisher
				pubWg.Go(func() {
					_ = p.Shutdown(shutdownCtx)
				})
			}
			pubWg.Wait()

			if err := shutdownClients(shutdownCtx); err != nil {
				logErr("warning: shutdown sdk client: %v", err)
			}

			if app.jsonOutput {
				health := selfCollector.Snapshot()
				return app.writeJSON(cmd, runResult{
					Status: "stopped",
					Health: &health,
				})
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
