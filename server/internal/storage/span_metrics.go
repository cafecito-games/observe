// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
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
	return trimmed, false
}

// deriveSpanMetrics synthesizes span.calls and (when duration is finite and
// positive) span.duration MetricSamples from a decoded root TransactionRecord.
// It is pure and holds no store state.
func deriveSpanMetrics(
	record model.TransactionRecord,
	spanConfig config.SpanMetricsConfig,
	fallbackTime time.Time,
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

	outcome := config.SpanOutcomeOK
	if isErrorTransactionStatus(record.Status) {
		outcome = config.SpanOutcomeError
	}

	serverID := ""
	if spanConfig.IncludeServerID {
		serverID = record.ServerID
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
		Attributes: map[string]any{
			config.SpanOpAttributeKey:      operation,
			config.SpanOutcomeAttributeKey: outcome,
		},
	})

	switch {
	case math.IsNaN(record.DurationMs) || math.IsInf(record.DurationMs, 0) || record.DurationMs < 0:
		dropReasons = append(dropReasons, SpanMetricDropReasonInvalidDuration)
	case record.DurationMs == 0:
		dropReasons = append(dropReasons, SpanMetricDropReasonNoDuration)
	default:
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
			Attributes: map[string]any{
				config.SpanOpAttributeKey: operation,
			},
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
