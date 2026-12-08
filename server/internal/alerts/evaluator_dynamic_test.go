// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type memRuleSetStore struct {
	*memAlertStore

	rsMu      sync.Mutex
	ruleSets  map[string]model.AlertRuleSet
	listErr   error
	getErr    error
	deleteErr error
	deleted   [][]string
}

func newMemRuleSetStore() *memRuleSetStore {
	return &memRuleSetStore{
		memAlertStore: newMemAlertStore(),
		ruleSets:      make(map[string]model.AlertRuleSet),
	}
}

func (s *memRuleSetStore) ListAlertRuleSets(context.Context) ([]model.AlertRuleSet, error) {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	names := make([]string, 0, len(s.ruleSets))
	for name := range s.ruleSets {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]model.AlertRuleSet, 0, len(names))
	for _, name := range names {
		set := s.ruleSets[name]
		set.Rules = slices.Clone(set.Rules)
		out = append(out, set)
	}
	return out, nil
}

func (s *memRuleSetStore) GetAlertRuleSet(_ context.Context, name string) (model.AlertRuleSet, bool, error) {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	if s.getErr != nil {
		return model.AlertRuleSet{}, false, s.getErr
	}
	set, ok := s.ruleSets[name]
	if !ok {
		return model.AlertRuleSet{}, false, nil
	}
	set.Rules = slices.Clone(set.Rules)
	return set, true, nil
}

func (s *memRuleSetStore) PutAlertRuleSet(_ context.Context, set model.AlertRuleSet) error {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	prev, exists := s.ruleSets[set.Name]
	if exists {
		set.Revision = prev.Revision + 1
	} else {
		set.Revision = 1
	}
	set.Rules = slices.Clone(set.Rules)
	s.ruleSets[set.Name] = set
	return nil
}

func (s *memRuleSetStore) DeleteAlertRuleSet(_ context.Context, name string) error {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	delete(s.ruleSets, name)
	return nil
}

func (s *memRuleSetStore) DeleteAlertStates(_ context.Context, ruleIDs []string) error {
	s.rsMu.Lock()
	if s.deleteErr != nil {
		err := s.deleteErr
		s.rsMu.Unlock()
		return err
	}
	s.deleted = append(s.deleted, slices.Clone(ruleIDs))
	s.rsMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	idSet := make(map[string]struct{}, len(ruleIDs))
	for _, id := range ruleIDs {
		idSet[id] = struct{}{}
	}
	for key := range s.states {
		if _, match := idSet[key.ruleID]; match {
			delete(s.states, key)
		}
	}
	return nil
}

func (s *memRuleSetStore) setListErr(err error) {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	s.listErr = err
}

func (s *memRuleSetStore) setGetErr(err error) {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	s.getErr = err
}

func (s *memRuleSetStore) setDeleteErr(err error) {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	s.deleteErr = err
}

func (s *memRuleSetStore) deletedCalls() [][]string {
	s.rsMu.Lock()
	defer s.rsMu.Unlock()
	return slices.Clone(s.deleted)
}

type failingOnRuleNotifier struct {
	mu       sync.Mutex
	failRule string
	err      error
	events   []Notification
}

func (n *failingOnRuleNotifier) Notify(_ context.Context, event Notification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, event)
	if event.RuleID == n.failRule {
		return n.err
	}
	return nil
}

func (n *failingOnRuleNotifier) snapshot() []Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.events)
}

func TestEvaluatorDynamicRuleSetEvaluatedOnNextPass(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	defaultNotifier := &recordingNotifier{}
	infraNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    defaultNotifier,
		"infra-critical": infraNotifier,
	})
	require.NoError(t, err)

	store := newMemRuleSetStore()
	backend := &fakeBackend{}

	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "cfg-absence",
				Type:           "absence",
				Severity:       "warning",
				Project:        "infra",
				Metric:         "host.heartbeat",
				For:            time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}

	eval := NewEvaluator(cfg, backend, store, reg, WithClock(clock))

	// Pass 1: only the config rule exists.
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	require.Len(t, defaultNotifier.snapshot(), 1)
	assert.Equal(t, "cfg-absence", defaultNotifier.snapshot()[0].RuleID)
	assert.Empty(t, infraNotifier.snapshot())

	// Write a submitted rule set directly to the store without restarting the evaluator.
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:             "high-error-rate",
				Type:           "absence",
				Severity:       "critical",
				Project:        "oakhaven",
				Metric:         "game.players",
				For:            time.Minute,
				RepeatInterval: time.Hour,
				Notify:         "infra-critical",
			},
			{
				ID:             "tick-silent",
				Type:           "absence",
				Severity:       "warning",
				Project:        "oakhaven",
				Metric:         "game.tick",
				For:            time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}))

	// Pass 2: submitted rules are loaded, qualified, evaluated, and routed.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	infraEvents := infraNotifier.snapshot()
	require.Len(t, infraEvents, 1)
	assert.Equal(t, "oakhaven-server/high-error-rate", infraEvents[0].RuleID)
	assert.Equal(t, "infra-critical", infraEvents[0].Destination)
	assert.Equal(t, TransitionFiring, infraEvents[0].Transition)

	defaultEvents := defaultNotifier.snapshot()
	require.Len(t, defaultEvents, 2)
	assert.Equal(t, "oakhaven-server/tick-silent", defaultEvents[1].RuleID)
	assert.Equal(t, "game-alerts", defaultEvents[1].Destination)
	assert.Equal(t, TransitionFiring, defaultEvents[1].Transition)

	// Verify qualified IDs in alert_states and alert_history.
	st, ok := store.state("oakhaven-server/high-error-rate", "")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusFiring, st.State)

	st, ok = store.state("oakhaven-server/tick-silent", "")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusFiring, st.State)

	st, ok = store.state("cfg-absence", "")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusFiring, st.State)

	hist, err := store.ListAlertHistory(context.Background(), 20)
	require.NoError(t, err)
	histRuleIDs := make([]string, 0, len(hist))
	for _, entry := range hist {
		histRuleIDs = append(histRuleIDs, entry.RuleID)
	}
	assert.Contains(t, histRuleIDs, "cfg-absence")
	assert.Contains(t, histRuleIDs, "oakhaven-server/high-error-rate")
	assert.Contains(t, histRuleIDs, "oakhaven-server/tick-silent")
}

func TestEvaluatorPrunesRemovedRuleAndResolvesFiring(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	defaultNotifier := &recordingNotifier{}
	infraNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    defaultNotifier,
		"infra-critical": infraNotifier,
	})
	require.NoError(t, err)

	store := newMemRuleSetStore()
	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			if query.Name == "ok.metric" {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Summary: map[string]float64{"avg": 10}},
					},
				}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{Summary: map[string]float64{"avg": 100}},
				},
			}, nil
		},
	}

	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:             "firing-rule",
				Type:           "metric_threshold",
				Severity:       "critical",
				Project:        "oakhaven",
				Metric:         "breach.metric",
				Agg:            "avg",
				Op:             ">",
				Threshold:      50,
				Window:         time.Minute,
				For:            0,
				RepeatInterval: time.Hour,
				NotifyResolved: false, // resolve-on-delete fires even when NotifyResolved is false
				Notify:         "infra-critical",
			},
			{
				ID:             "pending-rule",
				Type:           "metric_threshold",
				Severity:       "warning",
				Project:        "oakhaven",
				Metric:         "breach.metric",
				Agg:            "avg",
				Op:             ">",
				Threshold:      50,
				Window:         time.Minute,
				For:            5 * time.Minute,
				RepeatInterval: time.Hour,
			},
			{
				ID:             "ok-rule",
				Type:           "metric_threshold",
				Severity:       "info",
				Project:        "oakhaven",
				Metric:         "ok.metric",
				Agg:            "avg",
				Op:             ">",
				Threshold:      50,
				Window:         time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}))

	eval := NewEvaluator(config.AlertsConfig{}, backend, store, reg, WithClock(clock))

	// Pass 1: firing-rule fires, pending-rule is pending, ok-rule is ok.
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	require.Len(t, infraNotifier.snapshot(), 1)
	assert.Equal(t, TransitionFiring, infraNotifier.snapshot()[0].Transition)
	assert.Empty(t, defaultNotifier.snapshot())

	_, ok := store.state("oakhaven-server/firing-rule", "")
	require.True(t, ok)
	_, ok = store.state("oakhaven-server/pending-rule", "")
	require.True(t, ok)
	_, ok = store.state("oakhaven-server/ok-rule", "")
	require.True(t, ok)

	// Remove the entire rule set.
	require.NoError(t, store.DeleteAlertRuleSet(context.Background(), "oakhaven-server"))

	// Pass 2: firing-rule resolves to infra-critical; pending-rule and ok-rule are pruned silently.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	infraEvents := infraNotifier.snapshot()
	require.Len(t, infraEvents, 2)
	resolved := infraEvents[1]
	assert.Equal(t, "oakhaven-server/firing-rule", resolved.RuleID)
	assert.Equal(t, TransitionResolved, resolved.Transition)
	assert.Equal(t, "infra-critical", resolved.Destination)
	assert.Contains(t, resolved.Summary, "oakhaven-server/firing-rule")
	assert.Contains(t, resolved.Summary, "removed")
	assert.Empty(t, defaultNotifier.snapshot())

	// All three alert_states rows are deleted.
	_, ok = store.state("oakhaven-server/firing-rule", "")
	assert.False(t, ok)
	_, ok = store.state("oakhaven-server/pending-rule", "")
	assert.False(t, ok)
	_, ok = store.state("oakhaven-server/ok-rule", "")
	assert.False(t, ok)

	// History retains audit trail including the firing -> ok resolve transition.
	hist, err := store.ListAlertHistory(context.Background(), 20)
	require.NoError(t, err)
	var foundResolve bool
	for _, entry := range hist {
		if entry.RuleID == "oakhaven-server/firing-rule" &&
			entry.FromState == model.AlertStatusFiring &&
			entry.ToState == model.AlertStatusOK {
			foundResolve = true
			assert.True(t, entry.Notified)
			assert.Empty(t, entry.NotifyError)
			assert.Contains(t, entry.Summary, "removed")
		}
	}
	assert.True(t, foundResolve, "expected firing->ok transition in alert_history")

	// Pass 3: no additional resolves or deletions.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, infraNotifier.snapshot(), 2)
	assert.Empty(t, defaultNotifier.snapshot())
}

func TestEvaluatorPrunesDeletedRuleAfterRestart(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	defaultNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts": defaultNotifier,
	})
	require.NoError(t, err)

	store := newMemRuleSetStore()
	// Pre-populate alert_states as if a previous process left firing/ok states before restart.
	require.NoError(t, store.SaveAlertState(context.Background(), model.AlertState{
		RuleID:   "cfg-rule",
		GroupKey: "",
		State:    model.AlertStatusFiring,
		Severity: "warning",
		Since:    now.Add(-5 * time.Minute),
	}))
	require.NoError(t, store.SaveAlertState(context.Background(), model.AlertState{
		RuleID:   "removed-set/grouped-rule",
		GroupKey: "server_id=a",
		State:    model.AlertStatusFiring,
		Severity: "critical",
		Since:    now.Add(-5 * time.Minute),
	}))
	require.NoError(t, store.SaveAlertState(context.Background(), model.AlertState{
		RuleID:   "removed-set/grouped-rule",
		GroupKey: "server_id=b",
		State:    model.AlertStatusOK,
		Severity: "critical",
		Since:    now.Add(-5 * time.Minute),
	}))

	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "cfg-rule",
				Type:           "absence",
				Severity:       "warning",
				Project:        "infra",
				Metric:         "host.heartbeat",
				For:            time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}

	eval := NewEvaluator(cfg, &fakeBackend{}, store, reg, WithClock(clock))

	// First pass after restart: cfg-rule stays active; removed-set/grouped-rule resolves group a and prunes both.
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	events := defaultNotifier.snapshot()
	var resolveEvents []Notification
	for _, ev := range events {
		if ev.Transition == TransitionResolved {
			resolveEvents = append(resolveEvents, ev)
		}
	}
	require.Len(t, resolveEvents, 1)
	assert.Equal(t, "removed-set/grouped-rule", resolveEvents[0].RuleID)
	assert.Equal(t, "server_id=a", resolveEvents[0].GroupKey)
	assert.Equal(t, "game-alerts", resolveEvents[0].Destination)
	assert.Contains(t, resolveEvents[0].Summary, "removed")

	_, ok := store.state("cfg-rule", "")
	assert.True(t, ok, "config rule must not be pruned on restart")
	_, ok = store.state("removed-set/grouped-rule", "server_id=a")
	assert.False(t, ok)
	_, ok = store.state("removed-set/grouped-rule", "server_id=b")
	assert.False(t, ok)

	// Second pass emits no further resolves.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	resolveCount := 0
	for _, ev := range defaultNotifier.snapshot() {
		if ev.Transition == TransitionResolved {
			resolveCount++
		}
	}
	assert.Equal(t, 1, resolveCount)
}

func TestEvaluatorPruneNotifyFailureDoesNotAbortPruning(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	notifier := &failingOnRuleNotifier{
		failRule: "svc/rule-a",
		err:      errors.New("discord timeout"),
	}
	reg := NewSingleNotifierRegistry(notifier)
	store := newMemRuleSetStore()

	require.NoError(t, store.SaveAlertState(context.Background(), model.AlertState{
		RuleID:   "svc/rule-a",
		State:    model.AlertStatusFiring,
		Severity: "critical",
	}))
	require.NoError(t, store.SaveAlertState(context.Background(), model.AlertState{
		RuleID:   "svc/rule-b",
		State:    model.AlertStatusFiring,
		Severity: "critical",
	}))

	eval := NewEvaluator(config.AlertsConfig{}, &fakeBackend{}, store, reg, WithClock(clock))
	err := eval.EvaluateOnce(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "discord timeout")

	// Both rules attempted notification and both were pruned despite the error on rule-a.
	events := notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, "svc/rule-a", events[0].RuleID)
	assert.Equal(t, "svc/rule-b", events[1].RuleID)

	_, ok := store.state("svc/rule-a", "")
	assert.False(t, ok)
	_, ok = store.state("svc/rule-b", "")
	assert.False(t, ok)

	// Next pass does not retry or double-notify.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 2)
}

func TestEvaluatorPruneRetriesDeleteAlertStatesWithoutDuplicateResolve(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	notifier := &recordingNotifier{}
	reg := NewSingleNotifierRegistry(notifier)
	store := newMemRuleSetStore()

	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:             "firing-rule",
				Type:           "absence",
				Severity:       "critical",
				Project:        "oakhaven",
				Metric:         "game.players",
				For:            time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}))

	eval := NewEvaluator(config.AlertsConfig{}, &fakeBackend{}, store, reg, WithClock(clock))

	// Pass 1: rule fires.
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	require.Len(t, notifier.snapshot(), 1)
	assert.Equal(t, TransitionFiring, notifier.snapshot()[0].Transition)

	// Remove rule set and fail DeleteAlertStates transiently.
	require.NoError(t, store.DeleteAlertRuleSet(context.Background(), "oakhaven-server"))
	store.setDeleteErr(errors.New("sqlite locked"))

	// Pass 2: resolved notification is emitted once, DeleteAlertStates fails, state row still exists.
	now = now.Add(time.Minute)
	err := eval.EvaluateOnce(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sqlite locked")
	require.Len(t, notifier.snapshot(), 2)
	assert.Equal(t, TransitionResolved, notifier.snapshot()[1].Transition)

	_, stillExists := store.state("oakhaven-server/firing-rule", "")
	assert.True(t, stillExists)

	// Pass 3: DeleteAlertStates recovers -> retries deletion without emitting a second resolve.
	now = now.Add(time.Minute)
	store.setDeleteErr(nil)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 2)
	_, stillExists = store.state("oakhaven-server/firing-rule", "")
	assert.False(t, stillExists)
	assert.Len(t, store.deletedCalls(), 1)

	// Pass 4: nothing left to prune or notify.
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 2)
	assert.Len(t, store.deletedCalls(), 1)
}

func TestEvaluatorListRuleSetsErrorLeavesConfigRulesEvaluating(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	notifier := &recordingNotifier{}
	reg := NewSingleNotifierRegistry(notifier)
	store := newMemRuleSetStore()

	cfgBreaching := false
	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			if query.Name == "cfg.metric" && cfgBreaching {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Summary: map[string]float64{"avg": 99}},
					},
				}, nil
			}
			if query.Name == "sub.metric" {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Summary: map[string]float64{"avg": 99}},
					},
				}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{Summary: map[string]float64{"avg": 1}},
				},
			}, nil
		},
	}

	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:             "sub-rule",
				Type:           "metric_threshold",
				Severity:       "critical",
				Project:        "oakhaven",
				Metric:         "sub.metric",
				Agg:            "avg",
				Op:             ">",
				Threshold:      50,
				Window:         time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}))

	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "cfg-rule",
				Type:           "metric_threshold",
				Severity:       "warning",
				Project:        "infra",
				Metric:         "cfg.metric",
				Agg:            "avg",
				Op:             ">",
				Threshold:      50,
				Window:         time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	eval := NewEvaluator(cfg, backend, store, reg, WithClock(clock), WithLogger(logger))

	// Pass 1: sub-rule fires, cfg-rule is ok.
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	require.Len(t, notifier.snapshot(), 1)
	assert.Equal(t, "oakhaven-server/sub-rule", notifier.snapshot()[0].RuleID)

	// Pass 2: store fails on ListAlertRuleSets while cfg-rule starts breaching.
	now = now.Add(time.Minute)
	cfgBreaching = true
	store.setListErr(errors.New("sqlite busy"))

	err := eval.EvaluateOnce(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sqlite busy")
	assert.Contains(t, logBuf.String(), "sqlite busy")

	// Config rule still evaluated and fired; NO resolve emitted for sub-rule.
	events := notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, "cfg-rule", events[1].RuleID)
	assert.Equal(t, TransitionFiring, events[1].Transition)

	// Submitted rule state was NOT deleted.
	st, ok := store.state("oakhaven-server/sub-rule", "")
	require.True(t, ok)
	assert.Equal(t, model.AlertStatusFiring, st.State)

	// Pass 3: store recovers -> normal evaluation resumes with no spurious resolves.
	now = now.Add(time.Minute)
	store.setListErr(nil)
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	assert.Len(t, notifier.snapshot(), 2)
}

func TestEvaluatorValidateStoredRuleSets(t *testing.T) {
	t.Parallel()

	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    NoopNotifier{},
		"infra-critical": NoopNotifier{},
	})
	require.NoError(t, err)

	store := newMemRuleSetStore()
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{ID: "default-ok", Type: "absence", Metric: "m1", Notify: ""},
			{ID: "named-ok", Type: "absence", Metric: "m2", Notify: "infra-critical"},
		},
	}))

	eval := NewEvaluator(config.AlertsConfig{}, &fakeBackend{}, store, reg)
	require.NoError(t, eval.ValidateStoredRuleSets(context.Background()))

	// Add rules referencing unknown destinations across two rule sets.
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{ID: "bad-dest", Type: "absence", Metric: "m1", Notify: "removed-channel"},
		},
	}))
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "billing",
		Rules: []config.AlertRuleEntry{
			{ID: "other-bad", Type: "absence", Metric: "m2", Notify: "pager"},
		},
	}))

	valErr := eval.ValidateStoredRuleSets(context.Background())
	require.Error(t, valErr)
	assert.Contains(t, valErr.Error(), "oakhaven-server/bad-dest")
	assert.Contains(t, valErr.Error(), "removed-channel")
	assert.Contains(t, valErr.Error(), "billing/other-bad")
	assert.Contains(t, valErr.Error(), "pager")

	// Store read failure fails closed.
	store.setListErr(errors.New("disk io error"))
	readErr := eval.ValidateStoredRuleSets(context.Background())
	require.Error(t, readErr)
	assert.Contains(t, readErr.Error(), "disk io error")
}

func TestEvaluatorTestRuleQualifiedID(t *testing.T) {
	t.Parallel()

	defaultNotifier := &recordingNotifier{}
	infraNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    defaultNotifier,
		"infra-critical": infraNotifier,
	})
	require.NoError(t, err)

	store := newMemRuleSetStore()
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:        "high-error-rate",
				Type:      "log_rate",
				Severity:  "critical",
				Project:   "oakhaven",
				Op:        ">",
				Threshold: 20,
				Notify:    "infra-critical",
			},
		},
	}))

	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:       "cfg-rule",
				Type:     "absence",
				Severity: "warning",
				Project:  "infra",
				Metric:   "host.heartbeat",
			},
		},
	}

	eval := NewEvaluator(cfg, &fakeBackend{}, store, reg)

	// Qualified ID resolves directly from the rule set store without prior EvaluateOnce.
	require.NoError(t, eval.TestRule(context.Background(), "oakhaven-server/high-error-rate"))
	infraEvents := infraNotifier.snapshot()
	require.Len(t, infraEvents, 1)
	assert.Equal(t, "oakhaven-server/high-error-rate", infraEvents[0].RuleID)
	assert.Equal(t, "infra-critical", infraEvents[0].Destination)
	assert.Equal(t, TransitionTest, infraEvents[0].Transition)
	assert.Contains(t, infraEvents[0].Summary, "oakhaven-server/high-error-rate")

	// Config rule still works with bare ID.
	require.NoError(t, eval.TestRule(context.Background(), "cfg-rule"))
	defaultEvents := defaultNotifier.snapshot()
	require.Len(t, defaultEvents, 1)
	assert.Equal(t, "cfg-rule", defaultEvents[0].RuleID)

	// Missing rule in existing set -> not found.
	err = eval.TestRule(context.Background(), "oakhaven-server/missing")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	// Missing rule set -> not found.
	err = eval.TestRule(context.Background(), "missing-set/high-error-rate")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	// Store error is propagated rather than masked as not found.
	store.setGetErr(errors.New("database locked"))
	err = eval.TestRule(context.Background(), "oakhaven-server/high-error-rate")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database locked")
	assert.NotContains(t, err.Error(), "not found")
}
