// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

const (
	maxLogPaginationPages = 100
	logPageLimit          = 1000
	issueListLimit        = 200
)

// EvaluatorOption configures optional Evaluator dependencies.
type EvaluatorOption func(*Evaluator)

// WithClock overrides the time source used by the Evaluator.
func WithClock(clock func() time.Time) EvaluatorOption {
	return func(e *Evaluator) {
		if clock != nil {
			e.clock = clock
		}
	}
}

// WithLogger sets the structured logger used by the Evaluator.
func WithLogger(logger *slog.Logger) EvaluatorOption {
	return func(e *Evaluator) {
		if logger != nil {
			e.logger = logger
		}
	}
}

// WithRuleSetStore sets the store used to load submitted alert rule sets and prune deleted rule states.
func WithRuleSetStore(store model.AlertRuleSetStore) EvaluatorOption {
	return func(e *Evaluator) {
		if store != nil {
			e.ruleSets = store
		}
	}
}

// RetentionHorizonProvider reports the store's effective retention horizons for
// metric and log alert lookbacks.
type RetentionHorizonProvider interface {
	EffectiveMetricRetention() time.Duration
	EffectiveLogRetention() time.Duration
}

// WithRetentionHorizon overrides the effective retention horizons used to warn
// when a percent_change rule's baseline lookback exceeds stored history.
func WithRetentionHorizon(metricRetention, logRetention time.Duration) EvaluatorOption {
	return func(e *Evaluator) {
		e.metricRetention = metricRetention
		e.logRetention = logRetention
	}
}

type stateKey struct {
	ruleID   string
	groupKey string
}

// Evaluator periodically evaluates configured alert rules and delivers notifications.
type Evaluator struct {
	cfg             config.AlertsConfig
	backend         model.QueryBackend
	store           model.AlertStore
	ruleSets        model.AlertRuleSetStore
	notifiers       *NotifierRegistry
	clock           func() time.Time
	logger          *slog.Logger
	metricRetention time.Duration
	logRetention    time.Duration

	mu        sync.Mutex
	loaded    bool
	states    map[stateKey]model.AlertState
	lastRules map[string]config.AlertRuleEntry

	evalDurationMs *selfmetrics.LabeledDistribution
	rulesEvaluated atomic.Int64
	notifications  *selfmetrics.LabeledCounter
	warnings       *selfmetrics.LabeledCounter
}

// NewEvaluator constructs an alert rule evaluator.
func NewEvaluator(
	cfg config.AlertsConfig,
	backend model.QueryBackend,
	store model.AlertStore,
	notifiers *NotifierRegistry,
	opts ...EvaluatorOption,
) *Evaluator {
	if notifiers == nil {
		notifiers = NewSingleNotifierRegistry(NoopNotifier{})
	}
	var ruleSets model.AlertRuleSetStore
	if rs, ok := store.(model.AlertRuleSetStore); ok {
		ruleSets = rs
	}
	eval := &Evaluator{
		cfg:            cfg,
		backend:        backend,
		store:          store,
		ruleSets:       ruleSets,
		notifiers:      notifiers,
		clock:          func() time.Time { return time.Now().UTC() },
		logger:         slog.Default(),
		states:         make(map[stateKey]model.AlertState),
		lastRules:      make(map[string]config.AlertRuleEntry),
		evalDurationMs: selfmetrics.NewLabeledDistribution(nil),
		notifications:  selfmetrics.NewLabeledCounter(),
		warnings:       selfmetrics.NewLabeledCounter(),
	}
	for _, name := range notifiers.Names() {
		eval.notifications.Ensure(map[string]string{"notifier": name, "outcome": "sent"})
		eval.notifications.Ensure(map[string]string{"notifier": name, "outcome": "failed"})
	}
	if provider := resolveRetentionHorizonProvider(store, backend); provider != nil {
		eval.metricRetention = provider.EffectiveMetricRetention()
		eval.logRetention = provider.EffectiveLogRetention()
	}
	for _, opt := range opts {
		if opt != nil {
			opt(eval)
		}
	}
	eval.BindNotifierDependencies(resolvePushTargetStore(store, backend), eval.logger)
	return eval
}

func resolveRetentionHorizonProvider(store model.AlertStore, backend model.QueryBackend) RetentionHorizonProvider {
	if provider, ok := backend.(RetentionHorizonProvider); ok {
		return provider
	}
	if provider, ok := store.(RetentionHorizonProvider); ok {
		return provider
	}
	return nil
}

// BindNotifierDependencies attaches a push target store and logger to registered notifiers.
func (e *Evaluator) BindNotifierDependencies(store PushTargetStore, logger *slog.Logger) {
	if e == nil || e.notifiers == nil {
		return
	}
	e.notifiers.BindDependencies(store, logger)
}

// Close gracefully shuts down any stateful notifiers owned by the evaluator.
func (e *Evaluator) Close(ctx context.Context) error {
	if e == nil || e.notifiers == nil {
		return nil
	}
	return e.notifiers.Close(ctx)
}

func resolvePushTargetStore(store model.AlertStore, backend model.QueryBackend) PushTargetStore {
	if pushStore, ok := store.(PushTargetStore); ok {
		return pushStore
	}
	if pushStore, ok := backend.(PushTargetStore); ok {
		return pushStore
	}
	return nil
}

// ValidateStoredRuleSets verifies that every persisted alert rule references a
// notification destination present in the evaluator's NotifierRegistry.
func (e *Evaluator) ValidateStoredRuleSets(ctx context.Context) error {
	if e.ruleSets == nil {
		return nil
	}
	sets, err := e.ruleSets.ListAlertRuleSets(ctx)
	if err != nil {
		return fmt.Errorf("load stored alert rule sets: %w", err)
	}

	var offending []string
	now := e.clock().UTC()
	for _, set := range sets {
		for _, rule := range set.Rules {
			if rule.Notify != "" {
				if _, _, ok := e.notifiers.Resolve(rule.Notify); !ok {
					offending = append(offending, fmt.Sprintf("%s (destination %q)", QualifyRuleID(set.Name, rule.ID), rule.Notify))
				}
			}
			qualified := rule
			qualified.ID = QualifyRuleID(set.Name, rule.ID)
			if lookback, _, _, exceeds := CheckLookbackExceedsRetention(qualified, e.metricRetention, e.logRetention); exceeds {
				e.warnIfLookbackExceedsRetention(qualified, lookback, now.Add(-lookback))
			}
		}
	}
	if len(offending) > 0 {
		return fmt.Errorf(
			"stored alert rules reference unknown notifier destinations: %s (configured destinations: %s)",
			strings.Join(offending, ", "),
			strings.Join(e.notifiers.Names(), ", "),
		)
	}
	return nil
}

// Run evaluates all rules immediately and then on each eval_interval tick until ctx is cancelled.
func (e *Evaluator) Run(ctx context.Context) {
	interval := e.cfg.EvalInterval
	if interval <= 0 {
		interval = config.DefaultAlertEvalInterval
	}

	if ctx.Err() == nil {
		if err := e.EvaluateOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			e.logger.Error("alert evaluation failed", "error", err)
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.EvaluateOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				e.logger.Error("alert evaluation failed", "error", err)
			}
		}
	}
}

// EvaluateOnce runs a single evaluation pass across all configured and submitted alert rules.
func (e *Evaluator) EvaluateOnce(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := e.ensureLoadedLocked(ctx); err != nil {
		return err
	}

	now := e.clock().UTC()
	var errs []error

	rules, loadedRuleSets, err := e.loadRulesLocked(ctx)
	if err != nil {
		e.logger.Error("failed to load alert rule sets; evaluating config rules only", "error", err)
		errs = append(errs, fmt.Errorf("list alert rule sets: %w", err))
	}

	if loadedRuleSets {
		if err := e.pruneRemovedRulesLocked(ctx, rules, now); err != nil {
			errs = append(errs, err)
		}
	}

	for _, rule := range rules {
		e.lastRules[rule.ID] = rule
		if err := e.evaluateRuleLocked(ctx, rule, now); err != nil {
			errs = append(errs, fmt.Errorf("rule %q: %w", rule.ID, err))
		}
	}
	return errors.Join(errs...)
}

// TestRule sends a synthetic test notification for a configured or submitted alert rule.
func (e *Evaluator) TestRule(ctx context.Context, ruleID string) error {
	rule, ok, err := e.findRule(ctx, ruleID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("alert rule %q not found", ruleID)
	}

	var threshold *float64
	switch rule.Type {
	case alertrule.TypeMetricThreshold, alertrule.TypeLogRate:
		val := rule.Threshold
		threshold = &val
	case alertrule.TypePercentChange:
		if rule.ChangePercent != nil {
			val := *rule.ChangePercent
			threshold = &val
		}
	case alertrule.TypeSeasonalBaseline:
		if rule.BandPercent != nil {
			val := *rule.BandPercent
			threshold = &val
		} else if rule.BandAbsolute != nil {
			val := *rule.BandAbsolute
			threshold = &val
		}
	}

	notifier, destination, ok := e.notifiers.Resolve(rule.Notify)
	if !ok {
		e.recordNotification("unknown", false)
		e.logger.Error("alert notification destination not found",
			"rule_id", rule.ID,
			"destination", rule.Notify,
		)
		return fmt.Errorf("unknown notifier destination %q for rule %q", rule.Notify, rule.ID)
	}

	now := e.clock().UTC()
	window := rule.Window
	if window <= 0 {
		window = time.Minute
	}

	event := Notification{
		RuleID:        rule.ID,
		RuleType:      rule.Type,
		Severity:      effectiveSeverity(rule.Severity),
		Project:       rule.Project,
		Destination:   destination,
		Transition:    TransitionTest,
		Threshold:     threshold,
		Operator:      rule.Op,
		Summary:       fmt.Sprintf("Test notification for alert rule %q (%s)", rule.ID, rule.Type),
		TriageCommand: buildTriageCommand(rule, ""),
		MentionRoleID: rule.MentionRoleID,
		Timestamp:     now,
		FiredAt:       now,
		WindowFrom:    now.Add(-window),
		WindowTo:      now,
	}
	if err := notifier.Notify(ctx, event); err != nil {
		e.recordNotification(destination, false)
		return err
	}
	e.recordNotification(destination, true)
	return nil
}

func (e *Evaluator) findRule(ctx context.Context, ruleID string) (config.AlertRuleEntry, bool, error) {
	for _, rule := range e.cfg.Rules {
		if rule.ID == ruleID {
			return rule, true, nil
		}
	}
	if e.ruleSets == nil {
		return config.AlertRuleEntry{}, false, nil
	}
	ruleSetName, localID, hasSlash := strings.Cut(ruleID, "/")
	if !hasSlash || ruleSetName == "" || localID == "" || strings.Contains(localID, "/") {
		return config.AlertRuleEntry{}, false, nil
	}
	set, found, err := e.ruleSets.GetAlertRuleSet(ctx, ruleSetName)
	if err != nil {
		return config.AlertRuleEntry{}, false, fmt.Errorf("load alert rule set %q: %w", ruleSetName, err)
	}
	if !found {
		return config.AlertRuleEntry{}, false, nil
	}
	for _, rule := range set.Rules {
		if rule.ID == localID {
			rule.ID = QualifyRuleID(set.Name, rule.ID)
			return rule, true, nil
		}
	}
	return config.AlertRuleEntry{}, false, nil
}

func (e *Evaluator) loadRulesLocked(ctx context.Context) ([]config.AlertRuleEntry, bool, error) {
	if e.ruleSets == nil {
		return e.cfg.Rules, false, nil
	}
	sets, err := e.ruleSets.ListAlertRuleSets(ctx)
	if err != nil {
		return e.cfg.Rules, false, err
	}

	total := len(e.cfg.Rules)
	for _, set := range sets {
		total += len(set.Rules)
	}
	rules := make([]config.AlertRuleEntry, 0, total)
	rules = append(rules, e.cfg.Rules...)
	for _, set := range sets {
		for _, rule := range set.Rules {
			rule.ID = QualifyRuleID(set.Name, rule.ID)
			rules = append(rules, rule)
		}
	}
	return rules, true, nil
}

func (e *Evaluator) pruneRemovedRulesLocked(ctx context.Context, activeRules []config.AlertRuleEntry, now time.Time) error {
	activeRuleIDs := make(map[string]struct{}, len(activeRules))
	for _, rule := range activeRules {
		activeRuleIDs[rule.ID] = struct{}{}
	}

	var prunedKeys []stateKey
	for key := range e.states {
		if _, active := activeRuleIDs[key.ruleID]; !active {
			prunedKeys = append(prunedKeys, key)
		}
	}
	slices.SortFunc(prunedKeys, func(a, b stateKey) int {
		if c := cmp.Compare(a.ruleID, b.ruleID); c != 0 {
			return c
		}
		return cmp.Compare(a.groupKey, b.groupKey)
	})

	var (
		errs          []error
		prunedRuleSet = make(map[string]struct{})
		prunedRuleIDs []string
	)

	for _, key := range prunedKeys {
		state := e.states[key]
		if _, seen := prunedRuleSet[key.ruleID]; !seen {
			prunedRuleSet[key.ruleID] = struct{}{}
			prunedRuleIDs = append(prunedRuleIDs, key.ruleID)
		}

		if state.State == model.AlertStatusFiring {
			if err := e.resolveRemovedRuleLocked(ctx, key, state, now); err != nil {
				errs = append(errs, fmt.Errorf("rule %q: %w", key.ruleID, err))
			}
			// Mark as non-firing in memory so a DeleteAlertStates retry on a
			// subsequent pass will not emit a duplicate resolved notification.
			state.State = model.AlertStatusOK
			e.states[key] = state
		}
	}

	deleteSucceeded := true
	if len(prunedRuleIDs) > 0 && e.ruleSets != nil {
		if err := e.ruleSets.DeleteAlertStates(ctx, prunedRuleIDs); err != nil {
			deleteSucceeded = false
			errs = append(errs, fmt.Errorf("delete pruned alert states: %w", err))
		}
	}

	if deleteSucceeded {
		for _, key := range prunedKeys {
			delete(e.states, key)
		}
		for ruleID := range e.lastRules {
			if _, active := activeRuleIDs[ruleID]; !active {
				delete(e.lastRules, ruleID)
			}
		}
	}
	return errors.Join(errs...)
}

func (e *Evaluator) resolveRemovedRuleLocked(ctx context.Context, key stateKey, state model.AlertState, now time.Time) error {
	summary := fmt.Sprintf("Alert rule %q was removed; resolving", key.ruleID)

	notifyTarget := ""
	severity := effectiveSeverity(state.Severity)
	window := time.Minute
	var ruleType, project, mentionRoleID, triageCmd string
	if prevRule, ok := e.lastRules[key.ruleID]; ok {
		notifyTarget = prevRule.Notify
		ruleType = prevRule.Type
		project = prevRule.Project
		if prevRule.Severity != "" {
			severity = effectiveSeverity(prevRule.Severity)
		}
		if prevRule.Window > 0 {
			window = prevRule.Window
		}
		mentionRoleID = prevRule.MentionRoleID
		triageCmd = buildTriageCommand(prevRule, key.groupKey)
	}

	var (
		notified    bool
		notifyError string
		notifyErr   error
	)
	notifier, destination, ok := e.notifiers.Resolve(notifyTarget)
	if !ok {
		e.recordNotification("unknown", false)
		notifyErr = fmt.Errorf("unknown notifier destination %q for rule %q", notifyTarget, key.ruleID)
		notifyError = notifyErr.Error()
		e.logger.Error("alert notification destination not found",
			"rule_id", key.ruleID,
			"destination", notifyTarget,
		)
	} else {
		firedAt := state.Since
		if firedAt.IsZero() {
			firedAt = now
		}
		notif := Notification{
			RuleID:        key.ruleID,
			RuleType:      ruleType,
			Severity:      severity,
			Project:       project,
			GroupKey:      key.groupKey,
			Destination:   destination,
			Transition:    TransitionResolved,
			Summary:       summary,
			TriageCommand: triageCmd,
			MentionRoleID: mentionRoleID,
			Timestamp:     now,
			FiredAt:       firedAt,
			WindowFrom:    now.Add(-window),
			WindowTo:      now,
		}
		if err := notifier.Notify(ctx, notif); err != nil {
			e.recordNotification(destination, false)
			notifyErr = err
			notifyError = err.Error()
		} else {
			e.recordNotification(destination, true)
			notified = true
		}
	}

	var errs []error
	if e.store != nil {
		transition := model.AlertTransition{
			RuleID:       key.ruleID,
			GroupKey:     key.groupKey,
			TransitionAt: now,
			FromState:    model.AlertStatusFiring,
			ToState:      model.AlertStatusOK,
			Summary:      summary,
			Notified:     notified,
			NotifyError:  notifyError,
		}
		if err := e.store.AppendAlertTransition(ctx, transition); err != nil {
			errs = append(errs, fmt.Errorf("append alert transition: %w", err))
		}
	}
	if notifyErr != nil {
		errs = append(errs, fmt.Errorf("notify: %w", notifyErr))
	}
	return errors.Join(errs...)
}

func (e *Evaluator) ensureLoadedLocked(ctx context.Context) error {
	if e.loaded {
		return nil
	}
	if e.store != nil {
		persisted, err := e.store.LoadAlertStates(ctx)
		if err != nil {
			return fmt.Errorf("load alert states: %w", err)
		}
		for _, state := range persisted {
			key := stateKey{ruleID: state.RuleID, groupKey: state.GroupKey}
			e.states[key] = state
		}
	}
	e.loaded = true
	return nil
}

type ruleEvalFunc func(e *Evaluator, ctx context.Context, rule config.AlertRuleEntry, now time.Time) error

var ruleEvaluators = map[string]ruleEvalFunc{
	alertrule.TypeMetricThreshold:  (*Evaluator).evaluateMetricThresholdLocked,
	alertrule.TypeLogRate:          (*Evaluator).evaluateLogRateLocked,
	alertrule.TypeNewIssue:         (*Evaluator).evaluateNewIssueLocked,
	alertrule.TypeAbsence:          (*Evaluator).evaluateAbsenceLocked,
	alertrule.TypePercentChange:    (*Evaluator).evaluatePercentChangeLocked,
	alertrule.TypeSeasonalBaseline: (*Evaluator).evaluateSeasonalBaselineLocked,
}

func (e *Evaluator) evaluateRuleLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	start := time.Now()
	defer func() {
		e.rulesEvaluated.Add(1)
		if e.evalDurationMs != nil {
			e.evalDurationMs.Observe(
				map[string]string{"rule_type": normalizeRuleTypeLabel(rule.Type)},
				float64(time.Since(start))/float64(time.Millisecond),
			)
		}
	}()

	evalFn, ok := ruleEvaluators[rule.Type]
	if !ok {
		return fmt.Errorf("unsupported rule type %q", rule.Type)
	}
	return evalFn(e, ctx, rule, now)
}

func normalizeRuleTypeLabel(ruleType string) string {
	return alertrule.NormalizeRuleTypeLabel(ruleType)
}

func (e *Evaluator) recordNotification(destination string, sent bool) {
	if e == nil || e.notifications == nil {
		return
	}
	if destination == "" {
		destination = "unknown"
	}
	outcome := "failed"
	if sent {
		outcome = "sent"
	}
	e.notifications.Inc(map[string]string{
		"notifier": destination,
		"outcome":  outcome,
	})
}

func (e *Evaluator) recordEvaluationWarning(ruleType, reason string) {
	if e == nil || e.warnings == nil {
		return
	}
	e.warnings.Inc(map[string]string{
		"rule_type": normalizeRuleTypeLabel(ruleType),
		"reason":    reason,
	})
}

// RegisterSelfMetrics registers alert evaluation and notification health
// collectors on registry.
func (e *Evaluator) RegisterSelfMetrics(registry *selfmetrics.Registry) {
	if e == nil || registry == nil {
		return
	}
	registry.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.alerts.evaluation_duration_ms",
		Kind:              selfmetrics.KindDistribution,
		Unit:              "millisecond",
		Help:              "Duration of alert rule evaluations in milliseconds by rule type.",
		AllowedAttributes: []string{"rule_type"},
	}, func() []selfmetrics.Sample {
		return e.evalDurationMs.Samples("observe.alerts.evaluation_duration_ms", "millisecond")
	})

	registry.RegisterSpec(selfmetrics.Spec{
		Name: "observe.alerts.rules_evaluated",
		Kind: selfmetrics.KindCounter,
		Help: "Total alert rule evaluations executed.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(e.rulesEvaluated.Load())}}
	})

	registry.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.alerts.notifications",
		Kind:              selfmetrics.KindCounter,
		Help:              "Alert notification delivery attempts by notifier destination and outcome.",
		AllowedAttributes: []string{"notifier", "outcome"},
	}, func() []selfmetrics.Sample {
		return e.notifications.Samples("observe.alerts.notifications", "")
	})

	registry.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.alerts.evaluation_warnings",
		Kind:              selfmetrics.KindCounter,
		Help:              "Alert rule evaluation and reload warnings by rule type and reason.",
		AllowedAttributes: []string{"rule_type", "reason"},
	}, func() []selfmetrics.Sample {
		return e.warnings.Samples("observe.alerts.evaluation_warnings", "")
	})
}

func (e *Evaluator) evaluateMetricThresholdLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	window := rule.Window
	if window <= 0 {
		window = time.Minute
	}

	result, err := e.backend.QueryMetrics(ctx, model.MetricQuery{
		Project:      rule.Project,
		Name:         rule.Metric,
		From:         now.Add(-window),
		To:           now,
		Step:         window,
		Aggregations: []string{rule.Agg},
		Where:        maps.Clone(rule.Where),
		GroupBy:      slices.Clone(rule.GroupBy),
		RawOnly:      true,
	})
	if err != nil {
		return fmt.Errorf("query metrics: %w", err)
	}

	if len(rule.GroupBy) == 0 {
		var observed *float64
		var breaching bool
		if result != nil && len(result.Series) > 0 {
			for _, series := range result.Series {
				val, ok := extractSeriesValue(series, rule.Agg)
				if !ok {
					continue
				}
				v := val
				if observed == nil || isMoreSevere(v, *observed, rule.Op) {
					observed = &v
				}
			}
			if observed != nil {
				breaching = compareOp(*observed, rule.Op, rule.Threshold)
			}
		}
		summary := metricSummary(rule, "", observed, breaching)
		return e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     "",
			breaching:    breaching,
			observed:     observed,
			threshold:    new(rule.Threshold),
			operator:     rule.Op,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   now.Add(-window),
			windowTo:     now,
			now:          now,
		})
	}

	seenGroups := make(map[string]struct{})
	var errs []error
	if result != nil {
		for _, series := range result.Series {
			groupKey := formatGroupKey(rule.GroupBy, series.Labels)
			seenGroups[groupKey] = struct{}{}

			val, ok := extractSeriesValue(series, rule.Agg)
			var observed *float64
			var breaching bool
			if ok {
				v := val
				observed = &v
				breaching = compareOp(v, rule.Op, rule.Threshold)
			}
			summary := metricSummary(rule, groupKey, observed, breaching)
			if err := e.applyEvaluationLocked(ctx, evalOutcome{
				rule:         rule,
				groupKey:     groupKey,
				breaching:    breaching,
				observed:     observed,
				threshold:    new(rule.Threshold),
				operator:     rule.Op,
				summary:      summary,
				effectiveFor: rule.For,
				windowFrom:   now.Add(-window),
				windowTo:     now,
				now:          now,
			}); err != nil {
				errs = append(errs, err)
			}
		}
	}

	for _, groupKey := range e.activeGroupsForRuleLocked(rule.ID) {
		if _, seen := seenGroups[groupKey]; seen {
			continue
		}
		summary := fmt.Sprintf("Metric %s (%s) has no active breach for %s", rule.Metric, rule.Agg, groupKey)
		if err := e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     groupKey,
			breaching:    false,
			observed:     nil,
			threshold:    new(rule.Threshold),
			operator:     rule.Op,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   now.Add(-window),
			windowTo:     now,
			now:          now,
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (e *Evaluator) evaluateLogRateLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	window := rule.Window
	if window <= 0 {
		window = time.Minute
	}

	total, _, err := e.countMatchingLogs(ctx, rule, now.Add(-window), now)
	if err != nil {
		return err
	}

	observed := float64(total)
	breaching := compareOp(observed, rule.Op, rule.Threshold)
	summary := fmt.Sprintf("Matched %d logs in %s (threshold %s %s)", total, window, rule.Op, formatNumber(rule.Threshold))
	return e.applyEvaluationLocked(ctx, evalOutcome{
		rule:         rule,
		groupKey:     "",
		breaching:    breaching,
		observed:     &observed,
		threshold:    new(rule.Threshold),
		operator:     rule.Op,
		summary:      summary,
		effectiveFor: rule.For,
		windowFrom:   now.Add(-window),
		windowTo:     now,
		now:          now,
	})
}

func (e *Evaluator) countMatchingLogs(ctx context.Context, rule config.AlertRuleEntry, from, to time.Time) (int64, bool, error) {
	query := model.LogQuery{
		Project:  rule.Project,
		From:     from,
		To:       to,
		Search:   rule.Search,
		Levels:   slices.Clone(rule.Levels),
		Service:  rule.Service,
		ServerID: rule.ServerID,
		Limit:    logPageLimit,
	}
	if len(rule.Where) > 0 {
		attrs := make(map[string]string)
		for key, value := range rule.Where {
			switch key {
			case "service":
				if query.Service == "" {
					query.Service = value
				}
			case "server_id":
				if query.ServerID == "" {
					query.ServerID = value
				}
			case "environment":
				query.Environment = value
			case "release":
				query.Release = value
			default:
				attrs[key] = value
			}
		}
		if len(attrs) > 0 {
			query.Attributes = attrs
		}
	}

	var total int64
	var truncated bool
	for pageIndex := range maxLogPaginationPages {
		page, err := e.backend.QueryLogs(ctx, query)
		if err != nil {
			return 0, false, fmt.Errorf("query logs: %w", err)
		}
		if page == nil {
			break
		}
		total += int64(len(page.Logs))
		if !page.HasMore {
			break
		}
		if pageIndex == maxLogPaginationPages-1 || page.NextCursor == "" || page.NextCursor == query.Cursor {
			truncated = true
			break
		}
		query.Cursor = page.NextCursor
	}
	return total, truncated, nil
}

func (e *Evaluator) evaluateNewIssueLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	query := model.IssueQuery{
		Project: rule.Project,
		Status:  model.IssueStatusUnresolved,
		Service: rule.Service,
		Search:  rule.Search,
		Limit:   issueListLimit,
	}
	if len(rule.Levels) == 1 {
		query.Level = rule.Levels[0]
	}

	issues, err := e.backend.ListIssues(ctx, query)
	if err != nil {
		return fmt.Errorf("list issues: %w", err)
	}

	issueWindow := rule.Window
	if issueWindow <= 0 {
		issueWindow = time.Hour
	}

	seenGroups := make(map[string]struct{}, len(issues))
	var errs []error
	for _, issue := range issues {
		if issue.Status != "" && issue.Status != model.IssueStatusUnresolved {
			continue
		}
		if len(rule.Levels) > 0 && !slices.Contains(rule.Levels, issue.Level) {
			continue
		}
		seenGroups[issue.GroupID] = struct{}{}

		count := float64(issue.EventCount)
		summary := fmt.Sprintf("Unresolved issue %s: %s (level=%s, events=%d)", issue.GroupID, issue.Title, issue.Level, issue.EventCount)
		if err := e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     issue.GroupID,
			breaching:    true,
			observed:     &count,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   now.Add(-issueWindow),
			windowTo:     now,
			now:          now,
		}); err != nil {
			errs = append(errs, err)
		}
	}

	for _, groupKey := range e.activeGroupsForRuleLocked(rule.ID) {
		if _, stillOpen := seenGroups[groupKey]; stillOpen {
			continue
		}
		summary := fmt.Sprintf("Issue %s is no longer unresolved", groupKey)
		if err := e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     groupKey,
			breaching:    false,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   now.Add(-issueWindow),
			windowTo:     now,
			now:          now,
		}); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (e *Evaluator) evaluateAbsenceLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	lookback := rule.Window
	effectiveFor := rule.For
	if lookback <= 0 {
		if rule.For > 0 {
			lookback = rule.For
			// Querying the entire `for` window already proves sustained absence.
			effectiveFor = 0
		} else {
			lookback = time.Minute
		}
	}

	result, err := e.backend.QueryMetrics(ctx, model.MetricQuery{
		Project:      rule.Project,
		Name:         rule.Metric,
		From:         now.Add(-lookback),
		To:           now,
		Step:         lookback,
		Aggregations: []string{"count"},
		Where:        maps.Clone(rule.Where),
		GroupBy:      slices.Clone(rule.GroupBy),
		RawOnly:      true,
	})
	if err != nil {
		return fmt.Errorf("query metrics for absence: %w", err)
	}

	var totalSamples int64
	if result != nil {
		for _, series := range result.Series {
			totalSamples += seriesSampleCount(series)
		}
	}

	observed := float64(totalSamples)
	breaching := totalSamples == 0
	var summary string
	if breaching {
		summary = fmt.Sprintf("Metric %s produced zero samples in the last %s", rule.Metric, lookback)
	} else {
		summary = fmt.Sprintf("Metric %s reported %d samples in the last %s", rule.Metric, totalSamples, lookback)
	}

	return e.applyEvaluationLocked(ctx, evalOutcome{
		rule:         rule,
		groupKey:     "",
		breaching:    breaching,
		observed:     &observed,
		threshold:    new(1.0),
		operator:     "<",
		summary:      summary,
		effectiveFor: effectiveFor,
		windowFrom:   now.Add(-lookback),
		windowTo:     now,
		now:          now,
	})
}

type evalOutcome struct {
	rule         config.AlertRuleEntry
	groupKey     string
	breaching    bool
	observed     *float64
	threshold    *float64
	operator     string
	summary      string
	effectiveFor time.Duration
	windowFrom   time.Time
	windowTo     time.Time
	now          time.Time
}

func (e *Evaluator) applyEvaluationLocked(ctx context.Context, out evalOutcome) error {
	key := stateKey{ruleID: out.rule.ID, groupKey: out.groupKey}
	prev, exists := e.states[key]
	if !exists {
		prev = model.AlertState{
			RuleID:   out.rule.ID,
			GroupKey: out.groupKey,
			State:    model.AlertStatusOK,
			Severity: effectiveSeverity(out.rule.Severity),
			Since:    out.now,
		}
	}

	next := prev
	next.Severity = effectiveSeverity(out.rule.Severity)
	next.LastEval = out.now
	next.LastValue = cloneFloatPtr(out.observed)
	next.LastMessage = out.summary

	var (
		recordTransition bool
		fromState        = prev.State
		toState          = prev.State
		shouldNotify     bool
		notifyTransition string
	)

	if out.breaching {
		switch prev.State {
		case model.AlertStatusOK:
			if out.effectiveFor <= 0 {
				next.State = model.AlertStatusFiring
				next.Since = out.now
				toState = model.AlertStatusFiring
				recordTransition = true
				shouldNotify = true
				notifyTransition = TransitionFiring
			} else {
				next.State = model.AlertStatusPending
				next.Since = out.now
				toState = model.AlertStatusPending
				recordTransition = true
			}
		case model.AlertStatusPending:
			if out.now.Sub(prev.Since) >= out.effectiveFor {
				next.State = model.AlertStatusFiring
				next.Since = out.now
				toState = model.AlertStatusFiring
				recordTransition = true
				shouldNotify = true
				notifyTransition = TransitionFiring
			}
		case model.AlertStatusFiring:
			repeat := out.rule.RepeatInterval
			if repeat <= 0 {
				repeat = config.DefaultRepeatInterval
			}
			if prev.LastNotified.IsZero() || out.now.Sub(prev.LastNotified) >= repeat {
				toState = model.AlertStatusFiring
				recordTransition = true
				shouldNotify = true
				notifyTransition = TransitionFiring
			}
		}
	} else {
		switch prev.State {
		case model.AlertStatusPending:
			next.State = model.AlertStatusOK
			next.Since = out.now
			toState = model.AlertStatusOK
			recordTransition = true
		case model.AlertStatusFiring:
			next.State = model.AlertStatusOK
			next.Since = out.now
			toState = model.AlertStatusOK
			recordTransition = true
			if out.rule.NotifyResolved {
				shouldNotify = true
				notifyTransition = TransitionResolved
			}
		case model.AlertStatusOK:
			if !exists {
				next.Since = out.now
			}
		}
	}

	var (
		notified    bool
		notifyError string
		notifyErr   error
	)
	if shouldNotify {
		notifier, destination, ok := e.notifiers.Resolve(out.rule.Notify)
		if !ok {
			e.recordNotification("unknown", false)
			notifyErr = fmt.Errorf("unknown notifier destination %q for rule %q", out.rule.Notify, out.rule.ID)
			notifyError = notifyErr.Error()
			e.logger.Error("alert notification destination not found",
				"rule_id", out.rule.ID,
				"destination", out.rule.Notify,
			)
		} else {
			firedAt := out.now
			if (notifyTransition == TransitionResolved || prev.State == model.AlertStatusFiring) && !prev.Since.IsZero() {
				firedAt = prev.Since
			}
			notif := Notification{
				RuleID:        out.rule.ID,
				RuleType:      out.rule.Type,
				Severity:      effectiveSeverity(out.rule.Severity),
				Project:       out.rule.Project,
				GroupKey:      out.groupKey,
				Destination:   destination,
				Transition:    notifyTransition,
				ObservedValue: cloneFloatPtr(out.observed),
				Threshold:     cloneFloatPtr(out.threshold),
				Operator:      out.operator,
				Summary:       out.summary,
				TriageCommand: buildTriageCommand(out.rule, out.groupKey),
				MentionRoleID: out.rule.MentionRoleID,
				Timestamp:     out.now,
				FiredAt:       firedAt,
				WindowFrom:    out.windowFrom,
				WindowTo:      out.windowTo,
			}
			if err := notifier.Notify(ctx, notif); err != nil {
				e.recordNotification(destination, false)
				notifyErr = err
				notifyError = err.Error()
			} else {
				e.recordNotification(destination, true)
				notified = true
				next.LastNotified = out.now
			}
		}
	}

	e.states[key] = next

	var storeErrs []error
	if e.store != nil {
		if err := e.store.SaveAlertState(ctx, next); err != nil {
			storeErrs = append(storeErrs, fmt.Errorf("save alert state: %w", err))
		}
		if recordTransition {
			transition := model.AlertTransition{
				RuleID:       out.rule.ID,
				GroupKey:     out.groupKey,
				TransitionAt: out.now,
				FromState:    fromState,
				ToState:      toState,
				Value:        cloneFloatPtr(out.observed),
				Summary:      out.summary,
				Notified:     notified,
				NotifyError:  notifyError,
			}
			if err := e.store.AppendAlertTransition(ctx, transition); err != nil {
				storeErrs = append(storeErrs, fmt.Errorf("append alert transition: %w", err))
			}
		}
	}

	if notifyErr != nil {
		storeErrs = append(storeErrs, fmt.Errorf("notify: %w", notifyErr))
	}
	return errors.Join(storeErrs...)
}

func (e *Evaluator) activeGroupsForRuleLocked(ruleID string) []string {
	var groups []string
	for key, state := range e.states {
		if key.ruleID != ruleID || key.groupKey == "" {
			continue
		}
		if state.State == model.AlertStatusPending || state.State == model.AlertStatusFiring {
			groups = append(groups, key.groupKey)
		}
	}
	slices.Sort(groups)
	return groups
}

func extractSeriesValue(series model.MetricSeriesResult, agg string) (float64, bool) {
	hasSamples := len(series.Points) == 0
	for _, pt := range series.Points {
		if pt.Count > 0 || len(pt.Values) > 0 {
			hasSamples = true
			break
		}
	}
	if hasSamples && len(series.Summary) > 0 {
		if val, ok := series.Summary[agg]; ok {
			return val, true
		}
	}
	for index := len(series.Points) - 1; index >= 0; index-- {
		pt := series.Points[index]
		if val, ok := pt.Values[agg]; ok {
			return val, true
		}
	}
	return 0, false
}

func seriesSampleCount(series model.MetricSeriesResult) int64 {
	var total int64
	for _, pt := range series.Points {
		if pt.Count > 0 {
			total += pt.Count
			continue
		}
		if val, ok := pt.Values["count"]; ok && val > 0 {
			total += int64(val)
		}
	}
	if total == 0 && len(series.Points) == 0 && len(series.Summary) > 0 {
		if val, ok := series.Summary["count"]; ok && val > 0 {
			total = int64(val)
		}
	}
	return total
}

func compareOp(value float64, op string, threshold float64) bool {
	if !alertrule.IsValidComparisonOperator(op) {
		return false
	}
	switch op {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "==":
		return value == threshold
	default:
		return false
	}
}

func isMoreSevere(candidate, current float64, op string) bool {
	switch op {
	case "<", "<=":
		return candidate < current
	default:
		return candidate > current
	}
}

func formatGroupKey(groupBy []string, labels map[string]string) string {
	keys := slices.Clone(groupBy)
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, labels[key]))
	}
	return strings.Join(parts, ",")
}

func metricSummary(rule config.AlertRuleEntry, groupKey string, observed *float64, breaching bool) string {
	target := ""
	if groupKey != "" {
		target = " [" + groupKey + "]"
	}
	if observed == nil {
		return fmt.Sprintf("Metric %s (%s)%s has no samples in %s", rule.Metric, rule.Agg, target, rule.Window)
	}
	stateWord := "within threshold"
	if breaching {
		stateWord = "breached threshold"
	}
	return fmt.Sprintf(
		"Metric %s (%s)%s = %s %s (%s %s)",
		rule.Metric,
		rule.Agg,
		target,
		formatNumber(*observed),
		stateWord,
		rule.Op,
		formatNumber(rule.Threshold),
	)
}

func buildTriageCommand(rule config.AlertRuleEntry, groupKey string) string {
	switch rule.Type {
	case alertrule.TypeMetricThreshold, alertrule.TypeAbsence:
		parts := []string{"observe", "metrics", "query", rule.Metric}
		if rule.Project != "" {
			parts = append(parts, "--project", rule.Project)
		}
		where := make(map[string]string, len(rule.Where))
		maps.Copy(where, rule.Where)
		if groupKey != "" {
			for pair := range strings.SplitSeq(groupKey, ",") {
				if key, val, ok := strings.Cut(pair, "="); ok && key != "" && val != "" {
					where[key] = val
				}
			}
		}
		for _, key := range slices.Sorted(maps.Keys(where)) {
			parts = append(parts, "--where", fmt.Sprintf("%s=%s", key, where[key]))
		}
		if rule.Agg != "" {
			parts = append(parts, "--agg", rule.Agg)
		}
		parts = append(parts, "--since", "1h")
		return strings.Join(parts, " ")

	case alertrule.TypeLogRate:
		parts := []string{"observe", "logs", "query"}
		if rule.Project != "" {
			parts = append(parts, "--project", rule.Project)
		}
		if rule.Service != "" {
			parts = append(parts, "--service", rule.Service)
		}
		if rule.ServerID != "" {
			parts = append(parts, "--server", rule.ServerID)
		}
		if len(rule.Levels) > 0 {
			parts = append(parts, "--level", strings.Join(rule.Levels, ","))
		}
		if rule.Search != "" {
			parts = append(parts, "--q", fmt.Sprintf("%q", rule.Search))
		}
		parts = append(parts, "--since", "1h")
		return strings.Join(parts, " ")

	case alertrule.TypePercentChange:
		return buildPercentChangeTriageCommand(rule, groupKey)

	case alertrule.TypeSeasonalBaseline:
		return buildSeasonalBaselineTriageCommand(rule, groupKey)

	case alertrule.TypeNewIssue:
		parts := []string{"observe", "issues", "list"}
		if rule.Project != "" {
			parts = append(parts, "--project", rule.Project)
		}
		if rule.Service != "" {
			parts = append(parts, "--service", rule.Service)
		}
		parts = append(parts, "--status", "unresolved")
		return strings.Join(parts, " ")

	default:
		return "observe alerts list"
	}
}

func effectiveSeverity(severity string) string {
	if strings.TrimSpace(severity) == "" {
		return alertrule.DefaultSeverity
	}
	return strings.ToLower(strings.TrimSpace(severity))
}

func cloneFloatPtr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	return new(*value)
}
