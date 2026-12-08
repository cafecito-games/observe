// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type alertsState struct {
	snapshot *client.AlertsSnapshot
	stats    *client.ServerStats
	selected int
}

func (m *Model) clampAlertsSelection() {
	if m.alerts.snapshot == nil {
		m.alerts.selected = 0
		return
	}
	m.alerts.selected = clampSelection(m.alerts.selected, len(m.alerts.snapshot.States))
}

func (m Model) loadAlertsCmd() tea.Cmd {
	source := m.source
	return func() tea.Msg {
		if source == nil {
			return alertsLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var firstErr error
		alerts, err := source.GetAlerts(ctx, 25)
		if err != nil {
			firstErr = err
		}
		stats, err := source.Stats(ctx)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return alertsLoadedMsg{alerts: alerts, stats: stats, err: firstErr}
	}
}

func (m Model) renderAlerts(width, _ int) string {
	var panels []string

	// Panel 1: Alert Rule States
	stateLines := []string{
		m.styles.panelTitle.Render("Alert Rules"),
		m.styles.tableHeader.Render(fmt.Sprintf("%-8s %-10s %-26s %-12s %8s %s", "STATE", "SEVERITY", "RULE", "GROUP", "VALUE", "MESSAGE")),
	}
	if m.alerts.snapshot == nil || len(m.alerts.snapshot.States) == 0 {
		stateLines = append(stateLines, m.styles.muted.Render("No alert rules configured."))
	} else {
		msgW := max(width-74, 14)
		for i, st := range m.alerts.snapshot.States {
			valStr := "-"
			if st.LastValue != nil {
				valStr = fmt.Sprintf("%.2f", *st.LastValue)
			}
			plain := fmt.Sprintf("%-8s %-10s %-26s %-12s %8s %s",
				strings.ToUpper(string(st.State)),
				truncateText(st.Severity, 10),
				truncateText(st.RuleID, 26),
				truncateText(st.GroupKey, 12),
				valStr,
				truncateText(st.LastMessage, msgW),
			)
			if i == m.alerts.selected {
				stateLines = append(stateLines, m.styles.rowSelected.Render(plain))
			} else {
				styled := fmt.Sprintf("%s %-10s %-26s %-12s %8s %s",
					m.formatAlertStatusBadge(st.State),
					truncateText(st.Severity, 10),
					truncateText(st.RuleID, 26),
					truncateText(st.GroupKey, 12),
					valStr,
					truncateText(st.LastMessage, msgW),
				)
				stateLines = append(stateLines, styled)
			}
		}
	}
	panels = append(panels, m.styles.panel.Width(width).Render(strings.Join(stateLines, "\n")))

	// Panel 2: Recent Alert History
	histLines := []string{
		m.styles.panelTitle.Render("Recent Alert History"),
		m.styles.tableHeader.Render(fmt.Sprintf("%-14s %-24s %-18s %-8s %s", "TIME", "RULE", "TRANSITION", "NOTIFIED", "SUMMARY")),
	}
	if m.alerts.snapshot == nil || len(m.alerts.snapshot.History) == 0 {
		histLines = append(histLines, m.styles.muted.Render("No recent alert transitions."))
	} else {
		sumW := max(width-72, 14)
		for i, tr := range m.alerts.snapshot.History {
			if i >= 6 {
				break
			}
			notified := "no"
			if tr.Notified {
				notified = "yes"
			}
			histLines = append(histLines, fmt.Sprintf("%-14s %-24s %-18s %-8s %s",
				tr.TransitionAt.UTC().Format("01-02 15:04:05"),
				truncateText(tr.RuleID, 24),
				fmt.Sprintf("%s->%s", tr.FromState, tr.ToState),
				notified,
				truncateText(tr.Summary, sumW),
			))
		}
	}
	panels = append(panels, m.styles.panel.Width(width).Render(strings.Join(histLines, "\n")))

	// Panel 3: Observe Server Health & Partitions
	panels = append(panels, m.renderServerHealthPanel(width))
	return strings.Join(panels, "\n")
}

func (m Model) renderServerHealthPanel(width int) string {
	lines := []string{m.styles.panelTitle.Render("Observe Server Health")}
	if m.alerts.stats == nil {
		lines = append(lines, m.styles.muted.Render("No server stats available."))
		return m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))
	}
	s := m.alerts.stats
	uptime := (time.Duration(s.UptimeSeconds) * time.Second).String()
	lines = append(lines,
		fmt.Sprintf("uptime=%s  envelopes=%d (rejected=%d)  queue=%d  dropped=%d  series=%d  disk=%s",
			uptime,
			s.EnvelopesAccepted,
			s.EnvelopesRejected,
			s.QueueDepth,
			s.DroppedOnBackpress,
			s.SeriesCount,
			charts.FormatValue(float64(s.TotalDiskBytes), "bytes"),
		),
		fmt.Sprintf("ingested: metrics=%d  logs=%d  events=%d  attachments=%d  feedback=%d  tx=%d  sessions=%d",
			s.MetricsIngested,
			s.LogsIngested,
			s.EventsIngested,
			s.AttachmentsStored,
			s.FeedbackIngested,
			s.TransactionsStored,
			s.SessionsIngested,
		),
	)

	if len(s.Partitions) > 0 {
		lines = append(lines, "", m.styles.tableHeader.Render(fmt.Sprintf("%-12s %10s %-8s %-10s", "PARTITION", "SIZE", "SEALED", "ARCHIVED")))
		for i, p := range s.Partitions {
			if i >= 6 {
				break
			}
			sealed := "active"
			if p.Sealed {
				sealed = "sealed"
			}
			archived := "local"
			if p.Archived {
				archived = "archived"
			}
			lines = append(lines, fmt.Sprintf("%-12s %10s %-8s %-10s",
				p.Day,
				charts.FormatValue(float64(p.SizeBytes), "bytes"),
				sealed,
				archived,
			))
		}
	}
	return m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))
}

func (m Model) formatAlertStatusBadge(status client.AlertStatus) string {
	padded := fmt.Sprintf("%-8s", strings.ToUpper(string(status)))
	switch status {
	case client.AlertStatusFiring:
		return m.styles.errBadge.Render(padded)
	case client.AlertStatusPending:
		return m.styles.warnBadge.Render(padded)
	default:
		return m.styles.okBadge.Render(padded)
	}
}
