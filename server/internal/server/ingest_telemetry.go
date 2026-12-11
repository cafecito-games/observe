// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

// Rejection reasons reported by ingest controls, admission budgets, and handlers.
// This file is the single source of truth used by both enforcement and
// self-telemetry reporting so label cardinality stays strictly bounded.
const (
	// Legacy rejection reasons preserved verbatim for backwards compatibility.
	rejectReasonGlobalBytes       = "global_inflight_bytes"
	rejectReasonProjectBytes      = "project_inflight_bytes"
	rejectReasonContentLength     = "content_length_too_large"
	rejectReasonBodyTooLarge      = "body_too_large"
	rejectReasonBodyTimeout       = "body_read_timeout"
	rejectReasonRateLimit         = "rate_limit"
	rejectReasonRateLimitOversize = "rate_limit_batch_oversize"
	rejectReasonQueueFull         = "queue_full"
	rejectReasonDiskBudget        = "disk_budget"
	rejectReasonDecodeFailed      = "decode_failed"
	rejectReasonUnauthorized      = "unauthorized"
	rejectReasonUnknownProject    = "unknown_project"

	// Wave 1 Epic #356 rejection reasons.
	rejectReasonIngressInstanceRequests             = "ingress_instance_requests"
	rejectReasonIngressInstanceBytes                = "ingress_instance_bytes"
	rejectReasonIngressProjectRequests              = "ingress_project_requests"
	rejectReasonIngressProjectBytes                 = "ingress_project_bytes"
	rejectReasonIngressSourceRequests               = "ingress_source_requests"
	rejectReasonIngressSourceBytes                  = "ingress_source_bytes"
	rejectReasonIngressSourceTableFull              = "ingress_source_table_full"
	rejectReasonCategoryDisallowed                  = "category_disallowed"
	rejectReasonProjectQueueBytes                   = "project_queue_bytes"
	rejectReasonProjectQueueEnvelopes               = "project_queue_envelopes"
	rejectReasonProjectStorageQuota                 = "project_storage_quota"
	rejectReasonProjectStorageAccountingUnavailable = "project_storage_accounting_unavailable"
	rejectReasonMetricContractViolation             = "metric_contract_violation"
	rejectReasonMetricSeriesQuota                   = "metric_series_quota"
	rejectReasonIngestPolicyForbidden               = "ingest_policy_forbidden"

	// Wave 2 Epic #356 pre-registered rejection reasons.
	rejectReasonSubjectQuota              = "subject_quota"
	rejectReasonSessionQuota              = "session_quota"
	rejectReasonProjectPaused             = "project_paused"
	rejectReasonSenderBlocked             = "sender_blocked"
	rejectReasonQuarantineBudgetExhausted = "quarantine_budget_exhausted"

	fallbackRejectionReason = "other"
	fallbackProjectID       = config.UnknownProjectLabel
)

var knownRejectionReasons = map[string]struct{}{
	rejectReasonGlobalBytes:                         {},
	rejectReasonProjectBytes:                        {},
	rejectReasonContentLength:                       {},
	rejectReasonBodyTooLarge:                        {},
	rejectReasonBodyTimeout:                         {},
	rejectReasonRateLimit:                           {},
	rejectReasonRateLimitOversize:                   {},
	rejectReasonQueueFull:                           {},
	rejectReasonDiskBudget:                          {},
	rejectReasonDecodeFailed:                        {},
	rejectReasonUnauthorized:                        {},
	rejectReasonUnknownProject:                      {},
	rejectReasonIngressInstanceRequests:             {},
	rejectReasonIngressInstanceBytes:                {},
	rejectReasonIngressProjectRequests:              {},
	rejectReasonIngressProjectBytes:                 {},
	rejectReasonIngressSourceRequests:               {},
	rejectReasonIngressSourceBytes:                  {},
	rejectReasonIngressSourceTableFull:              {},
	rejectReasonCategoryDisallowed:                  {},
	rejectReasonProjectQueueBytes:                   {},
	rejectReasonProjectQueueEnvelopes:               {},
	rejectReasonProjectStorageQuota:                 {},
	rejectReasonProjectStorageAccountingUnavailable: {},
	rejectReasonMetricContractViolation:             {},
	rejectReasonMetricSeriesQuota:                   {},
	rejectReasonIngestPolicyForbidden:               {},
	rejectReasonSubjectQuota:                        {},
	rejectReasonSessionQuota:                        {},
	rejectReasonProjectPaused:                       {},
	rejectReasonSenderBlocked:                       {},
	rejectReasonQuarantineBudgetExhausted:           {},
}

func normalizeRejectionReason(reason string) string {
	if _, ok := knownRejectionReasons[reason]; ok {
		return reason
	}
	return fallbackRejectionReason
}

type projectReasonKey struct {
	projectID string
	reason    string
}

// ingestTelemetry aggregates bounded ingest rejection counts and known rejected
// bytes across both global reason totals and configured (project_id, reason)
// pairs. Unknown projects fold into "unknown" and unregistered reasons fold
// into "other".
type ingestTelemetry struct {
	knownProjects map[string]string

	mu                sync.Mutex
	rejections        map[string]int64
	projectRejections map[projectReasonKey]int64
	rejectedBytes     map[projectReasonKey]int64
}

func newIngestTelemetry(projects []config.ProjectConfig) *ingestTelemetry {
	knownProjects := make(map[string]string, len(projects)*2)
	for _, project := range projects {
		if project.ID == "" {
			continue
		}
		knownProjects[project.ID] = project.ID
	}
	for _, project := range projects {
		if project.ID == "" || project.Slug == "" {
			continue
		}
		if _, exists := knownProjects[project.Slug]; !exists {
			knownProjects[project.Slug] = project.ID
		}
	}
	return &ingestTelemetry{
		knownProjects:     knownProjects,
		rejections:        make(map[string]int64),
		projectRejections: make(map[projectReasonKey]int64),
		rejectedBytes:     make(map[projectReasonKey]int64),
	}
}

func (t *ingestTelemetry) normalizeProjectID(projectID string) string {
	if t == nil || projectID == "" {
		return fallbackProjectID
	}
	if canonical, ok := t.knownProjects[projectID]; ok {
		return canonical
	}
	return fallbackProjectID
}

// recordRejection increments the global per-reason counter and the bounded
// per-(project_id, reason) counter exactly once. When rejectedBytes <= 0 (byte
// count unknown), the byte contribution is omitted while the rejection is still
// counted.
func (t *ingestTelemetry) recordRejection(projectID, reason string, rejectedBytes int64) {
	if t == nil {
		return
	}
	normalizedProject := t.normalizeProjectID(projectID)
	normalizedReason := normalizeRejectionReason(reason)
	key := projectReasonKey{
		projectID: normalizedProject,
		reason:    normalizedReason,
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.rejections[normalizedReason]++
	t.projectRejections[key]++
	if rejectedBytes > 0 {
		current := t.rejectedBytes[key]
		if rejectedBytes > math.MaxInt64-current {
			t.rejectedBytes[key] = math.MaxInt64
		} else {
			t.rejectedBytes[key] = current + rejectedBytes
		}
	}
}

// rejectionCounts returns a copy of the global per-reason rejection counters.
func (t *ingestTelemetry) rejectionCounts() map[string]int64 {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.rejections) == 0 {
		return nil
	}
	return maps.Clone(t.rejections)
}

// projectRejectionCounts returns a deterministically sorted slice of per-project
// and per-reason rejection counts, including known rejected bytes when > 0.
func (t *ingestTelemetry) projectRejectionCounts() []model.ProjectRejectionCount {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if len(t.projectRejections) == 0 {
		t.mu.Unlock()
		return nil
	}
	entries := make([]model.ProjectRejectionCount, 0, len(t.projectRejections))
	for key, count := range t.projectRejections {
		entries = append(entries, model.ProjectRejectionCount{
			ProjectID: key.projectID,
			Reason:    key.reason,
			Count:     count,
			Bytes:     t.rejectedBytes[key],
		})
	}
	t.mu.Unlock()

	slices.SortFunc(entries, func(left, right model.ProjectRejectionCount) int {
		if projectCmp := cmp.Compare(left.ProjectID, right.ProjectID); projectCmp != 0 {
			return projectCmp
		}
		return cmp.Compare(left.Reason, right.Reason)
	})
	return entries
}

// projectRejectionSamples snapshots observe.ingest.project_rejections samples.
func (t *ingestTelemetry) projectRejectionSamples() []selfmetrics.Sample {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if len(t.projectRejections) == 0 {
		t.mu.Unlock()
		return nil
	}
	samples := make([]selfmetrics.Sample, 0, len(t.projectRejections))
	for key, count := range t.projectRejections {
		samples = append(samples, selfmetrics.Sample{
			Attributes: map[string]string{
				"project_id": key.projectID,
				"reason":     key.reason,
			},
			Value: float64(count),
		})
	}
	t.mu.Unlock()
	return samples
}

// rejectedBytesSamples snapshots observe.ingest.rejected_bytes samples for
// (project_id, reason) pairs with known rejected bytes (> 0).
func (t *ingestTelemetry) rejectedBytesSamples() []selfmetrics.Sample {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if len(t.rejectedBytes) == 0 {
		t.mu.Unlock()
		return nil
	}
	samples := make([]selfmetrics.Sample, 0, len(t.rejectedBytes))
	for key, totalBytes := range t.rejectedBytes {
		if totalBytes <= 0 {
			continue
		}
		samples = append(samples, selfmetrics.Sample{
			Attributes: map[string]string{
				"project_id": key.projectID,
				"reason":     key.reason,
			},
			Value: float64(totalBytes),
		})
	}
	t.mu.Unlock()
	return samples
}

func utilizationRatio(used, limit int64) float64 {
	if limit <= 0 || used <= 0 {
		return 0
	}
	return float64(used) / float64(limit)
}

func knownContentLength(contentLength int64) int64 {
	if contentLength > 0 {
		return contentLength
	}
	return 0
}

// recordIngestRejection records a rejected ingest request exactly once across
// Store.EnvelopesRejected and the bounded per-reason and per-project telemetry
// counters. Non-positive rejectedBytes values represent an unknown byte count
// and omit the byte contribution while still counting the rejection.
func (s *Server) recordIngestRejection(projectID, reason string, rejectedBytes int64) {
	if s == nil {
		return
	}
	if s.store != nil {
		s.store.RecordRejectedEnvelope()
	}
	if s.ingestTelemetry != nil {
		s.ingestTelemetry.recordRejection(projectID, reason, rejectedBytes)
	}
}

func (s *Server) maxQueuedBytes() int64 {
	if s != nil && s.cfg != nil && s.cfg.Storage.MaxQueuedBytes > 0 {
		return s.cfg.Storage.MaxQueuedBytes
	}
	return config.DefaultMaxQueuedBytes
}

func (s *Server) queueCapacity() int {
	if s != nil && s.cfg != nil && s.cfg.Server.QueueSize > 0 {
		return s.cfg.Server.QueueSize
	}
	return config.DefaultQueueSize
}

func (s *Server) ingestQueueOccupancy() (depth int, capacity int) {
	if s == nil {
		return 0, 0
	}
	s.drainMu.Lock()
	queue := s.ingestQueue
	s.drainMu.Unlock()
	if queue != nil {
		return len(queue), cap(queue)
	}
	return 0, s.queueCapacity()
}

func (s *Server) ingestSaturationStats(inflightBytes, queuedBytes int64) *model.IngestSaturationStats {
	if s == nil || s.store == nil || s.store.IsArchiveMode() {
		return nil
	}
	queueDepth, queueCap := s.ingestQueueOccupancy()
	saturation := &model.IngestSaturationStats{
		InflightUtilization:    utilizationRatio(inflightBytes, s.budget.globalLimitBytes()),
		QueuedBytesUtilization: utilizationRatio(queuedBytes, s.maxQueuedBytes()),
		QueueDepthUtilization:  utilizationRatio(int64(queueDepth), int64(queueCap)),
	}
	if enabled, lastBytes, maxBytes, shedding := s.diskBudget.snapshot(); enabled {
		diskUtilization := utilizationRatio(lastBytes, maxBytes)
		saturation.DiskBudgetUtilization = &diskUtilization
		saturation.DiskBudgetShedding = &shedding
	}
	return saturation
}
