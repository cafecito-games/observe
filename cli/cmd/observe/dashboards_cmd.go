// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/cli/internal/dashboardspec"
	"github.com/cafecito-games/observe/sdk/go/client"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

type dashboardValidateEntry struct {
	File      string                       `json:"file"`
	Dashboard string                       `json:"dashboard"`
	Title     string                       `json:"title"`
	Sections  int                          `json:"sections"`
	Widgets   int                          `json:"widgets"`
	Warnings  dashboard.ValidationWarnings `json:"warnings,omitempty"`
}

type dashboardValidateOutput struct {
	Valid      bool                     `json:"valid"`
	Path       string                   `json:"path"`
	Dashboards []dashboardValidateEntry `json:"dashboards"`
}

type dashboardApplyEntry struct {
	File string `json:"file"`
	client.DashboardPutResponse
}

type dashboardApplyOutput struct {
	DryRun  bool                  `json:"dry_run"`
	Applied []dashboardApplyEntry `json:"applied"`
	Pruned  []string              `json:"pruned"`
}

func (app *cliApp) newDashboardsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dashboards",
		Short: "Validate, apply, inspect, and delete declarative Observe dashboards",
	}
	cmd.AddCommand(
		app.newDashboardsValidateCommand(),
		app.newDashboardsApplyCommand(),
		app.newDashboardsListCommand(),
		app.newDashboardsGetCommand(),
		app.newDashboardsDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newDashboardsValidateCommand() *cobra.Command {
	var filePath string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate local dashboard YAML file(s) offline without contacting a server",
		Long: "Parse and validate a local dashboard YAML file or directory of *.yaml files\n" +
			"completely offline with no server, no token, and no network access.\n\n" +
			"Every validation error is reported together with its file, section id, row index,\n" +
			"and widget index so authoring mistakes can be fixed in a single pass.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := strings.TrimSpace(filePath)
			if path == "" {
				return usageError("--file is required")
			}

			loaded, err := dashboardspec.LoadPath(path)
			if err != nil {
				return runtimeError(err)
			}

			entries := make([]dashboardValidateEntry, 0, len(loaded))
			for _, item := range loaded {
				entries = append(entries, dashboardValidateEntry{
					File:      item.File,
					Dashboard: item.Dashboard.Dashboard,
					Title:     item.Dashboard.Title,
					Sections:  len(item.Dashboard.Sections),
					Widgets:   item.Dashboard.WidgetCount(),
					Warnings:  item.Dashboard.Lint(),
				})
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, dashboardValidateOutput{
					Valid:      true,
					Path:       path,
					Dashboards: entries,
				})
			}

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			writeLintWarnings := func() error {
				for _, entry := range entries {
					for _, warning := range entry.Warnings {
						if _, writeErr := fmt.Fprintf(errOut, "warning: %s: %s\n", entry.File, warning.String()); writeErr != nil {
							return writeErr
						}
					}
				}
				return nil
			}
			if len(entries) == 1 {
				entry := entries[0]
				if _, writeErr := fmt.Fprintf(
					out,
					"Valid dashboard %q (%d %s, %d %s) in %s\n",
					entry.Dashboard,
					entry.Sections,
					pluralize("section", "sections", entry.Sections),
					entry.Widgets,
					pluralize("widget", "widgets", entry.Widgets),
					entry.File,
				); writeErr != nil {
					return runtimeError(writeErr)
				}
				return runtimeError(writeLintWarnings())
			}

			rows := make([][]string, 0, len(entries))
			for _, entry := range entries {
				rows = append(rows, []string{
					entry.Dashboard,
					entry.Title,
					strconv.Itoa(entry.Sections),
					strconv.Itoa(entry.Widgets),
					entry.File,
				})
			}
			if err := writeTable(out, []string{"DASHBOARD", "TITLE", "SECTIONS", "WIDGETS", "FILE"}, rows); err != nil {
				return runtimeError(err)
			}
			return runtimeError(writeLintWarnings())
		},
	}

	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Path to a dashboard YAML file or directory of *.yaml files")
	return cmd
}

func (app *cliApp) newDashboardsApplyCommand() *cobra.Command {
	var (
		filePath string
		dryRun   bool
		prune    bool
		yes      bool
	)

	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Validate and publish local dashboard YAML file(s) to the Observe server",
		Long: "Parse and validate a local dashboard YAML file or directory of *.yaml files\n" +
			"offline, compile each board to the Query API JSON contract, and publish it.\n\n" +
			"Applying a directory is NOT atomic: boards are submitted one at a time in\n" +
			"lexicographical filename order. A failure partway through leaves earlier boards\n" +
			"applied, reports which boards were applied and which were not, and exits non-zero.\n\n" +
			"Each board's current revision is read from the server and echoed on PUT. On an\n" +
			"HTTP 409 conflict, apply exits non-zero without retrying so concurrent edits\n" +
			"(such as from an iPad) are never silently overwritten.\n\n" +
			"With --prune, server dashboards absent from the submission are listed and deleted\n" +
			"after all submitted boards succeed. In a non---dry-run run, --prune requires --yes\n" +
			"(or --json for non-interactive callers, or interactive TTY confirmation).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := strings.TrimSpace(filePath)
			if path == "" {
				return usageError("--file is required")
			}

			// Fail closed offline before opening any network connection or
			// computing prune deletions.
			loaded, err := dashboardspec.LoadPath(path)
			if err != nil {
				return runtimeError(err)
			}

			submittedNames := make(map[string]struct{}, len(loaded))
			for _, item := range loaded {
				submittedNames[item.Dashboard.Dashboard] = struct{}{}
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				ctx := cmd.Context()

				var toPrune []string
				if prune {
					existingBoards, listErr := backend.ListDashboards(ctx)
					if listErr != nil {
						return runtimeError(fmt.Errorf("list server dashboards for --prune: %w", listErr))
					}
					for _, summary := range existingBoards {
						if _, keep := submittedNames[summary.Name]; !keep {
							toPrune = append(toPrune, summary.Name)
						}
					}
					slices.Sort(toPrune)

					if len(toPrune) > 0 && !dryRun && !yes && !app.jsonOutput {
						promptOut := cmd.ErrOrStderr()
						if writeErr := writePrunePlan(promptOut, toPrune); writeErr != nil {
							return runtimeError(writeErr)
						}
						if !app.isInteractiveInput(cmd.InOrStdin()) {
							return runtimeError(errors.New(
								"--prune will delete the dashboards listed above; pass --yes to confirm (or --json for non-interactive callers, or --dry-run to preview)",
							))
						}
						if _, writeErr := fmt.Fprintf(
							promptOut,
							"Delete %d %s? [y/N]: ",
							len(toPrune),
							pluralize("dashboard", "dashboards", len(toPrune)),
						); writeErr != nil {
							return runtimeError(writeErr)
						}
						confirmed, confirmErr := readConfirmation(cmd.InOrStdin())
						if confirmErr != nil {
							return runtimeError(confirmErr)
						}
						if !confirmed {
							_, _ = fmt.Fprintln(promptOut)
							return runtimeError(errors.New("dashboard apply aborted"))
						}
					}
				}

				applied := make([]dashboardApplyEntry, 0, len(loaded))
				for index, item := range loaded {
					boardName := item.Dashboard.Dashboard
					expectedRevision, revErr := lookupDashboardRevision(ctx, backend, boardName)
					if revErr != nil {
						return runtimeError(formatPartialApplyError(
							dryRun,
							applied,
							item,
							loaded[index+1:],
							toPrune,
							fmt.Errorf("read current revision for %q (%s): %w", boardName, item.File, revErr),
						))
					}

					resp, putErr := backend.PutDashboard(ctx, boardName, client.DashboardSubmission{
						Revision: expectedRevision,
						Document: json.RawMessage(item.JSON),
						DryRun:   dryRun,
					})
					if putErr != nil {
						return runtimeError(formatPartialApplyError(
							dryRun,
							applied,
							item,
							loaded[index+1:],
							toPrune,
							formatDashboardPutError(item.File, boardName, putErr),
						))
					}

					applied = append(applied, dashboardApplyEntry{
						File:                 item.File,
						DashboardPutResponse: resp,
					})
				}

				pruned := make([]string, 0, len(toPrune))
				if prune && len(toPrune) > 0 {
					if dryRun {
						pruned = append(pruned, toPrune...)
					} else {
						if !app.jsonOutput && yes {
							if writeErr := writePrunePlan(cmd.OutOrStdout(), toPrune); writeErr != nil {
								return runtimeError(writeErr)
							}
						}
						for index, name := range toPrune {
							if _, delErr := backend.DeleteDashboard(ctx, name); delErr != nil {
								return runtimeError(formatPartialPruneError(applied, pruned, name, toPrune[index+1:], delErr))
							}
							pruned = append(pruned, name)
						}
					}
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, dashboardApplyOutput{
						DryRun:  dryRun,
						Applied: applied,
						Pruned:  pruned,
					})
				}

				out := cmd.OutOrStdout()
				for index, entry := range applied {
					if index > 0 {
						if _, writeErr := fmt.Fprintln(out); writeErr != nil {
							return runtimeError(writeErr)
						}
					}
					if writeErr := writeDashboardDiff(out, entry.DashboardPutResponse); writeErr != nil {
						return runtimeError(writeErr)
					}
				}

				if prune && len(pruned) > 0 {
					if _, writeErr := fmt.Fprintln(out); writeErr != nil {
						return runtimeError(writeErr)
					}
					if dryRun {
						_, writeErr := fmt.Fprintf(
							out,
							"Would prune %d %s: %s\n",
							len(pruned),
							pluralize("dashboard", "dashboards", len(pruned)),
							strings.Join(pruned, ", "),
						)
						return runtimeError(writeErr)
					}
					_, writeErr := fmt.Fprintf(
						out,
						"Pruned %d %s: %s\n",
						len(pruned),
						pluralize("dashboard", "dashboards", len(pruned)),
						strings.Join(pruned, ", "),
					)
					return runtimeError(writeErr)
				}
				return nil
			})
		},
	}

	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Path to a dashboard YAML file or directory of *.yaml files")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Validate against the server and preview diffs without applying or deleting")
	cmd.Flags().BoolVar(&prune, "prune", false, "Delete server dashboards absent from the submitted set")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Confirm --prune deletions without an interactive prompt")
	return cmd
}

func (app *cliApp) newDashboardsListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List dashboards stored on the Observe server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				boards, err := backend.ListDashboards(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if boards == nil {
					boards = []client.DashboardSummary{}
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{"dashboards": boards})
				}

				out := cmd.OutOrStdout()
				if len(boards) == 0 {
					_, writeErr := fmt.Fprintln(out, "No dashboards found.")
					return runtimeError(writeErr)
				}

				sorted := slices.Clone(boards)
				slices.SortFunc(sorted, func(a, b client.DashboardSummary) int {
					return strings.Compare(a.Name, b.Name)
				})
				rows := make([][]string, 0, len(sorted))
				for _, board := range sorted {
					rows = append(rows, []string{
						board.Name,
						nonEmptyOrDash(board.Title),
						nonEmptyOrDash(board.Project),
						strconv.FormatInt(board.Revision, 10),
						strconv.Itoa(board.WidgetCount),
						formatTimeShort(board.UpdatedAt),
						nonEmptyOrDash(board.UpdatedBy),
					})
				}
				return runtimeError(writeTable(out, []string{"NAME", "TITLE", "PROJECT", "REVISION", "WIDGETS", "UPDATED", "UPDATED_BY"}, rows))
			})
		},
	}
}

func (app *cliApp) newDashboardsGetCommand() *cobra.Command {
	var yamlOutput bool

	cmd := &cobra.Command{
		Use:   "get <name>",
		Short: "Fetch a stored dashboard from the Observe server",
		Long: "Fetch a stored dashboard by name.\n\n" +
			"Pass --yaml to render the stored document as canonical YAML. Note that --yaml is a\n" +
			"canonical projection of the stored JSON document, not a byte-for-byte round-trip of\n" +
			"an original input file: comments and formatting are not preserved, while the projected\n" +
			"YAML validates offline and re-applies to an identical stored document.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError("dashboard name is required")
			}
			if yamlOutput && app.jsonOutput {
				return usageError("--yaml and --json cannot be used together")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				stored, err := backend.GetDashboard(cmd.Context(), name)
				if err != nil {
					return runtimeError(err)
				}
				if yamlOutput {
					projected, projectErr := dashboardspec.ProjectJSONToYAML(stored.Document)
					if projectErr != nil {
						return runtimeError(fmt.Errorf("project dashboard %q to yaml: %w", name, projectErr))
					}
					_, writeErr := cmd.OutOrStdout().Write(projected)
					return runtimeError(writeErr)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, stored)
				}

				var doc dashboard.Dashboard
				_ = json.Unmarshal(stored.Document, &doc)

				out := cmd.OutOrStdout()
				if _, writeErr := fmt.Fprintf(
					out,
					"Dashboard:  %s\nTitle:      %s\nProject:    %s\nRevision:   %d\nUpdated:    %s\nUpdated by: %s\n",
					stored.Name,
					nonEmptyOrDash(doc.Title),
					nonEmptyOrDash(doc.Project),
					stored.Revision,
					formatTimeShort(stored.UpdatedAt),
					nonEmptyOrDash(stored.UpdatedBy),
				); writeErr != nil {
					return runtimeError(writeErr)
				}

				if len(doc.Sections) == 0 {
					return nil
				}
				if _, writeErr := fmt.Fprintln(out); writeErr != nil {
					return runtimeError(writeErr)
				}
				rows := make([][]string, 0, len(doc.Sections))
				for _, section := range doc.Sections {
					widgetCount := 0
					for _, row := range section.Rows {
						widgetCount += len(row.Widgets)
					}
					rows = append(rows, []string{
						section.ID,
						section.Title,
						strconv.Itoa(len(section.Rows)),
						strconv.Itoa(widgetCount),
						strconv.FormatBool(section.Collapsed),
					})
				}
				return runtimeError(writeTable(out, []string{"SECTION", "TITLE", "ROWS", "WIDGETS", "COLLAPSED"}, rows))
			})
		},
	}

	cmd.Flags().BoolVar(&yamlOutput, "yaml", false, "Render the stored dashboard as a canonical YAML projection")
	return cmd
}

func (app *cliApp) newDashboardsDeleteCommand() *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a stored dashboard from the Observe server",
		Long:  "Delete a stored dashboard by name. Interactive confirmation is required unless --yes is passed.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError("dashboard name is required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				if !yes {
					if !app.isInteractiveInput(cmd.InOrStdin()) {
						return runtimeError(fmt.Errorf(
							"deleting dashboard %q requires confirmation; pass --yes on non-interactive stdin",
							name,
						))
					}
					promptOut := cmd.ErrOrStderr()
					if _, writeErr := fmt.Fprintf(promptOut, "Delete dashboard %q? [y/N]: ", name); writeErr != nil {
						return runtimeError(writeErr)
					}
					confirmed, confirmErr := readConfirmation(cmd.InOrStdin())
					if confirmErr != nil {
						return runtimeError(confirmErr)
					}
					if !confirmed {
						_, _ = fmt.Fprintln(promptOut)
						return runtimeError(errors.New("dashboard deletion aborted"))
					}
				}

				resp, err := backend.DeleteDashboard(cmd.Context(), name)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, resp)
				}
				_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Deleted dashboard %q\n", name)
				return runtimeError(writeErr)
			})
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func lookupDashboardRevision(ctx context.Context, backend cliBackend, name string) (*int64, error) {
	stored, err := backend.GetDashboard(ctx, name)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	rev := stored.Revision
	return &rev, nil
}

func formatDashboardPutError(file, name string, err error) error {
	var conflictErr *client.DashboardConflictError
	if errors.As(err, &conflictErr) {
		var details []string
		if conflictErr.Revision > 0 {
			details = append(details, fmt.Sprintf("current revision %d", conflictErr.Revision))
		}
		if conflictErr.UpdatedBy != "" {
			details = append(details, fmt.Sprintf("updated by %s", conflictErr.UpdatedBy))
		}
		if conflictErr.UpdatedAt != nil && !conflictErr.UpdatedAt.IsZero() {
			details = append(details, fmt.Sprintf("at %s", conflictErr.UpdatedAt.UTC().Format(time.RFC3339)))
		}
		suffix := ""
		if len(details) > 0 {
			suffix = fmt.Sprintf(" (%s)", strings.Join(details, ", "))
		}
		return fmt.Errorf(
			"%s: dashboard %q changed on the server%s; not retrying — inspect the server version before re-applying",
			file,
			name,
			suffix,
		)
	}

	var validationErr *client.DashboardValidationError
	if errors.As(err, &validationErr) {
		if len(validationErr.Errors) > 0 {
			lines := make([]string, 0, len(validationErr.Errors)+1)
			lines = append(lines, fmt.Sprintf("%s: server rejected dashboard %q (422):", file, name))
			for _, issue := range validationErr.Errors {
				lines = append(lines, fmt.Sprintf("  - %s", issue.String()))
			}
			return errors.New(strings.Join(lines, "\n"))
		}
		return fmt.Errorf("%s: server rejected dashboard %q (422): %s", file, name, validationErr.Error())
	}

	return fmt.Errorf("%s: apply dashboard %q: %w", file, name, err)
}

func formatPartialApplyError(
	dryRun bool,
	applied []dashboardApplyEntry,
	failed dashboardspec.LoadedDashboard,
	remaining []dashboardspec.LoadedDashboard,
	pendingPrune []string,
	cause error,
) error {
	if len(applied) == 0 && len(remaining) == 0 && len(pendingPrune) == 0 {
		return cause
	}

	doneLabel := "Applied boards"
	pendingLabel := "Unapplied boards"
	pruneLabel := "Prune skipped (not deleted)"
	if dryRun {
		doneLabel = "Previewed boards (dry run — no changes applied)"
		pendingLabel = "Unpreviewed boards"
		pruneLabel = "Prune preview skipped (not deleted)"
	}

	var lines []string
	lines = append(lines, cause.Error())
	if len(applied) > 0 {
		names := make([]string, 0, len(applied))
		for _, entry := range applied {
			names = append(names, fmt.Sprintf("%s (rev %d)", entry.Name, entry.Revision))
		}
		lines = append(lines, fmt.Sprintf("%s: %s", doneLabel, strings.Join(names, ", ")))
	} else {
		lines = append(lines, fmt.Sprintf("%s: none", doneLabel))
	}

	unapplied := make([]string, 0, 1+len(remaining))
	unapplied = append(unapplied, failed.Dashboard.Dashboard)
	for _, item := range remaining {
		unapplied = append(unapplied, item.Dashboard.Dashboard)
	}
	lines = append(lines, fmt.Sprintf("%s: %s", pendingLabel, strings.Join(unapplied, ", ")))

	if len(pendingPrune) > 0 {
		lines = append(lines, fmt.Sprintf("%s: %s", pruneLabel, strings.Join(pendingPrune, ", ")))
	}
	return errors.New(strings.Join(lines, "\n"))
}

func formatPartialPruneError(
	applied []dashboardApplyEntry,
	pruned []string,
	failedName string,
	remaining []string,
	cause error,
) error {
	var lines []string
	lines = append(lines, fmt.Sprintf("prune dashboard %q: %v", failedName, cause))

	appliedNames := make([]string, 0, len(applied))
	for _, entry := range applied {
		appliedNames = append(appliedNames, fmt.Sprintf("%s (rev %d)", entry.Name, entry.Revision))
	}
	lines = append(lines, fmt.Sprintf("Applied boards: %s", strings.Join(appliedNames, ", ")))

	if len(pruned) > 0 {
		lines = append(lines, fmt.Sprintf("Pruned boards: %s", strings.Join(pruned, ", ")))
	} else {
		lines = append(lines, "Pruned boards: none")
	}

	unpruned := make([]string, 0, 1+len(remaining))
	unpruned = append(unpruned, failedName)
	unpruned = append(unpruned, remaining...)
	lines = append(lines, fmt.Sprintf("Unpruned boards: %s", strings.Join(unpruned, ", ")))
	return errors.New(strings.Join(lines, "\n"))
}

func writePrunePlan(out io.Writer, names []string) error {
	if _, err := fmt.Fprintln(out, "Dashboards absent from the submission that will be deleted:"); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := fmt.Fprintf(out, "  - %s\n", name); err != nil {
			return err
		}
	}
	return nil
}

func writeDashboardDiff(out io.Writer, resp client.DashboardPutResponse) error {
	if resp.DryRun {
		if _, err := fmt.Fprintf(out, "Dashboard %q (revision %d, dry run — no changes applied)\n", resp.Name, resp.Revision); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintf(out, "Applied dashboard %q (revision %d)\n", resp.Name, resp.Revision); err != nil {
			return err
		}
	}

	var rows [][]string
	for _, sec := range resp.Diff.SectionsAdded {
		rows = append(rows, []string{"section added", sec})
	}
	for _, sec := range resp.Diff.SectionsRemoved {
		rows = append(rows, []string{"section removed", sec})
	}
	for _, w := range resp.Diff.WidgetsAdded {
		rows = append(rows, []string{"widget added", formatWidgetChangeTarget(w)})
	}
	for _, w := range resp.Diff.WidgetsRemoved {
		rows = append(rows, []string{"widget removed", formatWidgetChangeTarget(w)})
	}
	for _, w := range resp.Diff.WidgetsChanged {
		rows = append(rows, []string{"widget changed", formatWidgetChangeTarget(w)})
	}

	if len(rows) == 0 {
		_, err := fmt.Fprintln(out, "No changes.")
		return err
	}
	return writeTable(out, []string{"ACTION", "TARGET"}, rows)
}

func formatWidgetChangeTarget(change client.DashboardWidgetChange) string {
	base := fmt.Sprintf("section %q row %d widget %d", change.Section, change.Row, change.Widget)
	switch {
	case change.Type != "" && change.Title != "":
		return fmt.Sprintf("%s (%s: %s)", base, change.Type, change.Title)
	case change.Type != "":
		return fmt.Sprintf("%s (%s)", base, change.Type)
	case change.Title != "":
		return fmt.Sprintf("%s (%s)", base, change.Title)
	default:
		return base
	}
}

func pluralize(singular, plural string, count int) string {
	if count == 1 {
		return singular
	}
	return plural
}
