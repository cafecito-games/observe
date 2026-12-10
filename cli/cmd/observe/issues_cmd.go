// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

const maxNoteFileBytes = 256 << 10 // 256 KiB

func (app *cliApp) newIssuesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issues",
		Short: "Inspect and manage grouped error issues",
	}
	cmd.AddCommand(
		app.newIssuesListCommand(),
		app.newIssuesGetCommand(),
		app.newIssuesGitHubCommand(),
		app.newIssuesStatusCommand("resolve", "Mark an issue as resolved", client.IssueStatusResolved),
		app.newIssuesStatusCommand("ignore", "Mark an issue as ignored", client.IssueStatusIgnored),
		app.newIssuesStatusCommand("reopen", "Reopen an issue as unresolved", client.IssueStatusUnresolved),
		app.newIssuesDeleteCommand(),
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
						formatIssueGitHubSummary(issue.GitHubIssues),
						formatTimeShort(issue.LastSeen),
						truncateString(issue.Title, 72),
					})
				}
				return runtimeError(writeTable(out, []string{"GROUP_ID", "STATUS", "LEVEL", "EVENTS", "SERVICE", "GITHUB", "LAST_SEEN", "TITLE"}, rows))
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
				for index, link := range issue.GitHubIssues {
					label := "GitHub"
					if index > 0 {
						label = ""
					}
					metaRows = append(metaRows, []string{label, formatIssueGitHubLink(link)})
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

func (app *cliApp) newIssuesGitHubCommand() *cobra.Command {
	var (
		preview        bool
		dryRun         bool
		events         int
		repo           string
		title          string
		labels         []string
		assignees      []string
		note           string
		noteFile       string
		allowDuplicate bool
	)

	cmd := &cobra.Command{
		Use:   "github <group_id>",
		Short: "Preview or file an agent-ready GitHub issue for an Observe issue",
		Long: "Builds a scrubbed, agent-ready diagnostic report for an Observe issue group and files\n" +
			"a GitHub issue via observe-server, or prints the Markdown report with --preview / --dry-run.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			groupID := strings.TrimSpace(args[0])
			if groupID == "" {
				return usageError("group_id is required")
			}
			if events < 0 {
				return usageError("--events must be non-negative")
			}
			if cmd.Flags().Changed("note") && cmd.Flags().Changed("note-file") {
				return usageError("--note and --note-file cannot be used together")
			}

			noteText := note
			if cmd.Flags().Changed("note-file") {
				loadedNote, err := readNoteFile(cmd.InOrStdin(), noteFile)
				if err != nil {
					return err
				}
				noteText = loadedNote
			}

			isPreview := preview || dryRun
			if isPreview {
				return app.withBackend(cmd, func(backend cliBackend) error {
					bundle, err := backend.GetIssueDiagnosticBundle(cmd.Context(), groupID, &client.DiagnosticBundleOptions{
						EventLimit: events,
						Note:       noteText,
					})
					if err != nil {
						return runtimeError(err)
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, bundle)
					}
					out := cmd.OutOrStdout()
					if _, writeErr := io.WriteString(out, bundle.Markdown); writeErr != nil {
						return runtimeError(writeErr)
					}
					if bundle.Markdown != "" && !strings.HasSuffix(bundle.Markdown, "\n") {
						if _, writeErr := fmt.Fprintln(out); writeErr != nil {
							return runtimeError(writeErr)
						}
					}
					return nil
				})
			}

			if cmd.Flags().Changed("events") && events > 0 {
				return usageError("--events is only supported with --preview or --dry-run")
			}

			var validatedRepo string
			if strings.TrimSpace(repo) != "" {
				parsedRepo, err := validateGitHubRepoArg(repo)
				if err != nil {
					return err
				}
				validatedRepo = parsedRepo
			}

			var requestLabels []string
			if cmd.Flags().Changed("label") {
				normalizedLabels, err := normalizeNonEmptyFlagValues(labels, "--label")
				if err != nil {
					return err
				}
				requestLabels = normalizedLabels
			}

			var requestAssignees []string
			if cmd.Flags().Changed("assignee") {
				normalizedAssignees, err := normalizeNonEmptyFlagValues(assignees, "--assignee")
				if err != nil {
					return err
				}
				requestAssignees = normalizedAssignees
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				resp, err := backend.CreateIssueGitHubIssue(cmd.Context(), groupID, client.CreateIssueGitHubIssueRequest{
					Repo:            validatedRepo,
					Title:           strings.TrimSpace(title),
					Labels:          requestLabels,
					Assignees:       requestAssignees,
					AdditionalNotes: noteText,
					AllowDuplicate:  allowDuplicate,
				})
				if err != nil {
					return runtimeError(formatIssueGitHubFilingError(err))
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, resp)
				}
				out := cmd.OutOrStdout()
				_, writeErr := fmt.Fprintf(out, "Filed GitHub issue %s#%d\n%s\n", resp.Repo, resp.IssueNumber, resp.HTMLURL)
				return runtimeError(writeErr)
			})
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&preview, "preview", false, "Preview the rendered Markdown diagnostic report without creating a GitHub issue")
	flags.BoolVar(&dryRun, "dry-run", false, "Alias for --preview: render the diagnostic report without creating a GitHub issue")
	flags.IntVar(&events, "events", 0, "Maximum number of recent events to inspect in preview mode")
	flags.StringVar(&repo, "repo", "", "Target GitHub repository in owner/repo form (overrides project default)")
	flags.StringVar(&title, "title", "", "Custom GitHub issue title (overrides suggested title)")
	flags.StringArrayVar(&labels, "label", nil, "GitHub issue label (repeatable; overrides project defaults)")
	flags.StringArrayVar(&assignees, "assignee", nil, "GitHub assignee username (repeatable; overrides project defaults)")
	flags.StringVar(&note, "note", "", "Additional triage note to include near the top of the report")
	flags.StringVar(&noteFile, "note-file", "", "Path to a UTF-8 file containing additional triage notes ('-' reads from stdin)")
	flags.BoolVar(&allowDuplicate, "allow-duplicate", false, "Allow filing another GitHub issue even if one is already linked")
	return cmd
}

func readNoteFile(stdin io.Reader, path string) (string, error) {
	trimmedPath := strings.TrimSpace(path)
	if trimmedPath == "" {
		return "", usageError("--note-file path must not be empty")
	}

	var reader io.Reader
	if trimmedPath == "-" {
		if stdin == nil {
			return "", usageError("cannot read --note-file from empty stdin")
		}
		reader = stdin
	} else {
		file, err := os.Open(trimmedPath)
		if err != nil {
			return "", runtimeError(fmt.Errorf("read --note-file %q: %w", trimmedPath, err))
		}
		defer func() {
			_ = file.Close()
		}()
		reader = file
	}

	raw, err := io.ReadAll(io.LimitReader(reader, maxNoteFileBytes+1))
	if err != nil {
		return "", runtimeError(fmt.Errorf("read --note-file %q: %w", trimmedPath, err))
	}
	if len(raw) > maxNoteFileBytes {
		return "", usageError("--note-file exceeds maximum size of %d bytes", maxNoteFileBytes)
	}
	if !utf8.Valid(raw) {
		return "", usageError("--note-file %q must be valid UTF-8 text", trimmedPath)
	}
	return string(raw), nil
}

func formatIssueGitHubFilingError(err error) error {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
		return err
	}

	message := strings.TrimSpace(apiErr.Message)
	lower := strings.ToLower(message)
	if isDuplicateGitHubIssueConflict(lower) {
		cleaned := stripDuplicateAPISuffix(message)
		if cleaned == "" {
			return errors.New("a GitHub issue is already linked to this Observe issue; re-run with --allow-duplicate to file another issue")
		}
		return fmt.Errorf("%s; re-run with --allow-duplicate to file another issue", cleaned)
	}
	if strings.Contains(lower, "not connected") || strings.Contains(lower, "expired") || strings.Contains(lower, "reconnect") {
		return fmt.Errorf("%s (run 'observe github connect' to authorize GitHub)", message)
	}
	return err
}

func isDuplicateGitHubIssueConflict(lowerMessage string) bool {
	return strings.Contains(lowerMessage, "already linked") ||
		strings.Contains(lowerMessage, "allow_duplicate") ||
		strings.Contains(lowerMessage, "duplicate") ||
		strings.Contains(lowerMessage, "https://") ||
		strings.Contains(lowerMessage, "http://")
}

func stripDuplicateAPISuffix(message string) string {
	const suffix = "; set allow_duplicate=true to file another issue"
	if len(message) >= len(suffix) && strings.EqualFold(message[len(message)-len(suffix):], suffix) {
		return strings.TrimSpace(message[:len(message)-len(suffix)])
	}
	return message
}

func formatIssueGitHubSummary(links []client.IssueGitHubLink) string {
	if len(links) == 0 {
		return "-"
	}
	first := formatIssueGitHubRef(links[0])
	if len(links) == 1 {
		return first
	}
	return fmt.Sprintf("%s (+%d)", first, len(links)-1)
}

func formatIssueGitHubRef(link client.IssueGitHubLink) string {
	if strings.TrimSpace(link.Repo) != "" && link.IssueNumber > 0 {
		return fmt.Sprintf("%s#%d", link.Repo, link.IssueNumber)
	}
	if link.IssueNumber > 0 {
		return fmt.Sprintf("#%d", link.IssueNumber)
	}
	return nonEmptyOrDash(link.HTMLURL)
}

func formatIssueGitHubLink(link client.IssueGitHubLink) string {
	reference := formatIssueGitHubRef(link)
	urlText := strings.TrimSpace(link.HTMLURL)
	if urlText != "" && reference != urlText {
		return fmt.Sprintf("%s (%s)", reference, urlText)
	}
	return reference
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
