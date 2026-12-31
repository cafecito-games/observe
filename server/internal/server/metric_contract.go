// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type metricContractViolation struct {
	statusCode int
	reason     string
	message    string
	retryAfter int
}

type compiledMetricRule struct {
	name              string
	kind              model.MetricType
	min               *float64
	max               *float64
	maxPastAge        time.Duration
	maxFutureSkew     time.Duration
	maxTags           int
	maxTagValueLength int
	allowUnknownTags  bool
	allowedTags       map[string]map[string]struct{}
	maxSeries         int
}

type metricSeriesWindow struct {
	initialized bool
	windowID    int64
	active      map[storage.MetricSeriesKey]struct{}
}

type projectMetricContract struct {
	strict          bool
	seriesWindow    time.Duration
	seriesWindowSec int64
	rules           map[string]*compiledMetricRule

	mu      sync.Mutex
	windows map[string]*metricSeriesWindow
}

// metricContractEnforcer validates decoded metrics against per-project
// MetricContractConfig rules and enforces windowed per-metric series budgets
// before envelopes are enqueued for storage persistence.
type metricContractEnforcer struct {
	clock    func() time.Time
	projects map[string]*projectMetricContract
}

func newMetricContractEnforcer(
	projects []config.ProjectConfig,
	storageMaxSeriesPerProject int,
	clock func() time.Time,
) (*metricContractEnforcer, error) {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}

	compiled := make(map[string]*projectMetricContract)
	for index, project := range projects {
		if project.MetricContract == nil {
			continue
		}
		label := fmt.Sprintf("projects[%d] (%s)", index, project.ID)
		if err := config.ValidateMetricContract(label, project.MetricContract, storageMaxSeriesPerProject); err != nil {
			return nil, err
		}

		contract := project.MetricContract
		seriesWindow := contract.EffectiveSeriesWindow()
		seriesWindowSec := max(int64(seriesWindow/time.Second), 1)

		rules := make(map[string]*compiledMetricRule, len(contract.Metrics))
		windows := make(map[string]*metricSeriesWindow)

		for _, ruleCfg := range contract.Metrics {
			var minVal *float64
			if ruleCfg.Min != nil {
				copied := *ruleCfg.Min
				minVal = &copied
			}
			var maxVal *float64
			if ruleCfg.Max != nil {
				copied := *ruleCfg.Max
				maxVal = &copied
			}

			maxPastAge := ruleCfg.MaxPastAge
			if maxPastAge == 0 {
				maxPastAge = contract.MaxPastAge
			}
			maxFutureSkew := ruleCfg.MaxFutureSkew
			if maxFutureSkew == 0 {
				maxFutureSkew = contract.MaxFutureSkew
			}

			var allowedTags map[string]map[string]struct{}
			if len(ruleCfg.AllowedTags) > 0 {
				allowedTags = make(map[string]map[string]struct{}, len(ruleCfg.AllowedTags))
				for key, vals := range ruleCfg.AllowedTags {
					if len(vals) == 0 {
						allowedTags[key] = nil
						continue
					}
					valueSet := make(map[string]struct{}, len(vals))
					for _, val := range vals {
						valueSet[val] = struct{}{}
					}
					allowedTags[key] = valueSet
				}
			}

			rule := &compiledMetricRule{
				name:              ruleCfg.Name,
				kind:              model.MetricType(ruleCfg.Kind),
				min:               minVal,
				max:               maxVal,
				maxPastAge:        maxPastAge,
				maxFutureSkew:     maxFutureSkew,
				maxTags:           ruleCfg.MaxTags,
				maxTagValueLength: ruleCfg.MaxTagValueLength,
				allowUnknownTags:  ruleCfg.AllowUnknownTags,
				allowedTags:       allowedTags,
				maxSeries:         ruleCfg.MaxSeries,
			}
			rules[rule.name] = rule

			if rule.maxSeries > 0 {
				windows[rule.name] = &metricSeriesWindow{}
			}
		}

		compiled[project.ID] = &projectMetricContract{
			strict:          contract.IsStrict(),
			seriesWindow:    seriesWindow,
			seriesWindowSec: seriesWindowSec,
			rules:           rules,
			windows:         windows,
		}
	}

	return &metricContractEnforcer{
		clock:    clock,
		projects: compiled,
	}, nil
}

func (e *metricContractEnforcer) now() time.Time {
	if e == nil || e.clock == nil {
		return time.Now().UTC()
	}
	return e.clock().UTC()
}

const maxReportedMetricNameRunes = 128

// validateReservedMetricNamespace rejects any decoded trace_metric batch that
// contains a sample under the server-owned span. metric prefix, independently
// of whether the project configures a metric_contract.
func validateReservedMetricNamespace(samples []model.MetricSample) *metricContractViolation {
	for _, sample := range samples {
		if config.IsReservedSpanMetricName(sample.Name) {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message: fmt.Sprintf(
					"metric %q uses reserved server-derived metric prefix %q",
					truncateMetricNameForError(strings.TrimSpace(sample.Name)),
					config.SpanMetricReservedPrefix,
				),
			}
		}
	}
	return nil
}

func truncateMetricNameForError(name string) string {
	if utf8.RuneCountInString(name) <= maxReportedMetricNameRunes {
		return name
	}
	count := 0
	for index := range name {
		if count == maxReportedMetricNameRunes {
			return name[:index] + "..."
		}
		count++
	}
	return name
}

// validateSchema runs Phase 1 (stateless validation with zero side effects)
// over every metric sample in a decoded batch.
func (e *metricContractEnforcer) validateSchema(
	projectID string,
	samples []model.MetricSample,
	now time.Time,
) *metricContractViolation {
	if e == nil || len(samples) == 0 {
		return nil
	}
	pc, ok := e.projects[projectID]
	if !ok {
		return nil
	}
	if now.IsZero() {
		now = e.now()
	} else {
		now = now.UTC()
	}

	for _, sample := range samples {
		rule, declared := pc.rules[sample.Name]
		if !declared {
			if pc.strict {
				return &metricContractViolation{
					statusCode: http.StatusBadRequest,
					reason:     rejectReasonMetricContractViolation,
					message:    "metric is not allowed by project metric contract",
				}
			}
			continue
		}

		if violation := validateSampleAgainstRule(sample, rule, now); violation != nil {
			return violation
		}
	}
	return nil
}

func validateSampleAgainstRule(
	sample model.MetricSample,
	rule *compiledMetricRule,
	now time.Time,
) *metricContractViolation {
	if sample.Type != rule.kind {
		return &metricContractViolation{
			statusCode: http.StatusBadRequest,
			reason:     rejectReasonMetricContractViolation,
			message:    fmt.Sprintf("metric %q kind %q does not match contract kind %q", rule.name, sample.Type, rule.kind),
		}
	}

	if math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
		return &metricContractViolation{
			statusCode: http.StatusBadRequest,
			reason:     rejectReasonMetricContractViolation,
			message:    fmt.Sprintf("metric %q value must be finite", rule.name),
		}
	}
	if rule.min != nil && sample.Value < *rule.min {
		return &metricContractViolation{
			statusCode: http.StatusBadRequest,
			reason:     rejectReasonMetricContractViolation,
			message:    fmt.Sprintf("metric %q value is below minimum bound", rule.name),
		}
	}
	if rule.max != nil && sample.Value > *rule.max {
		return &metricContractViolation{
			statusCode: http.StatusBadRequest,
			reason:     rejectReasonMetricContractViolation,
			message:    fmt.Sprintf("metric %q value exceeds maximum bound", rule.name),
		}
	}

	if rule.maxPastAge > 0 || rule.maxFutureSkew > 0 {
		if sample.Timestamp.IsZero() {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q timestamp is required", rule.name),
			}
		}
		ts := sample.Timestamp.UTC()
		if rule.maxPastAge > 0 && ts.Before(now.Add(-rule.maxPastAge)) {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q timestamp exceeds maximum past age", rule.name),
			}
		}
		if rule.maxFutureSkew > 0 && ts.After(now.Add(rule.maxFutureSkew)) {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q timestamp exceeds maximum future skew", rule.name),
			}
		}
	}

	if rule.maxTags > 0 && len(sample.Attributes) > rule.maxTags {
		return &metricContractViolation{
			statusCode: http.StatusBadRequest,
			reason:     rejectReasonMetricContractViolation,
			message:    fmt.Sprintf("metric %q exceeds maximum tag count (%d)", rule.name, rule.maxTags),
		}
	}

	for key, rawVal := range sample.Attributes {
		if strings.TrimSpace(key) == "" {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q contains an empty tag key", rule.name),
			}
		}
		allowedValues, keyDeclared := rule.allowedTags[key]
		if !keyDeclared && !rule.allowUnknownTags {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q contains disallowed tag key", rule.name),
			}
		}

		strVal := storage.StringifyMetricAttrValue(rawVal)
		if rule.maxTagValueLength > 0 && len(strVal) > rule.maxTagValueLength {
			return &metricContractViolation{
				statusCode: http.StatusBadRequest,
				reason:     rejectReasonMetricContractViolation,
				message:    fmt.Sprintf("metric %q tag value exceeds maximum length (%d bytes)", rule.name, rule.maxTagValueLength),
			}
		}
		if keyDeclared && len(allowedValues) > 0 {
			if _, permitted := allowedValues[strVal]; !permitted {
				return &metricContractViolation{
					statusCode: http.StatusBadRequest,
					reason:     rejectReasonMetricContractViolation,
					message:    fmt.Sprintf("metric %q contains disallowed tag value", rule.name),
				}
			}
		}
	}

	return nil
}

// admitSeries runs Phase 2 (atomic per-metric windowed series quota check and
// reservation). When commit is non-nil, commit is invoked only after every
// metric in the batch passes quota checks, and new series keys are recorded in
// the active window only if commit returns true.
func (e *metricContractEnforcer) admitSeries(
	projectID string,
	samples []model.MetricSample,
	commit func() bool,
) *metricContractViolation {
	runCommit := func() {
		if commit != nil {
			commit()
		}
	}

	if e == nil || len(samples) == 0 {
		runCommit()
		return nil
	}
	pc, ok := e.projects[projectID]
	if !ok || len(pc.windows) == 0 {
		runCommit()
		return nil
	}

	// Build deduplicated candidate series keys outside the per-project mutex so
	// canonicalization and SHA-256 hashing run concurrently across requests.
	candidates := make(map[string]map[storage.MetricSeriesKey]struct{})
	for _, sample := range samples {
		rule, exists := pc.rules[sample.Name]
		if !exists || rule.maxSeries <= 0 {
			continue
		}
		if sample.ProjectID == "" {
			sample.ProjectID = projectID
		}
		key := storage.CanonicalMetricSeriesKey(sample)
		byMetric, exists := candidates[rule.name]
		if !exists {
			byMetric = make(map[storage.MetricSeriesKey]struct{})
			candidates[rule.name] = byMetric
		}
		byMetric[key] = struct{}{}
	}
	if len(candidates) == 0 {
		runCommit()
		return nil
	}

	metricNames := make([]string, 0, len(candidates))
	for name := range candidates {
		metricNames = append(metricNames, name)
	}
	slices.Sort(metricNames)

	pc.mu.Lock()
	defer pc.mu.Unlock()

	// Sample the clock under the mutex so concurrent requests straddling a
	// window boundary evaluate against the current window and report an accurate
	// Retry-After for the applicable active window.
	nowSec := e.now().Unix()
	windowID := pc.windowIDForUnix(nowSec)
	pending := make(map[string][]storage.MetricSeriesKey, len(metricNames))

	for _, name := range metricNames {
		rule := pc.rules[name]
		tracker := pc.windows[name]
		if !tracker.initialized || windowID > tracker.windowID {
			tracker.windowID = windowID
			tracker.initialized = true
			tracker.active = make(map[storage.MetricSeriesKey]struct{})
		}

		var newKeys []storage.MetricSeriesKey
		for key := range candidates[name] {
			if _, active := tracker.active[key]; !active {
				newKeys = append(newKeys, key)
			}
		}
		if len(newKeys) == 0 {
			continue
		}
		if len(tracker.active)+len(newKeys) > rule.maxSeries {
			retryAfter := pc.retryAfterForWindow(tracker.windowID, nowSec)
			return &metricContractViolation{
				statusCode: http.StatusTooManyRequests,
				reason:     rejectReasonMetricSeriesQuota,
				message:    fmt.Sprintf("metric %q series quota exceeded (%d per %s)", rule.name, rule.maxSeries, pc.seriesWindow),
				retryAfter: retryAfter,
			}
		}
		pending[name] = newKeys
	}

	if commit != nil && !commit() {
		return nil
	}

	for name, newKeys := range pending {
		tracker := pc.windows[name]
		for _, key := range newKeys {
			tracker.active[key] = struct{}{}
		}
	}
	return nil
}

func (pc *projectMetricContract) windowIDForUnix(nowSec int64) int64 {
	windowSec := pc.seriesWindowSec
	windowID := nowSec / windowSec
	if nowSec < 0 && nowSec%windowSec != 0 {
		windowID--
	}
	return windowID
}

func (pc *projectMetricContract) retryAfterForWindow(activeWindowID, nowSec int64) int {
	nextRolloverSec := (activeWindowID + 1) * pc.seriesWindowSec
	return max(int(nextRolloverSec-nowSec), 1)
}

func (s *Server) writeMetricContractRejection(
	w http.ResponseWriter,
	projectID string,
	rejectedBytes int64,
	violation *metricContractViolation,
) {
	if violation == nil {
		return
	}
	if violation.statusCode == http.StatusTooManyRequests {
		s.droppedOnBackpressure.Add(1)
		retry := max(violation.retryAfter, 1)
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		w.Header().Set("X-Sentry-Rate-Limits", fmt.Sprintf("%d:metric_bucket:project", retry))
	}
	s.recordIngestRejection(projectID, violation.reason, rejectedBytes)
	writeJSONError(w, violation.statusCode, violation.message)
}
