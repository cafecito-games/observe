// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newLogsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Query and live-tail structured logs",
	}
	cmd.AddCommand(
		app.newLogsQueryCommand(),
		app.newLogsTailCommand(),
		app.newLogsDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newLogsQueryCommand() *cobra.Command {
	var (
		project     string
		service     string
		serverID    string
		levelFlags  []string
		environment string
		release     string
		traceID     string
		search      string
		attrFlags   []string
		sinceRaw    string
		fromRaw     string
		toRaw       string
		limit       int
		cursor      string
	)

	cmd := &cobra.Command{
		Use:   "query",
		Short: "Search structured logs using filters and FTS5 full-text queries",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			attrs, err := parseKeyValueFlags(attrFlags, "--attr")
			if err != nil {
				return err
			}
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			from, to, rangeErr := resolveTimeRange(time.Now().UTC(), timeRangeOptions{
				sinceRaw:     sinceRaw,
				sinceChanged: cmd.Flags().Changed("since"),
				fromRaw:      fromRaw,
				toRaw:        toRaw,
				defaultSince: time.Hour,
			})
			if rangeErr != nil {
				return rangeErr
			}

			query := cliLogQuery{
				Project:     project,
				From:        from,
				To:          to,
				Search:      search,
				Levels:      parseCSVFlags(levelFlags),
				Service:     service,
				ServerID:    serverID,
				Environment: environment,
				Release:     release,
				TraceID:     traceID,
				Attributes:  attrs,
				Limit:       limit,
				Cursor:      cursor,
			}
			page, queryErr := app.queryLogsPage(cmd.Context(), query)
			if queryErr != nil {
				return queryErr
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, page)
			}

			out := cmd.OutOrStdout()
			if page == nil || len(page.Logs) == 0 {
				if page != nil && page.HasMore {
					_, _ = fmt.Fprintln(out, "No matching logs found in the portion searched so far.")
					if page.NextCursor != "" {
						_, _ = fmt.Fprintf(out, "\nNext cursor: %s\n", page.NextCursor)
					}
					return nil
				}
				_, _ = fmt.Fprintln(out, "No logs found.")
				return nil
			}

			rows := make([][]string, 0, len(page.Logs))
			for _, record := range page.Logs {
				source := formatLogSource(record)
				rows = append(rows, []string{
					formatTimeShort(record.Timestamp),
					strings.ToUpper(record.Level),
					source,
					formatLogBodyWithAttrs(record),
				})
			}
			if err := writeTable(out, []string{"TIMESTAMP", "LEVEL", "SOURCE", "MESSAGE"}, rows); err != nil {
				return runtimeError(err)
			}
			if page.HasMore && page.NextCursor != "" {
				_, _ = fmt.Fprintf(out, "\nNext cursor: %s\n", page.NextCursor)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&serverID, "server", "", "Filter by server_id")
	cmd.Flags().StringSliceVar(&levelFlags, "level", nil, "Filter by log levels (comma-separated or repeatable, e.g. warn,error)")
	cmd.Flags().StringVar(&environment, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&traceID, "trace", "", "Filter by trace_id")
	cmd.Flags().StringVar(&search, "q", "", "FTS5 full-text search query")
	cmd.Flags().StringArrayVar(&attrFlags, "attr", nil, "Attribute filter in key=value form (repeatable)")
	cmd.Flags().StringVar(&sinceRaw, "since", "1h", "Relative lookback window (e.g. 15m, 1h, 7d, 2w)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().IntVar(&limit, "limit", 100, "Maximum number of log records to return")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Pagination cursor from a previous query")
	return cmd
}

func (app *cliApp) newLogsTailCommand() *cobra.Command {
	var (
		project     string
		service     string
		serverID    string
		levelFlags  []string
		environment string
		release     string
		traceID     string
		search      string
		attrFlags   []string
	)

	cmd := &cobra.Command{
		Use:   "tail",
		Short: "Stream live logs over SSE (NDJSON with --json, colorized single-line stream otherwise)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			attrs, err := parseKeyValueFlags(attrFlags, "--attr")
			if err != nil {
				return err
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				if backend.Offline() {
					return usageError("`observe logs tail` is not supported in offline --db mode; use `observe logs query --db ...`")
				}

				sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
				defer stop()

				query := client.LogQuery{
					Project:     project,
					Search:      search,
					Levels:      parseCSVFlags(levelFlags),
					Service:     service,
					ServerID:    serverID,
					Environment: environment,
					Release:     release,
					TraceID:     traceID,
					Attributes:  attrs,
				}
				records, errCh := backend.TailLogs(sigCtx, query)
				out := cmd.OutOrStdout()

				for records != nil || errCh != nil {
					select {
					case <-sigCtx.Done():
						return nil
					case record, ok := <-records:
						if !ok {
							records = nil
							continue
						}
						if app.jsonOutput {
							if writeErr := app.writeNDJSONLine(out, record); writeErr != nil {
								return runtimeError(writeErr)
							}
						} else {
							if writeErr := writeColorizedLogLine(out, record); writeErr != nil {
								return runtimeError(writeErr)
							}
						}
					case streamErr, ok := <-errCh:
						if !ok {
							errCh = nil
							continue
						}
						if streamErr != nil && sigCtx.Err() == nil {
							return runtimeError(streamErr)
						}
					}
				}
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&serverID, "server", "", "Filter by server_id")
	cmd.Flags().StringSliceVar(&levelFlags, "level", nil, "Filter by log levels (comma-separated or repeatable)")
	cmd.Flags().StringVar(&environment, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&traceID, "trace", "", "Filter by trace_id")
	cmd.Flags().StringVar(&search, "q", "", "FTS5 full-text search query")
	cmd.Flags().StringArrayVar(&attrFlags, "attr", nil, "Attribute filter in key=value form (repeatable)")
	return cmd
}

func formatLogSource(record client.LogRecord) string {
	var parts []string
	if record.Service != "" {
		parts = append(parts, record.Service)
	}
	if record.ServerID != "" {
		parts = append(parts, record.ServerID)
	}
	if len(parts) == 0 {
		if record.ProjectID != "" {
			return record.ProjectID
		}
		return "-"
	}
	return strings.Join(parts, "/")
}

func formatLogBodyWithAttrs(record client.LogRecord) string {
	body := strings.ReplaceAll(record.Body, "\n", " ")
	if len(record.Attributes) == 0 && record.TraceID == "" {
		return body
	}
	keys := make([]string, 0, len(record.Attributes))
	for key := range record.Attributes {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	var extras []string
	if record.TraceID != "" {
		extras = append(extras, "trace="+truncateString(record.TraceID, 12))
	}
	for _, key := range keys {
		extras = append(extras, fmt.Sprintf("%s=%v", key, record.Attributes[key]))
	}
	if len(extras) == 0 {
		return body
	}
	return body + "  [" + strings.Join(extras, " ") + "]"
}

func writeColorizedLogLine(out io.Writer, record client.LogRecord) error {
	ts := lipgloss.NewStyle().Foreground(lipgloss.Color("#94A3B8")).Render(formatTimeShort(record.Timestamp))
	level := renderLevelTag(record.Level)
	source := lipgloss.NewStyle().Foreground(lipgloss.Color("#38BDF8")).Render(formatLogSource(record))
	_, err := fmt.Fprintf(out, "%s %s %s %s\n", ts, level, source, formatLogBodyWithAttrs(record))
	return err
}

func renderLevelTag(level string) string {
	upper := strings.ToUpper(strings.TrimSpace(level))
	if upper == "" {
		upper = "INFO"
	}
	padded := fmt.Sprintf("%-5s", truncateString(upper, 5))
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error", "fatal", "critical":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#F43F5E")).Bold(true).Render(padded)
	case "warn", "warning":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#F59E0B")).Bold(true).Render(padded)
	case "debug", "trace":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#64748B")).Render(padded)
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Render(padded)
	}
}
