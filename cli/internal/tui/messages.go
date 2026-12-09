// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type refreshTickMsg time.Time

type projectsLoadedMsg struct {
	projects []client.ProjectSummary
	err      error
}

type overviewLoadedMsg struct {
	tickDuration *client.MetricQueryResult
	systemMs     *client.MetricQueryResult
	players      *client.MetricQueryResult
	ecsMemory    *client.MetricQueryResult
	stats        *client.ServerStats
	alerts       *client.AlertsSnapshot
	logs         *client.LogPage
	err          error
}

type metricNamesLoadedMsg struct {
	names []client.MetricNameInfo
	err   error
}

type metricDetailLoadedMsg struct {
	name   string
	result *client.MetricQueryResult
	err    error
}

type logsLoadedMsg struct {
	page *client.LogPage
	err  error
}

type tailStartedMsg struct {
	generation uint64
	records    <-chan client.LogRecord
	errs       <-chan error
	supported  bool
}

type tailLogMsg struct {
	generation uint64
	record     client.LogRecord
	records    <-chan client.LogRecord
	errs       <-chan error
}

type tailEndedMsg struct {
	generation uint64
	err        error
}

type issuesLoadedMsg struct {
	issues []client.IssueGroup
	err    error
}

type issueDetailLoadedMsg struct {
	detail *client.IssueDetail
	err    error
}

type issueUpdatedMsg struct {
	issue *client.IssueGroup
	err   error
}

type issueGitHubFiledMsg struct {
	groupID  string
	response *client.CreateIssueGitHubIssueResponse
	err      error
}

type attachmentLoadedMsg struct {
	eventID  string
	filename string
	data     []byte
	err      error
}

type feedbackLoadedMsg struct {
	items []client.FeedbackRecord
	err   error
}

type tracesLoadedMsg struct {
	transactions []client.TransactionRecord
	sessions     []client.SessionRollup
	err          error
}

type traceDetailLoadedMsg struct {
	bundle *client.TraceBundle
	err    error
}

type alertsLoadedMsg struct {
	alerts *client.AlertsSnapshot
	stats  *client.ServerStats
	err    error
}
