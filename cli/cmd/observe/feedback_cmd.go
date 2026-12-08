// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newFeedbackCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "feedback",
		Short: "Inspect player feedback and /bug reports",
	}
	cmd.AddCommand(app.newFeedbackListCommand())
	return cmd
}

func (app *cliApp) newFeedbackListCommand() *cobra.Command {
	var (
		project  string
		sinceRaw string
		fromRaw  string
		toRaw    string
		search   string
		limit    int
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List player feedback entries",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				from, to, rangeErr := resolveTimeRange(time.Now().UTC(), timeRangeOptions{
					sinceRaw:     sinceRaw,
					sinceChanged: cmd.Flags().Changed("since"),
					fromRaw:      fromRaw,
					toRaw:        toRaw,
					defaultSince: 7 * dayDuration,
					offline:      backend.Offline(),
					archiveDay:   backend.ArchiveDay(),
				})
				if rangeErr != nil {
					return rangeErr
				}

				items, err := backend.QueryFeedback(cmd.Context(), client.FeedbackQuery{
					Project: project,
					From:    from,
					To:      to,
					Search:  search,
					Limit:   limit,
				})
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, items)
				}

				out := cmd.OutOrStdout()
				if len(items) == 0 {
					_, _ = fmt.Fprintln(out, "No feedback entries found.")
					return nil
				}

				rows := make([][]string, 0, len(items))
				for _, item := range items {
					msg := strings.ReplaceAll(item.Message, "\n", " ")
					rows = append(rows, []string{
						item.ID,
						formatTimeShort(item.Timestamp),
						nonEmptyOrDash(item.Name),
						nonEmptyOrDash(item.Release),
						nonEmptyOrDash(item.AssociatedEventID),
						truncateString(msg, 72),
					})
				}
				return runtimeError(writeTable(out, []string{"ID", "TIMESTAMP", "NAME", "RELEASE", "EVENT_ID", "MESSAGE"}, rows))
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&sinceRaw, "since", "7d", "Relative lookback window (e.g. 24h, 7d, 14d, 2w)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&search, "q", "", "Substring search across name and message")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of feedback items to return")
	return cmd
}
