// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newIssuesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issues",
		Short: "Inspect and manage grouped error issues",
	}
	cmd.AddCommand(
		app.newIssuesListCommand(),
		app.newIssuesGetCommand(),
		app.newIssuesStatusCommand("resolve", "Mark an issue as resolved", client.IssueStatusResolved),
		app.newIssuesStatusCommand("ignore", "Mark an issue as ignored", client.IssueStatusIgnored),
		app.newIssuesStatusCommand("reopen", "Reopen an issue as unresolved", client.IssueStatusUnresolved),
	)
	return cmd
}

func (app *cliApp) newIssuesListCommand() *cobra.Command {
	var (
		project string
		status  string
		level   string
		service string
		search  string
		limit   int
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List grouped error issues",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			parsedStatus, err := parseIssueStatusFilter(status)
			if err != nil {
				return err
			}
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				issues, listErr := backend.ListIssues(cmd.Context(), client.IssueQuery{
					Project: project,
					Status:  parsedStatus,
					Level:   level,
					Service: service,
					Search:  search,
					Limit:   limit,
				})
				if listErr != nil {
					return runtimeError(listErr)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, issues)
				}

				out := cmd.OutOrStdout()
				if len(issues) == 0 {
					_, _ = fmt.Fprintln(out, "No issues found.")
					return nil
				}

				rows := make([][]string, 0, len(issues))
				for _, issue := range issues {
					svc := issue.Service
					if svc == "" {
						svc = "-"
					}
					rows = append(rows, []string{
						issue.GroupID,
						string(issue.Status),
						strings.ToUpper(issue.Level),
						strconv.FormatInt(issue.EventCount, 10),
						svc,
						formatTimeShort(issue.LastSeen),
						truncateString(issue.Title, 72),
					})
				}
				return runtimeError(writeTable(out, []string{"GROUP_ID", "STATUS", "LEVEL", "EVENTS", "SERVICE", "LAST_SEEN", "TITLE"}, rows))
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&status, "status", "unresolved", "Filter by status (unresolved, resolved, ignored, all)")
	cmd.Flags().StringVar(&level, "level", "", "Filter by error level")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&search, "q", "", "Substring search across issue title and culprit")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of issues to return")
	return cmd
}

func (app *cliApp) newIssuesGetCommand() *cobra.Command {
	var eventLimit int

	cmd := &cobra.Command{
		Use:   "get <group_id>",
		Short: "Show issue details and recent events",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			groupID := strings.TrimSpace(args[0])
			if groupID == "" {
				return usageError("group_id is required")
			}
			if eventLimit < 0 {
				return usageError("--events must be non-negative")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				detail, err := backend.GetIssue(cmd.Context(), groupID, eventLimit)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, detail)
				}

				out := cmd.OutOrStdout()
				issue := detail.Issue
				metaRows := [][]string{
					{"Group ID", issue.GroupID},
					{"Project", issue.ProjectID},
					{"Status", string(issue.Status)},
					{"Level", strings.ToUpper(issue.Level)},
					{"Title", issue.Title},
					{"Culprit", nonEmptyOrDash(issue.Culprit)},
					{"Service", nonEmptyOrDash(issue.Service)},
					{"Events", strconv.FormatInt(issue.EventCount, 10)},
					{"First seen", formatTimeShort(issue.FirstSeen)},
					{"Last seen", formatTimeShort(issue.LastSeen)},
					{"Last event", nonEmptyOrDash(issue.LastEventID)},
					{"Last release", nonEmptyOrDash(issue.LastRelease)},
					{"Last env", nonEmptyOrDash(issue.LastEnv)},
				}
				if err := writeTable(out, []string{"FIELD", "VALUE"}, metaRows); err != nil {
					return runtimeError(err)
				}

				if len(detail.Events) > 0 {
					_, _ = fmt.Fprintln(out)
					eventRows := make([][]string, 0, len(detail.Events))
					for _, event := range detail.Events {
						eventRows = append(eventRows, []string{
							event.EventID,
							formatTimeShort(event.Timestamp),
							strings.ToUpper(event.Level),
							nonEmptyOrDash(event.Release),
							nonEmptyOrDash(event.ServerID),
							truncateString(event.Title, 64),
						})
					}
					return runtimeError(writeTable(out, []string{"EVENT_ID", "TIMESTAMP", "LEVEL", "RELEASE", "SERVER", "TITLE"}, eventRows))
				}
				return nil
			})
		},
	}

	cmd.Flags().IntVar(&eventLimit, "events", 20, "Maximum number of recent events to include")
	return cmd
}

func (app *cliApp) newIssuesStatusCommand(use, short string, target client.IssueStatus) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <group_id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			groupID := strings.TrimSpace(args[0])
			if groupID == "" {
				return usageError("group_id is required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				updated, err := backend.UpdateIssueStatus(cmd.Context(), groupID, target)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, updated)
				}
				_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Issue %s marked %s (%s)\n", updated.GroupID, updated.Status, updated.Title)
				return runtimeError(writeErr)
			})
		},
	}
}

func parseIssueStatusFilter(raw string) (client.IssueStatus, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "unresolved":
		return client.IssueStatusUnresolved, nil
	case "resolved":
		return client.IssueStatusResolved, nil
	case "ignored":
		return client.IssueStatusIgnored, nil
	default:
		return "", usageError("invalid --status %q: must be unresolved, resolved, ignored, or all", raw)
	}
}

func nonEmptyOrDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
