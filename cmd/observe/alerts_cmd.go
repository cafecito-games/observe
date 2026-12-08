// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/internal/alerts"
	"github.com/cafecito-games/observe/internal/model"
)

const (
	defaultAlertRuleSetFile = "./alerts.yaml"
	maxListedUnchangedRules = 5
	gitRevParseTimeout      = 2 * time.Second
)

func (app *cliApp) newAlertsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "Inspect alert rule states, manage submitted rule sets, and list notification destinations",
	}
	cmd.AddCommand(
		app.newAlertsListCommand(),
		app.newAlertsTestCommand(),
		app.newAlertsSubmitCommand(),
		app.newAlertsValidateCommand(),
		app.newAlertsRuleSetsCommand(),
		app.newAlertsNotifiersCommand(),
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

func (app *cliApp) newAlertsValidateCommand() *cobra.Command {
	var filePath string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a local alerts.yaml rule set file without contacting a server",
		Long: "Parse and validate a local alerts.yaml file completely offline with no server,\n" +
			"no token, and no network access. Use this in CI to catch authoring mistakes early.\n\n" +
			"To also verify destination names, rule collisions, and preview server-side changes,\n" +
			"run `observe alerts submit --dry-run` against a running Observe server.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ruleSet, resolvedPath, err := loadAndParseRuleSetFile(filePath)
			if err != nil {
				return err
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, map[string]any{
					"valid":      true,
					"file":       resolvedPath,
					"ruleset":    ruleSet.RuleSet,
					"rule_count": len(ruleSet.Rules),
				})
			}

			noun := "rules"
			if len(ruleSet.Rules) == 1 {
				noun = "rule"
			}
			_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Valid rule set %q (%d %s) in %s\n", ruleSet.RuleSet, len(ruleSet.Rules), noun, resolvedPath)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&filePath, "file", defaultAlertRuleSetFile, "Path to alerts.yaml rule set file")
	return cmd
}

func (app *cliApp) newAlertsSubmitCommand() *cobra.Command {
	var (
		filePath string
		dryRun   bool
		prune    bool
		source   string
	)

	cmd := &cobra.Command{
		Use:   "submit",
		Short: "Submit a local alerts.yaml rule set to the Observe server",
		Long: "Parse and validate a local alerts.yaml file and declaratively replace the named\n" +
			"rule set on the Observe server.\n\n" +
			"By default (--prune=true), rules stored under this rule set that are absent from\n" +
			"the file are deleted. Pass --prune=false to suppress deletions.\n\n" +
			"Use --dry-run to validate against the server (catching unknown destinations and\n" +
			"rule ID collisions) and preview the diff without mutating server state. For offline\n" +
			"syntax and schema checks with no credentials, use `observe alerts validate`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(app.dbPath) != "" {
				return runtimeError(errors.New("submitting alert rule sets is not supported in offline --db mode"))
			}

			ruleSet, _, err := loadAndParseRuleSetFile(filePath)
			if err != nil {
				return err
			}

			if strings.TrimSpace(app.adminToken) == "" {
				return usageError("admin token is required: pass --admin-token or set %s", envObserveAdminToken)
			}

			resolvedSource := strings.TrimSpace(source)
			if resolvedSource == "" {
				resolvedSource = defaultSubmitSource(cmd.Context())
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				pruneCopy := prune
				diff, err := backend.PutAlertRuleSet(cmd.Context(), ruleSet.RuleSet, model.AlertRuleSetSubmission{
					Rules:  ruleSet.Rules,
					Source: resolvedSource,
					Prune:  &pruneCopy,
					DryRun: dryRun,
				})
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, diff)
				}
				return runtimeError(writeRuleSetDiffTable(cmd.OutOrStdout(), diff))
			})
		},
	}

	cmd.Flags().StringVar(&filePath, "file", defaultAlertRuleSetFile, "Path to alerts.yaml rule set file")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Validate against the server and preview the diff without applying changes")
	cmd.Flags().BoolVar(&prune, "prune", true, "Delete stored rules in this rule set that are absent from the file")
	cmd.Flags().StringVar(&source, "source", "", "Advisory provenance string (defaults to <user>@<host>[, git <short-sha>])")
	return cmd
}

func (app *cliApp) newAlertsRuleSetsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rulesets",
		Short: "List, inspect, or delete submitted alert rule sets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withAlertReadBackend(cmd, func(backend cliBackend) error {
				sets, err := backend.ListAlertRuleSets(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if sets == nil {
					sets = []model.AlertRuleSet{}
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{"rulesets": sets})
				}

				out := cmd.OutOrStdout()
				if len(sets) == 0 {
					_, writeErr := fmt.Fprintln(out, "No alert rule sets found.")
					return runtimeError(writeErr)
				}

				sorted := slices.Clone(sets)
				slices.SortFunc(sorted, func(a, b model.AlertRuleSet) int {
					return strings.Compare(a.Name, b.Name)
				})
				rows := make([][]string, 0, len(sorted))
				for _, set := range sorted {
					ruleCount := set.RuleCount
					if ruleCount == 0 && len(set.Rules) > 0 {
						ruleCount = len(set.Rules)
					}
					rows = append(rows, []string{
						set.Name,
						strconv.FormatInt(set.Revision, 10),
						strconv.Itoa(ruleCount),
						formatTimeShort(set.UpdatedAt),
						nonEmptyOrDash(set.Source),
					})
				}
				return runtimeError(writeTable(out, []string{"NAME", "REVISION", "RULES", "UPDATED", "SOURCE"}, rows))
			})
		},
	}

	cmd.AddCommand(
		app.newAlertsRuleSetsShowCommand(),
		app.newAlertsRuleSetsDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newAlertsRuleSetsShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "Show the metadata and rules of a submitted alert rule set",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError("ruleset name is required")
			}

			return app.withAlertReadBackend(cmd, func(backend cliBackend) error {
				set, err := backend.GetAlertRuleSet(cmd.Context(), name)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, set)
				}

				out := cmd.OutOrStdout()
				if _, err := fmt.Fprintf(out, "Ruleset:  %s\nRevision: %d\nUpdated:  %s\nSource:   %s\n",
					set.Name, set.Revision, formatTimeShort(set.UpdatedAt), nonEmptyOrDash(set.Source)); err != nil {
					return runtimeError(err)
				}
				if len(set.Rules) == 0 {
					_, writeErr := fmt.Fprintln(out, "\nNo rules in this rule set.")
					return runtimeError(writeErr)
				}

				if _, err := fmt.Fprintln(out); err != nil {
					return runtimeError(err)
				}
				rows := make([][]string, 0, len(set.Rules))
				for _, rule := range set.Rules {
					windowStr := "-"
					if rule.Window > 0 {
						windowStr = rule.Window.String()
					}
					forStr := "-"
					if rule.For > 0 {
						forStr = rule.For.String()
					}
					rows = append(rows, []string{
						rule.ID,
						rule.Type,
						nonEmptyOrDash(rule.Severity),
						nonEmptyOrDash(rule.Project),
						nonEmptyOrDash(rule.Notify),
						windowStr,
						forStr,
					})
				}
				return runtimeError(writeTable(out, []string{"ID", "TYPE", "SEVERITY", "PROJECT", "NOTIFY", "WINDOW", "FOR"}, rows))
			})
		},
	}
}

func (app *cliApp) newAlertsRuleSetsDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a submitted alert rule set and prune its alert states",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError("ruleset name is required")
			}
			if strings.TrimSpace(app.dbPath) != "" {
				return runtimeError(errors.New("deleting alert rule sets is not supported in offline --db mode"))
			}
			if strings.TrimSpace(app.adminToken) == "" {
				return usageError("admin token is required: pass --admin-token or set %s", envObserveAdminToken)
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				if err := backend.DeleteAlertRuleSet(cmd.Context(), name); err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{
						"ok":      true,
						"ruleset": name,
						"deleted": true,
					})
				}
				_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Deleted alert rule set %q\n", name)
				return runtimeError(writeErr)
			})
		},
	}
}

func (app *cliApp) newAlertsNotifiersCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "notifiers",
		Short: "List configured alert notification destinations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withAlertReadBackend(cmd, func(backend cliBackend) error {
				notifiers, err := backend.ListAlertNotifiers(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if notifiers == nil {
					notifiers = []model.AlertNotifierInfo{}
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{"notifiers": notifiers})
				}

				out := cmd.OutOrStdout()
				if len(notifiers) == 0 {
					_, writeErr := fmt.Fprintln(out, "No alert notifiers configured.")
					return runtimeError(writeErr)
				}

				sorted := slices.Clone(notifiers)
				slices.SortFunc(sorted, func(a, b model.AlertNotifierInfo) int {
					return strings.Compare(a.Name, b.Name)
				})
				rows := make([][]string, 0, len(sorted))
				for _, notifier := range sorted {
					rows = append(rows, []string{
						notifier.Name,
						nonEmptyOrDash(notifier.Type),
						nonEmptyOrDash(notifier.Mode),
						strconv.FormatBool(notifier.Default),
					})
				}
				return runtimeError(writeTable(out, []string{"NAME", "TYPE", "MODE", "DEFAULT"}, rows))
			})
		},
	}
}

func loadAndParseRuleSetFile(rawPath string) (alerts.RuleSetFile, string, error) {
	path := strings.TrimSpace(rawPath)
	if path == "" {
		return alerts.RuleSetFile{}, "", usageError("--file must not be empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return alerts.RuleSetFile{}, path, runtimeError(fmt.Errorf("read %s: %w", path, err))
	}
	ruleSet, err := alerts.ParseRuleSet(data)
	if err != nil {
		return alerts.RuleSetFile{}, path, runtimeError(fmt.Errorf("%s: %w", path, err))
	}
	return ruleSet, path, nil
}

func defaultSubmitSource(ctx context.Context) string {
	username := ""
	if currentUser, err := user.Current(); err == nil && currentUser != nil {
		username = strings.TrimSpace(currentUser.Username)
	}
	if username == "" {
		username = strings.TrimSpace(os.Getenv("USER"))
	}
	if username == "" {
		username = "unknown"
	}

	hostname, err := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	if err != nil || hostname == "" {
		hostname = "unknown"
	}

	base := fmt.Sprintf("%s@%s", username, hostname)

	gitCtx, cancel := context.WithTimeout(ctx, gitRevParseTimeout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "rev-parse", "--short", "HEAD")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err == nil {
		if sha := strings.TrimSpace(out.String()); sha != "" {
			return fmt.Sprintf("%s, git %s", base, sha)
		}
	}
	return base
}

func writeRuleSetDiffTable(out io.Writer, diff model.AlertRuleSetDiff) error {
	if diff.DryRun {
		if _, err := fmt.Fprintf(out, "Ruleset %q (revision %d, dry run — no changes applied)\n", diff.RuleSet, diff.Revision); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintf(out, "Submitted ruleset %q (revision %d)\n", diff.RuleSet, diff.Revision); err != nil {
			return err
		}
	}

	rows := make([][]string, 0, len(diff.Created)+len(diff.Updated)+len(diff.Deleted)+len(diff.Unchanged))
	appendActionRows := func(action string, names []string) {
		sorted := slices.Clone(names)
		slices.Sort(sorted)
		for _, name := range sorted {
			rows = append(rows, []string{action, name})
		}
	}
	appendActionRows("created", diff.Created)
	appendActionRows("updated", diff.Updated)
	appendActionRows("deleted", diff.Deleted)
	if len(diff.Unchanged) > maxListedUnchangedRules {
		rows = append(rows, []string{"unchanged", fmt.Sprintf("(%d rules)", len(diff.Unchanged))})
	} else {
		appendActionRows("unchanged", diff.Unchanged)
	}

	if len(rows) == 0 {
		_, err := fmt.Fprintln(out, "No rules in rule set.")
		return err
	}
	if err := writeTable(out, []string{"ACTION", "RULE"}, rows); err != nil {
		return err
	}

	if len(diff.Deleted) > 0 {
		noun := "rules"
		if len(diff.Deleted) == 1 {
			noun = "rule"
		}
		if diff.DryRun {
			if _, err := fmt.Fprintf(out, "\nNote: %d %s would be pruned (pass --prune=false to keep absent rules).\n", len(diff.Deleted), noun); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintf(out, "\nPruned %d %s removed from the file (pass --prune=false to keep absent rules).\n", len(diff.Deleted), noun); err != nil {
				return err
			}
		}
	}

	if len(diff.ResolvedNotifications) > 0 {
		resolved := slices.Clone(diff.ResolvedNotifications)
		slices.Sort(resolved)
		if diff.DryRun {
			if _, err := fmt.Fprintf(out, "Would send resolved notifications for: %s\n", strings.Join(resolved, ", ")); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintf(out, "Sent resolved notifications for: %s\n", strings.Join(resolved, ", ")); err != nil {
				return err
			}
		}
	}

	return nil
}
