// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type fakeBackend struct {
	mu           sync.Mutex
	metricResult func(query model.MetricQuery) (*model.MetricQueryResult, error)
	logResult    func(query model.LogQuery) (*model.LogPage, error)
	issues       []model.IssueGroup
	issuesErr    error
}

func (f *fakeBackend) Stats(context.Context) (*model.ServerStats, error) { return nil, nil }
func (f *fakeBackend) ListMetricNames(context.Context, string) ([]model.MetricNameInfo, error) {
	return nil, nil
}
func (f *fakeBackend) QueryMetrics(_ context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	f.mu.Lock()
	fn := f.metricResult
	f.mu.Unlock()
	if fn == nil {
		return &model.MetricQueryResult{Name: query.Name}, nil
	}
	return fn(query)
}
func (f *fakeBackend) QueryLogs(_ context.Context, query model.LogQuery) (*model.LogPage, error) {
	f.mu.Lock()
	fn := f.logResult
	f.mu.Unlock()
	if fn == nil {
		return &model.LogPage{}, nil
	}
	return fn(query)
}
func (f *fakeBackend) ListIssues(_ context.Context, query model.IssueQuery) ([]model.IssueGroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.issuesErr != nil {
		return nil, f.issuesErr
	}
	out := make([]model.IssueGroup, 0, len(f.issues))
	for _, issue := range f.issues {
		if query.Project != "" && issue.ProjectID != query.Project {
			continue
		}
		if query.Status != "" && issue.Status != query.Status {
			continue
		}
		if query.Level != "" && issue.Level != query.Level {
			continue
		}
		if query.Service != "" && issue.Service != query.Service {
			continue
		}
		out = append(out, issue)
	}
	return out, nil
}
func (f *fakeBackend) GetIssue(context.Context, string, int) (*model.IssueDetail, error) {
	return nil, nil
}
func (f *fakeBackend) UpdateIssueStatus(context.Context, string, model.IssueStatus) (*model.IssueGroup, error) {
	return nil, nil
}
func (f *fakeBackend) GetEvent(context.Context, string) (*model.EventRecord, error) { return nil, nil }
func (f *fakeBackend) GetAttachment(context.Context, string, string) (*model.AttachmentMeta, []byte, error) {
	return nil, nil, nil
}
func (f *fakeBackend) QueryFeedback(context.Context, model.FeedbackQuery) ([]model.FeedbackRecord, error) {
	return nil, nil
}
func (f *fakeBackend) QueryTransactions(context.Context, model.TransactionQuery) ([]model.TransactionRecord, error) {
	return nil, nil
}
func (f *fakeBackend) QueryTraceSummaries(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
	return nil, nil
}
func (f *fakeBackend) QueryTraceFacets(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
	return nil, nil
}
func (f *fakeBackend) GetTrace(context.Context, string) (*model.TraceBundle, error) { return nil, nil }
func (f *fakeBackend) QuerySessions(context.Context, model.SessionQuery) ([]model.SessionRollup, error) {
	return nil, nil
}
func (f *fakeBackend) GetAlerts(context.Context, int) (*model.AlertsSnapshot, error) {
	return nil, nil
}

type memAlertStore struct {
	mu      sync.Mutex
	states  map[stateKey]model.AlertState
	history []model.AlertTransition
}

func newMemAlertStore() *memAlertStore {
	return &memAlertStore{
		states: make(map[stateKey]model.AlertState),
	}
}

func (s *memAlertStore) LoadAlertStates(context.Context) ([]model.AlertState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.AlertState, 0, len(s.states))
	for _, st := range s.states {
		out = append(out, st)
	}
	return out, nil
}

func (s *memAlertStore) SaveAlertState(_ context.Context, state model.AlertState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[stateKey{ruleID: state.RuleID, groupKey: state.GroupKey}] = state
	return nil
}

func (s *memAlertStore) AppendAlertTransition(_ context.Context, transition model.AlertTransition) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	transition.ID = int64(len(s.history) + 1)
	s.history = append(s.history, transition)
	return nil
}

func (s *memAlertStore) ListAlertHistory(_ context.Context, limit int) ([]model.AlertTransition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.history)
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (s *memAlertStore) state(ruleID, groupKey string) (model.AlertState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[stateKey{ruleID: ruleID, groupKey: groupKey}]
	return st, ok
}

type recordingNotifier struct {
	mu     sync.Mutex
	events []Notification
	err    error
}

func (r *recordingNotifier) Notify(_ context.Context, event Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	return r.err
}

func (r *recordingNotifier) snapshot() []Notification {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func TestEvaluatorMetricThresholdStateMachineAndGrouping(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	nodeOneVal := 60.0
	nodeTwoVal := 20.0
	includeNodeOne := true

	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			series := []model.MetricSeriesResult{
				{
					Name:   query.Name,
					Labels: map[string]string{"server_id": "node-2"},
					Points: []model.MetricPoint{
						{Timestamp: now, Values: map[string]float64{"p99": nodeTwoVal}, Count: 10},
					},
				},
			}
			if includeNodeOne {
				series = append(series, model.MetricSeriesResult{
					Name:   query.Name,
					Labels: map[string]string{"server_id": "node-1"},
					Points: []model.MetricPoint{
						{Timestamp: now, Values: map[string]float64{"p99": nodeOneVal}, Count: 10},
					},
				})
			}
			return &model.MetricQueryResult{Name: query.Name, Series: series}, nil
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	cfg := config.AlertsConfig{
		EvalInterval: 15 * time.Second,
		Rules: []config.AlertRuleEntry{
			{
				ID:             "tick-p99",
				Type:           "metric_threshold",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "game.tick.duration_ms",
				Agg:            "p99",
				Window:         time.Minute,
				Where:          map[string]string{"service": "gameserver"},
				GroupBy:        []string{"server_id"},
				Op:             ">",
				Threshold:      45,
				For:            2 * time.Minute,
				RepeatInterval: 30 * time.Minute,
				NotifyResolved: true,
				MentionRoleID:  "role-ops",
			},
		},
	}

	eval := NewEvaluator(cfg, backend, store, NewSingleNotifierRegistry(notifier), WithClock(clock))

	// T+0m: node-1 breaches -> ok -> pending; node-2 -> ok. No notification yet.
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Empty(t, notifier.snapshot())
	nodeOneState, ok := store.state("tick-p99", "server_id=node-1")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusPending, nodeOneState.State)
	nodeTwoState, ok := store.state("tick-p99", "server_id=node-2")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusOK, nodeTwoState.State)

	// T+1m: still breaching, < 2m -> stays pending, no notification.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Empty(t, notifier.snapshot())
	nodeOneState, _ = store.state("tick-p99", "server_id=node-1")
	assert.Equal(t, model.AlertStatusPending, nodeOneState.State)

	// T+2m: sustained for 2m -> pending -> firing, notifies once.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, TransitionFiring, events[0].Transition)
	assert.Equal(t, "server_id=node-1", events[0].GroupKey)
	assert.Equal(t, "role-ops", events[0].MentionRoleID)
	require.NotNil(t, events[0].ObservedValue)
	assert.InDelta(t, 60.0, *events[0].ObservedValue, 0.001)
	assert.Contains(t, events[0].TriageCommand, "server_id=node-1")

	// T+10m: still firing, inside repeat_interval (30m) -> deduplicated.
	now = now.Add(8 * time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 1)

	// T+32m (30m after last notification): still firing -> repeat notification.
	now = now.Add(22 * time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	events = notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, TransitionFiring, events[1].Transition)

	// T+33m: node-1 drops below threshold -> firing -> ok, sends resolved notification.
	now = now.Add(time.Minute)
	nodeOneVal = 30.0
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	events = notifier.snapshot()
	require.Len(t, events, 3)
	assert.Equal(t, TransitionResolved, events[2].Transition)
	assert.Equal(t, "server_id=node-1", events[2].GroupKey)
	nodeOneState, _ = store.state("tick-p99", "server_id=node-1")
	assert.Equal(t, model.AlertStatusOK, nodeOneState.State)

	// Test disappearing firing group resolves cleanly too.
	now = now.Add(time.Minute)
	nodeOneVal = 70.0
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	now = now.Add(2 * time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	require.Len(t, notifier.snapshot(), 4)

	now = now.Add(time.Minute)
	includeNodeOne = false
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	events = notifier.snapshot()
	require.Len(t, events, 5)
	assert.Equal(t, TransitionResolved, events[4].Transition)
}

func TestEvaluatorLogRateNewIssueAbsenceAndRestart(t *testing.T) {
	now := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	logCount := 15
	absenceSamples := int64(0)
	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			if absenceSamples == 0 {
				return &model.MetricQueryResult{Name: query.Name}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{
						Name: query.Name,
						Points: []model.MetricPoint{
							{Timestamp: now, Count: absenceSamples, Values: map[string]float64{"count": float64(absenceSamples)}},
						},
					},
				},
			}, nil
		},
		logResult: func(query model.LogQuery) (*model.LogPage, error) {
			if query.Cursor == "" {
				firstBatch := min(logCount, 10)
				logs := make([]model.LogRecord, firstBatch)
				hasMore := logCount > firstBatch
				nextCursor := ""
				if hasMore {
					nextCursor = "page-2"
				}
				return &model.LogPage{Logs: logs, HasMore: hasMore, NextCursor: nextCursor}, nil
			}
			remaining := max(logCount-10, 0)
			return &model.LogPage{Logs: make([]model.LogRecord, remaining), HasMore: false}, nil
		},
		issues: []model.IssueGroup{
			{
				GroupID:    "grp-abc",
				ProjectID:  "game-server",
				Status:     model.IssueStatusUnresolved,
				Level:      "error",
				Title:      "panic: nil pointer",
				EventCount: 3,
			},
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "error-log-spike",
				Type:           "log_rate",
				Severity:       "warning",
				Project:        "game-server",
				Levels:         []string{"error"},
				Service:        "gameserver",
				Window:         time.Minute,
				Op:             ">=",
				Threshold:      10,
				For:            0,
				RepeatInterval: time.Hour,
				NotifyResolved: true,
			},
			{
				ID:             "new-game-issue",
				Type:           "new_issue",
				Severity:       "critical",
				Project:        "game-server",
				Levels:         []string{"error", "fatal"},
				RepeatInterval: time.Hour,
				NotifyResolved: true,
			},
			{
				ID:             "gameserver-silent",
				Type:           "absence",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "game.players",
				Where:          map[string]string{"server_id": "node-1"},
				For:            2 * time.Minute,
				RepeatInterval: time.Hour,
				NotifyResolved: true,
			},
		},
	}

	eval := NewEvaluator(cfg, backend, store, NewSingleNotifierRegistry(notifier), WithClock(clock))
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	events := notifier.snapshot()
	require.Len(t, events, 3)

	// Reload into a brand-new Evaluator sharing the same AlertStore: should NOT duplicate notifications!
	now = now.Add(time.Minute)
	evalReloaded := NewEvaluator(cfg, backend, store, NewSingleNotifierRegistry(notifier), WithClock(clock))
	require.NoError(t, evalReloaded.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 3)

	// Resolve all three: drop logs below threshold, resolve issue, resume samples.
	now = now.Add(time.Minute)
	logCount = 2
	absenceSamples = 5
	backend.mu.Lock()
	backend.issues[0].Status = model.IssueStatusResolved
	backend.mu.Unlock()
	require.NoError(t, evalReloaded.EvaluateOnce(context.Background()))
	events = notifier.snapshot()
	require.Len(t, events, 6)
	for _, ev := range events[3:] {
		assert.Equal(t, TransitionResolved, ev.Transition)
	}

	// Reopen the issue: new_issue must fire again!
	now = now.Add(time.Minute)
	backend.mu.Lock()
	backend.issues[0].Status = model.IssueStatusUnresolved
	backend.issues[0].EventCount = 4
	backend.mu.Unlock()
	require.NoError(t, evalReloaded.EvaluateOnce(context.Background()))
	events = notifier.snapshot()
	require.Len(t, events, 7)
	assert.Equal(t, "new-game-issue", events[6].RuleID)
	assert.Equal(t, TransitionFiring, events[6].Transition)
	assert.Equal(t, "grp-abc", events[6].GroupKey)
}

func TestEvaluatorTestRuleAndRunLoop(t *testing.T) {
	notifier := &recordingNotifier{}
	cfg := config.AlertsConfig{
		EvalInterval: 10 * time.Millisecond,
		Rules: []config.AlertRuleEntry{
			{
				ID:        "slow-tick",
				Type:      "metric_threshold",
				Severity:  "critical",
				Project:   "game-server",
				Metric:    "game.tick.duration_ms",
				Agg:       "p99",
				Op:        ">",
				Threshold: 45,
			},
		},
	}

	eval := NewEvaluator(cfg, &fakeBackend{}, newMemAlertStore(), NewSingleNotifierRegistry(notifier))
	require.NoError(t, eval.TestRule(context.Background(), "slow-tick"))
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, TransitionTest, events[0].Transition)
	assert.Equal(t, "slow-tick", events[0].RuleID)

	err := eval.TestRule(context.Background(), "nonexistent")
	require.Error(t, err)

	// Verify Run stops cleanly on context cancel.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		eval.Run(ctx)
	}()
	time.Sleep(35 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Evaluator.Run did not exit after context cancellation")
	}

	// Verify notify error is recorded in transition history.
	errStore := newMemAlertStore()
	errNotifier := &recordingNotifier{err: errors.New("webhook down")}
	errEval := NewEvaluator(config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:        "always-absent",
				Type:      "absence",
				Metric:    "game.players",
				For:       time.Minute,
				Severity:  "critical",
				Project:   "game-server",
				Threshold: 1,
			},
		},
	}, &fakeBackend{}, errStore, NewSingleNotifierRegistry(errNotifier))
	err = errEval.EvaluateOnce(context.Background())
	require.Error(t, err)
	hist, histErr := errStore.ListAlertHistory(context.Background(), 10)
	require.NoError(t, histErr)
	require.Len(t, hist, 1)
	assert.False(t, hist[0].Notified)
	assert.Contains(t, hist[0].NotifyError, "webhook down")
}
