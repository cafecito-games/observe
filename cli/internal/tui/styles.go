// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import "github.com/charmbracelet/lipgloss"

type theme struct {
	headerBar     lipgloss.Style
	brand         lipgloss.Style
	filterPill    lipgloss.Style
	rangePill     lipgloss.Style
	liveBadge     lipgloss.Style
	pausedBadge   lipgloss.Style
	offlineBadge  lipgloss.Style
	tabActive     lipgloss.Style
	tabInactive   lipgloss.Style
	panel         lipgloss.Style
	panelTitle    lipgloss.Style
	drawer        lipgloss.Style
	tableHeader   lipgloss.Style
	rowSelected   lipgloss.Style
	rowNormal     lipgloss.Style
	muted         lipgloss.Style
	accent        lipgloss.Style
	okBadge       lipgloss.Style
	warnBadge     lipgloss.Style
	errBadge      lipgloss.Style
	infoBadge     lipgloss.Style
	searchBar     lipgloss.Style
	footer        lipgloss.Style
	helpModal     lipgloss.Style
	kpiCard       lipgloss.Style
	kpiLabel      lipgloss.Style
	kpiValue      lipgloss.Style
	subTabActive  lipgloss.Style
	subTabPassive lipgloss.Style
}

func defaultTheme() theme {
	return theme{
		headerBar: lipgloss.NewStyle().
			Background(lipgloss.Color("#0F172A")).
			Foreground(lipgloss.Color("#F8FAFC")).
			Padding(0, 1),
		brand: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#38BDF8")),
		filterPill: lipgloss.NewStyle().
			Background(lipgloss.Color("#1E293B")).
			Foreground(lipgloss.Color("#E2E8F0")).
			Padding(0, 1),
		rangePill: lipgloss.NewStyle().
			Background(lipgloss.Color("#1E3A8A")).
			Foreground(lipgloss.Color("#DBEAFE")).
			Bold(true).
			Padding(0, 1),
		liveBadge: lipgloss.NewStyle().
			Background(lipgloss.Color("#065F46")).
			Foreground(lipgloss.Color("#A7F3D0")).
			Bold(true).
			Padding(0, 1),
		pausedBadge: lipgloss.NewStyle().
			Background(lipgloss.Color("#78350F")).
			Foreground(lipgloss.Color("#FDE68A")).
			Bold(true).
			Padding(0, 1),
		offlineBadge: lipgloss.NewStyle().
			Background(lipgloss.Color("#334155")).
			Foreground(lipgloss.Color("#CBD5E1")).
			Bold(true).
			Padding(0, 1),
		tabActive: lipgloss.NewStyle().
			Background(lipgloss.Color("#0284C7")).
			Foreground(lipgloss.Color("#F8FAFC")).
			Bold(true).
			Padding(0, 1),
		tabInactive: lipgloss.NewStyle().
			Background(lipgloss.Color("#1E293B")).
			Foreground(lipgloss.Color("#94A3B8")).
			Padding(0, 1),
		panel: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#334155")).
			Padding(0, 1),
		panelTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#E2E8F0")),
		drawer: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#38BDF8")).
			Padding(0, 1),
		tableHeader: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#94A3B8")),
		rowSelected: lipgloss.NewStyle().
			Background(lipgloss.Color("#1E3A5F")).
			Foreground(lipgloss.Color("#F8FAFC")).
			Bold(true),
		rowNormal: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#CBD5E1")),
		muted: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#64748B")),
		accent: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#38BDF8")).
			Bold(true),
		okBadge: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#34D399")).
			Bold(true),
		warnBadge: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F59E0B")).
			Bold(true),
		errBadge: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F43F5E")).
			Bold(true),
		infoBadge: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#38BDF8")).
			Bold(true),
		searchBar: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("#38BDF8")).
			Padding(0, 1),
		footer: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#94A3B8")),
		helpModal: lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("#38BDF8")).
			Background(lipgloss.Color("#0F172A")).
			Foreground(lipgloss.Color("#E2E8F0")).
			Padding(1, 2),
		kpiCard: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#334155")).
			Padding(0, 1),
		kpiLabel: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#94A3B8")),
		kpiValue: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#F8FAFC")),
		subTabActive: lipgloss.NewStyle().
			Background(lipgloss.Color("#334155")).
			Foreground(lipgloss.Color("#F8FAFC")).
			Bold(true).
			Padding(0, 1),
		subTabPassive: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#94A3B8")).
			Padding(0, 1),
	}
}
