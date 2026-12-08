// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type tracesState struct {
	transactions []client.TransactionRecord
	sessions     []client.SessionRollup
	selected     int
	search       string
	drawerOpen   bool
	detail       *client.TraceBundle
}

func (m *Model) clampTracesSelection() {
	m.traces.selected = clampSelection(m.traces.selected, len(m.traces.transactions))
}

func (m Model) loadTracesCmd() tea.Cmd {
	source := m.source
	from, to, _ := m.timeWindow()
	txQuery := client.TransactionQuery{
		Project:  m.project,
		From:     from,
		To:       to,
		Name:     m.traces.search,
		Service:  m.service,
		ServerID: m.serverID,
		Limit:    50,
	}
	sessQuery := client.SessionQuery{
		Project: m.project,
		From:    from,
		To:      to,
	}

	return func() tea.Msg {
		if source == nil {
			return tracesLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var firstErr error
		txs, err := source.QueryTransactions(ctx, txQuery)
		if err != nil {
			firstErr = err
		}
		sessions, err := source.QuerySessions(ctx, sessQuery)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return tracesLoadedMsg{
			transactions: txs,
			sessions:     sessions,
			err:          firstErr,
		}
	}
}

func (m Model) loadTraceDetailCmd(traceID string) tea.Cmd {
	source := m.source
	return func() tea.Msg {
		if source == nil || traceID == "" {
			return traceDetailLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bundle, err := source.GetTrace(ctx, traceID)
		return traceDetailLoadedMsg{bundle: bundle, err: err}
	}
}

func (m Model) renderTraces(width, height int) string {
	listHeight := max(height/3, 5)
	txLines := []string{
		m.styles.panelTitle.Render("Transactions") + " " + m.styles.muted.Render("(enter to inspect span waterfall)"),
		m.styles.tableHeader.Render(fmt.Sprintf("%-9s %-12s %8s %5s %-12s %s", "TIME", "OP", "DUR", "SPANS", "SERVICE", "NAME")),
	}
	if len(m.traces.transactions) == 0 {
		txLines = append(txLines, m.styles.muted.Render("No transactions recorded in window."))
	} else {
		start := 0
		if m.traces.selected >= listHeight {
			start = m.traces.selected - listHeight + 1
		}
		end := min(start+listHeight, len(m.traces.transactions))
		nameWidth := max(width-56, 14)
		for i := start; i < end; i++ {
			tx := m.traces.transactions[i]
			row := fmt.Sprintf("%-9s %-12s %8s %5d %-12s %s",
				tx.Timestamp.UTC().Format("15:04:05"),
				truncateText(tx.Op, 12),
				charts.FormatValue(tx.DurationMs, "ms"),
				tx.SpanCount,
				truncateText(tx.Service, 12),
				truncateText(tx.Name, nameWidth),
			)
			if i == m.traces.selected {
				txLines = append(txLines, m.styles.rowSelected.Render(row))
			} else {
				txLines = append(txLines, m.styles.rowNormal.Render(row))
			}
		}
	}

	out := []string{m.styles.panel.Width(width).Render(strings.Join(txLines, "\n"))}

	if m.traces.drawerOpen && m.traces.detail != nil {
		out = append(out, m.renderTraceWaterfallDrawer(m.traces.detail, width))
	}

	out = append(out, m.renderReleasesPanel(width))
	return strings.Join(out, "\n")
}

type waterfallSpan struct {
	op          string
	description string
	startSec    float64
	endSec      float64
	status      string
}

func (m Model) renderTraceWaterfallDrawer(bundle *client.TraceBundle, width int) string {
	lines := []string{
		m.styles.panelTitle.Render("Trace Waterfall: " + bundle.TraceID),
	}

	spans := extractWaterfallSpans(bundle.Transactions)
	if len(spans) == 0 {
		lines = append(lines, m.styles.muted.Render("No span timings available for this trace."))
	} else {
		minStart := spans[0].startSec
		maxEnd := spans[0].endSec
		for _, sp := range spans[1:] {
			if sp.startSec < minStart {
				minStart = sp.startSec
			}
			if sp.endSec > maxEnd {
				maxEnd = sp.endSec
			}
		}
		totalSpan := maxEnd - minStart
		if totalSpan <= 0 {
			totalSpan = 0.001
		}

		labelW := 24
		durW := 9
		barW := max(width-labelW-durW-10, 12)
		lines = append(lines, m.styles.tableHeader.Render(fmt.Sprintf("%-*s %-*s %*s", labelW, "SPAN", barW, "TIMELINE", durW, "DURATION")))

		for i, sp := range spans {
			if i >= 10 {
				lines = append(lines, m.styles.muted.Render(fmt.Sprintf("… +%d more spans", len(spans)-10)))
				break
			}
			durMs := max((sp.endSec-sp.startSec)*1000, 0)
			startCol := int(math.Floor(((sp.startSec - minStart) / totalSpan) * float64(barW)))
			endCol := int(math.Ceil(((sp.endSec - minStart) / totalSpan) * float64(barW)))
			startCol = clampSelection(startCol, barW)
			if endCol <= startCol {
				endCol = min(startCol+1, barW)
			}
			if endCol > barW {
				endCol = barW
			}

			bar := strings.Repeat("·", startCol) + strings.Repeat("█", endCol-startCol) + strings.Repeat("·", barW-endCol)
			label := sp.op
			if sp.description != "" {
				label += " " + sp.description
			}
			styledBar := m.styles.accent.Render(bar)
			if strings.Contains(strings.ToLower(sp.status), "err") || strings.Contains(strings.ToLower(sp.status), "fail") {
				styledBar = m.styles.errBadge.Render(bar)
			}
			lines = append(lines, fmt.Sprintf("%-*s %s %*s",
				labelW,
				truncateText(label, labelW),
				styledBar,
				durW,
				charts.FormatValue(durMs, "ms"),
			))
		}
	}

	if len(bundle.Logs) > 0 {
		lines = append(lines, "", m.styles.tableHeader.Render(fmt.Sprintf("Correlated Logs (%d):", len(bundle.Logs))))
		for i, rec := range bundle.Logs {
			if i >= 5 {
				break
			}
			lines = append(lines, fmt.Sprintf("  %s %s %s",
				m.styles.muted.Render(rec.Timestamp.UTC().Format("15:04:05")),
				formatLevelBadge(m.styles, rec.Level),
				truncateText(rec.Body, max(width-24, 16)),
			))
		}
	}

	if len(bundle.Events) > 0 {
		lines = append(lines, "", m.styles.tableHeader.Render(fmt.Sprintf("Correlated Events (%d):", len(bundle.Events))))
		for i, ev := range bundle.Events {
			if i >= 3 {
				break
			}
			lines = append(lines, fmt.Sprintf("  %s %s", m.styles.errBadge.Render(ev.EventID), truncateText(ev.Title, max(width-24, 16))))
		}
	}

	return m.styles.drawer.Width(width).Render(strings.Join(lines, "\n"))
}

func (m Model) renderReleasesPanel(width int) string {
	lines := []string{
		m.styles.panelTitle.Render("Release Health (Crash-Free Sessions)"),
		m.styles.tableHeader.Render(fmt.Sprintf("%-18s %-10s %8s %8s %8s %10s", "RELEASE", "ENV", "TOTAL", "OK", "CRASHED", "CRASH-FREE")),
	}
	if len(m.traces.sessions) == 0 {
		lines = append(lines, m.styles.muted.Render("No release session rollups in window."))
	} else {
		for i, s := range m.traces.sessions {
			if i >= 6 {
				break
			}
			pct := s.CrashFreeRate * 100
			if s.CrashFreeRate > 1 {
				pct = s.CrashFreeRate
			}
			pctText := fmt.Sprintf("%9.2f%%", pct)
			pctStyled := m.styles.okBadge.Render(pctText)
			if pct < 98 {
				pctStyled = m.styles.errBadge.Render(pctText)
			} else if pct < 99.5 {
				pctStyled = m.styles.warnBadge.Render(pctText)
			}
			lines = append(lines, fmt.Sprintf("%-18s %-10s %8d %8d %8d %s",
				truncateText(s.Release, 18),
				truncateText(s.Environment, 10),
				s.Total,
				s.OK,
				s.Crashed,
				pctStyled,
			))
		}
	}
	return m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))
}

func extractWaterfallSpans(txs []client.TransactionRecord) []waterfallSpan {
	var spans []waterfallSpan
	for _, tx := range txs {
		rootEnd := float64(tx.Timestamp.UnixNano()) / 1e9
		rootStart := rootEnd - tx.DurationMs/1000.0
		rootOp := tx.Op
		if rootOp == "" {
			rootOp = "transaction"
		}
		spans = append(spans, waterfallSpan{
			op:          rootOp,
			description: tx.Name,
			startSec:    rootStart,
			endSec:      rootEnd,
			status:      tx.Status,
		})

		if len(tx.RawPayload) == 0 {
			continue
		}
		var doc struct {
			Spans []struct {
				Op             string  `json:"op"`
				Description    string  `json:"description"`
				Status         string  `json:"status"`
				StartTimestamp float64 `json:"start_timestamp"`
				Timestamp      float64 `json:"timestamp"`
			} `json:"spans"`
		}
		if err := json.Unmarshal(tx.RawPayload, &doc); err != nil {
			continue
		}
		for _, child := range doc.Spans {
			if child.StartTimestamp <= 0 && child.Timestamp <= 0 {
				continue
			}
			end := child.Timestamp
			if end < child.StartTimestamp {
				end = child.StartTimestamp
			}
			spans = append(spans, waterfallSpan{
				op:          child.Op,
				description: child.Description,
				startSec:    child.StartTimestamp,
				endSec:      end,
				status:      child.Status,
			})
		}
	}

	slices.SortStableFunc(spans, func(a, b waterfallSpan) int {
		switch {
		case a.startSec < b.startSec:
			return -1
		case a.startSec > b.startSec:
			return 1
		default:
			return 0
		}
	})
	return spans
}
