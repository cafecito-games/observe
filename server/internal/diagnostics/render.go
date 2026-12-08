// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/model"
)

type renderedSection struct {
	key       string
	title     string
	priority  int // 1 = highest (preserved last), 8 = lowest (trimmed/omitted first)
	itemCount int
	full      string
	compact   string
	current   string
	included  bool
	truncated bool
}

func buildSuggestedTitle(issue model.IssueGroup) string {
	base := normalizeSingleLine(issue.Title)
	if base == "" {
		base = "Observe issue " + issue.GroupID
	}

	service := normalizeSingleLine(issue.Service)
	title := base
	if service != "" {
		prefix := "[" + service + "]"
		if !strings.HasPrefix(strings.ToLower(base), strings.ToLower(prefix)) {
			title = prefix + " " + base
		}
	}

	return truncateRunesWithEllipsis(title, MaxGitHubTitleLength)
}

func renderMarkdown(summary model.DiagnosticBundleSummary, maxBytes int) (string, bool, []model.DiagnosticBundleSection) {
	sections := buildSections(summary)

	assembled := joinActiveSections(sections, false, maxBytes)
	if len(assembled) <= maxBytes {
		return assembled, false, exportSectionStates(sections)
	}

	// Budget exceeded: trim/omit from lowest priority (8) down to highest (1).
	order := truncationOrder(sections)

	// Pass 1: try compact variants of sections from lowest priority to priority 2.
	for _, index := range order {
		section := &sections[index]
		if !section.included || section.compact == "" || len(section.compact) >= len(section.current) {
			continue
		}
		section.current = section.compact
		section.truncated = true
		if candidate := joinActiveSections(sections, true, maxBytes); len(candidate) <= maxBytes {
			return candidate, true, exportSectionStates(sections)
		}
	}

	// Pass 2: omit lower-priority sections (priority >= 3) completely before touching critical sections.
	for _, index := range order {
		section := &sections[index]
		if !section.included || section.priority < 3 {
			continue
		}
		section.included = false
		section.truncated = true
		if candidate := joinActiveSections(sections, true, maxBytes); len(candidate) <= maxBytes {
			return candidate, true, exportSectionStates(sections)
		}
	}

	// Pass 3: shrink remaining high-priority sections (follow_up, notes, exception, summary) if still over budget.
	for _, index := range order {
		section := &sections[index]
		if !section.included {
			continue
		}
		currentDoc := joinActiveSections(sections, true, maxBytes)
		if len(currentDoc) <= maxBytes {
			return currentDoc, true, exportSectionStates(sections)
		}
		excess := len(currentDoc) - maxBytes
		targetLen := len(section.current) - excess
		if targetLen <= 64 && section.priority > 1 {
			section.included = false
			section.truncated = true
			continue
		}
		if targetLen < len(section.current) {
			section.current = hardTruncateSection(section.current, max(targetLen, 0))
			section.truncated = true
		}
	}

	finalDoc := joinActiveSections(sections, true, maxBytes)
	if len(finalDoc) > maxBytes {
		finalDoc = hardTruncateUTF8(finalDoc, maxBytes)
	}
	return finalDoc, true, exportSectionStates(sections)
}

func truncationOrder(sections []renderedSection) []int {
	indices := make([]int, len(sections))
	for index := range sections {
		indices[index] = index
	}
	slices.SortFunc(indices, func(leftIdx, rightIdx int) int {
		left := sections[leftIdx]
		right := sections[rightIdx]
		if left.priority != right.priority {
			if left.priority > right.priority {
				return -1
			}
			return 1
		}
		// Tie-break in reverse display order for deterministic trimming.
		if leftIdx > rightIdx {
			return -1
		}
		if leftIdx < rightIdx {
			return 1
		}
		return 0
	})
	return indices
}

func joinActiveSections(sections []renderedSection, truncated bool, maxBytes int) string {
	parts := make([]string, 0, len(sections)+1)
	if truncated {
		parts = append(parts, fmt.Sprintf(
			"> [!NOTE]\n> This diagnostic report was truncated to stay within the %d-byte size budget. Lower-priority sections were shortened or omitted first.",
			maxBytes,
		))
	}
	for _, section := range sections {
		if section.included && strings.TrimSpace(section.current) != "" {
			parts = append(parts, strings.TrimSpace(section.current))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n"
}

func exportSectionStates(sections []renderedSection) []model.DiagnosticBundleSection {
	exported := make([]model.DiagnosticBundleSection, 0, len(sections))
	for _, section := range sections {
		exported = append(exported, model.DiagnosticBundleSection{
			Key:       section.key,
			Title:     section.title,
			Included:  section.included,
			Truncated: section.truncated,
			ItemCount: section.itemCount,
		})
	}
	return exported
}

func buildSections(summary model.DiagnosticBundleSummary) []renderedSection {
	sections := make([]renderedSection, 0, 13)

	if summary.AdditionalNotes != "" {
		full := renderNotesSection(summary.AdditionalNotes)
		sections = append(sections, renderedSection{
			key:       "notes",
			title:     "Triage Notes",
			priority:  1,
			itemCount: 1,
			full:      full,
			current:   full,
			included:  true,
		})
	}

	summaryFull := renderSummarySection(summary)
	sections = append(sections, renderedSection{
		key:       "summary",
		title:     "Issue Summary",
		priority:  1,
		itemCount: 1,
		full:      summaryFull,
		current:   summaryFull,
		included:  true,
	})

	if summary.PrimaryEvent != nil && (len(summary.PrimaryEvent.Exceptions) > 0 || summary.PrimaryEvent.Message != "") {
		frameCount := 0
		for _, exception := range summary.PrimaryEvent.Exceptions {
			frameCount += len(exception.Frames)
		}
		itemCount := max(frameCount, len(summary.PrimaryEvent.Exceptions))
		if itemCount == 0 {
			itemCount = 1
		}
		full, compact := renderExceptionSection(summary.PrimaryEvent)
		sections = append(sections, renderedSection{
			key:       "exception",
			title:     "Exception & Stack Trace",
			priority:  2,
			itemCount: itemCount,
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if summary.Trace != nil {
		spanTotal := 0
		for _, tx := range summary.Trace.Transactions {
			spanTotal += len(tx.Spans)
		}
		itemCount := max(spanTotal, len(summary.Trace.Transactions))
		full, compact := renderTraceSection(summary.Trace)
		sections = append(sections, renderedSection{
			key:       "trace",
			title:     "Correlated Trace",
			priority:  3,
			itemCount: itemCount,
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if len(summary.CorrelatedLogs) > 0 {
		full, compact := renderLogsSection(summary.CorrelatedLogs)
		sections = append(sections, renderedSection{
			key:       "logs",
			title:     "Correlated Logs",
			priority:  4,
			itemCount: len(summary.CorrelatedLogs),
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if hasContextsData(summary.PrimaryEvent) {
		itemCount := countContextItems(summary.PrimaryEvent)
		full, compact := renderContextsSection(summary.PrimaryEvent)
		sections = append(sections, renderedSection{
			key:       "contexts",
			title:     "Request & Runtime Contexts",
			priority:  5,
			itemCount: itemCount,
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if summary.ReleaseHealth != nil || (summary.PrimaryEvent != nil && len(summary.PrimaryEvent.Tags) > 0) {
		itemCount := 0
		if summary.ReleaseHealth != nil {
			itemCount++
		}
		if summary.PrimaryEvent != nil {
			itemCount += len(summary.PrimaryEvent.Tags)
		}
		full := renderTagsAndReleaseHealthSection(summary.PrimaryEvent, summary.ReleaseHealth)
		sections = append(sections, renderedSection{
			key:       "tags",
			title:     "Tags & Release Health",
			priority:  5,
			itemCount: itemCount,
			full:      full,
			current:   full,
			included:  true,
		})
	}

	if summary.PrimaryEvent != nil && len(summary.PrimaryEvent.Breadcrumbs) > 0 {
		full, compact := renderBreadcrumbsSection(summary.PrimaryEvent.Breadcrumbs)
		sections = append(sections, renderedSection{
			key:       "breadcrumbs",
			title:     "Breadcrumbs",
			priority:  6,
			itemCount: len(summary.PrimaryEvent.Breadcrumbs),
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if len(summary.Feedback) > 0 {
		full := renderFeedbackSection(summary.Feedback)
		sections = append(sections, renderedSection{
			key:       "feedback",
			title:     "User Feedback",
			priority:  6,
			itemCount: len(summary.Feedback),
			full:      full,
			current:   full,
			included:  true,
		})
	}

	if len(summary.Attachments) > 0 {
		full, compact := renderAttachmentsSection(summary.Attachments)
		sections = append(sections, renderedSection{
			key:       "attachments",
			title:     "Attachments",
			priority:  7,
			itemCount: len(summary.Attachments),
			full:      full,
			compact:   compact,
			current:   full,
			included:  true,
		})
	}

	if len(summary.RecentEvents) > 1 {
		full := renderRecentEventsSection(summary.RecentEvents)
		sections = append(sections, renderedSection{
			key:       "recent_events",
			title:     "Recent Events",
			priority:  7,
			itemCount: len(summary.RecentEvents),
			full:      full,
			current:   full,
			included:  true,
		})
	}

	if len(summary.FollowUpCommands) > 0 {
		full := renderFollowUpSection(summary.FollowUpCommands)
		sections = append(sections, renderedSection{
			key:       "follow_up",
			title:     "Agent Follow-Up Commands",
			priority:  2,
			itemCount: len(summary.FollowUpCommands),
			full:      full,
			current:   full,
			included:  true,
		})
	}

	jsonFull := renderJSONSummarySection(summary)
	sections = append(sections, renderedSection{
		key:       "json_summary",
		title:     "Machine-Readable Summary",
		priority:  8,
		itemCount: 1,
		full:      jsonFull,
		current:   jsonFull,
		included:  true,
	})

	return sections
}

func renderNotesSection(notes string) string {
	var builder strings.Builder
	builder.WriteString("## Triage Notes\n\n")
	builder.WriteString(strings.TrimSpace(notes))
	return builder.String()
}

func renderSummarySection(summary model.DiagnosticBundleSummary) string {
	issue := summary.Issue
	projectDisplay := issue.ProjectID
	if summary.ProjectSlug != "" && summary.ProjectSlug != issue.ProjectID {
		projectDisplay = fmt.Sprintf("%s (`%s`)", summary.ProjectSlug, issue.ProjectID)
	}

	var builder strings.Builder
	builder.WriteString("## Issue Summary\n\n")
	builder.WriteString("| Field | Value |\n")
	builder.WriteString("| --- | --- |\n")
	writeTableRow(&builder, "Group ID", "`"+issue.GroupID+"`")
	writeTableRow(&builder, "Project", projectDisplay)
	writeTableRow(&builder, "Status", string(issue.Status))
	writeTableRow(&builder, "Level", strings.ToUpper(issue.Level))
	if issue.Service != "" {
		writeTableRow(&builder, "Service", "`"+issue.Service+"`")
	}
	if issue.Culprit != "" {
		writeTableRow(&builder, "Culprit", "`"+escapeInlineCode(issue.Culprit)+"`")
	}
	writeTableRow(&builder, "Total Events", fmt.Sprintf("%d (sampled %d recent)", issue.EventCount, summary.EventSampleCount))
	writeTableRow(&builder, "First Seen", formatTimestampUTC(issue.FirstSeen))
	writeTableRow(&builder, "Last Seen", formatTimestampUTC(issue.LastSeen))
	if issue.LastRelease != "" {
		writeTableRow(&builder, "Latest Release", "`"+escapeInlineCode(issue.LastRelease)+"`")
	}
	if issue.LastEnv != "" {
		writeTableRow(&builder, "Latest Environment", "`"+escapeInlineCode(issue.LastEnv)+"`")
	}
	if len(summary.AffectedServers) > 0 {
		writeTableRow(&builder, "Affected Servers", formatCodeList(summary.AffectedServers, 8))
	}
	if len(summary.AffectedEnvironments) > 0 {
		writeTableRow(&builder, "Affected Environments", formatCodeList(summary.AffectedEnvironments, 8))
	}
	if len(summary.AffectedReleases) > 0 {
		writeTableRow(&builder, "Affected Releases", formatCodeList(summary.AffectedReleases, 8))
	}
	if summary.RedactionsApplied > 0 {
		writeTableRow(&builder, "Secret Redactions", fmt.Sprintf("%d applied", summary.RedactionsApplied))
	}

	if len(summary.HourlyCounts24h) > 0 {
		var total24h int64
		parts := make([]string, 0, len(summary.HourlyCounts24h))
		for _, bucket := range summary.HourlyCounts24h {
			total24h += bucket.Count
			parts = append(parts, fmt.Sprintf("%s=%d", bucket.Hour.UTC().Format("15:00Z"), bucket.Count))
		}
		fmt.Fprintf(&builder, "\n**24h Event Distribution (%d events across %d active hours):** %s",
			total24h, len(summary.HourlyCounts24h), strings.Join(parts, ", "))
	}

	return builder.String()
}

func renderExceptionSection(event *model.DiagnosticEventSummary) (string, string) {
	var full strings.Builder
	var compact strings.Builder

	header := fmt.Sprintf("## Exception & Stack Trace\n\nLatest event: `%s` at `%s`",
		event.EventID, formatTimestampUTC(event.Timestamp))
	if event.Transaction != "" {
		header += fmt.Sprintf(" (`%s`)", escapeInlineCode(event.Transaction))
	}
	header += "\n"
	full.WriteString(header)
	compact.WriteString(header)

	if len(event.Exceptions) == 0 && event.Message != "" {
		block := "\n" + fencedBlock("text", event.Message)
		full.WriteString(block)
		compact.WriteString(block)
		return full.String(), ""
	}

	for index, exception := range event.Exceptions {
		heading := formatExceptionHeadline(exception, index)
		full.WriteString("\n" + heading + "\n")
		compact.WriteString("\n" + heading + "\n")

		if len(exception.Frames) == 0 {
			continue
		}

		inAppFrames := make([]model.DiagnosticStackFrame, 0, len(exception.Frames))
		for _, frame := range exception.Frames {
			if frame.InApp {
				inAppFrames = append(inAppFrames, frame)
			}
		}

		if len(inAppFrames) > 0 && len(exception.Frames) > 10 {
			full.WriteString("\n**In-App Frames (innermost first):**\n\n")
			full.WriteString(fencedBlock("text", formatFramesText(inAppFrames, true)))
			fmt.Fprintf(&full, "\n\n<details>\n<summary>Full stack trace (%d frames, innermost first)</summary>\n\n%s\n\n</details>",
				len(exception.Frames), fencedBlock("text", formatFramesText(exception.Frames, true)))
		} else {
			full.WriteString("\n**Stack Trace (innermost first):**\n\n")
			full.WriteString(fencedBlock("text", formatFramesText(exception.Frames, true)))
		}

		// Compact variant keeps in-app frames (or top 10 frames) without source context lines.
		compactFrames := inAppFrames
		if len(compactFrames) == 0 {
			compactFrames = exception.Frames
		}
		if len(compactFrames) > 10 {
			compactFrames = compactFrames[:10]
		}
		compact.WriteString("\n**Stack Trace (compacted, innermost first):**\n\n")
		compact.WriteString(fencedBlock("text", formatFramesText(compactFrames, false)))
		if len(compactFrames) < len(exception.Frames) {
			fmt.Fprintf(&compact, "\n\n_Showing %d of %d frames (truncated to fit size budget)._", len(compactFrames), len(exception.Frames))
		}
	}

	return full.String(), compact.String()
}

func formatExceptionHeadline(exception model.DiagnosticException, index int) string {
	label := exception.Type
	if label == "" {
		label = fmt.Sprintf("Exception #%d", index+1)
	}
	headline := fmt.Sprintf("**`%s`**", escapeInlineCode(label))
	if exception.Mechanism != "" {
		headline += fmt.Sprintf(" _(mechanism: `%s`)_", escapeInlineCode(exception.Mechanism))
	}
	if exception.Value != "" {
		headline += ": " + exception.Value
	}
	return headline
}

func formatFramesText(frames []model.DiagnosticStackFrame, includeSourceContext bool) string {
	var builder strings.Builder
	for index, frame := range frames {
		if index > 0 {
			builder.WriteString("\n")
		}
		marker := "       "
		if frame.InApp {
			marker = "[in_app]"
		}
		fn := frame.Function
		if fn == "" {
			fn = "<anonymous>"
		}
		if frame.Module != "" && !strings.HasPrefix(fn, frame.Module) {
			fn = frame.Module + "." + fn
		}
		location := frame.Filename
		if location == "" {
			location = frame.AbsPath
		}
		if location == "" {
			location = "<unknown>"
		}
		if frame.LineNumber > 0 {
			location += fmt.Sprintf(":%d", frame.LineNumber)
			if frame.ColumnNumber > 0 {
				location += fmt.Sprintf(":%d", frame.ColumnNumber)
			}
		}
		fmt.Fprintf(&builder, "#%-2d %s %s (%s)", index, marker, fn, location)

		if includeSourceContext && (frame.ContextLine != "" || len(frame.PreContext) > 0 || len(frame.PostContext) > 0) {
			startLine := frame.LineNumber - len(frame.PreContext)
			for preIdx, pre := range frame.PreContext {
				fmt.Fprintf(&builder, "\n      %5d | %s", max(startLine+preIdx, 0), pre)
			}
			if frame.ContextLine != "" {
				fmt.Fprintf(&builder, "\n    > %5d | %s", max(frame.LineNumber, 0), frame.ContextLine)
			}
			for postIdx, post := range frame.PostContext {
				fmt.Fprintf(&builder, "\n      %5d | %s", max(frame.LineNumber+1+postIdx, 0), post)
			}
		}
	}
	return builder.String()
}

func renderTraceSection(trace *model.DiagnosticTraceSummary) (string, string) {
	var full strings.Builder
	var compact strings.Builder

	header := fmt.Sprintf("## Correlated Trace\n\n- **Trace ID:** `%s`\n", trace.TraceID)
	if trace.RootTransaction != nil {
		root := trace.RootTransaction
		header += fmt.Sprintf("- **Root Transaction:** `%s` (op=`%s`, status=`%s`, duration=`%.2fms`, spans=%d)\n",
			escapeInlineCode(root.Name),
			nonEmptyOrDash(root.Op),
			nonEmptyOrDash(root.Status),
			root.DurationMs,
			root.SpanCount,
		)
	}
	header += fmt.Sprintf("- **Correlated Items:** %d transaction(s), %d trace log(s), %d related event(s)\n",
		len(trace.Transactions), trace.TraceLogCount, trace.RelatedEventCount)

	full.WriteString(header)
	compact.WriteString(header)

	if len(trace.ErrorSpans) > 0 {
		full.WriteString("\n**Erroring Spans:**\n")
		compact.WriteString("\n**Erroring Spans:**\n")
		for index, span := range trace.ErrorSpans {
			line := fmt.Sprintf("- `%s` `%s` — `%s` (%.2fms, status=`%s`)",
				span.SpanID, nonEmptyOrDash(span.Op), escapeInlineCode(span.Description), span.DurationMs, span.Status)
			full.WriteString(line + "\n")
			if index < 5 {
				compact.WriteString(line + "\n")
			}
		}
		if len(trace.ErrorSpans) > 5 {
			fmt.Fprintf(&compact, "- _... %d more error spans omitted to fit size budget._\n", len(trace.ErrorSpans)-5)
		}
	}

	waterfall := renderSpanWaterfallText(trace.Transactions)
	if waterfall != "" {
		totalSpans := 0
		for _, tx := range trace.Transactions {
			totalSpans += len(tx.Spans)
		}
		if totalSpans > 12 {
			fmt.Fprintf(&full, "\n<details>\n<summary>Span waterfall (%d spans)</summary>\n\n%s\n\n</details>",
				totalSpans, fencedBlock("text", waterfall))
		} else {
			full.WriteString("\n**Span Waterfall:**\n\n" + fencedBlock("text", waterfall))
		}
	}

	return strings.TrimSpace(full.String()), strings.TrimSpace(compact.String())
}

func renderSpanWaterfallText(transactions []model.DiagnosticTransactionSummary) string {
	var lines []string
	for _, tx := range transactions {
		lines = append(lines, fmt.Sprintf("[tx] %s (%s) %.2fms status=%s",
			tx.Name, nonEmptyOrDash(tx.Op), tx.DurationMs, nonEmptyOrDash(tx.Status)))
		for _, span := range tx.Spans {
			indent := strings.Repeat("  ", max(span.Depth, 1))
			statusSuffix := ""
			if span.Status != "" {
				statusSuffix = " status=" + span.Status
			}
			if span.IsError {
				statusSuffix += " [ERROR]"
			}
			attrSuffix := formatCompactAttributes(span.Attributes, 4)
			if attrSuffix != "" {
				attrSuffix = " " + attrSuffix
			}
			label := span.Description
			if label == "" {
				label = span.Op
			}
			lines = append(lines, fmt.Sprintf("%s└─ +%.2fms %s (%s) %.2fms%s%s",
				indent, span.OffsetMs, label, nonEmptyOrDash(span.Op), span.DurationMs, statusSuffix, attrSuffix))
		}
	}
	return strings.Join(lines, "\n")
}

func renderLogsSection(logs []model.DiagnosticLogEntry) (string, string) {
	renderSubset := func(subset []model.DiagnosticLogEntry, total int, collapse bool) string {
		var lines []string
		for _, entry := range subset {
			source := entry.Source
			if entry.Service != "" {
				source += "/" + entry.Service
			}
			if entry.ServerID != "" {
				source += "@" + entry.ServerID
			}
			attrs := formatCompactAttributes(entry.Attributes, 6)
			line := fmt.Sprintf("%s %-5s [%s] %s",
				entry.Timestamp.UTC().Format("15:04:05.000Z"),
				strings.ToUpper(entry.Level),
				source,
				normalizeSingleLine(entry.Body),
			)
			if attrs != "" {
				line += " " + attrs
			}
			lines = append(lines, line)
		}

		block := fencedBlock("text", strings.Join(lines, "\n"))
		var builder strings.Builder
		builder.WriteString("## Correlated Logs\n\n")
		if collapse {
			fmt.Fprintf(&builder, "<details>\n<summary>Correlated logs (%d entries)</summary>\n\n%s\n\n</details>", len(subset), block)
		} else {
			builder.WriteString(block)
		}
		if len(subset) < total {
			fmt.Fprintf(&builder, "\n\n_Showing %d of %d correlated logs (truncated to fit size budget)._", len(subset), total)
		}
		return builder.String()
	}

	full := renderSubset(logs, len(logs), len(logs) > 10)
	if len(logs) <= 10 {
		return full, ""
	}
	compact := renderSubset(logs[len(logs)-10:], len(logs), true)
	return full, compact
}

func hasContextsData(event *model.DiagnosticEventSummary) bool {
	if event == nil {
		return false
	}
	return event.Request != nil || len(event.Contexts) > 0 || len(event.Extra) > 0
}

func countContextItems(event *model.DiagnosticEventSummary) int {
	if event == nil {
		return 0
	}
	count := len(event.Contexts) + len(event.Extra)
	if event.Request != nil {
		count++
	}
	return count
}

func renderContextsSection(event *model.DiagnosticEventSummary) (string, string) {
	var body strings.Builder
	var compactBody strings.Builder

	if event.Request != nil {
		var reqBlock strings.Builder
		reqBlock.WriteString("### HTTP Request\n\n")
		if event.Request.Method != "" || event.Request.URL != "" {
			fmt.Fprintf(&reqBlock, "- **Endpoint:** `%s %s`\n",
				nonEmptyOrDash(event.Request.Method), escapeInlineCode(event.Request.URL))
		}
		if event.Request.QueryString != "" {
			fmt.Fprintf(&reqBlock, "- **Query:** `%s`\n", escapeInlineCode(event.Request.QueryString))
		}
		if len(event.Request.Headers) > 0 {
			reqBlock.WriteString("- **Headers:** ")
			keys := sortedMapKeys(event.Request.Headers)
			headerParts := make([]string, 0, len(keys))
			for _, key := range keys {
				headerParts = append(headerParts, fmt.Sprintf("`%s: %s`", escapeInlineCode(key), escapeInlineCode(event.Request.Headers[key])))
			}
			reqBlock.WriteString(strings.Join(headerParts, ", ") + "\n")
		}
		body.WriteString(reqBlock.String() + "\n")
		compactBody.WriteString(reqBlock.String() + "\n")
	}

	if len(event.Contexts) > 0 {
		contextNames := sortedAnyMapKeys(event.Contexts)
		body.WriteString("### Runtime / OS / Device Contexts\n\n")
		compactBody.WriteString("### Runtime / OS / Device Contexts\n\n")
		for _, name := range contextNames {
			attrs := formatCompactAttributes(event.Contexts[name], 12)
			line := fmt.Sprintf("- **%s:** %s\n", name, attrs)
			body.WriteString(line)
			compactBody.WriteString(line)
		}
		body.WriteString("\n")
	}

	if len(event.Extra) > 0 {
		body.WriteString("### Extra Payload Fields\n\n")
		body.WriteString(fencedBlock("json", marshalPrettyJSON(event.Extra)) + "\n")
	}

	full := fmt.Sprintf("## Request & Runtime Contexts\n\n<details>\n<summary>Inspect request, runtime, OS, device, and extra context</summary>\n\n%s\n</details>",
		strings.TrimSpace(body.String()))

	var compact string
	if len(event.Extra) > 0 && strings.TrimSpace(compactBody.String()) != "" {
		compact = fmt.Sprintf("## Request & Runtime Contexts\n\n<details>\n<summary>Request & runtime context (extra fields omitted for budget)</summary>\n\n%s\n</details>",
			strings.TrimSpace(compactBody.String()))
	}
	return full, compact
}

func renderTagsAndReleaseHealthSection(
	event *model.DiagnosticEventSummary,
	releaseHealth *model.DiagnosticReleaseHealth,
) string {
	var builder strings.Builder
	builder.WriteString("## Tags & Release Health\n")

	if releaseHealth != nil {
		envLabel := ""
		if releaseHealth.Environment != "" {
			envLabel = fmt.Sprintf(" (%s)", releaseHealth.Environment)
		}
		fmt.Fprintf(&builder,
			"\n- **Release `%s`%s (%dh window):** %.2f%% crash-free (%d total, %d ok, %d errored, %d crashed, %d abnormal)\n",
			escapeInlineCode(releaseHealth.Release),
			envLabel,
			releaseHealth.WindowHours,
			releaseHealth.CrashFreeRate*100,
			releaseHealth.TotalSessions,
			releaseHealth.OKSessions,
			releaseHealth.ErroredSessions,
			releaseHealth.CrashedSessions,
			releaseHealth.AbnormalSessions,
		)
	}

	if event != nil && len(event.Tags) > 0 {
		builder.WriteString("\n| Tag | Value |\n| --- | --- |\n")
		for _, key := range sortedMapKeys(event.Tags) {
			writeTableRow(&builder, "`"+escapeInlineCode(key)+"`", "`"+escapeInlineCode(event.Tags[key])+"`")
		}
	}

	return strings.TrimSpace(builder.String())
}

func renderBreadcrumbsSection(breadcrumbs []model.DiagnosticBreadcrumb) (string, string) {
	renderSubset := func(subset []model.DiagnosticBreadcrumb, total int) string {
		var lines []string
		for _, crumb := range subset {
			label := nonEmptyOrDash(crumb.Category)
			if crumb.Type != "" && crumb.Type != crumb.Category {
				label = crumb.Type + "/" + label
			}
			line := fmt.Sprintf("%s %-5s [%s] %s",
				nonEmptyOrDash(crumb.Timestamp),
				strings.ToUpper(nonEmptyOrDash(crumb.Level)),
				label,
				normalizeSingleLine(crumb.Message),
			)
			if attrs := formatCompactAttributes(crumb.Data, 5); attrs != "" {
				line += " " + attrs
			}
			lines = append(lines, line)
		}
		var builder strings.Builder
		builder.WriteString("## Breadcrumbs\n\n")
		fmt.Fprintf(&builder, "<details>\n<summary>Breadcrumbs (%d of %d)</summary>\n\n%s\n\n</details>",
			len(subset), total, fencedBlock("text", strings.Join(lines, "\n")))
		return builder.String()
	}

	full := renderSubset(breadcrumbs, len(breadcrumbs))
	if len(breadcrumbs) <= 10 {
		return full, ""
	}
	compact := renderSubset(breadcrumbs[len(breadcrumbs)-10:], len(breadcrumbs))
	return full, compact
}

func renderFeedbackSection(feedback []model.DiagnosticFeedbackEntry) string {
	var builder strings.Builder
	builder.WriteString("## User Feedback\n\n")
	fmt.Fprintf(&builder, "<details>\n<summary>Associated user feedback (%d)</summary>\n\n", len(feedback))
	for _, entry := range feedback {
		author := entry.Name
		if author == "" {
			author = "Anonymous"
		}
		fmt.Fprintf(&builder, "- **%s** (`%s`, event `%s`): %s\n",
			escapeTableCell(author),
			formatTimestampUTC(entry.Timestamp),
			nonEmptyOrDash(entry.AssociatedEventID),
			normalizeSingleLine(entry.Message),
		)
	}
	builder.WriteString("\n</details>")
	return builder.String()
}

func renderAttachmentsSection(attachments []model.DiagnosticAttachmentEntry) (string, string) {
	var table strings.Builder
	table.WriteString("## Attachments\n\n")
	table.WriteString("| Filename | Event ID | Content Type | Size | SHA-256 |\n")
	table.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, att := range attachments {
		shaShort := att.SHA256
		if len(shaShort) > 12 {
			shaShort = shaShort[:12]
		}
		writeTableRow(
			&table,
			"`"+escapeInlineCode(att.Filename)+"`",
			"`"+escapeInlineCode(att.EventID)+"`",
			nonEmptyOrDash(att.ContentType),
			formatByteSize(att.SizeBytes),
			"`"+shaShort+"`",
		)
	}

	compact := strings.TrimSpace(table.String())
	var full strings.Builder
	full.WriteString(compact)

	hasExcerpts := false
	for _, att := range attachments {
		if att.TextExcerpt == "" {
			continue
		}
		hasExcerpts = true
		truncatedLabel := ""
		if att.ExcerptTruncated {
			truncatedLabel = ", truncated to 4 KiB"
		}
		fmt.Fprintf(&full, "\n\n<details>\n<summary>Text excerpt: <code>%s</code> (%s%s)</summary>\n\n%s\n\n</details>",
			escapeHTMLInline(att.Filename),
			formatByteSize(att.SizeBytes),
			truncatedLabel,
			fencedBlock("text", att.TextExcerpt),
		)
	}

	if !hasExcerpts {
		return compact, ""
	}
	return full.String(), compact
}

func renderRecentEventsSection(events []model.DiagnosticEventBrief) string {
	var builder strings.Builder
	builder.WriteString("## Recent Events\n\n")
	fmt.Fprintf(&builder, "<details>\n<summary>Recent occurrences (%d)</summary>\n\n", len(events))
	builder.WriteString("| Event ID | Timestamp (UTC) | Level | Server | Env | Release | Trace ID |\n")
	builder.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, event := range events {
		traceDisplay := "-"
		if event.TraceID != "" {
			traceDisplay = "`" + event.TraceID + "`"
		}
		writeTableRow(
			&builder,
			"`"+event.EventID+"`",
			formatTimestampUTC(event.Timestamp),
			strings.ToUpper(event.Level),
			nonEmptyOrDash(event.ServerID),
			nonEmptyOrDash(event.Environment),
			nonEmptyOrDash(event.Release),
			traceDisplay,
		)
	}
	builder.WriteString("\n</details>")
	return builder.String()
}

func renderFollowUpSection(commands []string) string {
	var builder strings.Builder
	builder.WriteString("## Agent Follow-Up Commands\n\n")
	builder.WriteString(fencedBlock("bash", strings.Join(commands, "\n")))
	return builder.String()
}

type compactMachineSummary struct {
	GroupID              string   `json:"group_id"`
	ProjectID            string   `json:"project_id"`
	ProjectSlug          string   `json:"project_slug,omitempty"`
	Status               string   `json:"status"`
	Level                string   `json:"level"`
	Service              string   `json:"service,omitempty"`
	Culprit              string   `json:"culprit,omitempty"`
	EventCount           int64    `json:"event_count"`
	FirstSeen            string   `json:"first_seen"`
	LastSeen             string   `json:"last_seen"`
	LastEventID          string   `json:"last_event_id,omitempty"`
	TraceID              string   `json:"trace_id,omitempty"`
	LastRelease          string   `json:"last_release,omitempty"`
	LastEnv              string   `json:"last_env,omitempty"`
	AffectedServers      []string `json:"affected_servers"`
	AffectedEnvironments []string `json:"affected_environments"`
	AffectedReleases     []string `json:"affected_releases"`
	ExceptionType        string   `json:"exception_type,omitempty"`
	ExceptionValue       string   `json:"exception_value,omitempty"`
	TopInAppFrame        string   `json:"top_in_app_frame,omitempty"`
	CorrelatedLogCount   int      `json:"correlated_log_count"`
	AttachmentCount      int      `json:"attachment_count"`
	FeedbackCount        int      `json:"feedback_count"`
	RedactionsApplied    int      `json:"redactions_applied"`
}

func renderJSONSummarySection(summary model.DiagnosticBundleSummary) string {
	compact := compactMachineSummary{
		GroupID:              summary.Issue.GroupID,
		ProjectID:            summary.Issue.ProjectID,
		ProjectSlug:          summary.ProjectSlug,
		Status:               string(summary.Issue.Status),
		Level:                summary.Issue.Level,
		Service:              summary.Issue.Service,
		Culprit:              summary.Issue.Culprit,
		EventCount:           summary.Issue.EventCount,
		FirstSeen:            formatTimestampUTC(summary.Issue.FirstSeen),
		LastSeen:             formatTimestampUTC(summary.Issue.LastSeen),
		LastEventID:          summary.Issue.LastEventID,
		LastRelease:          summary.Issue.LastRelease,
		LastEnv:              summary.Issue.LastEnv,
		AffectedServers:      summary.AffectedServers,
		AffectedEnvironments: summary.AffectedEnvironments,
		AffectedReleases:     summary.AffectedReleases,
		CorrelatedLogCount:   len(summary.CorrelatedLogs),
		AttachmentCount:      len(summary.Attachments),
		FeedbackCount:        len(summary.Feedback),
		RedactionsApplied:    summary.RedactionsApplied,
	}
	if summary.Trace != nil {
		compact.TraceID = summary.Trace.TraceID
	} else if summary.PrimaryEvent != nil {
		compact.TraceID = summary.PrimaryEvent.TraceID
	}
	if summary.PrimaryEvent != nil && len(summary.PrimaryEvent.Exceptions) > 0 {
		first := summary.PrimaryEvent.Exceptions[0]
		compact.ExceptionType = first.Type
		compact.ExceptionValue = first.Value
		for _, frame := range first.Frames {
			if frame.InApp {
				compact.TopInAppFrame = fmt.Sprintf("%s:%d (%s)", frame.Filename, frame.LineNumber, frame.Function)
				break
			}
		}
	}

	encoded := marshalPrettyJSON(compact)
	return fmt.Sprintf("## Machine-Readable Summary\n\n<details>\n<summary>Compact JSON metadata</summary>\n\n%s\n\n</details>",
		fencedBlock("json", encoded))
}

func fencedBlock(language, content string) string {
	maxRun := 2
	currentRun := 0
	for _, r := range content {
		if r == '`' {
			currentRun++
			if currentRun > maxRun {
				maxRun = currentRun
			}
		} else {
			currentRun = 0
		}
	}
	fence := strings.Repeat("`", maxRun+1)
	return fence + language + "\n" + strings.TrimRight(content, "\n") + "\n" + fence
}

func hardTruncateSection(section string, maxBytes int) string {
	const notice = "\n\n_... truncated to fit size budget ..._"
	if maxBytes <= len(notice) {
		return hardTruncateUTF8(section, maxBytes)
	}
	prefix := hardTruncateUTF8(section, maxBytes-len(notice))
	return strings.TrimRight(prefix, "\n ") + notice
}

func hardTruncateUTF8(text string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	limit := maxBytes
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func truncateRunesWithEllipsis(text string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	if maxRunes <= 3 {
		runes := []rune(text)
		return string(runes[:maxRunes])
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:maxRunes-3])) + "..."
}

func normalizeSingleLine(text string) string {
	fields := strings.Fields(text)
	return strings.Join(fields, " ")
}

func formatTimestampUTC(ts time.Time) string {
	if ts.IsZero() {
		return "-"
	}
	return ts.UTC().Format(time.RFC3339)
}

func writeTableRow(builder *strings.Builder, cells ...string) {
	builder.WriteString("|")
	for _, cell := range cells {
		builder.WriteString(" ")
		builder.WriteString(escapeTableCell(cell))
		builder.WriteString(" |")
	}
	builder.WriteString("\n")
}

func escapeTableCell(cell string) string {
	cleaned := strings.ReplaceAll(cell, "\r\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "|", `\|`)
	return cleaned
}

func escapeInlineCode(value string) string {
	cleaned := strings.ReplaceAll(value, "\r\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "`", "'")
	return cleaned
}

func escapeHTMLInline(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return replacer.Replace(value)
}

func formatCodeList(items []string, maxItems int) string {
	if len(items) == 0 {
		return "-"
	}
	limit := min(len(items), maxItems)
	parts := make([]string, 0, limit+1)
	for index := range limit {
		parts = append(parts, "`"+escapeInlineCode(items[index])+"`")
	}
	if len(items) > limit {
		parts = append(parts, fmt.Sprintf("_(+%d more)_", len(items)-limit))
	}
	return strings.Join(parts, ", ")
}

func formatCompactAttributes(attrs map[string]any, maxEntries int) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	limit := min(len(keys), maxEntries)
	parts := make([]string, 0, limit+1)
	for index := range limit {
		key := keys[index]
		valueStr := formatCompactValue(attrs[key])
		parts = append(parts, fmt.Sprintf("%s=%s", key, valueStr))
	}
	if len(keys) > limit {
		parts = append(parts, fmt.Sprintf("(+%d more)", len(keys)-limit))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func formatCompactValue(value any) string {
	switch typed := value.(type) {
	case string:
		single := normalizeSingleLine(typed)
		return truncateRunesWithEllipsis(single, 80)
	case json.Number:
		return typed.String()
	default:
		raw, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return truncateRunesWithEllipsis(string(raw), 80)
	}
}

func formatByteSize(sizeBytes int64) string {
	switch {
	case sizeBytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(sizeBytes)/(1<<20))
	case sizeBytes >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(sizeBytes)/(1<<10))
	default:
		return fmt.Sprintf("%d B", sizeBytes)
	}
}

func nonEmptyOrDash(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "-"
	}
	return trimmed
}

func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func sortedAnyMapKeys(values map[string]map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func marshalPrettyJSON(value any) string {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}
