// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"time"

	"github.com/cafecito-games/observe/internal/model"
)

type refreshTickMsg time.Time

type projectsLoadedMsg struct {
	projects []model.ProjectSummary
	err      error
}

type overviewLoadedMsg struct {
	tickDuration *model.MetricQueryResult
	systemMs     *model.MetricQueryResult
	players      *model.MetricQueryResult
	ecsMemory    *model.MetricQueryResult
	stats        *model.ServerStats
	alerts       *model.AlertsSnapshot
	logs         *model.LogPage
	err          error
}

type metricNamesLoadedMsg struct {
	names []model.MetricNameInfo
	err   error
}

type metricDetailLoadedMsg struct {
	name   string
	result *model.MetricQueryResult
	err    error
}

type logsLoadedMsg struct {
	page *model.LogPage
	err  error
}

type tailStartedMsg struct {
	generation uint64
	records    <-chan model.LogRecord
	errs       <-chan error
	supported  bool
}

type tailLogMsg struct {
	generation uint64
	record     model.LogRecord
	records    <-chan model.LogRecord
	errs       <-chan error
}

type tailEndedMsg struct {
	generation uint64
	err        error
}

type issuesLoadedMsg struct {
	issues []model.IssueGroup
	err    error
}

type issueDetailLoadedMsg struct {
	detail *model.IssueDetail
	err    error
}

type issueUpdatedMsg struct {
	issue *model.IssueGroup
	err   error
}

type attachmentLoadedMsg struct {
	eventID  string
	filename string
	data     []byte
	err      error
}

type feedbackLoadedMsg struct {
	items []model.FeedbackRecord
	err   error
}

type tracesLoadedMsg struct {
	transactions []model.TransactionRecord
	sessions     []model.SessionRollup
	err          error
}

type traceDetailLoadedMsg struct {
	bundle *model.TraceBundle
	err    error
}

type alertsLoadedMsg struct {
	alerts *model.AlertsSnapshot
	stats  *model.ServerStats
	err    error
}
