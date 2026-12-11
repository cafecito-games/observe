// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const (
	anomalyOutcomeInsufficientBaseline = "insufficient_baseline"
	anomalyOutcomeObserved             = "observed"
	anomalyOutcomeQuarantined          = "quarantined"
	anomalyOutcomeDropped              = "dropped"

	quarantineBackpressureRetrySeconds = 30
	maxRateBaselineWindows             = 16384
)

var credentialBearingKeys = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"x-sentry-auth":       {},
	"sentry_key":          {},
	"sentry_secret":       {},
	"dsn":                 {},
	"cookie":              {},
	"cookies":             {},
	"http_cookie":         {},
	"http_authorization":  {},
	"set-cookie":          {},
	"password":            {},
	"passwd":              {},
	"secret":              {},
	"api_key":             {},
	"apikey":              {},
	"x-api-key":           {},
	"token":               {},
	"access_token":        {},
	"refresh_token":       {},
	"id_token":            {},
	"private_key":         {},
	"client_secret":       {},
	"webhook_url":         {},
}

func isSensitiveQuarantineKey(key string) bool {
	if protocol.IsIPBearingKey(key) {
		return true
	}
	normalized := strings.ToLower(strings.TrimSpace(key))
	if _, matched := credentialBearingKeys[normalized]; matched {
		return true
	}
	if headerName, ok := strings.CutPrefix(normalized, "http.request.header."); ok {
		if _, matched := credentialBearingKeys[headerName]; matched {
			return true
		}
	}
	return false
}

type anomalyCounterKey struct {
	projectID string
	outcome   string
}

type anomalyMatch struct {
	ruleKind   string
	ruleTarget string
	reason     string
}

type anomalyEvaluation struct {
	configured           bool
	mode                 string
	detectedAt           time.Time
	insufficientBaseline bool
	matched              bool
	match                anomalyMatch
	maxQuarantineBytes   int64
	ttl                  time.Duration
}

type completedRateWindow struct {
	windowID int64
	count    int64
}

type compiledRateRule struct {
	category         string
	window           time.Duration
	windowNs         int64
	baselineWindowNs int64
	maxMultiplier    float64
	minAbsoluteRate  int
	maxCompleted     int

	hasActive      bool
	activeWindowID int64
	activeCount    int64
	completed      []completedRateWindow
	completedSum   int64
}

func (r *compiledRateRule) pruneCompleted(nowNs int64) {
	cutoffNs := nowNs - r.baselineWindowNs
	for len(r.completed) > 0 {
		windowStartNs := r.completed[0].windowID * r.windowNs
		if windowStartNs >= cutoffNs && len(r.completed) <= r.maxCompleted {
			break
		}
		r.completedSum -= r.completed[0].count
		r.completed = r.completed[1:]
	}
}

func (r *compiledRateRule) advanceWindow(currentWindowID, nowNs int64) {
	if !r.hasActive {
		r.hasActive = true
		r.activeWindowID = currentWindowID
		r.activeCount = 0
		r.pruneCompleted(nowNs)
		return
	}
	if currentWindowID > r.activeWindowID {
		if r.activeCount > 0 {
			r.completed = append(r.completed, completedRateWindow{
				windowID: r.activeWindowID,
				count:    r.activeCount,
			})
			r.completedSum += r.activeCount
		}
		r.activeWindowID = currentWindowID
		r.activeCount = 0
	}
	r.pruneCompleted(max(nowNs, r.activeWindowID*r.windowNs))
}

func (r *compiledRateRule) creditWindow(windowID, delta, nowNs int64) {
	if delta <= 0 {
		return
	}
	if windowID == r.activeWindowID {
		r.activeCount += delta
		return
	}
	// Out-of-order or backward clock timestamp: credit the matching completed
	// window if still within baseline_window rather than inflating the newer
	// active window's count.
	referenceNs := max(nowNs, r.activeWindowID*r.windowNs)
	if windowID*r.windowNs < referenceNs-r.baselineWindowNs {
		return
	}
	for index := len(r.completed) - 1; index >= 0; index-- {
		if r.completed[index].windowID == windowID {
			r.completed[index].count += delta
			r.completedSum += delta
			return
		}
		if r.completed[index].windowID < windowID {
			r.completed = slices.Insert(r.completed, index+1, completedRateWindow{
				windowID: windowID,
				count:    delta,
			})
			r.completedSum += delta
			r.pruneCompleted(referenceNs)
			return
		}
	}
	r.completed = slices.Insert(r.completed, 0, completedRateWindow{
		windowID: windowID,
		count:    delta,
	})
	r.completedSum += delta
	r.pruneCompleted(referenceNs)
}

func (r *compiledRateRule) windowCount(windowID int64) int64 {
	if r.hasActive && windowID == r.activeWindowID {
		return r.activeCount
	}
	for index := len(r.completed) - 1; index >= 0; index-- {
		if r.completed[index].windowID == windowID {
			return r.completed[index].count
		}
		if r.completed[index].windowID < windowID {
			break
		}
	}
	return 0
}

type compiledDistributionRule struct {
	metric    string
	maxZScore *float64
	minStddev float64
	maxRatio  *float64
	minRatio  *float64

	count int64
	mean  float64
	m2    float64
}

func (r *compiledDistributionRule) stddev() float64 {
	if r.count < 2 {
		return 0
	}
	variance := r.m2 / float64(r.count-1)
	if variance <= 0 {
		return 0
	}
	return math.Sqrt(variance)
}

func (r *compiledDistributionRule) fold(val float64) {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return
	}
	r.count++
	delta := val - r.mean
	r.mean += delta / float64(r.count)
	delta2 := val - r.mean
	r.m2 += delta * delta2
}

type projectAnomalyDetector struct {
	projectID          string
	mode               string
	baselineWindow     time.Duration
	minBaselineSamples int
	maxQuarantineBytes int64
	ttl                time.Duration
	rateRules          []*compiledRateRule
	distributionRules  map[string]*compiledDistributionRule
	distributionOrder  []string

	mu sync.Mutex
}

// anomalyQuarantineManager runs per-project deterministic rate and metric
// distribution anomaly detection with non-poisoning baselines and bounded
// self-telemetry counters.
type anomalyQuarantineManager struct {
	clock    func() time.Time
	projects map[string]*projectAnomalyDetector

	counterMu sync.Mutex
	counts    map[anomalyCounterKey]int64
}

func newAnomalyQuarantineManager(
	projects []config.ProjectConfig,
	clock func() time.Time,
) (*anomalyQuarantineManager, error) {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}

	compiledProjects := make(map[string]*projectAnomalyDetector)
	for index, project := range projects {
		if project.AnomalyQuarantine == nil {
			continue
		}
		if project.System {
			return nil, fmt.Errorf("projects[%d] (%s): anomaly_quarantine is not supported on the reserved system project", index, project.ID)
		}
		label := fmt.Sprintf("projects[%d] (%s)", index, project.ID)
		if err := config.ValidateAnomalyQuarantine(label, project.AnomalyQuarantine); err != nil {
			return nil, err
		}

		cfg := project.AnomalyQuarantine
		baselineWindow := cfg.EffectiveBaselineWindow()
		minSamples := cfg.EffectiveMinBaselineSamples()
		maxQuarantineBytes := cfg.EffectiveMaxQuarantineBytes()
		ttl := cfg.EffectiveTTL()

		rateRules := make([]*compiledRateRule, 0, len(cfg.RateRules))
		for _, ruleCfg := range cfg.RateRules {
			windowNs := max(ruleCfg.Window.Nanoseconds(), int64(time.Second))
			maxCompleted := int(min(max(int64(baselineWindow/ruleCfg.Window), 1), maxRateBaselineWindows))
			rateRules = append(rateRules, &compiledRateRule{
				category:         ruleCfg.Category,
				window:           ruleCfg.Window,
				windowNs:         windowNs,
				baselineWindowNs: baselineWindow.Nanoseconds(),
				maxMultiplier:    ruleCfg.MaxMultiplier,
				minAbsoluteRate:  ruleCfg.MinAbsoluteRate,
				maxCompleted:     maxCompleted,
			})
		}

		distRules := make(map[string]*compiledDistributionRule, len(cfg.DistributionRules))
		distOrder := make([]string, 0, len(cfg.DistributionRules))
		for _, ruleCfg := range cfg.DistributionRules {
			var maxZ, maxRatio, minRatio *float64
			if ruleCfg.MaxZScore != nil {
				copied := *ruleCfg.MaxZScore
				maxZ = &copied
			}
			if ruleCfg.MaxRatioToBaselineMean != nil {
				copied := *ruleCfg.MaxRatioToBaselineMean
				maxRatio = &copied
			}
			if ruleCfg.MinRatioToBaselineMean != nil {
				copied := *ruleCfg.MinRatioToBaselineMean
				minRatio = &copied
			}
			distRules[ruleCfg.Metric] = &compiledDistributionRule{
				metric:    ruleCfg.Metric,
				maxZScore: maxZ,
				minStddev: ruleCfg.MinStddev,
				maxRatio:  maxRatio,
				minRatio:  minRatio,
			}
			distOrder = append(distOrder, ruleCfg.Metric)
		}

		compiledProjects[project.ID] = &projectAnomalyDetector{
			projectID:          project.ID,
			mode:               cfg.Mode,
			baselineWindow:     baselineWindow,
			minBaselineSamples: minSamples,
			maxQuarantineBytes: maxQuarantineBytes,
			ttl:                ttl,
			rateRules:          rateRules,
			distributionRules:  distRules,
			distributionOrder:  distOrder,
		}
	}

	return &anomalyQuarantineManager{
		clock:    clock,
		projects: compiledProjects,
		counts:   make(map[anomalyCounterKey]int64),
	}, nil
}

func (m *anomalyQuarantineManager) now() time.Time {
	if m == nil || m.clock == nil {
		return time.Now().UTC()
	}
	return m.clock().UTC()
}

func (m *anomalyQuarantineManager) recordOutcome(projectID, outcome string) {
	if m == nil || projectID == "" || outcome == "" {
		return
	}
	m.counterMu.Lock()
	m.counts[anomalyCounterKey{projectID: projectID, outcome: outcome}]++
	m.counterMu.Unlock()
}

func (m *anomalyQuarantineManager) anomalySamples() []selfmetrics.Sample {
	if m == nil {
		return nil
	}
	m.counterMu.Lock()
	if len(m.counts) == 0 {
		m.counterMu.Unlock()
		return nil
	}
	samples := make([]selfmetrics.Sample, 0, len(m.counts))
	for key, count := range m.counts {
		samples = append(samples, selfmetrics.Sample{
			Attributes: map[string]string{
				"project_id": key.projectID,
				"outcome":    key.outcome,
			},
			Value: float64(count),
		})
	}
	m.counterMu.Unlock()
	return samples
}

// admit evaluates decoded against the project's configured anomaly rules under
// the per-project detector mutex and, when the envelope is allowed through
// (not flagged, or in observe mode), invokes downstreamAdmit while holding the
// mutex so concurrent rate evaluations cannot race past the rate threshold and
// rejected batches never establish or alter the baseline.
//
// In isolate mode when an anomaly is matched, downstreamAdmit is NOT invoked
// and the detector mutex is released before returning so quarantine SQLite I/O
// runs outside detector.mu.
func (m *anomalyQuarantineManager) admit(
	projectID string,
	decoded *model.DecodedEnvelope,
	now time.Time,
	downstreamAdmit func() bool,
) anomalyEvaluation {
	runDownstream := func() {
		if downstreamAdmit != nil {
			downstreamAdmit()
		}
	}

	if m == nil || decoded == nil {
		runDownstream()
		return anomalyEvaluation{}
	}
	detector, ok := m.projects[projectID]
	if !ok {
		runDownstream()
		return anomalyEvaluation{}
	}
	categoryCounts := envelopeCategoryCounts(decoded)
	totalRecords := totalEnvelopeRecords(categoryCounts)

	var valuesByMetric map[string][]float64
	if len(detector.distributionRules) > 0 && len(decoded.Metrics) > 0 {
		for _, sample := range decoded.Metrics {
			if _, watched := detector.distributionRules[sample.Name]; !watched {
				continue
			}
			if math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
				continue
			}
			if valuesByMetric == nil {
				valuesByMetric = make(map[string][]float64)
			}
			valuesByMetric[sample.Name] = append(valuesByMetric[sample.Name], sample.Value)
		}
	}

	detector.mu.Lock()

	// Sample the clock under the per-project mutex when no explicit timestamp is
	// supplied so concurrent requests straddling a rate-window boundary evaluate
	// and credit strictly in lock order.
	if now.IsZero() {
		now = m.now()
	} else {
		now = now.UTC()
	}
	nowNs := now.UnixNano()

	result := anomalyEvaluation{
		configured:         true,
		mode:               detector.mode,
		detectedAt:         now,
		maxQuarantineBytes: detector.maxQuarantineBytes,
		ttl:                detector.ttl,
	}

	type pendingRateFold struct {
		rule     *compiledRateRule
		windowID int64
		delta    int64
	}
	var rateFolds []pendingRateFold

	// Phase 1: evaluate all applicable rate rules without mutating activeCount.
	for _, rule := range detector.rateRules {
		var delta int64
		if rule.category == "" {
			delta = int64(totalRecords)
		} else {
			delta = int64(categoryCounts[rule.category])
		}
		if delta <= 0 {
			continue
		}

		windowID := windowIDForTime(now, rule.windowNs)
		rule.advanceWindow(windowID, nowNs)

		if len(rule.completed) < detector.minBaselineSamples {
			result.insufficientBaseline = true
			rateFolds = append(rateFolds, pendingRateFold{rule: rule, windowID: windowID, delta: delta})
			continue
		}

		baselineAvg := float64(rule.completedSum) / float64(len(rule.completed))
		projected := rule.windowCount(windowID) + delta
		if projected >= int64(rule.minAbsoluteRate) && float64(projected) > baselineAvg*rule.maxMultiplier {
			if !result.matched {
				target := rule.category
				if target == "" {
					target = "all"
				}
				result.matched = true
				result.match = anomalyMatch{
					ruleKind:   model.QuarantineRuleKindRate,
					ruleTarget: target,
					reason: fmt.Sprintf(
						"rate spike for %s: window count %d exceeds baseline average %.2f * %.2f",
						target, projected, baselineAvg, rule.maxMultiplier,
					),
				}
			}
			continue
		}
		rateFolds = append(rateFolds, pendingRateFold{rule: rule, windowID: windowID, delta: delta})
	}

	// Phase 2: evaluate all applicable distribution rules against pre-envelope baseline.
	for _, metricName := range detector.distributionOrder {
		values := valuesByMetric[metricName]
		if len(values) == 0 {
			continue
		}
		rule := detector.distributionRules[metricName]
		if rule.count < int64(detector.minBaselineSamples) {
			result.insufficientBaseline = true
			continue
		}

		stddev := rule.stddev()
		for _, val := range values {
			if match, flagged := checkDistributionSample(rule, stddev, val); flagged {
				if !result.matched {
					result.matched = true
					result.match = match
				}
				break
			}
		}
	}

	// Flagged in isolate mode: release detector.mu immediately before quarantine
	// SQLite storage I/O and never invoke downstream normal admission.
	if result.matched && detector.mode == config.AnomalyQuarantineModeIsolate {
		detector.mu.Unlock()
		return result
	}

	// Flagged in observe mode: record telemetry and pass through to downstream
	// admission without folding suspect samples into baseline.
	if result.matched {
		detector.mu.Unlock()
		m.recordOutcome(projectID, anomalyOutcomeObserved)
		runDownstream()
		return result
	}

	// Not flagged: run downstream admission atomically under detector.mu so
	// concurrent rate checks serialize cleanly and rejected batches never alter
	// baseline state.
	admitted := true
	if downstreamAdmit != nil {
		admitted = downstreamAdmit()
	}
	if admitted {
		for _, fold := range rateFolds {
			fold.rule.creditWindow(fold.windowID, fold.delta, nowNs)
		}
		for _, metricName := range detector.distributionOrder {
			values := valuesByMetric[metricName]
			if len(values) == 0 {
				continue
			}
			rule := detector.distributionRules[metricName]
			for _, val := range values {
				rule.fold(val)
			}
		}
	}
	detector.mu.Unlock()

	if admitted && result.insufficientBaseline {
		m.recordOutcome(projectID, anomalyOutcomeInsufficientBaseline)
	}
	return result
}

func checkDistributionSample(rule *compiledDistributionRule, stddev, value float64) (anomalyMatch, bool) {
	if rule.maxZScore != nil {
		effectiveStddev := max(stddev, rule.minStddev)
		deviation := math.Abs(value - rule.mean)
		limit := (*rule.maxZScore) * effectiveStddev
		if deviation > limit {
			return anomalyMatch{
				ruleKind:   model.QuarantineRuleKindDistribution,
				ruleTarget: rule.metric,
				reason: fmt.Sprintf(
					"metric %q value %g deviates by %g from baseline mean %g (limit %g, stddev %g)",
					rule.metric, value, deviation, rule.mean, limit, effectiveStddev,
				),
			}, true
		}
	}
	if rule.maxRatio != nil && rule.mean > 0 && value > rule.mean*(*rule.maxRatio) {
		return anomalyMatch{
			ruleKind:   model.QuarantineRuleKindDistribution,
			ruleTarget: rule.metric,
			reason: fmt.Sprintf(
				"metric %q value %g exceeds baseline mean %g * max ratio %g",
				rule.metric, value, rule.mean, *rule.maxRatio,
			),
		}, true
	}
	if rule.minRatio != nil && rule.mean > 0 && value < rule.mean*(*rule.minRatio) {
		return anomalyMatch{
			ruleKind:   model.QuarantineRuleKindDistribution,
			ruleTarget: rule.metric,
			reason: fmt.Sprintf(
				"metric %q value %g is below baseline mean %g * min ratio %g",
				rule.metric, value, rule.mean, *rule.minRatio,
			),
		}, true
	}
	return anomalyMatch{}, false
}

func windowIDForTime(ts time.Time, windowNs int64) int64 {
	unixNs := ts.UTC().UnixNano()
	id := unixNs / windowNs
	if unixNs < 0 && unixNs%windowNs != 0 {
		id--
	}
	return id
}

func envelopeCategoryCounts(decoded *model.DecodedEnvelope) map[string]int {
	counts := make(map[string]int, 8)
	if len(decoded.Metrics) > 0 {
		counts[config.CategoryTraceMetric] = len(decoded.Metrics)
	}
	if len(decoded.Logs) > 0 {
		counts[config.CategoryLog] = len(decoded.Logs)
	}
	if len(decoded.Events) > 0 {
		counts[config.CategoryEvent] = len(decoded.Events)
	}
	if len(decoded.Attachments) > 0 {
		counts[config.CategoryAttachment] = len(decoded.Attachments)
	}
	if len(decoded.Feedback) > 0 {
		counts[config.CategoryFeedback] = len(decoded.Feedback)
	}
	if len(decoded.Transactions) > 0 {
		counts[config.CategoryTransaction] = len(decoded.Transactions)
	}
	if len(decoded.Sessions) > 0 {
		counts[config.CategorySession] = len(decoded.Sessions)
	}
	if len(decoded.ClientReports) > 0 {
		counts[config.CategoryClientReport] = len(decoded.ClientReports)
	}
	return counts
}

func totalEnvelopeRecords(counts map[string]int) int {
	total := 0
	for _, count := range counts {
		total += count
	}
	return total
}

// admitWithAnomalyQuarantine evaluates a decoded envelope against the project's
// configured anomaly rules. For normal or observe-mode envelopes it invokes
// downstreamAdmit atomically under the per-project detector mutex so concurrent
// rate spikes cannot bypass thresholds and rejected batches never alter the
// baseline. For isolated suspect envelopes it skips downstreamAdmit entirely
// and stores a scrubbed summary in meta.db (202) or drops fail-closed (429).
func (s *Server) admitWithAnomalyQuarantine(
	ctx context.Context,
	w http.ResponseWriter,
	project config.ProjectConfig,
	decoded *model.DecodedEnvelope,
	envelopeBytes int64,
	downstreamAdmit func() bool,
) {
	if s == nil || s.anomalyQuarantine == nil {
		if downstreamAdmit != nil {
			downstreamAdmit()
		}
		return
	}
	eval := s.anomalyQuarantine.admit(project.ID, decoded, time.Time{}, downstreamAdmit)
	if !eval.configured || !eval.matched || eval.mode != config.AnomalyQuarantineModeIsolate {
		return
	}
	now := eval.detectedAt
	if now.IsZero() {
		now = s.anomalyQuarantineNow()
	}

	// Isolate mode: never write quarantine rows into meta.db while global disk
	// shedding is active; fail closed by dropping the suspect batch without
	// leaking into normal rollups or alerts.
	if s.diskBudgetExceeded() {
		s.dropQuarantinedEnvelope(w, project.ID, envelopeBytes, errors.New("global disk budget exhausted"))
		return
	}

	// Isolate mode: atomically exclude the suspect envelope from normal
	// storage/rollups/queries/alerts and attempt bounded scrubbed quarantine.
	payloadJSON, recordCount, err := buildScrubbedQuarantinePayload(decoded)
	if err != nil {
		s.dropQuarantinedEnvelope(w, project.ID, envelopeBytes, err)
		return
	}

	sample := model.QuarantineSample{
		ProjectID:     project.ID,
		DetectedAt:    now,
		ExpiresAt:     now.Add(eval.ttl),
		RuleKind:      eval.match.ruleKind,
		RuleTarget:    eval.match.ruleTarget,
		Reason:        eval.match.reason,
		RecordCount:   recordCount,
		EnvelopeBytes: envelopeBytes,
		SizeBytes:     int64(len(payloadJSON)),
		Payload:       payloadJSON,
	}

	storeFn := s.storeQuarantineSampleFunc
	if storeFn == nil {
		storeFn = s.store.StoreQuarantineSample
	}
	if _, storeErr := storeFn(ctx, sample, eval.maxQuarantineBytes, now); storeErr != nil {
		s.dropQuarantinedEnvelope(w, project.ID, envelopeBytes, storeErr)
		return
	}

	s.anomalyQuarantine.recordOutcome(project.ID, anomalyOutcomeQuarantined)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte("{\"status\":\"quarantined\"}\n"))
}

func (s *Server) dropQuarantinedEnvelope(
	w http.ResponseWriter,
	projectID string,
	envelopeBytes int64,
	cause error,
) {
	if cause != nil && !errors.Is(cause, storage.ErrQuarantineBudgetExhausted) {
		s.logger.Warn("dropping suspect batch because quarantine storage is unavailable", "project_id", projectID, "error", cause)
	}
	s.droppedOnBackpressure.Add(1)
	s.recordIngestRejection(projectID, rejectReasonQuarantineBudgetExhausted, envelopeBytes)
	s.anomalyQuarantine.recordOutcome(projectID, anomalyOutcomeDropped)
	w.Header().Set("Retry-After", strconv.Itoa(quarantineBackpressureRetrySeconds))
	w.Header().Set("X-Sentry-Rate-Limits", strconv.Itoa(quarantineBackpressureRetrySeconds)+"::project")
	writeJSONError(w, http.StatusTooManyRequests, "quarantine budget exhausted")
}

type quarantineAttachmentSummary struct {
	EventID        string    `json:"event_id,omitempty"`
	Timestamp      time.Time `json:"timestamp,omitzero"`
	Filename       string    `json:"filename"`
	ContentType    string    `json:"content_type,omitempty"`
	AttachmentType string    `json:"attachment_type,omitempty"`
	SizeBytes      int64     `json:"size_bytes"`
	SHA256         string    `json:"sha256"`
}

type quarantineEventSummary struct {
	EventID        string            `json:"event_id"`
	Timestamp      time.Time         `json:"timestamp"`
	Level          string            `json:"level"`
	Service        string            `json:"service,omitempty"`
	ServerID       string            `json:"server_id,omitempty"`
	Environment    string            `json:"environment,omitempty"`
	Release        string            `json:"release,omitempty"`
	Title          string            `json:"title"`
	Culprit        string            `json:"culprit,omitempty"`
	ExceptionType  string            `json:"exception_type,omitempty"`
	ExceptionValue string            `json:"exception_value,omitempty"`
	TraceID        string            `json:"trace_id,omitempty"`
	Tags           map[string]string `json:"tags,omitempty"`
	Payload        json.RawMessage   `json:"payload,omitempty"`
}

type quarantineFeedbackSummary struct {
	ID                string    `json:"id"`
	AssociatedEventID string    `json:"associated_event_id,omitempty"`
	Timestamp         time.Time `json:"timestamp"`
	Name              string    `json:"name,omitempty"`
	Message           string    `json:"message"`
	Release           string    `json:"release,omitempty"`
	Environment       string    `json:"environment,omitempty"`
}

type quarantineTransactionSummary struct {
	EventID     string            `json:"event_id"`
	TraceID     string            `json:"trace_id"`
	SpanID      string            `json:"span_id"`
	Timestamp   time.Time         `json:"timestamp"`
	Name        string            `json:"name"`
	Op          string            `json:"op,omitempty"`
	Status      string            `json:"status,omitempty"`
	DurationMs  float64           `json:"duration_ms"`
	Service     string            `json:"service,omitempty"`
	ServerID    string            `json:"server_id,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Release     string            `json:"release,omitempty"`
	SpanCount   int               `json:"span_count"`
	Tags        map[string]string `json:"tags,omitempty"`
}

type quarantineSessionSummary struct {
	Timestamp   time.Time `json:"timestamp"`
	Release     string    `json:"release,omitempty"`
	Environment string    `json:"environment,omitempty"`
	Status      string    `json:"status"`
}

type quarantinePayloadSummary struct {
	EventID       string                         `json:"event_id,omitempty"`
	SentAt        time.Time                      `json:"sent_at,omitzero"`
	RecordCounts  map[string]int                 `json:"record_counts,omitempty"`
	Metrics       []model.MetricSample           `json:"metrics,omitempty"`
	Logs          []model.LogRecord              `json:"logs,omitempty"`
	Events        []quarantineEventSummary       `json:"events,omitempty"`
	Attachments   []quarantineAttachmentSummary  `json:"attachments,omitempty"`
	Feedback      []quarantineFeedbackSummary    `json:"feedback,omitempty"`
	Transactions  []quarantineTransactionSummary `json:"transactions,omitempty"`
	Sessions      []quarantineSessionSummary     `json:"sessions,omitempty"`
	ClientReports []model.ClientReportDiscard    `json:"client_reports,omitempty"`
}

func buildScrubbedQuarantinePayload(decoded *model.DecodedEnvelope) (json.RawMessage, int, error) {
	counts := envelopeCategoryCounts(decoded)
	totalRecords := totalEnvelopeRecords(counts)

	summary := quarantinePayloadSummary{
		EventID:      decoded.EventID,
		SentAt:       decoded.SentAt.UTC(),
		RecordCounts: counts,
	}

	if len(decoded.Metrics) > 0 {
		summary.Metrics = make([]model.MetricSample, len(decoded.Metrics))
		for index, item := range decoded.Metrics {
			copied := item
			copied.Attributes = scrubQuarantineAttributes(item.Attributes)
			summary.Metrics[index] = copied
		}
	}

	if len(decoded.Logs) > 0 {
		summary.Logs = make([]model.LogRecord, len(decoded.Logs))
		for index, item := range decoded.Logs {
			copied := item
			copied.Body = scrubQuarantineJSONString(item.Body)
			copied.Attributes = scrubQuarantineAttributes(item.Attributes)
			summary.Logs[index] = copied
		}
	}

	if len(decoded.Events) > 0 {
		summary.Events = make([]quarantineEventSummary, len(decoded.Events))
		for index, item := range decoded.Events {
			var scrubbedPayload json.RawMessage
			if len(item.RawPayload) > 0 {
				if cleaned, err := scrubQuarantineRawJSON(item.RawPayload); err == nil {
					scrubbedPayload = cleaned
				}
			}
			summary.Events[index] = quarantineEventSummary{
				EventID:        item.EventID,
				Timestamp:      item.Timestamp.UTC(),
				Level:          item.Level,
				Service:        item.Service,
				ServerID:       item.ServerID,
				Environment:    item.Environment,
				Release:        item.Release,
				Title:          item.Title,
				Culprit:        item.Culprit,
				ExceptionType:  item.ExceptionType,
				ExceptionValue: item.ExceptionValue,
				TraceID:        item.TraceID,
				Tags:           scrubQuarantineStringMap(item.Tags),
				Payload:        scrubbedPayload,
			}
		}
	}

	if len(decoded.Attachments) > 0 {
		summary.Attachments = make([]quarantineAttachmentSummary, len(decoded.Attachments))
		for index, item := range decoded.Attachments {
			digest := sha256.Sum256(item.Data)
			summary.Attachments[index] = quarantineAttachmentSummary{
				EventID:        item.EventID,
				Timestamp:      item.Timestamp.UTC(),
				Filename:       item.Filename,
				ContentType:    item.ContentType,
				AttachmentType: item.AttachmentType,
				SizeBytes:      int64(len(item.Data)),
				SHA256:         hex.EncodeToString(digest[:]),
			}
		}
	}

	if len(decoded.Feedback) > 0 {
		summary.Feedback = make([]quarantineFeedbackSummary, len(decoded.Feedback))
		for index, item := range decoded.Feedback {
			summary.Feedback[index] = quarantineFeedbackSummary{
				ID:                item.ID,
				AssociatedEventID: item.AssociatedEventID,
				Timestamp:         item.Timestamp.UTC(),
				Name:              item.Name,
				Message:           item.Message,
				Release:           item.Release,
				Environment:       item.Environment,
			}
		}
	}

	if len(decoded.Transactions) > 0 {
		summary.Transactions = make([]quarantineTransactionSummary, len(decoded.Transactions))
		for index, item := range decoded.Transactions {
			summary.Transactions[index] = quarantineTransactionSummary{
				EventID:     item.EventID,
				TraceID:     item.TraceID,
				SpanID:      item.SpanID,
				Timestamp:   item.Timestamp.UTC(),
				Name:        item.Name,
				Op:          item.Op,
				Status:      item.Status,
				DurationMs:  item.DurationMs,
				Service:     item.Service,
				ServerID:    item.ServerID,
				Environment: item.Environment,
				Release:     item.Release,
				SpanCount:   item.SpanCount,
				Tags:        scrubQuarantineStringMap(item.Tags),
			}
		}
	}

	if len(decoded.Sessions) > 0 {
		summary.Sessions = make([]quarantineSessionSummary, len(decoded.Sessions))
		for index, item := range decoded.Sessions {
			summary.Sessions[index] = quarantineSessionSummary{
				Timestamp:   item.Timestamp.UTC(),
				Release:     item.Release,
				Environment: item.Environment,
				Status:      item.Status,
			}
		}
	}

	if len(decoded.ClientReports) > 0 {
		summary.ClientReports = slices.Clone(decoded.ClientReports)
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal quarantine summary: %w", err)
	}
	scrubbed, err := scrubQuarantineRawJSON(encoded)
	if err != nil {
		return nil, 0, fmt.Errorf("scrub quarantine summary: %w", err)
	}
	return scrubbed, totalRecords, nil
}

func scrubQuarantineStringMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	cleaned := make(map[string]string, len(input))
	for key, val := range input {
		if isSensitiveQuarantineKey(key) {
			continue
		}
		cleaned[key] = val
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func scrubQuarantineAttributes(input map[string]any) map[string]any {
	if len(input) == 0 {
		return nil
	}
	cleaned := make(map[string]any, len(input))
	for key, val := range input {
		if isSensitiveQuarantineKey(key) {
			continue
		}
		cleaned[key] = scrubQuarantineValue(val)
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func scrubQuarantineRawJSON(raw []byte) (json.RawMessage, error) {
	ipScrubbed, err := protocol.ScrubJSON(raw)
	if err != nil {
		return nil, err
	}
	var parsed any
	if err := json.Unmarshal(ipScrubbed, &parsed); err != nil {
		return nil, err
	}
	cleaned := scrubQuarantineValue(parsed)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

func scrubQuarantineValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(typed))
		for key, nested := range typed {
			if isSensitiveQuarantineKey(key) {
				continue
			}
			trimmedKey := strings.TrimSpace(key)
			if strings.EqualFold(trimmedKey, "headers") || strings.EqualFold(trimmedKey, "tags") {
				if pairs, ok := nested.([]any); ok {
					cleaned[key] = scrubQuarantineKeyValuePairs(pairs)
					continue
				}
			}
			cleaned[key] = scrubQuarantineValue(nested)
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(typed))
		for index, element := range typed {
			cleaned[index] = scrubQuarantineValue(element)
		}
		return cleaned
	case string:
		return scrubQuarantineJSONString(typed)
	default:
		return value
	}
}

func scrubQuarantineJSONString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw
	}
	if !json.Valid([]byte(trimmed)) {
		return raw
	}
	cleaned, err := scrubQuarantineRawJSON([]byte(trimmed))
	if err != nil {
		return raw
	}
	return string(cleaned)
}

func scrubQuarantineKeyValuePairs(pairs []any) []any {
	cleaned := make([]any, 0, len(pairs))
	for _, entry := range pairs {
		pair, ok := entry.([]any)
		if ok && len(pair) >= 1 {
			if pairKey, isStr := pair[0].(string); isStr && isSensitiveQuarantineKey(pairKey) {
				continue
			}
		}
		cleaned = append(cleaned, scrubQuarantineValue(entry))
	}
	return cleaned
}
