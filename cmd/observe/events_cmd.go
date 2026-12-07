// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/internal/model"
)

func (app *cliApp) newEventsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "events",
		Short: "Inspect full error events and download event attachments",
	}
	cmd.AddCommand(
		app.newEventsGetCommand(),
		app.newEventsAttachmentCommand(),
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

func formatExceptionSummary(event *model.EventRecord) string {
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
