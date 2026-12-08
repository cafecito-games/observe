// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

var metricAggOptions = []string{"p99", "p95", "p50", "avg", "max", "rate"}

type metricsState struct {
	names    []client.MetricNameInfo
	filter   string
	selected int
	aggIdx   int
	detail   *client.MetricQueryResult
}

func newMetricsState() metricsState {
	return metricsState{aggIdx: 0}
}

func (s *metricsState) currentAgg() string {
	return metricAggOptions[s.aggIdx]
}

func (s *metricsState) cycleAggregation() {
	s.aggIdx = (s.aggIdx + 1) % len(metricAggOptions)
}

func (s metricsState) filteredNames() []client.MetricNameInfo {
	if s.filter == "" {
		return s.names
	}
	needle := strings.ToLower(s.filter)
	out := make([]client.MetricNameInfo, 0, len(s.names))
	for _, info := range s.names {
		if strings.Contains(strings.ToLower(info.Name), needle) ||
			strings.Contains(strings.ToLower(string(info.Type)), needle) {
			out = append(out, info)
		}
	}
	return out
}

func (m Model) loadMetricNamesCmd() tea.Cmd {
	source := m.source
	project := m.project
	return func() tea.Msg {
		if source == nil {
			return metricNamesLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		names, err := source.ListMetricNames(ctx, project)
		return metricNamesLoadedMsg{names: names, err: err}
	}
}

func (m Model) loadSelectedMetricCmd() tea.Cmd {
	filtered := m.metrics.filteredNames()
	if len(filtered) == 0 || m.metrics.selected >= len(filtered) {
		return nil
	}
	target := filtered[m.metrics.selected]
	source := m.source
	project := m.project
	service := m.service
	serverID := m.serverID
	from, to, step := m.timeWindow()
	agg := m.metrics.currentAgg()

	where := map[string]string{}
	if service != "" {
		where["service"] = service
	}
	if serverID != "" {
		where["server_id"] = serverID
	}

	aggs := []string{agg}
	if target.Type == client.MetricTypeDistribution && (agg == "p50" || agg == "p95" || agg == "p99") {
		aggs = []string{"p50", "p95", "p99", "max"}
	}

	return func() tea.Msg {
		if source == nil {
			return metricDetailLoadedMsg{name: target.Name}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := source.QueryMetrics(ctx, client.MetricQuery{
			Project:      project,
			Name:         target.Name,
			From:         from,
			To:           to,
			Step:         step,
			Aggregations: aggs,
			Where:        where,
		})
		return metricDetailLoadedMsg{name: target.Name, result: res, err: err}
	}
}

func (m Model) renderMetrics(width, height int) string {
	filtered := m.metrics.filteredNames()
	// Both panels add 2 columns of border and are joined with a single space.
	listWidth := min(max(width/3, 26), 40)
	detailWidth := max(width-listWidth-5, 30)

	// Left: Metric picker list
	listLines := []string{
		m.styles.panelTitle.Render("Metrics") + " " + m.styles.muted.Render(fmt.Sprintf("(%d)", len(filtered))),
	}
	if m.metrics.filter != "" {
		listLines = append(listLines, m.styles.accent.Render("filter: "+m.metrics.filter))
	}
	if len(filtered) == 0 {
		listLines = append(listLines, m.styles.muted.Render("No metrics match filter."))
	} else {
		maxRows := max(height-4, 6)
		start := 0
		if m.metrics.selected >= maxRows {
			start = m.metrics.selected - maxRows + 1
		}
		end := min(start+maxRows, len(filtered))
		for i := start; i < end; i++ {
			info := filtered[i]
			rowText := fmt.Sprintf("%-*s %s", max(listWidth-14, 10), truncateText(info.Name, max(listWidth-14, 10)), truncateText(string(info.Type), 4))
			if i == m.metrics.selected {
				listLines = append(listLines, m.styles.rowSelected.Render(rowText))
			} else {
				listLines = append(listLines, m.styles.rowNormal.Render(rowText))
			}
		}
	}
	leftPanel := m.styles.panel.Width(listWidth).Render(strings.Join(listLines, "\n"))

	// Right: Aggregation pills + Braille chart + summary table
	aggParts := make([]string, len(metricAggOptions))
	for i, opt := range metricAggOptions {
		if i == m.metrics.aggIdx {
			aggParts[i] = m.styles.subTabActive.Render(opt)
		} else {
			aggParts[i] = m.styles.subTabPassive.Render(opt)
		}
	}
	aggBar := m.styles.tableHeader.Render("Agg: ") + strings.Join(aggParts, " ")

	var chartSeries []charts.Series
	unit := ""
	title := "Select a metric"
	if len(filtered) > 0 && m.metrics.selected < len(filtered) {
		title = filtered[m.metrics.selected].Name
		unit = filtered[m.metrics.selected].Unit
	}
	if m.metrics.detail != nil {
		if m.metrics.detail.Name != "" {
			title = m.metrics.detail.Name
		}
		chartSeries = buildMetricExplorerSeries(m.metrics.detail, m.metrics.currentAgg())
		if len(m.metrics.detail.Series) > 0 && m.metrics.detail.Series[0].Unit != "" {
			unit = m.metrics.detail.Series[0].Unit
		}
	}

	chartStr := charts.LineChart(chartSeries, charts.LineChartOptions{
		Title:      title,
		Width:      max(detailWidth-4, 20),
		Height:     max(height/2, 6),
		Unit:       unit,
		ShowLegend: true,
	})

	summaryTable := m.renderMetricSummaryTable(detailWidth-4, unit)
	rightPanel := m.styles.panel.Width(detailWidth).Render(strings.Join([]string{
		aggBar,
		chartStr,
		"",
		summaryTable,
	}, "\n"))

	return lipgloss.JoinHorizontal(lipgloss.Top, leftPanel, " ", rightPanel)
}

func buildMetricExplorerSeries(result *client.MetricQueryResult, activeAgg string) []charts.Series {
	if result == nil || len(result.Series) == 0 {
		return nil
	}
	// If there is a single series with multiple quantiles (e.g. p50/p95/p99), plot each quantile as its own line.
	if len(result.Series) == 1 && result.Series[0].Type == client.MetricTypeDistribution {
		multi := buildQuantileChartSeries(result, []string{"p50", "p95", "p99"})
		if len(multi) > 1 {
			return multi
		}
	}

	out := make([]charts.Series, 0, len(result.Series))
	for i, s := range result.Series {
		name := formatLabels(s.Labels)
		if name == "" {
			name = activeAgg
		}
		pts := make([]charts.Point, 0, len(s.Points))
		for _, p := range s.Points {
			val, ok := p.Values[activeAgg]
			if !ok {
				for _, anyVal := range p.Values {
					val = anyVal
					ok = true
					break
				}
			}
			if ok {
				pts = append(pts, charts.Point{Time: p.Timestamp, Value: val})
			}
		}
		if len(pts) > 0 {
			out = append(out, charts.Series{
				Name:   name,
				Color:  charts.DefaultSeriesPalette[i%len(charts.DefaultSeriesPalette)],
				Points: pts,
			})
		}
	}
	return out
}

func (m Model) renderMetricSummaryTable(width int, unit string) string {
	if m.metrics.detail == nil || len(m.metrics.detail.Series) == 0 {
		return m.styles.muted.Render("No summary statistics.")
	}
	agg := m.metrics.currentAgg()
	lines := []string{
		m.styles.tableHeader.Render(fmt.Sprintf("%-24s %10s %10s %10s", "SERIES", strings.ToUpper(agg), "POINTS", "UNIT")),
	}
	for i, s := range m.metrics.detail.Series {
		if i >= 6 {
			break
		}
		label := formatLabels(s.Labels)
		if label == "" {
			label = s.Name
		}
		val := seriesSummaryOrLatest(s, agg)
		u := s.Unit
		if u == "" {
			u = unit
		}
		row := fmt.Sprintf("%-24s %10s %10d %10s",
			truncateText(label, 24),
			charts.FormatValue(val, u),
			len(s.Points),
			truncateText(u, 10),
		)
		lines = append(lines, truncateText(row, max(width, 20)))
	}
	return strings.Join(lines, "\n")
}
