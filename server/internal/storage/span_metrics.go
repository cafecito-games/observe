// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// defaultSpanMetricDedupeCapacity bounds the writer-goroutine-local recent
	// transaction event_id set used to suppress double-counting on SDK retries.
	defaultSpanMetricDedupeCapacity = 20000

	// SpanMetricsDerivedMetricName is the self-telemetry counter for derived
	// span metric samples folded into 10-second accumulators.
	SpanMetricsDerivedMetricName = "observe.storage.span_metrics_derived"

	// SpanMetricsDroppedMetricName is the self-telemetry counter for derived
	// span metric samples skipped or normalized by reason.
	SpanMetricsDroppedMetricName = "observe.storage.span_metrics_dropped"

	// SpanMetricsRoutesMetricName is the self-telemetry gauge for distinct
	// span.route values currently tracked per project by the writer route budget.
	SpanMetricsRoutesMetricName = "observe.storage.span_metrics_routes"

	// SpanMetricDropReasonNoDuration records a transaction with DurationMs == 0
	// whose span.duration observation was skipped while span.calls still folded.
	SpanMetricDropReasonNoDuration = "no_duration"

	// SpanMetricDropReasonInvalidDuration records a transaction with a negative,
	// NaN, or infinite DurationMs whose span.duration observation was skipped.
	SpanMetricDropReasonInvalidDuration = "invalid_duration"

	// SpanMetricDropReasonInvalidOp records a transaction whose op exceeded
	// config.SpanOpMaxLength bytes or contained control characters and was
	// replaced with config.SpanOpInvalid.
	SpanMetricDropReasonInvalidOp = "invalid_op"

	// SpanMetricDropReasonSeriesBudget records a derived sample skipped because
	// resolveOrCreateSeries rejected it due to series budget or lookup failure.
	SpanMetricDropReasonSeriesBudget = "series_budget"

	// SpanMetricDropReasonDuplicate records a transaction skipped from
	// derivation because its event_id was already seen in the replay window.
	SpanMetricDropReasonDuplicate = "duplicate"

	// SpanMetricDropReasonRouteBudget records a transaction whose extracted
	// span.route was collapsed into config.SpanRouteOverflowValue because the
	// per-(project, span.op) route budget was already full.
	SpanMetricDropReasonRouteBudget = "route_budget"
)

// SpanDerivedMetricNames is the closed vocabulary of metric attribute values
// emitted by observe.storage.span_metrics_derived.
var SpanDerivedMetricNames = []string{
	config.SpanCallsMetricName,
	config.SpanDurationMetricName,
}

// SpanMetricDropReasons is the closed vocabulary of reason attribute values
// emitted by observe.storage.span_metrics_dropped.
var SpanMetricDropReasons = []string{
	SpanMetricDropReasonNoDuration,
	SpanMetricDropReasonInvalidDuration,
	SpanMetricDropReasonInvalidOp,
	SpanMetricDropReasonSeriesBudget,
	SpanMetricDropReasonDuplicate,
	SpanMetricDropReasonRouteBudget,
}

// spanMetricDerivation holds the pure result of deriving span metrics from a
// single decoded root transaction record.
type spanMetricDerivation struct {
	samples     []model.MetricSample
	dropReasons []string
}

// normalizeSpanOp normalizes a raw transaction op into a bounded label value.
// Empty or whitespace-only values map to config.SpanOpUnknown. Values exceeding
// config.SpanOpMaxLength bytes or containing control characters map to
// config.SpanOpInvalid with invalid=true.
func normalizeSpanOp(raw string) (string, bool) {
	if raw == "" {
		return config.SpanOpUnknown, false
	}
	if len(raw) > config.SpanOpMaxLength || strings.ContainsFunc(raw, unicode.IsControl) {
		return config.SpanOpInvalid, true
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return config.SpanOpUnknown, false
	}
	return strings.Clone(trimmed), false
}

// spanRouteBucketKey scopes distinct span.route tracking per (project, span.op).
type spanRouteBucketKey struct {
	projectID string
	op        string
}

// spanRouteTracker enforces per-(project, span.op) span_metrics.max_routes
// budgets and collapses overflow routes into config.SpanRouteOverflowValue.
//
// Mutation happens exclusively on Store.writerLoop (single-threaded, lock-free
// on already-known and overflow routes). projectEntries counts admitted
// (projectID, op, route) entries to enforce the per-project memory ceiling
// across all operations, while projectRoutes tracks the deduplicated set of
// distinct route strings per project published via snapshotCounts for
// self-telemetry. A leaf RWMutex protects only snapshotCounts so scrapers can
// read per-project distinct route counts concurrently without synchronizing
// with the writer hot path.
//
// All newly retained map keys (projectID, op, route) are cloned via
// strings.Clone so neither decoded nor direct Go callers can pin oversized
// backing buffers for the writer's lifetime.
//
// Tracker state is intentionally in-memory only and restarts from zero on
// server restart; previously minted metric_series rows remain matched by
// canonical series hash while new routes count against a fresh budget.
type spanRouteTracker struct {
	maxPerProject  int
	byBucket       map[spanRouteBucketKey]map[string]struct{}
	projectEntries map[string]int
	projectRoutes  map[string]map[string]struct{}

	mu             sync.RWMutex
	snapshotCounts map[string]int
}

func newSpanRouteTracker(maxPerProject int) *spanRouteTracker {
	return &spanRouteTracker{
		maxPerProject:  maxPerProject,
		byBucket:       make(map[spanRouteBucketKey]map[string]struct{}),
		projectEntries: make(map[string]int),
		projectRoutes:  make(map[string]map[string]struct{}),
		snapshotCounts: make(map[string]int),
	}
}

func sanitizeStoredSpanRoute(route string) string {
	if route == "" || len(route) > config.SpanRouteMaxLength || strings.ContainsFunc(route, unicode.IsControl) {
		return ""
	}
	if strings.TrimSpace(route) == "" {
		return ""
	}
	return route
}

// resolve returns the effective span.route attribute value (empty when omitted)
// and whether the route was collapsed to config.SpanRouteOverflowValue due to
// reaching maxRoutes or the per-project tracker ceiling.
func (t *spanRouteTracker) resolve(projectID, operation, rawRoute string, maxRoutes int) (resolvedRoute string, collapsed bool) {
	if maxRoutes <= 0 {
		return "", false
	}
	route := sanitizeStoredSpanRoute(rawRoute)
	if route == "" {
		return "", false
	}
	if route == config.SpanRouteOverflowValue {
		return config.SpanRouteOverflowValue, false
	}
	if t == nil {
		return strings.Clone(route), false
	}

	key := spanRouteBucketKey{projectID: projectID, op: operation}
	routes := t.byBucket[key]
	if _, exists := routes[route]; exists {
		return route, false
	}
	if len(routes) >= maxRoutes || (t.maxPerProject > 0 && t.projectEntries[projectID] >= t.maxPerProject) {
		return config.SpanRouteOverflowValue, true
	}

	clonedProjectID := strings.Clone(projectID)
	clonedOp := strings.Clone(operation)
	clonedRoute := strings.Clone(route)
	clonedKey := spanRouteBucketKey{projectID: clonedProjectID, op: clonedOp}

	if routes == nil {
		routes = make(map[string]struct{}, min(maxRoutes, 16))
		t.byBucket[clonedKey] = routes
	}
	routes[clonedRoute] = struct{}{}
	t.projectEntries[clonedProjectID]++

	distinctRoutes := t.projectRoutes[clonedProjectID]
	if distinctRoutes == nil {
		distinctRoutes = make(map[string]struct{}, min(maxRoutes, 16))
		t.projectRoutes[clonedProjectID] = distinctRoutes
	}
	if _, seenProjectRoute := distinctRoutes[clonedRoute]; !seenProjectRoute {
		distinctRoutes[clonedRoute] = struct{}{}
		t.mu.Lock()
		t.snapshotCounts[clonedProjectID] = len(distinctRoutes)
		t.mu.Unlock()
	}
	return clonedRoute, false
}

func (t *spanRouteTracker) snapshotProjectCounts() map[string]int {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	copied := maps.Clone(t.snapshotCounts)
	t.mu.RUnlock()
	return copied
}

// deriveSpanMetrics synthesizes span.calls and (when duration is finite and
// positive) span.duration MetricSamples from a decoded root TransactionRecord.
// When routeTracker is non-nil, it enforces spanConfig.EffectiveMaxRoutes()
// per (project, span.op) once per transaction so both samples carry identical
// span.route attributes.
func deriveSpanMetrics(
	record model.TransactionRecord,
	spanConfig config.SpanMetricsConfig,
	fallbackTime time.Time,
	routeTracker *spanRouteTracker,
) spanMetricDerivation {
	if !spanConfig.IsEnabled() {
		return spanMetricDerivation{}
	}

	timestamp := record.Timestamp
	if timestamp.IsZero() {
		timestamp = fallbackTime
	}

	var dropReasons []string
	operation, invalidOp := normalizeSpanOp(record.Op)
	if invalidOp {
		dropReasons = append(dropReasons, SpanMetricDropReasonInvalidOp)
	}

	resolvedRoute, routeCollapsed := routeTracker.resolve(
		record.ProjectID,
		operation,
		record.Route,
		spanConfig.EffectiveMaxRoutes(),
	)
	if routeCollapsed {
		dropReasons = append(dropReasons, SpanMetricDropReasonRouteBudget)
	}

	outcome := config.SpanOutcomeOK
	if isErrorTransactionStatus(record.Status) {
		outcome = config.SpanOutcomeError
	}

	serverID := ""
	if spanConfig.IncludeServerID {
		serverID = record.ServerID
	}

	callsAttrs := map[string]any{
		config.SpanOpAttributeKey:      operation,
		config.SpanOutcomeAttributeKey: outcome,
	}
	if resolvedRoute != "" {
		callsAttrs[config.SpanRouteAttributeKey] = resolvedRoute
	}

	samples := make([]model.MetricSample, 0, 2)
	samples = append(samples, model.MetricSample{
		Timestamp:   timestamp,
		ProjectID:   record.ProjectID,
		Name:        config.SpanCallsMetricName,
		Type:        model.MetricTypeCounter,
		Value:       1,
		Service:     record.Service,
		ServerID:    serverID,
		Environment: record.Environment,
		Release:     record.Release,
		Attributes:  callsAttrs,
	})

	switch {
	case math.IsNaN(record.DurationMs) || math.IsInf(record.DurationMs, 0) || record.DurationMs < 0:
		dropReasons = append(dropReasons, SpanMetricDropReasonInvalidDuration)
	case record.DurationMs == 0:
		dropReasons = append(dropReasons, SpanMetricDropReasonNoDuration)
	default:
		durationAttrs := map[string]any{
			config.SpanOpAttributeKey: operation,
		}
		if resolvedRoute != "" {
			durationAttrs[config.SpanRouteAttributeKey] = resolvedRoute
		}
		samples = append(samples, model.MetricSample{
			Timestamp:   timestamp,
			ProjectID:   record.ProjectID,
			Name:        config.SpanDurationMetricName,
			Type:        model.MetricTypeDistribution,
			Value:       record.DurationMs,
			Unit:        config.SpanDurationMetricUnit,
			Service:     record.Service,
			ServerID:    serverID,
			Environment: record.Environment,
			Release:     record.Release,
			Attributes:  durationAttrs,
		})
	}

	return spanMetricDerivation{
		samples:     samples,
		dropReasons: dropReasons,
	}
}

// recentEventIDSet is a bounded, oldest-first (FIFO) deduplication set owned
// exclusively by the single-threaded Store.writerLoop goroutine. Entries are
// stored as fixed-size SHA-256 digests of length-prefixed (projectID, eventID)
// pairs so untrusted, arbitrarily large event_id strings are never retained in
// writer memory and identical event_ids across different projects never collide.
type recentEventIDSet struct {
	capacity int
	ring     [][32]byte
	head     int
	present  map[[32]byte]struct{}
}

func newRecentEventIDSet(capacity int) *recentEventIDSet {
	if capacity <= 0 {
		return &recentEventIDSet{}
	}
	return &recentEventIDSet{
		capacity: capacity,
		ring:     make([][32]byte, 0, min(capacity, 256)),
		present:  make(map[[32]byte]struct{}, min(capacity, 256)),
	}
}

func hashTransactionEventKey(projectID, eventID string) [32]byte {
	hasher := sha256.New()
	var lengthPrefix [8]byte
	binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(projectID)))
	_, _ = hasher.Write(lengthPrefix[:])
	_, _ = hasher.Write([]byte(projectID))
	binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(eventID)))
	_, _ = hasher.Write(lengthPrefix[:])
	_, _ = hasher.Write([]byte(eventID))
	var digest [32]byte
	copy(digest[:], hasher.Sum(nil))
	return digest
}

// add records (projectID, eventID) and reports whether it was already present
// in the window. Empty event IDs are never deduplicated and always return false.
func (r *recentEventIDSet) add(projectID, eventID string) bool {
	if r == nil || r.capacity <= 0 || eventID == "" {
		return false
	}
	digest := hashTransactionEventKey(projectID, eventID)
	if _, exists := r.present[digest]; exists {
		return true
	}
	if len(r.ring) < r.capacity {
		r.ring = append(r.ring, digest)
		r.present[digest] = struct{}{}
		return false
	}
	evicted := r.ring[r.head]
	delete(r.present, evicted)
	r.ring[r.head] = digest
	r.head = (r.head + 1) % r.capacity
	r.present[digest] = struct{}{}
	return false
}

func (s *Store) spanMetricsConfigForProject(projectID string) config.SpanMetricsConfig {
	if s == nil {
		return config.SpanMetricsConfig{}
	}
	if project, ok := s.projectByID[projectID]; ok {
		return project.SpanMetrics
	}
	return config.SpanMetricsConfig{}
}

func (s *Store) effectiveSpanMetricDedupeCapacity() int {
	if s != nil && s.spanMetricDedupeCapacity > 0 {
		return s.spanMetricDedupeCapacity
	}
	return defaultSpanMetricDedupeCapacity
}
