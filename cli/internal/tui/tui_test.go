// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/tui"
	"github.com/cafecito-games/observe/sdk/go/client"
)

var _ tui.DataSource = (*client.Client)(nil)

type mockDataSource struct {
	mu sync.Mutex

	err             error
	tailUnsupported bool
	tailRecords     []client.LogRecord
	issues          []client.IssueGroup
	updatedStatuses map[string]client.IssueStatus
	lastLogSearch   string
	lastMetricAggs  []string
	now             time.Time
	githubFileCalls int
	lastGitHubGroup string
	lastGitHubReq   client.CreateIssueGitHubIssueRequest
	githubFileResp  client.CreateIssueGitHubIssueResponse
	githubFileErr   error
	githubFileHook  func(groupID string, req client.CreateIssueGitHubIssueRequest) (client.CreateIssueGitHubIssueResponse, error)
}

func newMockDataSource() *mockDataSource {
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	return &mockDataSource{
		now:             now,
		updatedStatuses: map[string]client.IssueStatus{},
		issues: []client.IssueGroup{
			{
				GroupID:     "grp-panic-1",
				ProjectID:   "1",
				Status:      client.IssueStatusUnresolved,
				Level:       "error",
				Title:       "runtime error: invalid memory address",
				Culprit:     "world/combat.go",
				Service:     "gameserver",
				FirstSeen:   now.Add(-2 * time.Hour),
				LastSeen:    now.Add(-5 * time.Minute),
				EventCount:  17,
				LastEventID: "evt-100",
				LastRelease: "v1.4.2",
				LastEnv:     "prod",
			},
			{
				GroupID:     "grp-net-2",
				ProjectID:   "1",
				Status:      client.IssueStatusUnresolved,
				Level:       "warning",
				Title:       "websocket write deadline exceeded",
				Service:     "api",
				FirstSeen:   now.Add(-time.Hour),
				LastSeen:    now.Add(-2 * time.Minute),
				EventCount:  4,
				LastEventID: "evt-101",
			},
		},
	}
}

func (m *mockDataSource) Stats(_ context.Context) (*client.ServerStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return &client.ServerStats{
		UptimeSeconds:      7200,
		EnvelopesAccepted:  4500,
		EnvelopesRejected:  3,
		MetricsIngested:    320000,
		LogsIngested:       1500,
		EventsIngested:     24,
		AttachmentsStored:  6,
		FeedbackIngested:   5,
		TransactionsStored: 400,
		SessionsIngested:   250,
		QueueDepth:         4,
		DroppedOnBackpress: 0,
		SeriesCount:        118,
		TotalDiskBytes:     256 * 1024 * 1024,
		Partitions: []client.PartitionInfo{
			{Day: "2026-12-07", SizeBytes: 120 * 1024 * 1024, Sealed: false, Archived: false},
			{Day: "2026-12-06", SizeBytes: 136 * 1024 * 1024, Sealed: true, Archived: true},
		},
	}, nil
}

func (m *mockDataSource) ListProjects(_ context.Context) ([]client.ProjectSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return []client.ProjectSummary{
		{ID: "1", Slug: "game-server", StripIP: true},
		{ID: "2", Slug: "game-client", StripIP: true},
	}, nil
}

func (m *mockDataSource) ListMetricNames(_ context.Context, _ string) ([]client.MetricNameInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return []client.MetricNameInfo{
		{ProjectID: "1", Name: "game.tick.duration_ms", Type: client.MetricTypeDistribution, Unit: "ms", Series: 2},
		{ProjectID: "1", Name: "game.tick.system_ms", Type: client.MetricTypeDistribution, Unit: "ms", Series: 12},
		{ProjectID: "1", Name: "game.players", Type: client.MetricTypeGauge, Unit: "count", Series: 1},
		{ProjectID: "1", Name: "game.ecs.memory_used_bytes", Type: client.MetricTypeGauge, Unit: "bytes", Series: 1},
	}, nil
}

func (m *mockDataSource) QueryMetrics(_ context.Context, query client.MetricQuery) (*client.MetricQueryResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.lastMetricAggs = append([]string(nil), query.Aggregations...)
	base := m.now.Add(-30 * time.Minute)

	switch query.Name {
	case "game.tick.system_ms":
		return &client.MetricQueryResult{
			Name: query.Name,
			From: query.From,
			To:   query.To,
			Step: query.Step,
			Series: []client.MetricSeriesResult{
				{
					Name:    query.Name,
					Type:    client.MetricTypeDistribution,
					Unit:    "ms",
					Labels:  map[string]string{"system": "combat_resolution"},
					Summary: map[string]float64{"p99": 16.4},
				},
				{
					Name:    query.Name,
					Type:    client.MetricTypeDistribution,
					Unit:    "ms",
					Labels:  map[string]string{"system": "ai_perception"},
					Summary: map[string]float64{"p99": 7.2},
				},
			},
		}, nil
	case "game.players":
		return &client.MetricQueryResult{
			Name: query.Name,
			Series: []client.MetricSeriesResult{
				{
					Name: query.Name,
					Type: client.MetricTypeGauge,
					Unit: "count",
					Points: []client.MetricPoint{
						{Timestamp: base, Values: map[string]float64{"last": 32}},
						{Timestamp: base.Add(10 * time.Minute), Values: map[string]float64{"last": 45}},
						{Timestamp: base.Add(20 * time.Minute), Values: map[string]float64{"last": 58}},
					},
					Summary: map[string]float64{"last": 58},
				},
			},
		}, nil
	case "game.ecs.memory_used_bytes":
		return &client.MetricQueryResult{
			Name: query.Name,
			Series: []client.MetricSeriesResult{
				{
					Name: query.Name,
					Type: client.MetricTypeGauge,
					Unit: "bytes",
					Points: []client.MetricPoint{
						{Timestamp: base, Values: map[string]float64{"last": 64 * 1024 * 1024}},
						{Timestamp: base.Add(15 * time.Minute), Values: map[string]float64{"last": 82 * 1024 * 1024}},
					},
					Summary: map[string]float64{"last": 82 * 1024 * 1024},
				},
			},
		}, nil
	default:
		return &client.MetricQueryResult{
			Name: query.Name,
			From: query.From,
			To:   query.To,
			Step: query.Step,
			Series: []client.MetricSeriesResult{
				{
					Name: query.Name,
					Type: client.MetricTypeDistribution,
					Unit: "ms",
					Points: []client.MetricPoint{
						{Timestamp: base, Values: map[string]float64{"p50": 11.2, "p95": 23.4, "p99": 38.5, "avg": 14.0, "max": 44.0, "rate": 20.0}},
						{Timestamp: base.Add(10 * time.Minute), Values: map[string]float64{"p50": 13.0, "p95": 28.1, "p99": 47.2, "avg": 16.5, "max": 52.0, "rate": 20.0}},
						{Timestamp: base.Add(20 * time.Minute), Values: map[string]float64{"p50": 12.1, "p95": 26.0, "p99": 41.0, "avg": 15.1, "max": 48.0, "rate": 20.0}},
					},
					Summary: map[string]float64{"p50": 12.1, "p95": 26.0, "p99": 47.2, "avg": 15.2, "max": 52.0, "rate": 20.0},
				},
			},
		}, nil
	}
}

func (m *mockDataSource) QueryLogs(_ context.Context, query client.LogQuery) (*client.LogPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.lastLogSearch = query.Search
	return &client.LogPage{
		Logs: []client.LogRecord{
			{
				ID:          1,
				Timestamp:   m.now.Add(-2 * time.Minute),
				ProjectID:   "1",
				Level:       "warn",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "v1.4.2",
				TraceID:     "trace-abc-99",
				Body:        "slow tick exceeded 45ms budget",
				Attributes:  map[string]any{"tick_ms": 48.7, "zone": "town_square"},
			},
			{
				ID:        2,
				Timestamp: m.now.Add(-time.Minute),
				ProjectID: "1",
				Level:     "error",
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "failed to flush player inventory",
			},
		},
	}, nil
}

func (m *mockDataSource) TailLogs(ctx context.Context, _ client.LogQuery) (<-chan client.LogRecord, <-chan error) {
	m.mu.Lock()
	unsupported := m.tailUnsupported
	toSend := append([]client.LogRecord(nil), m.tailRecords...)
	m.mu.Unlock()

	if unsupported {
		return nil, nil
	}

	records := make(chan client.LogRecord, len(toSend)+1)
	errs := make(chan error, 1)
	go func() {
		defer close(records)
		defer close(errs)
		for _, rec := range toSend {
			select {
			case records <- rec:
			case <-ctx.Done():
				return
			}
		}
		<-ctx.Done()
	}()
	return records, errs
}

func (m *mockDataSource) ListIssues(_ context.Context, _ client.IssueQuery) ([]client.IssueGroup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return append([]client.IssueGroup(nil), m.issues...), nil
}

func (m *mockDataSource) GetIssue(_ context.Context, groupID string, _ int) (*client.IssueDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	var target client.IssueGroup
	for _, iss := range m.issues {
		if iss.GroupID == groupID {
			target = iss
			break
		}
	}
	rawEvent := json.RawMessage(`{
		"exception": {"values": [{"type": "RuntimeError", "value": "nil combat target", "stacktrace": {"frames": [{"filename": "combat.go", "function": "ResolveSwing", "lineno": 142, "in_app": true}]}}]},
		"breadcrumbs": {"values": [{"category": "combat", "message": "player swung sword"}]}
	}`)
	return &client.IssueDetail{
		Issue: target,
		Events: []client.EventRecord{
			{
				EventID:     "evt-100",
				GroupID:     groupID,
				Timestamp:   m.now,
				Title:       target.Title,
				Release:     "v1.4.2",
				Environment: "prod",
				Tags:        map[string]string{"server_id": "node-1", "zone": "town_square"},
				RawPayload:  rawEvent,
				Attachments: []client.AttachmentMeta{
					{EventID: "evt-100", Filename: "bug_report.json", SizeBytes: 42},
				},
			},
		},
	}, nil
}

func (m *mockDataSource) UpdateIssueStatus(_ context.Context, groupID string, status client.IssueStatus) (*client.IssueGroup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.updatedStatuses[groupID] = status
	for i := range m.issues {
		if m.issues[i].GroupID == groupID {
			m.issues[i].Status = status
			updated := m.issues[i]
			return &updated, nil
		}
	}
	return &client.IssueGroup{GroupID: groupID, Status: status}, nil
}

func (m *mockDataSource) CreateIssueGitHubIssue(_ context.Context, groupID string, req client.CreateIssueGitHubIssueRequest) (client.CreateIssueGitHubIssueResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.githubFileCalls++
	m.lastGitHubGroup = groupID
	m.lastGitHubReq = req
	if m.err != nil {
		return client.CreateIssueGitHubIssueResponse{}, m.err
	}
	if m.githubFileHook != nil {
		return m.githubFileHook(groupID, req)
	}
	if m.githubFileErr != nil {
		return client.CreateIssueGitHubIssueResponse{}, m.githubFileErr
	}
	return m.githubFileResp, nil
}

func (m *mockDataSource) GetEvent(_ context.Context, eventID string) (*client.EventRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return &client.EventRecord{EventID: eventID}, nil
}

func (m *mockDataSource) GetAttachment(_ context.Context, eventID, filename string) (*client.AttachmentMeta, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, nil, m.err
	}
	payload := []byte(`{"character":"Alden","zone":"dungeon_crypt","fps":59.8}`)
	return &client.AttachmentMeta{
		EventID:   eventID,
		Filename:  filename,
		SizeBytes: int64(len(payload)),
	}, payload, nil
}

func (m *mockDataSource) QueryFeedback(_ context.Context, _ client.FeedbackQuery) ([]client.FeedbackRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return []client.FeedbackRecord{
		{
			ID:                "fb-42",
			AssociatedEventID: "evt-100",
			ProjectID:         "2",
			Timestamp:         m.now.Add(-10 * time.Minute),
			Name:              "Alden",
			Message:           "clipped through the inn stairs",
			Release:           "v1.4.2",
			Environment:       "prod",
		},
	}, nil
}

func (m *mockDataSource) QueryTransactions(_ context.Context, _ client.TransactionQuery) ([]client.TransactionRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return []client.TransactionRecord{
		{
			EventID:    "tx-1",
			TraceID:    "trace-abc-99",
			SpanID:     "span-root",
			Timestamp:  m.now,
			ProjectID:  "1",
			Name:       "tick.process_zone",
			Op:         "game.tick",
			Status:     "ok",
			DurationMs: 42.5,
			Service:    "gameserver",
			SpanCount:  2,
		},
	}, nil
}

func (m *mockDataSource) GetTrace(_ context.Context, traceID string) (*client.TraceBundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	endSec := float64(m.now.UnixNano()) / 1e9
	startSec := endSec - 0.0425
	rawTx, _ := json.Marshal(map[string]any{
		"spans": []map[string]any{
			{"op": "ecs.combat", "description": "resolve_hits", "status": "ok", "start_timestamp": startSec + 0.005, "timestamp": startSec + 0.025},
			{"op": "db.query", "description": "save_inventory", "status": "ok", "start_timestamp": startSec + 0.026, "timestamp": endSec - 0.002},
		},
	})
	return &client.TraceBundle{
		TraceID: traceID,
		Transactions: []client.TransactionRecord{
			{
				EventID:    "tx-1",
				TraceID:    traceID,
				Timestamp:  m.now,
				Name:       "tick.process_zone",
				Op:         "game.tick",
				Status:     "ok",
				DurationMs: 42.5,
				RawPayload: rawTx,
			},
		},
		Logs: []client.LogRecord{
			{ID: 1, Timestamp: m.now, Level: "warn", Body: "slow tick exceeded 45ms budget", TraceID: traceID},
		},
		Events: []client.EventRecord{
			{EventID: "evt-100", Title: "runtime error: invalid memory address"},
		},
	}, nil
}

func (m *mockDataSource) QuerySessions(_ context.Context, _ client.SessionQuery) ([]client.SessionRollup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	return []client.SessionRollup{
		{
			ProjectID:     "2",
			BucketHour:    m.now.Truncate(time.Hour),
			Release:       "v1.4.2",
			Environment:   "prod",
			Total:         500,
			OK:            497,
			Crashed:       3,
			CrashFreeRate: 0.994,
		},
	}, nil
}

func (m *mockDataSource) GetAlerts(_ context.Context, _ int) (*client.AlertsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	val := 51.4
	return &client.AlertsSnapshot{
		States: []client.AlertState{
			{
				RuleID:      "gameserver-tick-overrun-p99",
				GroupKey:    "node-1",
				State:       client.AlertStatusFiring,
				Severity:    "critical",
				Since:       m.now.Add(-5 * time.Minute),
				LastEval:    m.now,
				LastValue:   &val,
				LastMessage: "p99 51.4ms > 45ms",
			},
			{
				RuleID:   "gameserver-silent",
				GroupKey: "node-1",
				State:    client.AlertStatusOK,
				Severity: "critical",
				Since:    m.now.Add(-2 * time.Hour),
				LastEval: m.now,
			},
		},
		History: []client.AlertTransition{
			{
				ID:           1,
				RuleID:       "gameserver-tick-overrun-p99",
				TransitionAt: m.now.Add(-5 * time.Minute),
				FromState:    client.AlertStatusPending,
				ToState:      client.AlertStatusFiring,
				Summary:      "tick latency over budget",
				Notified:     true,
			},
		},
	}, nil
}

// execCmd recursively executes non-ticker tea.Cmds returned by Update so headless tests
// deterministically process async data responses without spawning background sleeps.
func execCmd(t *testing.T, modelVal tui.Model, cmd tea.Cmd, maxDepth int) tui.Model {
	t.Helper()
	if cmd == nil || maxDepth <= 0 {
		return modelVal
	}
	msg := cmd()
	if msg == nil {
		return modelVal
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			modelVal = execCmd(t, modelVal, sub, maxDepth-1)
		}
		return modelVal
	}
	nextModel, nextCmd := modelVal.Update(msg)
	updated, ok := nextModel.(tui.Model)
	require.True(t, ok)
	return execCmd(t, updated, nextCmd, maxDepth-1)
}

func sendKey(t *testing.T, m tui.Model, key string) (tui.Model, tea.Cmd) {
	t.Helper()
	var msg tea.KeyMsg
	switch key {
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "backspace":
		msg = tea.KeyMsg{Type: tea.KeyBackspace}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "ctrl+c":
		msg = tea.KeyMsg{Type: tea.KeyCtrlC}
	case "ctrl+d":
		msg = tea.KeyMsg{Type: tea.KeyCtrlD}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	}
	next, cmd := m.Update(msg)
	updated, ok := next.(tui.Model)
	require.True(t, ok)
	return updated, cmd
}

func TestTUIAllSixTabsAndInteractions(t *testing.T) {
	t.Parallel()

	mock := newMockDataSource()
	mock.tailRecords = []client.LogRecord{
		{
			ID:        999,
			Timestamp: mock.now,
			Level:     "error",
			Service:   "gameserver",
			ServerID:  "node-1",
			Body:      "live sse combat timeout",
			TraceID:   "trace-abc-99",
		},
	}

	m := tui.NewModel(mock, tui.Options{
		Project:         "game-server",
		ServerID:        "node-1",
		TimeRange:       "1h",
		RefreshInterval: time.Hour, // avoid timer firing during test
		Now:             func() time.Time { return mock.now },
	})
	defer m.Close()

	// Resize to standard desktop terminal
	next, _ := m.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	m = next.(tui.Model)

	// Load initial Overview data (simulate initial load without waiting on tick timer)
	m, cmd := sendKey(t, m, "r")
	m = execCmd(t, m, cmd, 4)

	// 1. Overview view assertions
	view1 := m.View()
	assert.Contains(t, view1, "OBSERVE")
	assert.Contains(t, view1, "LIVE")
	assert.Contains(t, view1, "game.tick.duration_ms")
	assert.Contains(t, view1, "50ms tick budget")
	assert.Contains(t, view1, "combat_resolution")
	assert.Contains(t, view1, "Players (game.players)")
	assert.Contains(t, view1, "ECS Memory")
	assert.Contains(t, view1, "gameserver-tick-overrun-p99")
	assert.Contains(t, view1, "slow tick exceeded 45ms budget")

	// Global controls: time range cycle (1h -> 6h), live/pause toggle, help overlay
	m, cmd = sendKey(t, m, "t")
	assert.Equal(t, "6h", m.TimeRangeLabel())
	m = execCmd(t, m, cmd, 2)

	m, _ = sendKey(t, m, " ")
	assert.False(t, m.IsLive())
	assert.Contains(t, m.View(), "PAUSED")
	m, _ = sendKey(t, m, " ")
	assert.True(t, m.IsLive())

	m, _ = sendKey(t, m, "?")
	assert.Contains(t, m.View(), "Observe TUI Keybindings")
	m, _ = sendKey(t, m, "esc")
	assert.NotContains(t, m.View(), "Observe TUI Keybindings")

	// 2. Metrics Explorer tab
	m, cmd = sendKey(t, m, "2")
	assert.Equal(t, tui.TabMetrics, m.ActiveTab())
	m = execCmd(t, m, cmd, 5)
	view2 := m.View()
	assert.Contains(t, view2, "game.tick.duration_ms")
	assert.Contains(t, view2, "game.players")

	// Navigate down and cycle aggregation
	m, cmd = sendKey(t, m, "j")
	m = execCmd(t, m, cmd, 3)
	m, cmd = sendKey(t, m, "a")
	m = execCmd(t, m, cmd, 3)
	assert.Contains(t, m.View(), "p95")

	// Filter metrics with /
	m, _ = sendKey(t, m, "/")
	for _, ch := range "players" {
		m, _ = sendKey(t, m, string(ch))
	}
	m, cmd = sendKey(t, m, "enter")
	m = execCmd(t, m, cmd, 3)
	assert.Contains(t, m.View(), "filter: players")
	m, cmd = sendKey(t, m, "esc")
	m = execCmd(t, m, cmd, 3)

	// 3. Logs & Live Tail tab
	m, cmd = sendKey(t, m, "3")
	assert.Equal(t, tui.TabLogs, m.ActiveTab())
	// Execute only bounded depth because SSE waits for ctx cancel after sending tailRecords.
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			msg := sub()
			nextM, nextCmd := m.Update(msg)
			m = nextM.(tui.Model)
			if nextCmd != nil {
				// Pull the single queued SSE record
				msg2 := nextCmd()
				nextM2, _ := m.Update(msg2)
				m = nextM2.(tui.Model)
			}
		}
	}
	view3 := m.View()
	assert.Contains(t, view3, "live sse combat timeout")
	assert.Contains(t, view3, "SSE LIVE")

	// Cycle level filter & search
	m, _ = sendKey(t, m, "l")
	assert.Contains(t, m.View(), "WARN+ERR")

	m, _ = sendKey(t, m, "/")
	for _, ch := range "timeout" {
		m, _ = sendKey(t, m, string(ch))
	}
	m, _ = sendKey(t, m, "enter")
	assert.Contains(t, m.View(), "timeout")

	// Open log detail drawer and jump to trace via 'T'
	m, _ = sendKey(t, m, "enter")
	assert.Contains(t, m.View(), "Log Detail")
	m, cmd = sendKey(t, m, "T")
	assert.Equal(t, tui.TabTraces, m.ActiveTab())
	m = execCmd(t, m, cmd, 4)

	// 5. Traces & Releases assertions (arrived via 'T' jump)
	view5 := m.View()
	assert.Contains(t, view5, "Trace Waterfall: trace-abc-99")
	assert.Contains(t, view5, "ecs.combat")
	assert.Contains(t, view5, "db.query")
	assert.Contains(t, view5, "Correlated Logs")
	assert.Contains(t, view5, "Release Health")
	assert.Contains(t, view5, "99.40%")

	// 4. Issues & Feedback tab
	m, cmd = sendKey(t, m, "4")
	assert.Equal(t, tui.TabIssues, m.ActiveTab())
	m = execCmd(t, m, cmd, 4)
	assert.Contains(t, m.View(), "runtime error: invalid memory address")

	// Open issue detail drawer -> loads stacktrace, breadcrumbs, tags, and inline bug_report.json preview
	m, cmd = sendKey(t, m, "enter")
	m = execCmd(t, m, cmd, 5)
	view4Detail := m.View()
	assert.Contains(t, view4Detail, "ResolveSwing")
	assert.Contains(t, view4Detail, "player swung sword")
	assert.Contains(t, view4Detail, "bug_report.json")
	assert.Contains(t, view4Detail, "dungeon_crypt")

	// Resolve ('x') and ignore ('i')
	m, cmd = sendKey(t, m, "x")
	m = execCmd(t, m, cmd, 3)
	mock.mu.Lock()
	assert.Equal(t, client.IssueStatusResolved, mock.updatedStatuses["grp-panic-1"])
	mock.mu.Unlock()

	m, _ = sendKey(t, m, "j")
	m, cmd = sendKey(t, m, "i")
	m = execCmd(t, m, cmd, 3)
	mock.mu.Lock()
	assert.Equal(t, client.IssueStatusIgnored, mock.updatedStatuses["grp-net-2"])
	mock.mu.Unlock()

	// Toggle /bug Player Feedback sub-tab
	m, cmd = sendKey(t, m, "f")
	m = execCmd(t, m, cmd, 4)
	view4Feedback := m.View()
	assert.Contains(t, view4Feedback, "Alden")
	assert.Contains(t, view4Feedback, "clipped through the inn stairs")
	m, _ = sendKey(t, m, "enter")
	assert.Contains(t, m.View(), "Player /bug Feedback")

	// 6. Alerts & Health tab
	m, cmd = sendKey(t, m, "6")
	assert.Equal(t, tui.TabAlerts, m.ActiveTab())
	m = execCmd(t, m, cmd, 4)
	view6 := m.View()
	assert.Contains(t, view6, "Alert Rules")
	assert.Contains(t, view6, "FIRING")
	assert.Contains(t, view6, "Recent Alert History")
	assert.Contains(t, view6, "Observe Server Health")
	assert.Contains(t, view6, "2026-12-07")
	assert.Contains(t, view6, "archived")

	// Narrow terminal resize renders cleanly without panicking
	next, _ = m.Update(tea.WindowSizeMsg{Width: 50, Height: 20})
	m = next.(tui.Model)
	assert.NotEmpty(t, m.View())

	// Quit via 'q'
	_, quitCmd := sendKey(t, m, "q")
	require.NotNil(t, quitCmd)
	assert.IsType(t, tea.QuitMsg{}, quitCmd())
}

func TestTUIOfflineModeAndErrorStates(t *testing.T) {
	t.Parallel()

	t.Run("offline archive with nil TailLogs degrades gracefully", func(t *testing.T) {
		t.Parallel()
		mock := newMockDataSource()
		mock.tailUnsupported = true

		m := tui.NewModel(mock, tui.Options{
			InitialTab: tui.TabLogs,
			Offline:    true,
			Now:        func() time.Time { return mock.now },
		})
		defer m.Close()

		assert.False(t, m.IsLive())
		// Pressing space in offline mode keeps live disabled.
		m, _ = sendKey(t, m, " ")
		assert.False(t, m.IsLive())

		m, cmd := sendKey(t, m, "r")
		m = execCmd(t, m, cmd, 4)
		view := m.View()
		assert.Contains(t, view, "OFFLINE")
		assert.Contains(t, view, "TAIL:UNAVAILABLE")
		assert.Contains(t, view, "slow tick exceeded 45ms budget")
	})

	t.Run("backend errors surface in view without panicking", func(t *testing.T) {
		t.Parallel()
		mock := newMockDataSource()
		mock.err = errors.New("connection refused")

		m := tui.NewModel(mock, tui.Options{
			InitialTab: tui.TabOverview,
			Offline:    true,
			Now:        func() time.Time { return mock.now },
		})
		defer m.Close()

		for _, key := range []string{"r", "2", "3", "4", "5", "6"} {
			var cmd tea.Cmd
			m, cmd = sendKey(t, m, key)
			m = execCmd(t, m, cmd, 3)
			view := m.View()
			assert.Contains(t, view, "Error: connection refused")
		}
	})

	t.Run("ctrl+c quits cleanly", func(t *testing.T) {
		t.Parallel()
		m := tui.NewModel(nil, tui.Options{Offline: true})
		defer m.Close()
		_, cmd := sendKey(t, m, "ctrl+c")
		require.NotNil(t, cmd)
		assert.IsType(t, tea.QuitMsg{}, cmd())
	})
}

func TestTUIIssueDetailGitHubDisplayAndFiling(t *testing.T) {
	t.Parallel()

	mock := newMockDataSource()
	mock.issues[0].GitHubIssues = []client.IssueGitHubLink{
		{
			ID:          1,
			GroupID:     "grp-panic-1",
			Repo:        "cafecito-games/uzir",
			IssueNumber: 123,
			HTMLURL:     "https://github.com/cafecito-games/uzir/issues/123",
		},
	}
	mock.githubFileHook = func(groupID string, req client.CreateIssueGitHubIssueRequest) (client.CreateIssueGitHubIssueResponse, error) {
		if groupID == "grp-panic-1" && !req.AllowDuplicate {
			return client.CreateIssueGitHubIssueResponse{}, &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "github issue already linked for grp-panic-1: cafecito-games/uzir#123 (https://github.com/cafecito-games/uzir/issues/123)",
			}
		}
		return client.CreateIssueGitHubIssueResponse{
			IssueGitHubLink: client.IssueGitHubLink{
				ID:          2,
				GroupID:     groupID,
				Repo:        "cafecito-games/uzir",
				IssueNumber: 124,
				HTMLURL:     "https://github.com/cafecito-games/uzir/issues/124",
			},
			AuthKind: client.GitHubFilingAuthUserOAuth,
		}, nil
	}

	m := tui.NewModel(mock, tui.Options{
		InitialTab:      tui.TabIssues,
		RefreshInterval: time.Hour,
		Now:             func() time.Time { return mock.now },
	})
	defer m.Close()

	next, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	m = next.(tui.Model)

	// Load issues and open detail drawer for grp-panic-1.
	m, cmd := sendKey(t, m, "r")
	m = execCmd(t, m, cmd, 4)
	m, cmd = sendKey(t, m, "enter")
	m = execCmd(t, m, cmd, 5)

	detailView := m.View()
	assert.Contains(t, detailView, "cafecito-games/uzir#123")
	assert.Contains(t, detailView, "https://github.com/cafecito-games/uzir/issues/123")
	assert.Contains(t, detailView, "g github")

	// Open filing prompt and cancel with esc -> no API call made.
	m, _ = sendKey(t, m, "g")
	assert.Contains(t, m.View(), "File GitHub Issue: grp-panic-1")
	assert.Contains(t, m.View(), "Already linked: cafecito-games/uzir#123")
	m, _ = sendKey(t, m, "esc")
	assert.NotContains(t, m.View(), "File GitHub Issue: grp-panic-1")
	assert.Equal(t, 0, mock.githubFileCalls)

	// File without duplicate toggle -> triggers 409 conflict banner.
	m, _ = sendKey(t, m, "g")
	m, cmd = sendKey(t, m, "enter")
	m = execCmd(t, m, cmd, 3)
	conflictView := m.View()
	assert.Contains(t, conflictView, "Error:")
	assert.Contains(t, conflictView, "cafecito-games/uzir#123")
	assert.Contains(t, conflictView, "ctrl+d")

	// Retry with triage note + ctrl+d allow duplicate -> succeeds and appends new linked issue.
	m, _ = sendKey(t, m, "g")
	for _, ch := range "repro note" {
		if ch == ' ' {
			m, _ = sendKey(t, m, " ")
		} else {
			m, _ = sendKey(t, m, string(ch))
		}
	}
	m, _ = sendKey(t, m, "ctrl+d")
	assert.Contains(t, m.View(), "allow duplicate: on")
	m, cmd = sendKey(t, m, "enter")
	m = execCmd(t, m, cmd, 3)

	mock.mu.Lock()
	assert.Equal(t, 2, mock.githubFileCalls)
	assert.Equal(t, "grp-panic-1", mock.lastGitHubGroup)
	assert.Equal(t, "repro note", mock.lastGitHubReq.AdditionalNotes)
	assert.True(t, mock.lastGitHubReq.AllowDuplicate)
	mock.mu.Unlock()

	filedView := m.View()
	assert.Contains(t, filedView, "cafecito-games/uzir#124")
	assert.Contains(t, filedView, "https://github.com/cafecito-games/uzir/issues/124")
	assert.NotContains(t, filedView, "Error: github issue")

	// Offline mode refuses GitHub filing cleanly.
	offlineModel := tui.NewModel(mock, tui.Options{
		InitialTab: tui.TabIssues,
		Offline:    true,
		Now:        func() time.Time { return mock.now },
	})
	defer offlineModel.Close()
	offlineModel, cmd = sendKey(t, offlineModel, "r")
	offlineModel = execCmd(t, offlineModel, cmd, 3)
	offlineModel, _ = sendKey(t, offlineModel, "g")
	assert.Contains(t, offlineModel.View(), "cannot file GitHub issues")
}
