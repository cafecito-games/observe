// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newSessionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sessions",
		Short: "Inspect release-health session rollups and crash-free rates",
	}
	cmd.AddCommand(app.newSessionsListCommand())
	return cmd
}

func (app *cliApp) newSessionsListCommand() *cobra.Command {
	var (
		project     string
		release     string
		environment string
		sinceRaw    string
		fromRaw     string
		toRaw       string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List hourly release-health session rollups",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				from, to, rangeErr := resolveTimeRange(time.Now().UTC(), timeRangeOptions{
					sinceRaw:     sinceRaw,
					sinceChanged: cmd.Flags().Changed("since"),
					fromRaw:      fromRaw,
					toRaw:        toRaw,
					defaultSince: dayDuration,
					offline:      backend.Offline(),
					archiveDay:   backend.ArchiveDay(),
				})
				if rangeErr != nil {
					return rangeErr
				}

				rollups, err := backend.QuerySessions(cmd.Context(), client.SessionQuery{
					Project:     project,
					From:        from,
					To:          to,
					Release:     release,
					Environment: environment,
				})
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, rollups)
				}

				out := cmd.OutOrStdout()
				if len(rollups) == 0 {
					_, _ = fmt.Fprintln(out, "No session rollups found.")
					return nil
				}

				rows := make([][]string, 0, len(rollups))
				for _, rollup := range rollups {
					rate := rollup.CrashFreeRate
					if rate <= 1.0 {
						rate *= 100
					}
					rows = append(rows, []string{
						formatTimeShort(rollup.BucketHour),
						nonEmptyOrDash(rollup.ProjectID),
						nonEmptyOrDash(rollup.Release),
						nonEmptyOrDash(rollup.Environment),
						strconv.FormatInt(rollup.Total, 10),
						strconv.FormatInt(rollup.OK, 10),
						strconv.FormatInt(rollup.Errored, 10),
						strconv.FormatInt(rollup.Crashed, 10),
						strconv.FormatInt(rollup.Abnormal, 10),
						fmt.Sprintf("%.2f%%", rate),
					})
				}
				return runtimeError(writeTable(out, []string{
					"BUCKET_HOUR", "PROJECT", "RELEASE", "ENV", "TOTAL", "OK", "ERRORED", "CRASHED", "ABNORMAL", "CRASH_FREE",
				}, rows))
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&environment, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&sinceRaw, "since", "24h", "Relative lookback window (e.g. 6h, 24h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	return cmd
}
