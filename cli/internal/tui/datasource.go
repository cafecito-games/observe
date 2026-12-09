// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cafecito-games/observe/sdk/go/client"
)

// DataSource provides read access and optional live log tailing to the Observe TUI.
// Both pkg/client.Client and offline SQLite archive wrappers satisfy this interface.
type DataSource interface {
	client.QueryBackend
	ListProjects(ctx context.Context) ([]client.ProjectSummary, error)
	TailLogs(ctx context.Context, query client.LogQuery) (<-chan client.LogRecord, <-chan error)
	CreateIssueGitHubIssue(ctx context.Context, groupID string, req client.CreateIssueGitHubIssueRequest) (client.CreateIssueGitHubIssueResponse, error)
}

// Tab identifies one of the six top-level TUI views.
type Tab int

const (
	TabOverview Tab = iota
	TabMetrics
	TabLogs
	TabIssues
	TabTraces
	TabAlerts
)

var tabLabels = []string{
	"1 Overview",
	"2 Metrics",
	"3 Logs",
	"4 Issues",
	"5 Traces",
	"6 Alerts",
}

// TimeRange defines a selectable lookback window and appropriate metric rollup step.
type TimeRange struct {
	Label    string
	Duration time.Duration
	Step     time.Duration
}

var timeRanges = []TimeRange{
	{Label: "15m", Duration: 15 * time.Minute, Step: 10 * time.Second},
	{Label: "1h", Duration: time.Hour, Step: time.Minute},
	{Label: "6h", Duration: 6 * time.Hour, Step: 5 * time.Minute},
	{Label: "24h", Duration: 24 * time.Hour, Step: 15 * time.Minute},
	{Label: "7d", Duration: 7 * 24 * time.Hour, Step: time.Hour},
}

// Options configures the initial state and runtime behavior of the Observe TUI.
type Options struct {
	Project         string
	Service         string
	ServerID        string
	InitialTab      Tab
	TimeRange       string
	RefreshInterval time.Duration
	Offline         bool
	NoAltScreen     bool
	Now             func() time.Time
}

// Run starts the interactive Bubble Tea TUI program until the user quits or ctx is canceled.
func Run(ctx context.Context, source DataSource, opts Options) error {
	m := NewModel(source, opts)
	defer m.Close()

	programOpts := []tea.ProgramOption{tea.WithContext(ctx)}
	if !opts.NoAltScreen {
		programOpts = append(programOpts, tea.WithAltScreen())
	}

	program := tea.NewProgram(m, programOpts...)
	_, err := program.Run()
	return err
}

func resolveTimeRangeIndex(label string) int {
	for i, tr := range timeRanges {
		if tr.Label == label {
			return i
		}
	}
	return 1 // default "1h"
}
