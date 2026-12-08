// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/config"
	"github.com/cafecito-games/observe/scout/tail"
)

func (app *cliApp) newHealthCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "health",
		Short: "Report local observe-scout health counters without contacting Observe",
		Long: "Evaluate configured host collectors and log sources locally and report the same " +
			"self-observability fields published under host.scout.*, for local inspection when " +
			"the Observe server is unreachable.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config path is required")
			}

			startTime := time.Now()

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(err)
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

			sink := collect.NewRecordingSink()
			runner, err := collect.NewRunner(collect.RunnerConfig{
				Interval:   cfg.Metrics.Interval,
				Collectors: collectors,
				Sink:       sink,
			})
			if err != nil {
				return runtimeError(err)
			}
			runner.RunOnce(cmd.Context())

			tailSources := make([]tail.SourceConfig, 0, len(cfg.Logs.Sources))
			for _, src := range cfg.Logs.Sources {
				tailSources = append(tailSources, tail.SourceConfig{
					Name:                  src.Name,
					Paths:                 src.Paths,
					Service:               src.Service,
					Format:                src.Format,
					DefaultSeverity:       src.DefaultSeverity,
					MultilineStartPattern: src.MultilineStartPattern,
				})
			}
			scanResult := tail.InspectSources(tailSources, cfg.Logs.FingerprintBytes)

			scrapeErrors := make(map[string]int64, len(cfg.Metrics.Scrape))
			for _, target := range cfg.Metrics.Scrape {
				scrapeErrors[target.Name] = 0
			}

			selfCollector := collect.NewScoutCollector(collect.ScoutConfig{
				StartTime: startTime,
				SourcesMatched: func() map[string]int {
					return scanResult.SourcesMatched
				},
				UnreadableFiles: func() map[string]int {
					return scanResult.UnreadableFilesBySource
				},
				CollectorErrors: runner.AllCollectorErrors,
				CounterResets: func() uint64 {
					if tracker == nil {
						return 0
					}
					return tracker.Resets()
				},
				ScrapeErrors: func() map[string]int64 {
					return scrapeErrors
				},
			})

			snap := selfCollector.Snapshot()
			if app.jsonOutput {
				return app.writeJSON(cmd, snap)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "uptime_seconds: %.3f\n", snap.UptimeSeconds)
			_, _ = fmt.Fprintf(out, "queue_depth: %d\n", snap.QueueDepth)
			_, _ = fmt.Fprintf(out, "counter_resets: %d\n", snap.CounterResets)
			_, _ = fmt.Fprintf(out, "logs_shipped: %d\n", snap.LogsShipped)
			_, _ = fmt.Fprintf(out, "flush_failures: %d\n", snap.FlushFailures)

			for _, source := range sortedMapKeysInt(snap.SourcesMatched) {
				_, _ = fmt.Fprintf(out, "source %s: matched=%d unreadable=%d\n",
					source, snap.SourcesMatched[source], snap.UnreadableFiles[source])
			}
			for _, collector := range sortedMapKeysInt64(snap.CollectorErrors) {
				_, _ = fmt.Fprintf(out, "collector_errors %s: %d\n", collector, snap.CollectorErrors[collector])
			}
			for _, target := range sortedMapKeysInt64(snap.ScrapeErrors) {
				_, _ = fmt.Fprintf(out, "scrape_errors %s: %d\n", target, snap.ScrapeErrors[target])
			}
			for _, reason := range collect.ValidDropReasons() {
				_, _ = fmt.Fprintf(out, "lines_dropped %s: %d\n", reason, snap.LinesDropped[reason])
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe-scout YAML configuration file")
	return cmd
}

func sortedMapKeysInt(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedMapKeysInt64(values map[string]int64) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
