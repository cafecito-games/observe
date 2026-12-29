// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cafecito-games/observe/sdk/go/client"
)

const tuiLogLoadTimeout = 10 * time.Second

type logLevelPreset struct {
	label  string
	levels []string
}

var logLevelPresets = []logLevelPreset{
	{label: "ALL", levels: nil},
	{label: "WARN+ERR", levels: []string{"warn", "error", "fatal"}},
	{label: "ERROR", levels: []string{"error", "fatal"}},
	{label: "INFO", levels: []string{"info"}},
	{label: "DEBUG", levels: []string{"debug"}},
}

type logsState struct {
	records       []client.LogRecord
	hasMore       bool
	selected      int
	search        string
	levelIdx      int
	drawerOpen    bool
	tailSupported bool
	tailActive    bool
}

func newLogsState() logsState {
	return logsState{tailSupported: true}
}

func (s *logsState) cycleLevelFilter() {
	s.levelIdx = (s.levelIdx + 1) % len(logLevelPresets)
	s.selected = 0
}

func (s logsState) currentLevelPreset() logLevelPreset {
	return logLevelPresets[s.levelIdx]
}

func (m *Model) clampLogsSelection() {
	m.logs.selected = clampSelection(m.logs.selected, len(m.logs.records))
}

func (m Model) buildLogQuery() client.LogQuery {
	from, to, _ := m.timeWindow()
	return client.LogQuery{
		Project:  m.project,
		From:     from,
		To:       to,
		Search:   m.logs.search,
		Levels:   m.logs.currentLevelPreset().levels,
		Service:  m.service,
		ServerID: m.serverID,
		Limit:    100,
	}
}

func (m Model) loadLogsCmd() tea.Cmd {
	source := m.source
	query := m.buildLogQuery()
	return func() tea.Msg {
		if source == nil {
			return logsLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), tuiLogLoadTimeout)
		defer cancel()
		page, err := fetchLogsThroughEmptyPages(ctx, source, query)
		return logsLoadedMsg{page: page, err: err}
	}
}

func fetchLogsThroughEmptyPages(ctx context.Context, source DataSource, query client.LogQuery) (*client.LogPage, error) {
	seenCursors := make(map[string]struct{})
	var lastPartialPage *client.LogPage
	for {
		page, err := source.QueryLogs(ctx, query)
		if err != nil {
			if lastPartialPage != nil && errors.Is(err, context.DeadlineExceeded) {
				return lastPartialPage, nil
			}
			return nil, err
		}
		if page == nil || len(page.Logs) > 0 || !page.HasMore || page.NextCursor == "" {
			return page, nil
		}
		if _, repeated := seenCursors[page.NextCursor]; repeated {
			return page, nil
		}
		seenCursors[page.NextCursor] = struct{}{}
		lastPartialPage = page
		if ctx.Err() != nil {
			return page, nil
		}
		query.Cursor = page.NextCursor
	}
}

func (m Model) startTailCmd() tea.Cmd {
	if m.offline || m.source == nil || m.tail == nil {
		return nil
	}
	source := m.source
	query := m.buildLogQuery()
	query.From = time.Time{}
	query.To = time.Time{}
	ctx, gen := m.tail.next()

	return func() tea.Msg {
		records, errs := source.TailLogs(ctx, query)
		if records == nil {
			return tailStartedMsg{generation: gen, supported: false}
		}
		return tailStartedMsg{
			generation: gen,
			records:    records,
			errs:       errs,
			supported:  true,
		}
	}
}

func waitNextTailLogCmd(generation uint64, records <-chan client.LogRecord, errs <-chan error) tea.Cmd {
	return func() tea.Msg {
		if records == nil {
			return tailEndedMsg{generation: generation}
		}
		select {
		case rec, ok := <-records:
			if !ok {
				var err error
				if errs != nil {
					err = <-errs
				}
				return tailEndedMsg{generation: generation, err: err}
			}
			return tailLogMsg{
				generation: generation,
				record:     rec,
				records:    records,
				errs:       errs,
			}
		case err, ok := <-errs:
			if ok && err != nil {
				return tailEndedMsg{generation: generation, err: err}
			}
			return tailEndedMsg{generation: generation}
		}
	}
}

func (m Model) jumpToSelectedLogTrace() (tea.Model, tea.Cmd) {
	if len(m.logs.records) == 0 || m.logs.selected >= len(m.logs.records) {
		return m, nil
	}
	traceID := m.logs.records[m.logs.selected].TraceID
	if traceID == "" {
		m.statusMsg = "Selected log has no trace_id"
		return m, nil
	}
	m.tail.stop()
	m.logs.tailActive = false
	m.activeTab = TabTraces
	m.traces.drawerOpen = true
	m.loading = true
	m.statusMsg = "Jumping to trace " + traceID
	return m, tea.Batch(m.loadTracesCmd(), m.loadTraceDetailCmd(traceID))
}

func (m Model) renderLogs(width, height int) string {
	preset := m.logs.currentLevelPreset()
	tailBadge := m.styles.muted.Render("TAIL:OFF")
	switch {
	case m.offline || !m.logs.tailSupported:
		tailBadge = m.styles.offlineBadge.Render("TAIL:UNAVAILABLE")
	case m.logs.tailActive:
		tailBadge = m.styles.liveBadge.Render("SSE LIVE")
	case !m.live:
		tailBadge = m.styles.pausedBadge.Render("TAIL:PAUSED")
	}

	searchDisplay := m.logs.search
	if searchDisplay == "" {
		searchDisplay = "(none — press / for FTS5 search)"
	}
	toolbar := fmt.Sprintf("%s  %s %s  %s %s",
		tailBadge,
		m.styles.tableHeader.Render("Level:"),
		m.styles.accent.Render(preset.label),
		m.styles.tableHeader.Render("FTS5:"),
		m.styles.rowNormal.Render(truncateText(searchDisplay, max(width-46, 12))),
	)

	listHeight := max(height-6, 6)
	if m.logs.drawerOpen {
		listHeight = max(height/2-2, 4)
	}

	lines := []string{
		toolbar,
		m.styles.tableHeader.Render(fmt.Sprintf("%-9s %-5s %-12s %-10s %s", "TIME", "LVL", "SERVICE", "SERVER", "MESSAGE")),
	}
	if len(m.logs.records) == 0 {
		if m.logs.hasMore {
			lines = append(lines, m.styles.muted.Render("Search incomplete: no matches found in the portion searched so far (older logs remain unsearched)."))
		} else {
			lines = append(lines, m.styles.muted.Render("No logs matched the current filters."))
		}
	} else {
		start := 0
		if m.logs.selected >= listHeight {
			start = m.logs.selected - listHeight + 1
		}
		end := min(start+listHeight, len(m.logs.records))
		msgWidth := max(width-45, 16)
		for i := start; i < end; i++ {
			rec := m.logs.records[i]
			ts := rec.Timestamp.UTC().Format("15:04:05")
			plain := fmt.Sprintf("%-9s %-5s %-12s %-10s %s",
				ts,
				truncateText(strings.ToUpper(rec.Level), 5),
				truncateText(rec.Service, 12),
				truncateText(rec.ServerID, 10),
				truncateText(rec.Body, msgWidth),
			)
			if i == m.logs.selected {
				lines = append(lines, m.styles.rowSelected.Render(plain))
			} else {
				styled := fmt.Sprintf("%s %s %-12s %-10s %s",
					m.styles.muted.Render(fmt.Sprintf("%-9s", ts)),
					formatLevelBadge(m.styles, rec.Level),
					truncateText(rec.Service, 12),
					truncateText(rec.ServerID, 10),
					truncateText(rec.Body, msgWidth),
				)
				lines = append(lines, styled)
			}
		}
	}

	out := []string{m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))}

	if m.logs.drawerOpen && len(m.logs.records) > 0 && m.logs.selected < len(m.logs.records) {
		rec := m.logs.records[m.logs.selected]
		out = append(out, m.renderLogDrawer(rec, width))
	}
	return strings.Join(out, "\n")
}

func (m Model) renderLogDrawer(rec client.LogRecord, width int) string {
	header := m.styles.panelTitle.Render("Log Detail")
	if rec.TraceID != "" {
		header += "  " + m.styles.accent.Render("trace_id="+rec.TraceID+" (press T to inspect trace)")
	}
	meta := fmt.Sprintf("timestamp=%s  level=%s  service=%s  server=%s  env=%s  release=%s",
		rec.Timestamp.UTC().Format(time.RFC3339),
		rec.Level,
		rec.Service,
		rec.ServerID,
		rec.Environment,
		rec.Release,
	)

	attrsText := "{}"
	if len(rec.Attributes) > 0 {
		if raw, err := json.MarshalIndent(rec.Attributes, "", "  "); err == nil {
			attrsText = string(raw)
		}
	}
	attrLines := strings.Split(attrsText, "\n")
	if len(attrLines) > 10 {
		attrLines = append(attrLines[:10], "  …")
	}

	content := strings.Join([]string{
		header,
		m.styles.muted.Render(truncateText(meta, max(width-4, 20))),
		m.styles.rowNormal.Render("body: " + rec.Body),
		m.styles.tableHeader.Render("attributes:"),
		strings.Join(attrLines, "\n"),
	}, "\n")
	return m.styles.drawer.Width(width).Render(content)
}
