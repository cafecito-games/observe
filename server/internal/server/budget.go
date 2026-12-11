// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"maps"
	"sync"
)

// Rejection reasons reported by the ingest byte budget and the ingest handler.
// They are exposed through ServerStats so an operator can tell a saturated
// server apart from a misconfigured one.
const (
	rejectReasonGlobalBytes           = "global_inflight_bytes"
	rejectReasonProjectBytes          = "project_inflight_bytes"
	rejectReasonContentLength         = "content_length_too_large"
	rejectReasonBodyTooLarge          = "body_too_large"
	rejectReasonBodyTimeout           = "body_read_timeout"
	rejectReasonRateLimit             = "rate_limit"
	rejectReasonRateLimitOversize     = "rate_limit_batch_oversize"
	rejectReasonQueueFull             = "queue_full"
	rejectReasonDiskBudget            = "disk_budget"
	rejectReasonDecodeFailed          = "decode_failed"
	rejectReasonCategoryDisallowed    = "category_disallowed"
	rejectReasonUnauthorized          = "unauthorized"
	rejectReasonIngestPolicyForbidden = "ingest_policy_forbidden"
	rejectReasonUnknownProject        = "unknown_project"
)

// ingestBudget admits envelope bytes rather than envelope counts. A
// count-bounded queue admits queue_size * max_envelope_bytes of resident payload
// in the worst case, so admission is denominated in bytes and held from the
// request body read until storage has taken the envelope.
//
// Reservations are denominated in envelope wire bytes: the larger of the raw
// request body and its decompressed form. Decoded Go records occupy a multiple
// of that, so the defaults are set well below available memory.
type ingestBudget struct {
	globalLimit  int64
	projectLimit int64

	mu          sync.Mutex
	globalUsed  int64
	projectUsed map[string]int64
	rejections  map[string]int64
}

func newIngestBudget(globalLimit, projectLimit int64) *ingestBudget {
	if projectLimit > globalLimit && globalLimit > 0 {
		projectLimit = globalLimit
	}
	return &ingestBudget{
		globalLimit:  globalLimit,
		projectLimit: projectLimit,
		projectUsed:  make(map[string]int64),
		rejections:   make(map[string]int64),
	}
}

// budgetReservation is a held claim on ingest bytes. Every code path that
// obtains one must release it exactly once: on decode failure, rate-limit
// rejection, queue backpressure, successful persistence, or shutdown drain.
type budgetReservation struct {
	budget    *ingestBudget
	projectID string

	mu       sync.Mutex
	bytes    int64
	released bool
}

// reserve claims bytes for projectID. It returns the reservation, or the
// rejection reason when either the global or the per-project budget is
// exhausted.
func (b *ingestBudget) reserve(projectID string, bytes int64) (*budgetReservation, string) {
	if b == nil {
		return nil, ""
	}
	if bytes < 0 {
		bytes = 0
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if reason := b.admitLocked(projectID, bytes); reason != "" {
		b.rejections[reason]++
		return nil, reason
	}
	b.globalUsed += bytes
	b.projectUsed[projectID] += bytes
	return &budgetReservation{budget: b, projectID: projectID, bytes: bytes}, ""
}

func (b *ingestBudget) admitLocked(projectID string, bytes int64) string {
	if b.globalLimit > 0 && b.globalUsed+bytes > b.globalLimit {
		return rejectReasonGlobalBytes
	}
	if b.projectLimit > 0 && b.projectUsed[projectID]+bytes > b.projectLimit {
		return rejectReasonProjectBytes
	}
	return ""
}

// grow raises an existing reservation to at least total bytes, which is how a
// compressed body is accounted once its decompressed size is known. It returns
// the rejection reason when the larger claim does not fit.
func (r *budgetReservation) grow(total int64) string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.released {
		return ""
	}
	extra := total - r.bytes
	if extra <= 0 {
		return ""
	}

	budget := r.budget
	budget.mu.Lock()
	defer budget.mu.Unlock()

	if reason := budget.admitLocked(r.projectID, extra); reason != "" {
		budget.rejections[reason]++
		return reason
	}
	budget.globalUsed += extra
	budget.projectUsed[r.projectID] += extra
	r.bytes = total
	return ""
}

// release returns the reserved bytes to the budget. It is idempotent so a
// handler can release on an error path without tracking whether a later owner
// already did.
func (r *budgetReservation) release() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.released {
		return
	}
	r.released = true

	budget := r.budget
	budget.mu.Lock()
	defer budget.mu.Unlock()
	budget.globalUsed -= r.bytes
	if budget.globalUsed < 0 {
		budget.globalUsed = 0
	}
	remaining := budget.projectUsed[r.projectID] - r.bytes
	if remaining <= 0 {
		delete(budget.projectUsed, r.projectID)
	} else {
		budget.projectUsed[r.projectID] = remaining
	}
}

// recordRejection counts a rejection that happened outside reserve, so that all
// ingest rejection reasons are reported from one place.
func (b *ingestBudget) recordRejection(reason string) {
	if b == nil || reason == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rejections[reason]++
}

// inflightBytes reports the currently reserved ingest bytes.
func (b *ingestBudget) inflightBytes() int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.globalUsed
}

// rejectionCounts returns a copy of the per-reason rejection counters.
func (b *ingestBudget) rejectionCounts() map[string]int64 {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.rejections) == 0 {
		return nil
	}
	return maps.Clone(b.rejections)
}
