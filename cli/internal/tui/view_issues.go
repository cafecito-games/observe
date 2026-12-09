// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type issuesState struct {
	items                []client.IssueGroup
	feedback             []client.FeedbackRecord
	selected             int
	search               string
	showFeedback         bool
	drawerOpen           bool
	detail               *client.IssueDetail
	attachmentName       string
	attachmentJSON       string
	filingPromptActive   bool
	filingGroupID        string
	filingTitle          string
	filingNote           string
	filingAllowDuplicate bool
	filingExistingRef    string
	filingInFlight       bool
}

func newIssuesState() issuesState {
	return issuesState{}
}

func (m *Model) clampIssuesSelection() {
	if m.issues.showFeedback {
		m.issues.selected = clampSelection(m.issues.selected, len(m.issues.feedback))
	} else {
		m.issues.selected = clampSelection(m.issues.selected, len(m.issues.items))
	}
}

func (m Model) loadIssuesTabCmd() tea.Cmd {
	if m.issues.showFeedback {
		return m.loadFeedbackCmd()
	}
	return m.loadIssuesCmd()
}

func (m Model) loadIssuesCmd() tea.Cmd {
	source := m.source
	query := client.IssueQuery{
		Project: m.project,
		Service: m.service,
		Search:  m.issues.search,
		Limit:   100,
	}
	return func() tea.Msg {
		if source == nil {
			return issuesLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := source.ListIssues(ctx, query)
		return issuesLoadedMsg{issues: issues, err: err}
	}
}

func (m Model) loadFeedbackCmd() tea.Cmd {
	source := m.source
	from, to, _ := m.timeWindow()
	query := client.FeedbackQuery{
		Project: m.project,
		From:    from,
		To:      to,
		Search:  m.issues.search,
		Limit:   100,
	}
	return func() tea.Msg {
		if source == nil {
			return feedbackLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := source.QueryFeedback(ctx, query)
		return feedbackLoadedMsg{items: items, err: err}
	}
}

func (m Model) loadIssueDetailCmd(groupID string) tea.Cmd {
	source := m.source
	return func() tea.Msg {
		if source == nil {
			return issueDetailLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		detail, err := source.GetIssue(ctx, groupID, 5)
		if err != nil {
			return issueDetailLoadedMsg{err: err}
		}
		// If the latest event omits RawPayload or Attachments, enrich via GetEvent.
		if detail != nil && len(detail.Events) > 0 && len(detail.Events[0].RawPayload) == 0 && detail.Events[0].EventID != "" {
			if full, getErr := source.GetEvent(ctx, detail.Events[0].EventID); getErr == nil && full != nil {
				detail.Events[0] = *full
			}
		}
		return issueDetailLoadedMsg{detail: detail}
	}
}

func (m Model) loadPreviewAttachmentCmd() tea.Cmd {
	if m.source == nil || m.issues.detail == nil || len(m.issues.detail.Events) == 0 {
		return nil
	}
	latest := m.issues.detail.Events[0]
	var candidate string
	for _, att := range latest.Attachments {
		lower := strings.ToLower(att.Filename)
		if lower == "bug_report.json" || lower == "telemetry.json" {
			candidate = att.Filename
			break
		}
	}
	if candidate == "" {
		for _, att := range latest.Attachments {
			if strings.HasSuffix(strings.ToLower(att.Filename), ".json") {
				candidate = att.Filename
				break
			}
		}
	}
	if candidate == "" {
		return nil
	}

	source := m.source
	eventID := latest.EventID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, data, err := source.GetAttachment(ctx, eventID, candidate)
		return attachmentLoadedMsg{
			eventID:  eventID,
			filename: candidate,
			data:     data,
			err:      err,
		}
	}
}

func (m Model) updateSelectedIssueStatus(status client.IssueStatus) (tea.Model, tea.Cmd) {
	if len(m.issues.items) == 0 || m.issues.selected >= len(m.issues.items) || m.source == nil {
		return m, nil
	}
	groupID := m.issues.items[m.issues.selected].GroupID
	source := m.source
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := source.UpdateIssueStatus(ctx, groupID, status)
		return issueUpdatedMsg{issue: updated, err: err}
	}
}

func (m Model) openGitHubFilingPrompt() (tea.Model, tea.Cmd) {
	if m.issues.filingInFlight {
		return m, nil
	}
	if m.offline {
		m.statusMsg = "Offline archive mode (cannot file GitHub issues)"
		return m, nil
	}
	if m.source == nil {
		return m, nil
	}

	var target *client.IssueGroup
	if m.issues.drawerOpen && m.issues.detail != nil {
		issueCopy := m.issues.detail.Issue
		target = &issueCopy
	} else if len(m.issues.items) > 0 && m.issues.selected < len(m.issues.items) {
		issueCopy := m.issues.items[m.issues.selected]
		target = &issueCopy
	}
	if target == nil || strings.TrimSpace(target.GroupID) == "" {
		return m, nil
	}

	m.issues.filingPromptActive = true
	m.issues.filingGroupID = target.GroupID
	m.issues.filingTitle = target.Title
	m.issues.filingNote = ""
	m.issues.filingAllowDuplicate = false
	m.issues.filingExistingRef = ""
	if len(target.GitHubIssues) > 0 {
		m.issues.filingExistingRef = formatTUIGitHubLink(target.GitHubIssues[0])
	}
	m.lastErr = ""
	return m, nil
}

func (m Model) handleGitHubFilingKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.issues.filingPromptActive = false
		m.issues.filingNote = ""
		m.issues.filingAllowDuplicate = false
		m.statusMsg = "GitHub filing cancelled"
		return m, nil
	case tea.KeyCtrlD:
		m.issues.filingAllowDuplicate = !m.issues.filingAllowDuplicate
		return m, nil
	case tea.KeyEnter:
		groupID := m.issues.filingGroupID
		note := strings.TrimSpace(m.issues.filingNote)
		allowDuplicate := m.issues.filingAllowDuplicate
		m.issues.filingPromptActive = false
		m.issues.filingNote = ""
		m.issues.filingAllowDuplicate = false
		m.issues.filingInFlight = true
		m.lastErr = ""
		m.statusMsg = "Filing GitHub issue..."
		return m, m.fileIssueGitHubIssueCmd(groupID, note, allowDuplicate)
	case tea.KeyBackspace:
		runes := []rune(m.issues.filingNote)
		if len(runes) > 0 {
			m.issues.filingNote = string(runes[:len(runes)-1])
		}
		return m, nil
	case tea.KeySpace:
		m.issues.filingNote += " "
		return m, nil
	case tea.KeyRunes:
		m.issues.filingNote += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m Model) fileIssueGitHubIssueCmd(groupID, note string, allowDuplicate bool) tea.Cmd {
	source := m.source
	return func() tea.Msg {
		if source == nil {
			return issueGitHubFiledMsg{groupID: groupID, err: errors.New("data source is unavailable")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := source.CreateIssueGitHubIssue(ctx, groupID, client.CreateIssueGitHubIssueRequest{
			AdditionalNotes: note,
			AllowDuplicate:  allowDuplicate,
		})
		if err != nil {
			return issueGitHubFiledMsg{groupID: groupID, err: err}
		}
		return issueGitHubFiledMsg{groupID: groupID, response: &resp}
	}
}

func (m Model) renderIssues(width, height int) string {
	issuesTab := m.styles.subTabActive.Render("Issues")
	feedbackTab := m.styles.subTabPassive.Render("/bug Feedback")
	if m.issues.showFeedback {
		issuesTab = m.styles.subTabPassive.Render("Issues")
		feedbackTab = m.styles.subTabActive.Render("/bug Feedback")
	}
	subHeader := issuesTab + " " + feedbackTab
	if m.issues.search != "" {
		subHeader += "  " + m.styles.accent.Render("search: "+m.issues.search)
	}

	if m.issues.showFeedback {
		return m.renderFeedbackView(subHeader, width, height)
	}
	return m.renderIssuesListView(subHeader, width, height)
}

func (m Model) renderIssuesListView(subHeader string, width, height int) string {
	listHeight := max(height-6, 6)
	if m.issues.drawerOpen {
		listHeight = max(height/2-3, 4)
	}

	lines := []string{
		subHeader,
		m.styles.tableHeader.Render(fmt.Sprintf("%-10s %-5s %6s %-12s %-10s %s", "STATUS", "LVL", "COUNT", "SERVICE", "LAST SEEN", "TITLE")),
	}
	if len(m.issues.items) == 0 {
		lines = append(lines, m.styles.muted.Render("No grouped issues found."))
	} else {
		start := 0
		if m.issues.selected >= listHeight {
			start = m.issues.selected - listHeight + 1
		}
		end := min(start+listHeight, len(m.issues.items))
		titleWidth := max(width-52, 16)
		for i := start; i < end; i++ {
			iss := m.issues.items[i]
			seen := iss.LastSeen.UTC().Format("01-02 15:04")
			plain := fmt.Sprintf("%-10s %-5s %6d %-12s %-10s %s",
				truncateText(string(iss.Status), 10),
				truncateText(strings.ToUpper(iss.Level), 5),
				iss.EventCount,
				truncateText(iss.Service, 12),
				truncateText(seen, 10),
				truncateText(iss.Title, titleWidth),
			)
			if i == m.issues.selected {
				lines = append(lines, m.styles.rowSelected.Render(plain))
			} else {
				statusStyled := m.formatIssueStatusBadge(iss.Status)
				styled := fmt.Sprintf("%s %s %6d %-12s %-10s %s",
					statusStyled,
					formatLevelBadge(m.styles, iss.Level),
					iss.EventCount,
					truncateText(iss.Service, 12),
					m.styles.muted.Render(fmt.Sprintf("%-10s", truncateText(seen, 10))),
					truncateText(iss.Title, titleWidth),
				)
				lines = append(lines, styled)
			}
		}
	}

	out := []string{m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))}
	if m.issues.filingPromptActive {
		out = append(out, m.renderIssueGitHubFilingPrompt(width))
	}
	if m.issues.drawerOpen && m.issues.detail != nil {
		out = append(out, m.renderIssueDetailDrawer(width))
	}
	return strings.Join(out, "\n")
}

func (m Model) renderIssueGitHubFilingPrompt(width int) string {
	promptLines := []string{
		m.styles.panelTitle.Render("File GitHub Issue: "+m.issues.filingGroupID) + "  " +
			m.styles.muted.Render(truncateText(m.issues.filingTitle, max(width-38, 16))),
	}
	if m.issues.filingExistingRef != "" {
		dupState := "off"
		if m.issues.filingAllowDuplicate {
			dupState = "on"
		}
		promptLines = append(promptLines, m.styles.warnBadge.Render(
			fmt.Sprintf("Already linked: %s  (ctrl+d allow duplicate: %s)", m.issues.filingExistingRef, dupState),
		))
	}
	promptLines = append(promptLines,
		m.styles.rowNormal.Render("Note (optional): "+m.issues.filingNote+"▌"),
		m.styles.muted.Render("enter confirm & file · esc cancel · ctrl+d toggle duplicate"),
	)
	return m.styles.searchBar.Width(width).Render(strings.Join(promptLines, "\n"))
}

func (m Model) renderIssueDetailDrawer(width int) string {
	detail := m.issues.detail
	iss := detail.Issue
	lines := []string{
		m.styles.panelTitle.Render("Issue "+iss.GroupID) + "  " + m.formatIssueStatusBadge(iss.Status) + "  " + m.styles.muted.Render("(x resolve · i ignore · g github · esc close)"),
		m.styles.rowNormal.Render("title:   " + iss.Title),
	}
	if iss.Culprit != "" {
		lines = append(lines, m.styles.muted.Render("culprit: "+iss.Culprit))
	}
	for index, link := range iss.GitHubIssues {
		prefix := "github:  "
		if index > 0 {
			prefix = "         "
		}
		lines = append(lines, m.styles.accent.Render(prefix+formatTUIGitHubLink(link)))
	}

	if len(detail.Events) > 0 {
		ev := detail.Events[0]
		lines = append(lines, m.styles.muted.Render(fmt.Sprintf("latest event: %s  release:%s  env:%s", ev.EventID, ev.Release, ev.Environment)))

		if len(ev.Tags) > 0 {
			lines = append(lines, m.styles.tableHeader.Render("tags: ")+truncateText(formatLabels(ev.Tags), max(width-12, 20)))
		}

		frames, breadcrumbs := parseSentryEventDetails(ev.RawPayload)
		if len(frames) > 0 {
			lines = append(lines, m.styles.tableHeader.Render("stacktrace:"))
			for i, frame := range frames {
				if i >= 6 {
					lines = append(lines, m.styles.muted.Render(fmt.Sprintf("  … +%d more frames", len(frames)-6)))
					break
				}
				lines = append(lines, "  "+truncateText(frame, max(width-8, 20)))
			}
		}
		if len(breadcrumbs) > 0 {
			lines = append(lines, m.styles.tableHeader.Render("breadcrumbs:"))
			for i, bc := range breadcrumbs {
				if i >= 4 {
					break
				}
				lines = append(lines, "  "+m.styles.muted.Render(truncateText(bc, max(width-8, 20))))
			}
		}
		if len(ev.Attachments) > 0 {
			attNames := make([]string, len(ev.Attachments))
			for i, att := range ev.Attachments {
				attNames[i] = fmt.Sprintf("%s (%s)", att.Filename, charts.FormatValue(float64(att.SizeBytes), "bytes"))
			}
			lines = append(lines, m.styles.tableHeader.Render("attachments: ")+strings.Join(attNames, ", "))
		}
		if m.issues.attachmentName != "" && m.issues.attachmentJSON != "" {
			lines = append(lines, m.styles.accent.Render("preview "+m.issues.attachmentName+":"))
			previewLines := strings.Split(m.issues.attachmentJSON, "\n")
			if len(previewLines) > 8 {
				previewLines = append(previewLines[:8], "  …")
			}
			for _, pl := range previewLines {
				lines = append(lines, "  "+truncateText(pl, max(width-8, 20)))
			}
		}
	}

	return m.styles.drawer.Width(width).Render(strings.Join(lines, "\n"))
}

func (m Model) renderFeedbackView(subHeader string, width, height int) string {
	listHeight := max(height-6, 6)
	if m.issues.drawerOpen {
		listHeight = max(height/2-3, 4)
	}

	lines := []string{
		subHeader,
		m.styles.tableHeader.Render(fmt.Sprintf("%-12s %-14s %-10s %-10s %s", "TIME", "PLAYER", "RELEASE", "EVENT", "MESSAGE")),
	}
	if len(m.issues.feedback) == 0 {
		lines = append(lines, m.styles.muted.Render("No /bug player feedback in window."))
	} else {
		start := 0
		if m.issues.selected >= listHeight {
			start = m.issues.selected - listHeight + 1
		}
		end := min(start+listHeight, len(m.issues.feedback))
		msgWidth := max(width-54, 16)
		for i := start; i < end; i++ {
			fb := m.issues.feedback[i]
			ts := fb.Timestamp.UTC().Format("01-02 15:04")
			row := fmt.Sprintf("%-12s %-14s %-10s %-10s %s",
				ts,
				truncateText(fb.Name, 14),
				truncateText(fb.Release, 10),
				truncateText(fb.AssociatedEventID, 10),
				truncateText(fb.Message, msgWidth),
			)
			if i == m.issues.selected {
				lines = append(lines, m.styles.rowSelected.Render(row))
			} else {
				lines = append(lines, m.styles.rowNormal.Render(row))
			}
		}
	}

	out := []string{m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))}
	if m.issues.drawerOpen && len(m.issues.feedback) > 0 && m.issues.selected < len(m.issues.feedback) {
		fb := m.issues.feedback[m.issues.selected]
		drawerLines := []string{
			m.styles.panelTitle.Render("Player /bug Feedback " + fb.ID),
			m.styles.muted.Render(fmt.Sprintf("player=%s  release=%s  env=%s  event=%s", fb.Name, fb.Release, fb.Environment, fb.AssociatedEventID)),
			m.styles.rowNormal.Render("message: " + fb.Message),
		}
		if len(fb.Payload) > 0 {
			drawerLines = append(drawerLines, m.styles.tableHeader.Render("payload:"), prettyJSONOrRaw(fb.Payload))
		}
		out = append(out, m.styles.drawer.Width(width).Render(strings.Join(drawerLines, "\n")))
	}
	return strings.Join(out, "\n")
}

func (m Model) formatIssueStatusBadge(status client.IssueStatus) string {
	padded := fmt.Sprintf("%-10s", truncateText(string(status), 10))
	switch status {
	case client.IssueStatusResolved:
		return m.styles.okBadge.Render(padded)
	case client.IssueStatusIgnored:
		return m.styles.muted.Render(padded)
	default:
		return m.styles.errBadge.Render(padded)
	}
}

func parseSentryEventDetails(raw json.RawMessage) ([]string, []string) {
	if len(raw) == 0 {
		return nil, nil
	}
	var doc struct {
		Exception struct {
			Values []struct {
				Type       string `json:"type"`
				Value      string `json:"value"`
				Stacktrace struct {
					Frames []struct {
						Filename string `json:"filename"`
						Function string `json:"function"`
						Lineno   int    `json:"lineno"`
						InApp    bool   `json:"in_app"`
					} `json:"frames"`
				} `json:"stacktrace"`
			} `json:"values"`
		} `json:"exception"`
		Breadcrumbs struct {
			Values []struct {
				Category string `json:"category"`
				Message  string `json:"message"`
				Level    string `json:"level"`
			} `json:"values"`
		} `json:"breadcrumbs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil
	}

	var frames []string
	for _, ex := range doc.Exception.Values {
		if ex.Type != "" || ex.Value != "" {
			frames = append(frames, fmt.Sprintf("%s: %s", ex.Type, ex.Value))
		}
		list := slices.Clone(ex.Stacktrace.Frames)
		slices.Reverse(list)
		for _, f := range list {
			marker := " "
			if f.InApp {
				marker = "*"
			}
			frames = append(frames, fmt.Sprintf("%s %s (%s:%d)", marker, f.Function, f.Filename, f.Lineno))
		}
	}

	var breadcrumbs []string
	for _, bc := range doc.Breadcrumbs.Values {
		if bc.Category == "" && bc.Message == "" {
			continue
		}
		breadcrumbs = append(breadcrumbs, fmt.Sprintf("[%s] %s", bc.Category, bc.Message))
	}
	return frames, breadcrumbs
}

func prettyJSONOrRaw(data []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err == nil {
		return buf.String()
	}
	return string(data)
}

func formatTUIGitHubLink(link client.IssueGitHubLink) string {
	ref := ""
	switch {
	case strings.TrimSpace(link.Repo) != "" && link.IssueNumber > 0:
		ref = fmt.Sprintf("%s#%d", link.Repo, link.IssueNumber)
	case link.IssueNumber > 0:
		ref = fmt.Sprintf("#%d", link.IssueNumber)
	}
	urlText := strings.TrimSpace(link.HTMLURL)
	switch {
	case ref != "" && urlText != "":
		return fmt.Sprintf("%s (%s)", ref, urlText)
	case ref != "":
		return ref
	default:
		return urlText
	}
}

func appendUniqueGitHubLink(existing []client.IssueGitHubLink, added client.IssueGitHubLink) []client.IssueGitHubLink {
	for _, item := range existing {
		if (added.ID > 0 && item.ID == added.ID) ||
			(strings.EqualFold(item.Repo, added.Repo) && item.IssueNumber == added.IssueNumber && added.IssueNumber > 0) {
			return existing
		}
	}
	return append(existing, added)
}

func formatTUIGitHubFilingError(err error) string {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
		message := strings.TrimSpace(apiErr.Message)
		lower := strings.ToLower(message)
		if strings.Contains(lower, "already linked") || strings.Contains(lower, "allow_duplicate") || strings.Contains(lower, "duplicate") {
			return message + " (press g then ctrl+d to allow duplicate)"
		}
		if message != "" {
			return message
		}
	}
	return err.Error()
}
