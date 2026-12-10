// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func (app *cliApp) newEventsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "events",
		Short: "Inspect full error events, download attachments, and repair native symbolication",
	}
	cmd.AddCommand(
		app.newEventsGetCommand(),
		app.newEventsAttachmentCommand(),
		app.newEventsResymbolicateCommand(),
		app.newEventsDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newEventsGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <event_id>",
		Short: "Fetch full event details, payload, and attachment metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			eventID := strings.TrimSpace(args[0])
			if eventID == "" {
				return usageError("event_id is required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				event, err := backend.GetEvent(cmd.Context(), eventID)
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, event)
				}

				out := cmd.OutOrStdout()
				rows := [][]string{
					{"Event ID", event.EventID},
					{"Group ID", nonEmptyOrDash(event.GroupID)},
					{"Project", nonEmptyOrDash(event.ProjectID)},
					{"Timestamp", formatTimeShort(event.Timestamp)},
					{"Level", strings.ToUpper(event.Level)},
					{"Title", nonEmptyOrDash(event.Title)},
					{"Culprit", nonEmptyOrDash(event.Culprit)},
					{"Exception", formatExceptionSummary(event)},
					{"Service", nonEmptyOrDash(event.Service)},
					{"Server", nonEmptyOrDash(event.ServerID)},
					{"Environment", nonEmptyOrDash(event.Environment)},
					{"Release", nonEmptyOrDash(event.Release)},
					{"Trace ID", nonEmptyOrDash(event.TraceID)},
					{"Tags", formatLabels(event.Tags)},
				}
				if err := writeTable(out, []string{"FIELD", "VALUE"}, rows); err != nil {
					return runtimeError(err)
				}

				if len(event.Attachments) > 0 {
					_, _ = fmt.Fprintln(out)
					attRows := make([][]string, 0, len(event.Attachments))
					for _, att := range event.Attachments {
						attRows = append(attRows, []string{
							att.Filename,
							nonEmptyOrDash(att.ContentType),
							formatBytesHuman(att.SizeBytes),
							att.SHA256,
						})
					}
					if err := writeTable(out, []string{"ATTACHMENT", "CONTENT_TYPE", "SIZE", "SHA256"}, attRows); err != nil {
						return runtimeError(err)
					}
				}

				if len(event.RawPayload) > 0 {
					var pretty bytes.Buffer
					if indentErr := json.Indent(&pretty, event.RawPayload, "", "  "); indentErr == nil {
						_, _ = fmt.Fprintf(out, "\nPayload:\n%s\n", pretty.String())
					} else {
						_, _ = fmt.Fprintf(out, "\nPayload:\n%s\n", string(event.RawPayload))
					}
				}
				return nil
			})
		},
	}
}

func (app *cliApp) newEventsAttachmentCommand() *cobra.Command {
	var outputPath string

	cmd := &cobra.Command{
		Use:   "attachment <event_id> <filename>",
		Short: "Download a raw event attachment (e.g. bug_report.json, telemetry.json, minidump)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			eventID := strings.TrimSpace(args[0])
			filename := strings.TrimSpace(args[1])
			if eventID == "" || filename == "" {
				return usageError("event_id and filename are required")
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				meta, data, err := backend.GetAttachment(cmd.Context(), eventID, filename)
				if err != nil {
					return runtimeError(err)
				}

				dst := strings.TrimSpace(outputPath)
				if dst != "" && dst != "-" {
					if mkErr := os.MkdirAll(filepath.Dir(dst), 0o755); mkErr != nil {
						return runtimeError(fmt.Errorf("create output directory for %q: %w", dst, mkErr))
					}
					if writeErr := os.WriteFile(dst, data, 0o600); writeErr != nil {
						return runtimeError(fmt.Errorf("write attachment to %q: %w", dst, writeErr))
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, map[string]any{
							"attachment":  meta,
							"output_path": dst,
							"bytes":       len(data),
						})
					}
					_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Saved %s (%s, sha256=%s) to %s\n", meta.Filename, formatBytesHuman(int64(len(data))), meta.SHA256, dst)
					return runtimeError(writeErr)
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, map[string]any{
						"attachment":  meta,
						"bytes":       len(data),
						"data_base64": base64.StdEncoding.EncodeToString(data),
					})
				}

				_, writeErr := cmd.OutOrStdout().Write(data)
				return runtimeError(writeErr)
			})
		},
	}

	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "Write attachment bytes to file path (defaults to stdout)")
	return cmd
}

func formatExceptionSummary(event *client.EventRecord) string {
	if event.ExceptionType == "" && event.ExceptionValue == "" {
		return "-"
	}
	if event.ExceptionType != "" && event.ExceptionValue != "" {
		return event.ExceptionType + ": " + event.ExceptionValue
	}
	if event.ExceptionType != "" {
		return event.ExceptionType
	}
	return event.ExceptionValue
}

func (app *cliApp) newEventsResymbolicateCommand() *cobra.Command {
	var (
		project  string
		release  string
		statuses []string
		dryRun   bool
		yes      bool
	)

	cmd := &cobra.Command{
		Use:   "resymbolicate",
		Short: "Re-run native symbolication and fingerprinting on stored unsymbolicated events",
		Long: "Triggers server-side repair symbolication and re-fingerprinting for stored native events whose " +
			"symbolication status is missing_symbols, partial, or failed. Already-symbolicated events are untouched.\n\n" +
			"Re-fingerprinting may move events into new issue groups and leave old groups abandoned (requiring manual " +
			"reconciliation of any linked GitHub issues). Interactive confirmation is required unless --yes or --dry-run is set.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			parsedStatuses, err := parseResymbolicateStatuses(statuses)
			if err != nil {
				return err
			}

			return app.withAuthenticatedBackend(cmd, func(backend cliBackend) error {
				if !dryRun && !yes {
					if !app.isInteractiveInput(cmd.InOrStdin()) {
						return runtimeError(errors.New(
							"resymbolicate modifies stored issue group assignments; pass --yes to confirm on non-interactive stdin (or --dry-run to preview)",
						))
					}

					promptOut := cmd.ErrOrStderr()
					if _, writeErr := fmt.Fprintf(
						promptOut,
						"Resymbolicating events may reassign issue groups and leave existing groups abandoned (requiring manual GitHub link reconciliation). Continue? [y/N]: ",
					); writeErr != nil {
						return runtimeError(writeErr)
					}

					confirmed, confirmErr := readConfirmation(cmd.InOrStdin())
					if confirmErr != nil {
						return runtimeError(confirmErr)
					}
					if !confirmed {
						_, _ = fmt.Fprintln(promptOut)
						return runtimeError(errors.New("resymbolication aborted"))
					}
				}

				result, err := backend.ResymbolicateEvents(cmd.Context(), client.ResymbolicateEventsRequest{
					Project:  strings.TrimSpace(project),
					Release:  strings.TrimSpace(release),
					Statuses: parsedStatuses,
					DryRun:   dryRun,
				})
				if err != nil {
					return runtimeError(err)
				}
				if result.AbandonedGroups == nil {
					result.AbandonedGroups = []string{}
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, result)
				}

				out := cmd.OutOrStdout()
				rows := [][]string{
					{"Mode", resymbolicateModeLabel(result.DryRun)},
					{"Events Scanned", strconv.Itoa(result.EventsScanned)},
					{"Events Resymbolicated", strconv.Itoa(result.EventsResymbolicated)},
					{"Events Moved", strconv.Itoa(result.EventsMoved)},
					{"Unchanged", strconv.Itoa(result.Unchanged)},
					{"Abandoned Groups", strconv.Itoa(len(result.AbandonedGroups))},
				}
				if err := writeTable(out, []string{"METRIC", "VALUE"}, rows); err != nil {
					return runtimeError(err)
				}

				if len(result.AbandonedGroups) > 0 {
					_, _ = fmt.Fprintln(out)
					groupRows := make([][]string, 0, len(result.AbandonedGroups))
					for _, groupID := range result.AbandonedGroups {
						groupRows = append(groupRows, []string{groupID})
					}
					if err := writeTable(out, []string{"ABANDONED_GROUP_ID"}, groupRows); err != nil {
						return runtimeError(err)
					}
					_, _ = fmt.Fprintln(out, "\nNote: check any GitHub issue links pointing to the abandoned group(s) above and reconcile them manually.")
				}
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter events by project ID or slug")
	cmd.Flags().StringVar(&release, "release", "", "Filter events by release version")
	cmd.Flags().StringSliceVar(&statuses, "status", nil, "Repairable symbolication statuses to include (missing_symbols, partial, failed)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview resymbolication without modifying stored events or issue groups")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func parseResymbolicateStatuses(rawValues []string) ([]client.SymbolicationStatus, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}
	parsed := make([]client.SymbolicationStatus, 0, len(rawValues))
	for _, raw := range rawValues {
		normalized := client.SymbolicationStatus(strings.ToLower(strings.TrimSpace(raw)))
		switch normalized {
		case client.SymbolicationStatusMissingSymbols,
			client.SymbolicationStatusPartial,
			client.SymbolicationStatusFailed:
			parsed = append(parsed, normalized)
		default:
			return nil, usageError("invalid --status %q: must be one of missing_symbols, partial, failed", raw)
		}
	}
	return parsed, nil
}

func resymbolicateModeLabel(dryRun bool) string {
	if dryRun {
		return "dry-run"
	}
	return "applied"
}

func (app *cliApp) isInteractiveInput(input io.Reader) bool {
	if app.isInputTTY != nil {
		return app.isInputTTY(input)
	}
	file, ok := input.(*os.File)
	if !ok || file == nil {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
