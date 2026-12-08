// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type overviewState struct {
	tickDuration *client.MetricQueryResult
	systemMs     *client.MetricQueryResult
	players      *client.MetricQueryResult
	ecsMemory    *client.MetricQueryResult
	stats        *client.ServerStats
	alerts       *client.AlertsSnapshot
	logs         *client.LogPage
}

func (m Model) loadOverviewCmd() tea.Cmd {
	source := m.source
	project := m.project
	service := m.service
	serverID := m.serverID
	from, to, step := m.timeWindow()

	where := map[string]string{}
	if service != "" {
		where["service"] = service
	}
	if serverID != "" {
		where["server_id"] = serverID
	}

	return func() tea.Msg {
		if source == nil {
			return overviewLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var firstErr error
		recordErr := func(err error) {
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}

		tickRes, err := source.QueryMetrics(ctx, client.MetricQuery{
			Project:      project,
			Name:         "game.tick.duration_ms",
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: []string{"p50", "p95", "p99"},
			Where:        where,
		})
		recordErr(err)

		sysRes, err := source.QueryMetrics(ctx, client.MetricQuery{
			Project:      project,
			Name:         "game.tick.system_ms",
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: []string{"p99"},
			Where:        where,
			GroupBy:      []string{"system"},
			Top:          8,
		})
		recordErr(err)

		playersRes, err := source.QueryMetrics(ctx, client.MetricQuery{
			Project:      project,
			Name:         "game.players",
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: []string{"last"},
			Where:        where,
		})
		recordErr(err)

		memRes, err := source.QueryMetrics(ctx, client.MetricQuery{
			Project:      project,
			Name:         "game.ecs.memory_used_bytes",
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: []string{"last"},
			Where:        where,
		})
		recordErr(err)

		stats, err := source.Stats(ctx)
		recordErr(err)

		alerts, err := source.GetAlerts(ctx, 10)
		recordErr(err)

		logsPage, err := source.QueryLogs(ctx, client.LogQuery{
			Project:  project,
			From:     from,
			To:       to,
			Levels:   []string{"warn", "error", "fatal"},
			Service:  service,
			ServerID: serverID,
			Limit:    6,
		})
		recordErr(err)

		return overviewLoadedMsg{
			tickDuration: tickRes,
			systemMs:     sysRes,
			players:      playersRes,
			ecsMemory:    memRes,
			stats:        stats,
			alerts:       alerts,
			logs:         logsPage,
			err:          firstErr,
		}
	}
}

func (m Model) renderOverview(width, _ int) string {
	var parts []string

	// KPI sparkline row
	kpiCards := m.renderOverviewKPICards(width)
	parts = append(parts, kpiCards)

	// Main chart + slowest ECS systems side-by-side when wide enough, else stacked.
	if width >= 96 {
		// Each panel adds 2 columns of border, and the panels are joined with a
		// single space, so the two content widths must sum to width-5.
		leftW := (width * 58) / 100
		rightW := max(width-leftW-5, 20)
		tickPanel := m.renderTickChartPanel(leftW)
		sysPanel := m.renderSlowSystemsPanel(rightW)
		parts = append(parts, lipgloss.JoinHorizontal(lipgloss.Top, tickPanel, " ", sysPanel))
	} else {
		parts = append(parts, m.renderTickChartPanel(width))
		parts = append(parts, m.renderSlowSystemsPanel(width))
	}

	// Bottom row: firing alerts + recent warn/error logs
	alertsPanel := m.renderOverviewAlertsPanel(width)
	logsPanel := m.renderOverviewLogsPanel(width)
	parts = append(parts, alertsPanel, logsPanel)

	return strings.Join(parts, "\n")
}

func (m Model) renderOverviewKPICards(width int) string {
	// Three cards, each adding 2 columns of border, joined by two single-space
	// gaps: 3*(cardWidth+2) + 2 must not exceed width.
	cardWidth := max((width-8)/3, 18)
	sparkWidth := max(cardWidth-6, 8)

	playersVals, playersLast := extractMetricSeriesValues(m.overview.players, "last")
	playersCard := m.styles.kpiCard.Width(cardWidth).Render(strings.Join([]string{
		m.styles.kpiLabel.Render("Players (game.players)"),
		m.styles.kpiValue.Render(charts.FormatValue(playersLast, "count")),
		charts.StyledSparkline(playersVals, sparkWidth, "#38BDF8"),
	}, "\n"))

	memVals, memLast := extractMetricSeriesValues(m.overview.ecsMemory, "last")
	memCard := m.styles.kpiCard.Width(cardWidth).Render(strings.Join([]string{
		m.styles.kpiLabel.Render("ECS Memory"),
		m.styles.kpiValue.Render(charts.FormatValue(memLast, "bytes")),
		charts.StyledSparkline(memVals, sparkWidth, "#A78BFA"),
	}, "\n"))

	queueVal := "0"
	droppedVal := "0"
	if m.overview.stats != nil {
		queueVal = fmt.Sprintf("%d", m.overview.stats.QueueDepth)
		droppedVal = fmt.Sprintf("%d", m.overview.stats.DroppedOnBackpress)
	}
	queueCard := m.styles.kpiCard.Width(cardWidth).Render(strings.Join([]string{
		m.styles.kpiLabel.Render("Ingest Queue / Dropped"),
		m.styles.kpiValue.Render(queueVal + " / " + droppedVal),
		m.styles.muted.Render(m.formatOverviewIngestSummary()),
	}, "\n"))

	return lipgloss.JoinHorizontal(lipgloss.Top, playersCard, " ", memCard, " ", queueCard)
}

func (m Model) formatOverviewIngestSummary() string {
	if m.overview.stats == nil {
		return "waiting for stats"
	}
	return fmt.Sprintf("series:%d disk:%s",
		m.overview.stats.SeriesCount,
		charts.FormatValue(float64(m.overview.stats.TotalDiskBytes), "bytes"),
	)
}

func (m Model) renderTickChartPanel(width int) string {
	chartSeries := buildQuantileChartSeries(m.overview.tickDuration, []string{"p50", "p95", "p99"})
	rendered := charts.LineChart(chartSeries, charts.LineChartOptions{
		Title:      "game.tick.duration_ms (p50 / p95 / p99)",
		Width:      max(width-4, 20),
		Height:     8,
		Unit:       "ms",
		ShowLegend: true,
		Threshold: &charts.Threshold{
			Value: 50,
			Label: "50ms tick budget",
			Color: "#EF4444",
		},
	})
	return m.styles.panel.Width(width).Render(rendered)
}

func (m Model) renderSlowSystemsPanel(width int) string {
	var items []charts.BarItem
	if m.overview.systemMs != nil {
		for _, s := range m.overview.systemMs.Series {
			label := s.Labels["system"]
			if label == "" {
				label = formatLabels(s.Labels)
			}
			if label == "" {
				label = s.Name
			}
			val := seriesSummaryOrLatest(s, "p99")
			color := "#38BDF8"
			if val >= 15 {
				color = "#F43F5E"
			} else if val >= 5 {
				color = "#F59E0B"
			}
			items = append(items, charts.BarItem{
				Label: label,
				Value: val,
				Unit:  "ms",
				Color: color,
			})
		}
		slices.SortFunc(items, func(a, b charts.BarItem) int {
			switch {
			case a.Value > b.Value:
				return -1
			case a.Value < b.Value:
				return 1
			default:
				return strings.Compare(a.Label, b.Label)
			}
		})
		if len(items) > 8 {
			items = items[:8]
		}
	}

	title := m.styles.panelTitle.Render("Slowest ECS Systems (game.tick.system_ms p99)")
	body := m.styles.muted.Render("No system timings recorded in window.")
	if len(items) > 0 {
		body = charts.HorizontalBars(items, max(width-4, 20))
	}
	return m.styles.panel.Width(width).Render(title + "\n" + body)
}

func (m Model) renderOverviewAlertsPanel(width int) string {
	title := m.styles.panelTitle.Render("Active Alerts")
	var firing []client.AlertState
	if m.overview.alerts != nil {
		for _, st := range m.overview.alerts.States {
			if st.State == client.AlertStatusFiring || st.State == client.AlertStatusPending {
				firing = append(firing, st)
			}
		}
	}
	if len(firing) == 0 {
		return m.styles.panel.Width(width).Render(title + "  " + m.styles.okBadge.Render("ALL OK"))
	}

	lines := []string{title}
	for _, st := range firing {
		badge := m.styles.warnBadge.Render("PENDING")
		if st.State == client.AlertStatusFiring {
			badge = m.styles.errBadge.Render("FIRING ")
		}
		valStr := ""
		if st.LastValue != nil {
			valStr = fmt.Sprintf(" (%.2f)", *st.LastValue)
		}
		line := fmt.Sprintf("%s %s %s%s  %s", badge, st.RuleID, st.GroupKey, valStr, st.LastMessage)
		lines = append(lines, truncateText(line, max(width-4, 20)))
	}
	return m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))
}

func (m Model) renderOverviewLogsPanel(width int) string {
	title := m.styles.panelTitle.Render("Recent Warn / Error Logs")
	if m.overview.logs == nil || len(m.overview.logs.Logs) == 0 {
		return m.styles.panel.Width(width).Render(title + "\n" + m.styles.muted.Render("No warn/error logs in window."))
	}
	lines := []string{title}
	for _, rec := range m.overview.logs.Logs {
		ts := rec.Timestamp.UTC().Format("15:04:05")
		src := rec.ServerID
		if src == "" {
			src = rec.Service
		}
		bodyMax := max(width-28, 12)
		line := fmt.Sprintf("%s %s %-10s %s",
			m.styles.muted.Render(ts),
			formatLevelBadge(m.styles, rec.Level),
			truncateText(src, 10),
			truncateText(rec.Body, bodyMax),
		)
		lines = append(lines, line)
	}
	return m.styles.panel.Width(width).Render(strings.Join(lines, "\n"))
}

func extractMetricSeriesValues(result *client.MetricQueryResult, agg string) ([]float64, float64) {
	if result == nil || len(result.Series) == 0 {
		return nil, 0
	}
	pts := result.Series[0].Points
	if len(pts) == 0 {
		return nil, 0
	}
	vals := make([]float64, 0, len(pts))
	for _, pt := range pts {
		if v, ok := pt.Values[agg]; ok {
			vals = append(vals, v)
		} else {
			for _, anyVal := range pt.Values {
				vals = append(vals, anyVal)
				break
			}
		}
	}
	if len(vals) == 0 {
		return nil, 0
	}
	return vals, vals[len(vals)-1]
}

func buildQuantileChartSeries(result *client.MetricQueryResult, aggs []string) []charts.Series {
	if result == nil || len(result.Series) == 0 {
		return nil
	}
	primary := result.Series[0]
	out := make([]charts.Series, 0, len(aggs))
	for i, agg := range aggs {
		pts := make([]charts.Point, 0, len(primary.Points))
		for _, p := range primary.Points {
			if val, ok := p.Values[agg]; ok {
				pts = append(pts, charts.Point{Time: p.Timestamp, Value: val})
			}
		}
		if len(pts) == 0 {
			continue
		}
		out = append(out, charts.Series{
			Name:   agg,
			Color:  charts.DefaultSeriesPalette[i%len(charts.DefaultSeriesPalette)],
			Points: pts,
		})
	}
	return out
}

func seriesSummaryOrLatest(s client.MetricSeriesResult, agg string) float64 {
	if v, ok := s.Summary[agg]; ok {
		return v
	}
	for i := len(s.Points) - 1; i >= 0; i-- {
		if v, ok := s.Points[i].Values[agg]; ok {
			return v
		}
	}
	for _, v := range s.Summary {
		return v
	}
	return 0
}

func formatLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + labels[k]
	}
	return strings.Join(parts, ",")
}
