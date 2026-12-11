// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newTracesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traces",
		Short: "Search performance transactions and inspect correlated traces",
	}
	cmd.AddCommand(
		app.newTracesListCommand(),
		app.newTracesGetCommand(),
		app.newTracesDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newTracesListCommand() *cobra.Command {
	var (
		project  string
		op       string
		name     string
		service  string
		serverID string
		minMs    float64
		sinceRaw string
		fromRaw  string
		toRaw    string
		limit    int
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List performance transactions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if minMs < 0 {
				return usageError("--min-ms must be non-negative")
			}
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				from, to, rangeErr := resolveTimeRange(time.Now().UTC(), timeRangeOptions{
					sinceRaw:     sinceRaw,
					sinceChanged: cmd.Flags().Changed("since"),
					fromRaw:      fromRaw,
					toRaw:        toRaw,
					defaultSince: time.Hour,
					offline:      backend.Offline(),
					archiveDay:   backend.ArchiveDay(),
				})
				if rangeErr != nil {
					return rangeErr
				}

				txs, err := backend.QueryTransactions(cmd.Context(), client.TransactionQuery{
					Project:       project,
					From:          from,
					To:            to,
					Op:            op,
					Name:          name,
					Service:       service,
					ServerID:      serverID,
					MinDurationMs: minMs,
					Limit:         limit,
				})
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, txs)
				}

				out := cmd.OutOrStdout()
				if len(txs) == 0 {
					_, _ = fmt.Fprintln(out, "No transactions found.")
					return nil
				}

				rows := make([][]string, 0, len(txs))
				for _, tx := range txs {
					rows = append(rows, []string{
						tx.TraceID,
						formatTimeShort(tx.Timestamp),
						nonEmptyOrDash(tx.Op),
						fmt.Sprintf("%.2fms", tx.DurationMs),
						strconv.Itoa(tx.SpanCount),
						nonEmptyOrDash(tx.Status),
						nonEmptyOrDash(tx.Service),
						truncateString(tx.Name, 56),
					})
				}
				return runtimeError(writeTable(out, []string{"TRACE_ID", "TIMESTAMP", "OP", "DURATION", "SPANS", "STATUS", "SERVICE", "NAME"}, rows))
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&op, "op", "", "Filter by operation (e.g. http.server, db.query)")
	cmd.Flags().StringVar(&name, "name", "", "Filter by transaction name")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&serverID, "server", "", "Filter by server_id")
	cmd.Flags().Float64Var(&minMs, "min-ms", 0, "Filter transactions slower than min milliseconds")
	cmd.Flags().StringVar(&sinceRaw, "since", "1h", "Relative lookback window (e.g. 15m, 1h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of transactions to return")
	return cmd
}

type decodedSpan struct {
	SpanID         string  `json:"span_id"`
	ParentSpanID   string  `json:"parent_span_id"`
	Op             string  `json:"op"`
	Description    string  `json:"description"`
	Status         string  `json:"status"`
	StartTimestamp float64 `json:"start_timestamp"`
	Timestamp      float64 `json:"timestamp"`
}

type decodedTxPayload struct {
	Spans []decodedSpan `json:"spans"`
}

func (app *cliApp) newTracesGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <trace_id>",
		Short: "Show correlated transactions, spans, logs, and events for a trace_id",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			traceID := strings.TrimSpace(args[0])
			if traceID == "" {
				return usageError("trace_id is required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				bundle, err := backend.GetTrace(cmd.Context(), traceID)
				if err != nil {
					var apiErr *client.APIError
					if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
						return &cliError{
							exitCode: exitCodeFailure,
							message:  fmt.Sprintf("no such trace %q", traceID),
							err:      err,
						}
					}
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, bundle)
				}

				out := cmd.OutOrStdout()
				_, _ = fmt.Fprintf(out, "Trace: %s (transactions=%d, logs=%d, events=%d)\n",
					bundle.TraceID, len(bundle.Transactions), len(bundle.Logs), len(bundle.Events))

				if len(bundle.Transactions) > 0 {
					_, _ = fmt.Fprintln(out, "\nTransactions & Spans:")
					txRows := make([][]string, 0, len(bundle.Transactions))
					for _, tx := range bundle.Transactions {
						txRows = append(txRows, []string{
							tx.SpanID,
							nonEmptyOrDash(tx.Op),
							fmt.Sprintf("%.2fms", tx.DurationMs),
							nonEmptyOrDash(tx.Status),
							nonEmptyOrDash(tx.Service),
							tx.Name,
						})
						if len(tx.RawPayload) > 0 {
							var payload decodedTxPayload
							if json.Unmarshal(tx.RawPayload, &payload) == nil {
								for _, span := range payload.Spans {
									durMs := 0.0
									if span.Timestamp >= span.StartTimestamp && span.StartTimestamp > 0 {
										durMs = (span.Timestamp - span.StartTimestamp) * 1000
									}
									desc := span.Description
									if desc == "" {
										desc = span.Op
									}
									txRows = append(txRows, []string{
										"  " + nonEmptyOrDash(span.SpanID),
										nonEmptyOrDash(span.Op),
										fmt.Sprintf("%.2fms", durMs),
										nonEmptyOrDash(span.Status),
										"-",
										"  └─ " + desc,
									})
								}
							}
						}
					}
					if err := writeTable(out, []string{"SPAN_ID", "OP", "DURATION", "STATUS", "SERVICE", "NAME"}, txRows); err != nil {
						return runtimeError(err)
					}
				}

				if len(bundle.Logs) > 0 {
					_, _ = fmt.Fprintln(out, "\nCorrelated Logs:")
					logRows := make([][]string, 0, len(bundle.Logs))
					for _, record := range bundle.Logs {
						logRows = append(logRows, []string{
							formatTimeShort(record.Timestamp),
							strings.ToUpper(record.Level),
							formatLogSource(record),
							formatLogBodyWithAttrs(record),
						})
					}
					if err := writeTable(out, []string{"TIMESTAMP", "LEVEL", "SOURCE", "MESSAGE"}, logRows); err != nil {
						return runtimeError(err)
					}
				}

				if len(bundle.Events) > 0 {
					_, _ = fmt.Fprintln(out, "\nCorrelated Events:")
					eventRows := make([][]string, 0, len(bundle.Events))
					for _, event := range bundle.Events {
						eventRows = append(eventRows, []string{
							event.EventID,
							formatTimeShort(event.Timestamp),
							strings.ToUpper(event.Level),
							nonEmptyOrDash(event.GroupID),
							truncateString(event.Title, 64),
						})
					}
					if err := writeTable(out, []string{"EVENT_ID", "TIMESTAMP", "LEVEL", "GROUP_ID", "TITLE"}, eventRows); err != nil {
						return runtimeError(err)
					}
				}

				return nil
			})
		},
	}
}
