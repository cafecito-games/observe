// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/cli/internal/tui"
)

func (app *cliApp) newTUICommand() *cobra.Command {
	var (
		project   string
		service   string
		serverID  string
		refresh   string
		tabName   string
		timeRange string
	)

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive Observe terminal UI",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tab, err := parseTUITab(tabName)
			if err != nil {
				return err
			}
			return app.runTUI(cmd, project, service, serverID, refresh, timeRange, tab)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Initial project ID or slug filter")
	cmd.Flags().StringVar(&service, "service", "", "Initial service filter")
	cmd.Flags().StringVar(&serverID, "server", "", "Initial server_id filter")
	cmd.Flags().StringVar(&refresh, "refresh", "5s", "Auto-refresh interval (e.g. 2s, 5s, 10s)")
	cmd.Flags().StringVar(&tabName, "tab", "overview", "Initial tab (overview, metrics, logs, issues, traces, alerts)")
	cmd.Flags().StringVar(&timeRange, "range", "1h", "Initial lookback window (15m, 1h, 6h, 24h, 7d)")
	return cmd
}

func (app *cliApp) newTopCommand() *cobra.Command {
	var (
		project   string
		service   string
		serverID  string
		refresh   string
		timeRange string
	)

	cmd := &cobra.Command{
		Use:   "top",
		Short: "Launch the live game-server overview dashboard (shortcut for `observe tui --tab overview`)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runTUI(cmd, project, service, serverID, refresh, timeRange, tui.TabOverview)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Initial project ID or slug filter")
	cmd.Flags().StringVar(&service, "service", "", "Initial service filter")
	cmd.Flags().StringVar(&serverID, "server", "", "Initial server_id filter")
	cmd.Flags().StringVar(&refresh, "refresh", "5s", "Auto-refresh interval (e.g. 2s, 5s, 10s)")
	cmd.Flags().StringVar(&timeRange, "range", "1h", "Initial lookback window (15m, 1h, 6h, 24h, 7d)")
	return cmd
}

func (app *cliApp) runTUI(
	cmd *cobra.Command,
	project, service, serverID, refreshRaw, timeRange string,
	initialTab tui.Tab,
) error {
	refreshDur, err := parseDuration(refreshRaw)
	if err != nil {
		return usageError("invalid --refresh %q: %v", refreshRaw, err)
	}

	return app.withBackend(cmd, func(backend cliBackend) error {
		opts := tui.Options{
			Project:         project,
			Service:         service,
			ServerID:        serverID,
			InitialTab:      initialTab,
			TimeRange:       timeRange,
			RefreshInterval: refreshDur,
			Offline:         backend.Offline(),
		}
		if backend.Offline() && backend.ArchiveDay() != "" {
			if dayStart, parseErr := time.Parse("2006-01-02", backend.ArchiveDay()); parseErr == nil {
				dayEnd := dayStart.UTC().Add(dayDuration - time.Second)
				if dayEnd.Before(time.Now().UTC()) {
					opts.Now = func() time.Time { return dayEnd }
					if !cmd.Flags().Changed("range") {
						opts.TimeRange = "24h"
					}
				}
			}
		}

		sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()

		if err := tui.Run(sigCtx, backend, opts); err != nil {
			return runtimeError(err)
		}
		return nil
	})
}

func parseTUITab(raw string) (tui.Tab, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "overview", "1":
		return tui.TabOverview, nil
	case "metrics", "2":
		return tui.TabMetrics, nil
	case "logs", "3":
		return tui.TabLogs, nil
	case "issues", "4":
		return tui.TabIssues, nil
	case "traces", "5":
		return tui.TabTraces, nil
	case "alerts", "6":
		return tui.TabAlerts, nil
	default:
		return tui.TabOverview, usageError("invalid --tab %q: must be overview, metrics, logs, issues, traces, or alerts", raw)
	}
}
