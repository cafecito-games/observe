// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
)

const maxSourceTableFullRetrySeconds = 60

// ingressDecision describes the admission outcome for a pre-decode ingress
// request or streaming wire-byte charge.
type ingressDecision struct {
	allowed    bool
	retryAfter int
	reason     string
}

func (d ingressDecision) sentryHeader() string {
	retry := max(d.retryAfter, 1)
	return fmt.Sprintf("%d::project", retry)
}

func (d ingressDecision) message() string {
	switch d.reason {
	case rejectReasonIngressSourceTableFull:
		return "ingest source tracking table full"
	case rejectReasonIngressInstanceBytes, rejectReasonIngressProjectBytes, rejectReasonIngressSourceBytes:
		return "ingest wire byte budget exceeded"
	default:
		return "ingest request rate limit exceeded"
	}
}

// ingressLimitError is returned by ingressMeteredReader when streaming wire
// bytes exhaust an active pre-decode byte budget.
type ingressLimitError struct {
	decision  ingressDecision
	bytesRead int64
}

func (e *ingressLimitError) Error() string {
	return "ingress limit exceeded: " + e.decision.reason
}

// ingressLimiter enforces validated instance, project, and per-source
// pre-decode request and wire-byte budgets before body reading, decompression,
// or decoding.
type ingressLimiter struct {
	clock          func() time.Time
	trustedProxies []netip.Prefix

	hasInstance      bool
	instanceMu       sync.Mutex
	instanceRequests *tokenBucket
	instanceBytes    *tokenBucket

	projects map[string]*projectIngressLimiter
}

type projectIngressLimiter struct {
	mu       sync.Mutex
	requests *tokenBucket
	bytes    *tokenBucket
	sources  *boundedQuotaTable
}

// boundedQuotaTable tracks per-key request and wire-byte token buckets under a
// hard entry cap with O(1) LRU idle-expiry ordering and fail-closed table-full
// shedding. It is structured as a reusable primitive for both per-source
// (#357) and future per-subject/session (#363) ingress quotas.
type boundedQuotaTable struct {
	requestsPerSec float64
	requestsBurst  float64
	bytesPerSec    float64
	bytesBurst     float64
	maxEntries     int
	idleTTL        time.Duration

	entries map[string]*quotaTableEntry
	head    *quotaTableEntry // oldest lastSeen
	tail    *quotaTableEntry // newest lastSeen
}

type quotaTableEntry struct {
	key           string
	requests      *tokenBucket
	bytes         *tokenBucket
	lastSeen      time.Time
	activeStreams int
	prev          *quotaTableEntry
	next          *quotaTableEntry
}

func newBoundedQuotaTable(
	requestsPerSec, requestsBurst int,
	bytesPerSec, bytesBurst int64,
	maxEntries int,
	idleTTL time.Duration,
) *boundedQuotaTable {
	return &boundedQuotaTable{
		requestsPerSec: float64(requestsPerSec),
		requestsBurst:  float64(requestsBurst),
		bytesPerSec:    float64(bytesPerSec),
		bytesBurst:     float64(bytesBurst),
		maxEntries:     maxEntries,
		idleTTL:        idleTTL,
		entries:        make(map[string]*quotaTableEntry),
	}
}

func newIngressLimiter(policy config.IngressPolicy, clock func() time.Time) *ingressLimiter {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	now := clock()

	limiter := &ingressLimiter{
		clock:          clock,
		trustedProxies: append([]netip.Prefix(nil), policy.TrustedProxies...),
		projects:       make(map[string]*projectIngressLimiter, len(policy.Projects)),
	}

	if policy.InstanceRequestsPerSec > 0 {
		limiter.hasInstance = true
		limiter.instanceRequests = newTokenBucket(
			float64(policy.InstanceRequestsPerSec),
			float64(policy.InstanceRequestsBurst),
			now,
		)
	}
	if policy.InstanceBytesPerSec > 0 {
		limiter.hasInstance = true
		limiter.instanceBytes = newTokenBucket(
			float64(policy.InstanceBytesPerSec),
			float64(policy.InstanceBytesBurst),
			now,
		)
	}

	for projectID, projectPolicy := range policy.Projects {
		entry := &projectIngressLimiter{}
		if projectPolicy.RequestsPerSec > 0 {
			entry.requests = newTokenBucket(
				float64(projectPolicy.RequestsPerSec),
				float64(projectPolicy.RequestsBurst),
				now,
			)
		}
		if projectPolicy.BytesPerSec > 0 {
			entry.bytes = newTokenBucket(
				float64(projectPolicy.BytesPerSec),
				float64(projectPolicy.BytesBurst),
				now,
			)
		}
		if projectPolicy.SourceConfigured() {
			entry.sources = newBoundedQuotaTable(
				projectPolicy.SourceRequestsPerSec,
				projectPolicy.SourceRequestsBurst,
				projectPolicy.SourceBytesPerSec,
				projectPolicy.SourceBytesBurst,
				projectPolicy.MaxSources,
				projectPolicy.SourceIdleTTL,
			)
		}
		limiter.projects[projectID] = entry
	}

	return limiter
}

func (l *ingressLimiter) now() time.Time {
	return l.clock().UTC()
}

// ResolveSource returns the trusted-proxy-aware source key for request r.
// Callers must never log the returned value.
func (l *ingressLimiter) ResolveSource(r *http.Request) string {
	var trusted []netip.Prefix
	if l != nil {
		trusted = l.trustedProxies
	}
	return ResolveIngressSource(r, trusted)
}

// allowInstanceRequest enforces only the instance-wide request budget (used
// when rejecting requests for unknown or system projects before reading any
// body).
func (l *ingressLimiter) allowInstanceRequest() ingressDecision {
	if l == nil || l.instanceRequests == nil {
		return ingressDecision{allowed: true}
	}

	l.instanceMu.Lock()
	defer l.instanceMu.Unlock()

	now := l.now()
	allowed, retryAfter, _ := l.instanceRequests.check(1, now)
	if !allowed {
		return ingressDecision{
			allowed:    false,
			retryAfter: max(retryAfter, 1),
			reason:     rejectReasonIngressInstanceRequests,
		}
	}
	l.instanceRequests.consume(1)
	return ingressDecision{allowed: true}
}

// ingressAttempt tracks pre-decode accounting for a single HTTP request attempt
// so wire bytes pre-charged via Content-Length are never double-charged during
// body reads, and active streaming source entries are held until the attempt
// completes.
type ingressAttempt struct {
	limiter           *ingressLimiter
	project           *projectIngressLimiter
	sourceEntry       *quotaTableEntry
	sourceKey         string
	bytesCharged      int64
	hasByteBudgets    bool
	preDecodeRefunded bool
	finished          bool
}

// beginRequest atomically checks and admits a request against all configured
// instance, project, and per-source pre-decode request and wire-byte budgets.
// If any scope rejects the request, zero tokens are consumed and no new source
// entry is inserted.
func (l *ingressLimiter) beginRequest(
	r *http.Request,
	projectID string,
	contentLength int64,
) (*ingressAttempt, ingressDecision) {
	if l == nil {
		return nil, ingressDecision{allowed: true}
	}

	project := l.projects[projectID]
	if !l.hasInstance && project == nil {
		return nil, ingressDecision{allowed: true}
	}

	var sourceKey string
	if project != nil && project.sources != nil {
		sourceKey = ResolveIngressSource(r, l.trustedProxies)
	}

	// Fixed lock order: instanceMu before project.mu.
	if l.hasInstance {
		l.instanceMu.Lock()
		defer l.instanceMu.Unlock()
	}
	if project != nil {
		project.mu.Lock()
		defer project.mu.Unlock()
	}

	now := l.now()

	var precheckBytes, prechargeBytes int64
	switch {
	case contentLength > 0:
		precheckBytes = contentLength
		prechargeBytes = contentLength
	case contentLength < 0:
		// For chunked/unknown-length requests, verify at least one byte of
		// budget is available up front without consuming it so an already-dry
		// byte bucket refuses immediately with zero body reads.
		precheckBytes = 1
		prechargeBytes = 0
	default:
		precheckBytes = 0
		prechargeBytes = 0
	}

	var (
		rejected      bool
		primaryReason string
		maxRetry      int
	)
	recordFailure := func(reason string, retry int) {
		rejected = true
		if primaryReason == "" {
			primaryReason = reason
		}
		maxRetry = max(maxRetry, max(retry, 1))
	}

	// Phase 1: check all configured scopes without consuming tokens or creating
	// new source entries.
	if l.instanceRequests != nil {
		if ok, retry, _ := l.instanceRequests.check(1, now); !ok {
			recordFailure(rejectReasonIngressInstanceRequests, retry)
		}
	}
	if l.instanceBytes != nil && precheckBytes > 0 {
		if ok, retry, _ := l.instanceBytes.check(precheckBytes, now); !ok {
			recordFailure(rejectReasonIngressInstanceBytes, retry)
		}
	}

	if project != nil {
		if project.requests != nil {
			if ok, retry, _ := project.requests.check(1, now); !ok {
				recordFailure(rejectReasonIngressProjectRequests, retry)
			}
		}
		if project.bytes != nil && precheckBytes > 0 {
			if ok, retry, _ := project.bytes.check(precheckBytes, now); !ok {
				recordFailure(rejectReasonIngressProjectBytes, retry)
			}
		}
	}

	var existingSource *quotaTableEntry
	if project != nil && project.sources != nil {
		var tableFullRetry int
		existingSource, tableFullRetry = project.sources.prepareLocked(sourceKey, now)
		switch {
		case tableFullRetry > 0:
			recordFailure(rejectReasonIngressSourceTableFull, tableFullRetry)
		case existingSource != nil:
			if existingSource.requests != nil {
				if ok, retry, _ := existingSource.requests.check(1, now); !ok {
					recordFailure(rejectReasonIngressSourceRequests, retry)
				}
			}
			if existingSource.bytes != nil && precheckBytes > 0 {
				if ok, retry, _ := existingSource.bytes.check(precheckBytes, now); !ok {
					recordFailure(rejectReasonIngressSourceBytes, retry)
				}
			}
		default:
			if ok, retry := checkFreshBucket(1, project.sources.requestsPerSec, project.sources.requestsBurst); !ok {
				recordFailure(rejectReasonIngressSourceRequests, retry)
			}
			if precheckBytes > 0 {
				if ok, retry := checkFreshBucket(precheckBytes, project.sources.bytesPerSec, project.sources.bytesBurst); !ok {
					recordFailure(rejectReasonIngressSourceBytes, retry)
				}
			}
		}
	}

	if rejected {
		return nil, ingressDecision{
			allowed:    false,
			retryAfter: max(maxRetry, 1),
			reason:     primaryReason,
		}
	}

	// Phase 2: commit admission atomically across all configured scopes.
	if l.instanceRequests != nil {
		l.instanceRequests.consume(1)
	}
	if l.instanceBytes != nil && prechargeBytes > 0 {
		l.instanceBytes.consume(prechargeBytes)
	}
	if project != nil {
		if project.requests != nil {
			project.requests.consume(1)
		}
		if project.bytes != nil && prechargeBytes > 0 {
			project.bytes.consume(prechargeBytes)
		}
		if project.sources != nil {
			if existingSource == nil {
				existingSource = project.sources.insertLocked(sourceKey, now)
			}
			if existingSource.requests != nil {
				existingSource.requests.consume(1)
			}
			if existingSource.bytes != nil && prechargeBytes > 0 {
				existingSource.bytes.consume(prechargeBytes)
			}
			existingSource.activeStreams++
		}
	}

	hasByteBudgets := l.instanceBytes != nil ||
		(project != nil && (project.bytes != nil || (project.sources != nil && project.sources.bytesPerSec > 0)))

	return &ingressAttempt{
		limiter:        l,
		project:        project,
		sourceEntry:    existingSource,
		sourceKey:      sourceKey,
		bytesCharged:   prechargeBytes,
		hasByteBudgets: hasByteBudgets,
	}, ingressDecision{allowed: true}
}

func (a *ingressAttempt) wrapBody(body io.Reader) io.Reader {
	if a == nil || body == nil || !a.hasByteBudgets {
		return body
	}
	return &ingressMeteredReader{
		body:         body,
		attempt:      a,
		bytesCharged: a.bytesCharged,
	}
}

func (a *ingressAttempt) finish() {
	if a == nil || a.finished {
		return
	}
	a.finished = true
	if a.project == nil || a.sourceEntry == nil {
		return
	}
	a.project.mu.Lock()
	defer a.project.mu.Unlock()
	if a.sourceEntry.activeStreams > 0 {
		a.sourceEntry.activeStreams--
	}
	a.sourceEntry.lastSeen = a.limiter.now()
	if a.project.sources != nil {
		a.project.sources.moveToTailLocked(a.sourceEntry)
	}
}

// refundPreDecode returns the pre-decode request and declared wire-byte tokens
// charged during beginRequest. Used when an authenticated subject or session
// quota refuses a request before body reads so an over-quota subject cannot
// drain shared project or instance ingress capacity needed by other subjects.
func (a *ingressAttempt) refundPreDecode() {
	if a == nil || a.finished || a.preDecodeRefunded {
		return
	}
	a.preDecodeRefunded = true
	l := a.limiter
	if l.hasInstance {
		l.instanceMu.Lock()
		defer l.instanceMu.Unlock()
	}
	if a.project != nil {
		a.project.mu.Lock()
		defer a.project.mu.Unlock()
	}

	now := l.now()
	if l.instanceRequests != nil {
		bucketRefundTokens(l.instanceRequests, 1, now)
	}
	if l.instanceBytes != nil && a.bytesCharged > 0 {
		bucketRefundTokens(l.instanceBytes, a.bytesCharged, now)
	}
	if a.project != nil {
		if a.project.requests != nil {
			bucketRefundTokens(a.project.requests, 1, now)
		}
		if a.project.bytes != nil && a.bytesCharged > 0 {
			bucketRefundTokens(a.project.bytes, a.bytesCharged, now)
		}
		if a.sourceEntry != nil {
			if a.sourceEntry.requests != nil {
				bucketRefundTokens(a.sourceEntry.requests, 1, now)
			}
			if a.sourceEntry.bytes != nil && a.bytesCharged > 0 {
				bucketRefundTokens(a.sourceEntry.bytes, a.bytesCharged, now)
			}
		}
	}
	a.bytesCharged = 0
}

func (a *ingressAttempt) reserveWireBytes(want int64) int64 {
	if a == nil || !a.hasByteBudgets || want <= 0 {
		return want
	}
	want = min(want, int64(ingestReadChunkBytes))

	l := a.limiter
	if l.hasInstance {
		l.instanceMu.Lock()
		defer l.instanceMu.Unlock()
	}
	if a.project != nil {
		a.project.mu.Lock()
		defer a.project.mu.Unlock()
	}

	now := l.now()
	if a.sourceEntry != nil {
		a.sourceEntry.lastSeen = now
		if a.project != nil && a.project.sources != nil {
			a.project.sources.moveToTailLocked(a.sourceEntry)
		}
	}

	available := want
	if l.instanceBytes != nil {
		available = min(available, bucketAvailableTokens(l.instanceBytes, now))
	}
	if a.project != nil && a.project.bytes != nil {
		available = min(available, bucketAvailableTokens(a.project.bytes, now))
	}
	if a.sourceEntry != nil && a.sourceEntry.bytes != nil {
		available = min(available, bucketAvailableTokens(a.sourceEntry.bytes, now))
	}
	if available <= 0 {
		return 0
	}

	if l.instanceBytes != nil {
		l.instanceBytes.consume(available)
	}
	if a.project != nil && a.project.bytes != nil {
		a.project.bytes.consume(available)
	}
	if a.sourceEntry != nil && a.sourceEntry.bytes != nil {
		a.sourceEntry.bytes.consume(available)
	}
	return available
}

func (a *ingressAttempt) refundWireBytes(unused int64) {
	if a == nil || !a.hasByteBudgets || unused <= 0 {
		return
	}
	l := a.limiter
	if l.hasInstance {
		l.instanceMu.Lock()
		defer l.instanceMu.Unlock()
	}
	if a.project != nil {
		a.project.mu.Lock()
		defer a.project.mu.Unlock()
	}

	now := l.now()
	if l.instanceBytes != nil {
		bucketRefundTokens(l.instanceBytes, unused, now)
	}
	if a.project != nil && a.project.bytes != nil {
		bucketRefundTokens(a.project.bytes, unused, now)
	}
	if a.sourceEntry != nil && a.sourceEntry.bytes != nil {
		bucketRefundTokens(a.sourceEntry.bytes, unused, now)
	}
}

func (a *ingressAttempt) chargeWireBytes(delta int64) ingressDecision {
	if a == nil || !a.hasByteBudgets || delta <= 0 {
		return ingressDecision{allowed: true}
	}
	l := a.limiter
	if l.hasInstance {
		l.instanceMu.Lock()
		defer l.instanceMu.Unlock()
	}
	if a.project != nil {
		a.project.mu.Lock()
		defer a.project.mu.Unlock()
	}

	now := l.now()
	if a.sourceEntry != nil {
		a.sourceEntry.lastSeen = now
		if a.project != nil && a.project.sources != nil {
			a.project.sources.moveToTailLocked(a.sourceEntry)
		}
	}

	var (
		rejected      bool
		primaryReason string
		maxRetry      int
	)
	recordFailure := func(reason string, retry int) {
		rejected = true
		if primaryReason == "" {
			primaryReason = reason
		}
		maxRetry = max(maxRetry, max(retry, 1))
	}

	if l.instanceBytes != nil {
		if ok, retry, _ := l.instanceBytes.check(delta, now); !ok {
			recordFailure(rejectReasonIngressInstanceBytes, retry)
		}
	}
	if a.project != nil && a.project.bytes != nil {
		if ok, retry, _ := a.project.bytes.check(delta, now); !ok {
			recordFailure(rejectReasonIngressProjectBytes, retry)
		}
	}
	if a.sourceEntry != nil && a.sourceEntry.bytes != nil {
		if ok, retry, _ := a.sourceEntry.bytes.check(delta, now); !ok {
			recordFailure(rejectReasonIngressSourceBytes, retry)
		}
	}

	if rejected {
		return ingressDecision{
			allowed:    false,
			retryAfter: max(maxRetry, 1),
			reason:     primaryReason,
		}
	}

	if l.instanceBytes != nil {
		l.instanceBytes.consume(delta)
	}
	if a.project != nil && a.project.bytes != nil {
		a.project.bytes.consume(delta)
	}
	if a.sourceEntry != nil && a.sourceEntry.bytes != nil {
		a.sourceEntry.bytes.consume(delta)
	}
	return ingressDecision{allowed: true}
}

// ingressMeteredReader wraps a request body to charge streaming wire bytes as
// they arrive while avoiding double accounting for bytes already charged up
// front via Content-Length.
type ingressMeteredReader struct {
	body         io.Reader
	attempt      *ingressAttempt
	bytesRead    int64
	bytesCharged int64
	readWindow   int64
	eofSeen      bool
	limitErr     *ingressLimitError
}

func (r *ingressMeteredReader) Read(p []byte) (int, error) {
	if r.eofSeen {
		return 0, io.EOF
	}
	if r.limitErr != nil {
		return 0, r.limitErr
	}
	if len(p) == 0 {
		return 0, nil
	}

	if prepaid := r.bytesCharged - r.bytesRead; prepaid > 0 {
		limit := min(int64(len(p)), prepaid)
		n, err := r.body.Read(p[:limit])
		if n > 0 {
			r.bytesRead += int64(n)
		}
		if errors.Is(err, io.EOF) {
			r.eofSeen = true
		}
		return n, err
	}

	// Atomically reserve wire-byte tokens before calling r.body.Read so
	// concurrent streaming readers cannot double-spend the same shared tokens.
	// Start with a modest window that ramps up on full reads so small or
	// stalled chunked requests do not temporarily lock a full 64 KiB chunk out
	// of shared byte buckets; any unused portion is refunded immediately after
	// Read. Skip pre-reservation on 1-byte reads (such as readReservedBody's
	// post-body EOF probe) so a finished declared-length request does not
	// momentarily subtract a byte from shared buckets just to observe io.EOF.
	var granted int64
	if len(p) > 1 {
		want := nextStreamReadWindow(r.readWindow, int64(len(p)))
		granted = r.attempt.reserveWireBytes(want)
	}
	if granted <= 0 {
		var probe [1]byte
		n, err := r.body.Read(probe[:])
		if n > 0 {
			if decision := r.attempt.chargeWireBytes(int64(n)); !decision.allowed {
				r.bytesRead += int64(n)
				r.limitErr = &ingressLimitError{decision: decision, bytesRead: r.bytesRead}
				return 0, r.limitErr
			}
			r.bytesRead += int64(n)
			r.bytesCharged += int64(n)
			p[0] = probe[0]
			if errors.Is(err, io.EOF) {
				r.eofSeen = true
			}
			return n, err
		}
		if errors.Is(err, io.EOF) {
			r.eofSeen = true
		}
		return 0, err
	}

	n, err := r.body.Read(p[:granted])
	if unused := granted - int64(n); unused > 0 {
		r.attempt.refundWireBytes(unused)
	}
	r.readWindow = advanceStreamReadWindow(r.readWindow, granted, int64(n))
	if n > 0 {
		r.bytesRead += int64(n)
		r.bytesCharged += int64(n)
	}
	if errors.Is(err, io.EOF) {
		r.eofSeen = true
	}
	return n, err
}

// prepareLocked looks up key in the bounded source table, expiring idle
// entries as needed. It never inserts a new entry; callers call insertLocked
// only after all admission checks succeed.
func (t *boundedQuotaTable) prepareLocked(key string, now time.Time) (existing *quotaTableEntry, tableFullRetry int) {
	if entry, ok := t.entries[key]; ok {
		if entry.activeStreams == 0 && t.isExpired(entry, now) {
			t.resetBucketsLocked(entry, now)
		}
		entry.lastSeen = now
		t.moveToTailLocked(entry)
		return entry, 0
	}

	t.evictExpiredLocked(now)
	if len(t.entries) < t.maxEntries {
		return nil, 0
	}
	return nil, t.retryAfterTableFullLocked(now)
}

func (t *boundedQuotaTable) insertLocked(key string, now time.Time) *quotaTableEntry {
	entry := &quotaTableEntry{
		key:      key,
		lastSeen: now,
	}
	t.resetBucketsLocked(entry, now)
	t.entries[key] = entry
	t.appendTailLocked(entry)
	return entry
}

func (t *boundedQuotaTable) resetBucketsLocked(entry *quotaTableEntry, now time.Time) {
	if t.requestsPerSec > 0 {
		entry.requests = newTokenBucket(t.requestsPerSec, t.requestsBurst, now)
	} else {
		entry.requests = nil
	}
	if t.bytesPerSec > 0 {
		entry.bytes = newTokenBucket(t.bytesPerSec, t.bytesBurst, now)
	} else {
		entry.bytes = nil
	}
}

func (t *boundedQuotaTable) isExpired(entry *quotaTableEntry, now time.Time) bool {
	return t.idleTTL > 0 && now.Sub(entry.lastSeen) >= t.idleTTL
}

func (t *boundedQuotaTable) evictExpiredLocked(now time.Time) {
	for cur := t.head; cur != nil; {
		next := cur.next
		if !t.isExpired(cur, now) {
			break
		}
		if cur.activeStreams == 0 {
			t.removeLocked(cur)
		}
		cur = next
	}
}

func (t *boundedQuotaTable) retryAfterTableFullLocked(now time.Time) int {
	for cur := t.head; cur != nil; cur = cur.next {
		if cur.activeStreams > 0 {
			continue
		}
		remaining := cur.lastSeen.Add(t.idleTTL).Sub(now)
		if remaining <= 0 {
			return 1
		}
		if remaining > t.idleTTL {
			remaining = t.idleTTL
		}
		seconds := int(math.Ceil(remaining.Seconds()))
		return min(max(seconds, 1), maxSourceTableFullRetrySeconds)
	}
	return 1
}

func (t *boundedQuotaTable) appendTailLocked(entry *quotaTableEntry) {
	entry.prev = t.tail
	entry.next = nil
	if t.tail != nil {
		t.tail.next = entry
	} else {
		t.head = entry
	}
	t.tail = entry
}

func (t *boundedQuotaTable) moveToTailLocked(entry *quotaTableEntry) {
	if t.tail == entry {
		return
	}
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		t.head = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	}
	entry.prev = nil
	entry.next = nil
	t.appendTailLocked(entry)
}

func (t *boundedQuotaTable) removeLocked(entry *quotaTableEntry) {
	delete(t.entries, entry.key)
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		t.head = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	} else {
		t.tail = entry.prev
	}
	entry.prev = nil
	entry.next = nil
}

func (t *boundedQuotaTable) countLocked() int {
	return len(t.entries)
}

func (l *ingressLimiter) sourceTableLen(projectID string) int {
	if l == nil {
		return 0
	}
	project := l.projects[projectID]
	if project == nil {
		return 0
	}
	project.mu.Lock()
	defer project.mu.Unlock()
	if project.sources == nil {
		return 0
	}
	return project.sources.countLocked()
}

func (l *ingressLimiter) activeStreamCount(projectID string) int {
	if l == nil {
		return 0
	}
	project := l.projects[projectID]
	if project == nil {
		return 0
	}
	project.mu.Lock()
	defer project.mu.Unlock()
	if project.sources == nil {
		return 0
	}
	total := 0
	for _, entry := range project.sources.entries {
		total += entry.activeStreams
	}
	return total
}

func checkFreshBucket(cost int64, ratePerSec, capacity float64) (bool, int) {
	if ratePerSec <= 0 || cost <= 0 {
		return true, 0
	}
	if float64(cost) <= capacity {
		return true, 0
	}
	return false, max(int(math.Ceil(capacity/ratePerSec)), 1)
}

func bucketAvailableTokens(bucket *tokenBucket, now time.Time) int64 {
	bucket.refill(now)
	if bucket.tokens < 1 {
		return 0
	}
	if bucket.tokens >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(math.Floor(bucket.tokens))
}

func bucketRefundTokens(bucket *tokenBucket, unused int64, now time.Time) {
	if unused <= 0 {
		return
	}
	bucket.refill(now)
	bucket.tokens = math.Min(bucket.capacity, bucket.tokens+float64(unused))
}

// ResolveIngressSource extracts the rate-limiting source address for request r.
// It uses the direct TCP peer address (r.RemoteAddr) unless that peer is
// explicitly matched by trustedProxies. Untrusted, malformed, or conflicting
// forwarding headers always fail closed to the direct peer address.
// Callers must never log the returned address.
func ResolveIngressSource(r *http.Request, trustedProxies []netip.Prefix) string {
	if r == nil {
		return "unknown"
	}
	peerAddr, ok := parsePeerAddr(r.RemoteAddr)
	if !ok {
		return "unknown"
	}
	if !isTrustedProxy(peerAddr, trustedProxies) {
		return peerAddr.String()
	}

	xffValues := r.Header.Values("X-Forwarded-For")
	fwdValues := r.Header.Values("Forwarded")
	hasXFF := len(xffValues) > 0
	hasFwd := len(fwdValues) > 0
	if !hasXFF && !hasFwd {
		return peerAddr.String()
	}

	var (
		xffAddr netip.Addr
		xffOK   bool
		fwdAddr netip.Addr
		fwdOK   bool
	)
	if hasXFF {
		xffAddr, xffOK = parseForwardedForChain(xffValues, trustedProxies)
	}
	if hasFwd {
		fwdAddr, fwdOK = parseRFC7239ForwardedChain(fwdValues, trustedProxies)
	}

	switch {
	case hasXFF && hasFwd:
		if xffOK && fwdOK && xffAddr == fwdAddr {
			return xffAddr.String()
		}
		return peerAddr.String()
	case hasXFF:
		if xffOK {
			return xffAddr.String()
		}
		return peerAddr.String()
	default:
		if fwdOK {
			return fwdAddr.String()
		}
		return peerAddr.String()
	}
}

func parsePeerAddr(remoteAddress string) (netip.Addr, bool) {
	raw := strings.TrimSpace(remoteAddress)
	if raw == "" {
		return netip.Addr{}, false
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.TrimSpace(strings.Trim(raw, "[]"))
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() || len(trusted) == 0 {
		return false
	}
	unmapped := addr.Unmap()
	for _, prefix := range trusted {
		if prefix.Contains(unmapped) {
			return true
		}
	}
	return false
}

func parseForwardedForChain(values []string, trusted []netip.Prefix) (netip.Addr, bool) {
	var hops []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			hops = append(hops, part)
		}
	}
	if len(hops) == 0 {
		return netip.Addr{}, false
	}

	for index := len(hops) - 1; index >= 0; index-- {
		addr, ok := parseForwardedIP(strings.TrimSpace(hops[index]))
		if !ok {
			return netip.Addr{}, false
		}
		if !isTrustedProxy(addr, trusted) {
			return addr, true
		}
	}
	// Every hop in the chain matched trusted_proxies; fall back to peer IP.
	return netip.Addr{}, false
}

func parseRFC7239ForwardedChain(values []string, trusted []netip.Prefix) (netip.Addr, bool) {
	var elements []string
	for _, value := range values {
		parts, ok := splitRespectingQuotes(value, ',')
		if !ok || len(parts) == 0 {
			return netip.Addr{}, false
		}
		elements = append(elements, parts...)
	}
	if len(elements) == 0 {
		return netip.Addr{}, false
	}

	for index := len(elements) - 1; index >= 0; index-- {
		addr, ok := parseRFC7239ForElement(elements[index])
		if !ok {
			return netip.Addr{}, false
		}
		if !isTrustedProxy(addr, trusted) {
			return addr, true
		}
	}
	// Every hop in the chain matched trusted_proxies; fall back to peer IP.
	return netip.Addr{}, false
}

func parseRFC7239ForElement(element string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(element)
	if trimmed == "" {
		return netip.Addr{}, false
	}
	params, ok := splitRespectingQuotes(trimmed, ';')
	if !ok {
		return netip.Addr{}, false
	}

	var (
		foundFor bool
		forValue string
	)
	for _, param := range params {
		param = strings.TrimSpace(param)
		if param == "" {
			return netip.Addr{}, false
		}
		key, rawVal, hasEq := strings.Cut(param, "=")
		if !hasEq {
			return netip.Addr{}, false
		}
		trimmedKey := strings.TrimSpace(key)
		if !isRFC7230Token(trimmedKey) {
			return netip.Addr{}, false
		}
		unquoted, valid := parseRFC7239ParamValue(strings.TrimSpace(rawVal))
		if !valid {
			return netip.Addr{}, false
		}
		if !strings.EqualFold(trimmedKey, "for") {
			continue
		}
		if foundFor {
			// Ambiguous duplicate for= parameter in the same element.
			return netip.Addr{}, false
		}
		foundFor = true
		forValue = unquoted
	}
	if !foundFor {
		return netip.Addr{}, false
	}
	return parseForwardedIP(forValue)
}

func parseRFC7239ParamValue(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if raw[0] == '"' {
		return unquoteRFC7239Value(raw)
	}
	if !isRFC7230Token(raw) {
		return "", false
	}
	return raw, true
}

func isRFC7230Token(value string) bool {
	if value == "" {
		return false
	}
	for index := 0; index < len(value); index++ {
		ch := value[index]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if isAlpha || isDigit {
			continue
		}
		switch ch {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func parseForwardedIP(raw string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}, false
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		if addr.Zone() != "" {
			return netip.Addr{}, false
		}
		return addr.Unmap(), true
	}
	if addrPort, err := netip.ParseAddrPort(trimmed); err == nil {
		addr := addrPort.Addr()
		if addr.Zone() != "" {
			return netip.Addr{}, false
		}
		return addr.Unmap(), true
	}
	// RFC 7239 allows bracketed IPv6 without port, e.g. for="[2001:db8::1]".
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := trimmed[1 : len(trimmed)-1]
		if addr, err := netip.ParseAddr(inner); err == nil && addr.Is6() && addr.Zone() == "" {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func splitRespectingQuotes(input string, sep byte) ([]string, bool) {
	var (
		parts   []string
		start   int
		inQuote bool
		escaped bool
	)
	for index := 0; index < len(input); index++ {
		ch := input[index]
		if inQuote {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inQuote = false
			}
			continue
		}
		if ch == '"' {
			inQuote = true
			continue
		}
		if ch == sep {
			parts = append(parts, input[start:index])
			start = index + 1
		}
	}
	if inQuote || escaped {
		return nil, false
	}
	parts = append(parts, input[start:])
	return parts, true
}

func unquoteRFC7239Value(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if raw[0] != '"' {
		if strings.ContainsRune(raw, '"') {
			return "", false
		}
		return raw, true
	}
	if len(raw) < 2 || raw[len(raw)-1] != '"' {
		return "", false
	}
	var builder strings.Builder
	builder.Grow(len(raw) - 2)
	escaped := false
	for index := 1; index < len(raw)-1; index++ {
		ch := raw[index]
		if escaped {
			builder.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return "", false
		}
		builder.WriteByte(ch)
	}
	if escaped {
		return "", false
	}
	return builder.String(), true
}

// WithIngressClock overrides the clock used by the pre-decode ingress limiter
// for deterministic testing of token refill and source idle expiry.
func WithIngressClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.ingressClock = clock
		}
	}
}

func (s *Server) writeIngressRejection(w http.ResponseWriter, projectID string, rejectedBytes int64, decision ingressDecision) {
	s.droppedOnBackpressure.Add(1)
	s.recordIngestRejection(projectID, decision.reason, rejectedBytes)
	retry := max(decision.retryAfter, 1)
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	w.Header().Set("X-Sentry-Rate-Limits", decision.sentryHeader())
	writeJSONError(w, http.StatusTooManyRequests, decision.message())
}
