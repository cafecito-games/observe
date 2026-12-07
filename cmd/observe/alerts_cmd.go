// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func (app *cliApp) newAlertsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "Inspect alert rule states, history, and trigger synthetic test notifications",
	}
	cmd.AddCommand(
		app.newAlertsListCommand(),
		app.newAlertsTestCommand(),
	)
	return cmd
}

func (app *cliApp) newAlertsListCommand() *cobra.Command {
	var limit int

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List current alert rule states and recent alert transitions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				snapshot, err := backend.GetAlerts(cmd.Context(), limit)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, snapshot)
				}

				out := cmd.OutOrStdout()
				if snapshot == nil || (len(snapshot.States) == 0 && len(snapshot.History) == 0) {
					_, _ = fmt.Fprintln(out, "No alert states or history found.")
					return nil
				}

				if len(snapshot.States) > 0 {
					stateRows := make([][]string, 0, len(snapshot.States))
					for _, st := range snapshot.States {
						valStr := "-"
						if st.LastValue != nil {
							valStr = strconv.FormatFloat(*st.LastValue, 'f', -1, 64)
						}
						stateRows = append(stateRows, []string{
							st.RuleID,
							nonEmptyOrDash(st.GroupKey),
							strings.ToUpper(string(st.State)),
							nonEmptyOrDash(st.Severity),
							valStr,
							formatTimeShort(st.Since),
							truncateString(st.LastMessage, 64),
						})
					}
					if err := writeTable(out, []string{"RULE_ID", "GROUP", "STATE", "SEVERITY", "VALUE", "SINCE", "MESSAGE"}, stateRows); err != nil {
						return runtimeError(err)
					}
				}

				if len(snapshot.History) > 0 {
					if len(snapshot.States) > 0 {
						_, _ = fmt.Fprintln(out)
					}
					histRows := make([][]string, 0, len(snapshot.History))
					for _, tr := range snapshot.History {
						histRows = append(histRows, []string{
							formatTimeShort(tr.TransitionAt),
							tr.RuleID,
							nonEmptyOrDash(tr.GroupKey),
							fmt.Sprintf("%s -> %s", tr.FromState, tr.ToState),
							strconv.FormatBool(tr.Notified),
							truncateString(tr.Summary, 64),
						})
					}
					if err := writeTable(out, []string{"TIMESTAMP", "RULE_ID", "GROUP", "TRANSITION", "NOTIFIED", "SUMMARY"}, histRows); err != nil {
						return runtimeError(err)
					}
				}
				return nil
			})
		},
	}

	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of alert history transitions to include")
	return cmd
}

func (app *cliApp) newAlertsTestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "test <rule_id>",
		Short: "Send a synthetic test notification for an alert rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ruleID := strings.TrimSpace(args[0])
			if ruleID == "" {
				return usageError("rule_id is required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				if err := backend.TestAlert(cmd.Context(), ruleID); err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{
						"ok":      true,
						"rule_id": ruleID,
						"status":  "sent",
					})
				}
				_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Sent test alert notification for rule %q\n", ruleID)
				return runtimeError(writeErr)
			})
		},
	}
}
