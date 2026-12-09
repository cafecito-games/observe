// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func (app *cliApp) newStatsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "Show Observe server self-observability telemetry and partition disk usage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				stats, err := backend.Stats(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, stats)
				}

				out := cmd.OutOrStdout()
				uptime := (time.Duration(stats.UptimeSeconds) * time.Second).String()
				rows := [][]string{
					{"Uptime", uptime},
					{"Envelopes", fmt.Sprintf("%d accepted / %d rejected", stats.EnvelopesAccepted, stats.EnvelopesRejected)},
					{"Metrics ingested", strconv.FormatInt(stats.MetricsIngested, 10)},
					{"Logs ingested", strconv.FormatInt(stats.LogsIngested, 10)},
					{"Events ingested", strconv.FormatInt(stats.EventsIngested, 10)},
					{"Attachments stored", strconv.FormatInt(stats.AttachmentsStored, 10)},
					{"Feedback ingested", strconv.FormatInt(stats.FeedbackIngested, 10)},
					{"Transactions stored", strconv.FormatInt(stats.TransactionsStored, 10)},
					{"Sessions ingested", strconv.FormatInt(stats.SessionsIngested, 10)},
					{"SDK discarded", strconv.FormatInt(stats.SDKDiscardedEvents, 10)},
					{"Unknown items", strconv.FormatInt(stats.UnknownItems, 10)},
					{"Dropped (backpressure)", strconv.FormatInt(stats.DroppedOnBackpress, 10)},
					{"Queue depth", strconv.Itoa(stats.QueueDepth)},
					{"Active series", strconv.Itoa(stats.SeriesCount)},
					{"Total disk", formatBytesHuman(stats.TotalDiskBytes)},
				}
				if err := writeTable(out, []string{"METRIC", "VALUE"}, rows); err != nil {
					return runtimeError(err)
				}

				if len(stats.Partitions) > 0 {
					_, _ = fmt.Fprintln(out)
					partRows := make([][]string, 0, len(stats.Partitions))
					for _, part := range stats.Partitions {
						partRows = append(partRows, []string{
							part.Day,
							formatBytesHuman(part.SizeBytes),
							strconv.FormatBool(part.Sealed),
							strconv.FormatBool(part.Archived),
							part.Path,
						})
					}
					if err := writeTable(out, []string{"DAY", "SIZE", "SEALED", "ARCHIVED", "PATH"}, partRows); err != nil {
						return runtimeError(err)
					}
				}
				return nil
			})
		},
	}
}

func (app *cliApp) newProjectsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "projects",
		Short: "List configured Sentry projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				projects, err := backend.ListProjects(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, projects)
				}

				out := cmd.OutOrStdout()
				if len(projects) == 0 {
					_, _ = fmt.Fprintln(out, "No projects found.")
					return nil
				}

				rows := make([][]string, 0, len(projects))
				for _, project := range projects {
					origins := "-"
					if len(project.AllowedOrigins) > 0 {
						origins = strings.Join(project.AllowedOrigins, ",")
					}
					rows = append(rows, []string{
						project.ID,
						project.Slug,
						strconv.FormatBool(project.StripIP),
						nonEmptyOrDash(project.GitHubRepo),
						origins,
					})
				}
				return runtimeError(writeTable(out, []string{"ID", "SLUG", "STRIP_IP", "GITHUB_REPO", "ALLOWED_ORIGINS"}, rows))
			})
		},
	}
}
