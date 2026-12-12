// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const maxSubjectTableFullRetrySeconds = 60

// WithSubjectQuotaClock overrides the clock used by the per-subject and
// per-session quota limiter for deterministic testing of token refill and
// idle-entry expiry.
func WithSubjectQuotaClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.subjectQuotaClock = clock
		}
	}
}

type subjectQuotaKey struct {
	issuer    string
	projectID string
	subject   string
}

type sessionQuotaKey struct {
	issuer    string
	projectID string
	subject   string
	sessionID string
}

type subjectQuotaDecision struct {
	allowed      bool
	retryAfter   int
	reason       string
	categories   []string
	tableFull    bool
	byteExceeded bool
	authError    *ingestAuthError
}

func (d subjectQuotaDecision) sentryHeader() string {
	retry := max(d.retryAfter, 1)
	return fmt.Sprintf("%d:%s:project", retry, strings.Join(d.categories, ";"))
}

func (d subjectQuotaDecision) message() string {
	switch {
	case d.tableFull && d.reason == rejectReasonSessionQuota:
		return "ingest session tracking table full"
	case d.tableFull:
		return "ingest subject tracking table full"
	case d.byteExceeded && d.reason == rejectReasonSessionQuota:
		return "ingest session wire byte quota exceeded"
	case d.byteExceeded:
		return "ingest subject wire byte quota exceeded"
	case d.reason == rejectReasonSessionQuota:
		return "ingest session quota exceeded"
	default:
		return "ingest subject quota exceeded"
	}
}

// subjectQuotaLimitError is returned by subjectMeteredReader when streaming
// wire bytes exhaust an active per-subject or per-session byte quota.
type subjectQuotaLimitError struct {
	decision  subjectQuotaDecision
	bytesRead int64
}

func (e *subjectQuotaLimitError) Error() string {
	return "subject quota exceeded: " + e.decision.reason
}

type subjectQuotaBucketSpec struct {
	requestsPerSec float64
	requestsBurst  float64
	bytesPerSec    float64
	bytesBurst     float64
	metricsPerSec  float64
	logsPerSec     float64
	eventsPerMin   float64
	itemsPerSec    float64
}

type subjectQuotaEntry[K comparable] struct {
	key           K
	requests      *tokenBucket
	bytes         *tokenBucket
	metrics       *tokenBucket
	logs          *tokenBucket
	events        *tokenBucket
	items         *tokenBucket
	lastSeen      time.Time
	activeStreams int
	prev          *subjectQuotaEntry[K]
	next          *subjectQuotaEntry[K]
}

// boundedSubjectTable tracks per-key pre-decode and post-decode token buckets
// under a hard entry cap with O(1) LRU idle-expiry ordering and fail-closed
// table-full shedding.
type boundedSubjectTable[K comparable] struct {
	spec       subjectQuotaBucketSpec
	maxEntries int
	idleTTL    time.Duration

	entries map[K]*subjectQuotaEntry[K]
	head    *subjectQuotaEntry[K] // oldest lastSeen
	tail    *subjectQuotaEntry[K] // newest lastSeen
}

func newBoundedSubjectTable[K comparable](
	spec subjectQuotaBucketSpec,
	maxEntries int,
	idleTTL time.Duration,
) *boundedSubjectTable[K] {
	return &boundedSubjectTable[K]{
		spec:       spec,
		maxEntries: maxEntries,
		idleTTL:    idleTTL,
		entries:    make(map[K]*subjectQuotaEntry[K]),
	}
}

type projectSubjectQuotaLimiter struct {
	mu                sync.Mutex
	requireSession    bool
	subjectPostDecode bool
	sessionPostDecode bool
	hasPostDecode     bool
	subjects          *boundedSubjectTable[subjectQuotaKey]
	sessions          *boundedSubjectTable[sessionQuotaKey]
}

// subjectQuotaLimiter enforces validated per-subject and per-session pre-decode
// request/wire-byte quotas and post-decode category record quotas for signed
// projects.
type subjectQuotaLimiter struct {
	clock    func() time.Time
	projects map[string]*projectSubjectQuotaLimiter
}

func newSubjectQuotaLimiter(policy config.SubjectQuotaPolicy, clock func() time.Time) *subjectQuotaLimiter {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	limiter := &subjectQuotaLimiter{
		clock:    clock,
		projects: make(map[string]*projectSubjectQuotaLimiter, len(policy.Projects)),
	}

	for projectID, projectPolicy := range policy.Projects {
		entry := &projectSubjectQuotaLimiter{
			requireSession:    projectPolicy.RequireSession,
			subjectPostDecode: projectPolicy.SubjectPostDecodeConfigured(),
			sessionPostDecode: projectPolicy.SessionPostDecodeConfigured(),
			hasPostDecode:     projectPolicy.PostDecodeConfigured(),
		}
		if projectPolicy.SubjectConfigured() {
			entry.subjects = newBoundedSubjectTable[subjectQuotaKey](
				subjectQuotaBucketSpec{
					requestsPerSec: float64(projectPolicy.RequestsPerSec),
					requestsBurst:  float64(projectPolicy.RequestsBurst),
					bytesPerSec:    float64(projectPolicy.BytesPerSec),
					bytesBurst:     float64(projectPolicy.BytesBurst),
					metricsPerSec:  float64(projectPolicy.MetricsPerSec),
					logsPerSec:     float64(projectPolicy.LogsPerSec),
					eventsPerMin:   float64(projectPolicy.EventsPerMin),
					itemsPerSec:    float64(projectPolicy.ItemsPerSec),
				},
				projectPolicy.MaxSubjects,
				projectPolicy.IdleTTL,
			)
		}
		if projectPolicy.SessionConfigured() {
			entry.sessions = newBoundedSubjectTable[sessionQuotaKey](
				subjectQuotaBucketSpec{
					requestsPerSec: float64(projectPolicy.SessionRequestsPerSec),
					requestsBurst:  float64(projectPolicy.SessionRequestsBurst),
					bytesPerSec:    float64(projectPolicy.SessionBytesPerSec),
					bytesBurst:     float64(projectPolicy.SessionBytesBurst),
					metricsPerSec:  float64(projectPolicy.SessionMetricsPerSec),
					logsPerSec:     float64(projectPolicy.SessionLogsPerSec),
					eventsPerMin:   float64(projectPolicy.SessionEventsPerMin),
					itemsPerSec:    float64(projectPolicy.SessionItemsPerSec),
				},
				projectPolicy.MaxSessions,
				projectPolicy.IdleTTL,
			)
		}
		limiter.projects[projectID] = entry
	}

	return limiter
}

func (l *subjectQuotaLimiter) now() time.Time {
	return l.clock().UTC()
}

// subjectQuotaAttempt holds pre-decode wire-byte accounting and active-stream
// refcounts for a single signed ingest HTTP request attempt.
type subjectQuotaAttempt struct {
	limiter        *subjectQuotaLimiter
	project        *projectSubjectQuotaLimiter
	subjectEntry   *subjectQuotaEntry[subjectQuotaKey]
	sessionEntry   *subjectQuotaEntry[sessionQuotaKey]
	bytesCharged   int64
	hasByteBudgets bool
	finished       bool
}

func validateSignedQuotaIdentity(
	projectID string,
	requireSession bool,
	identity *VerifiedIngestIdentity,
) *ingestAuthError {
	if identity == nil ||
		identity.Mode != config.IngestPolicyModeSigned ||
		identity.Issuer == "" ||
		identity.Subject == "" ||
		identity.ProjectID != projectID {
		return unauthorizedIngestError("missing_verified_signed_identity")
	}
	if requireSession && identity.SessionID == "" {
		return forbiddenIngestError(
			"signed ingest credential must include a session identifier (sid)",
			"missing_session_id",
		)
	}
	return nil
}

// beginRequest atomically checks verified identity requirements, bounded
// subject/session table capacity, and pre-decode request and wire-byte quotas.
// If any check rejects, zero tokens are consumed and no new entries are inserted.
func (l *subjectQuotaLimiter) beginRequest(
	projectID string,
	identity *VerifiedIngestIdentity,
	contentLength int64,
) (*subjectQuotaAttempt, subjectQuotaDecision) {
	if l == nil {
		return nil, subjectQuotaDecision{allowed: true}
	}
	project, ok := l.projects[projectID]
	if !ok {
		return nil, subjectQuotaDecision{allowed: true}
	}

	if authErr := validateSignedQuotaIdentity(projectID, project.requireSession, identity); authErr != nil {
		return nil, subjectQuotaDecision{
			allowed:   false,
			authError: authErr,
		}
	}

	checkSubject := project.subjects != nil
	checkSession := project.sessions != nil && identity.SessionID != ""
	if !checkSubject && !checkSession {
		return nil, subjectQuotaDecision{allowed: true}
	}

	subjectKey := subjectQuotaKey{
		issuer:    identity.Issuer,
		projectID: identity.ProjectID,
		subject:   identity.Subject,
	}
	sessionKey := sessionQuotaKey{
		issuer:    identity.Issuer,
		projectID: identity.ProjectID,
		subject:   identity.Subject,
		sessionID: identity.SessionID,
	}

	project.mu.Lock()
	defer project.mu.Unlock()

	now := l.now()

	var precheckBytes, prechargeBytes int64
	if contentLength > 0 {
		precheckBytes = contentLength
		prechargeBytes = contentLength
	} else {
		// For chunked/unknown or zero declared lengths (r.ContentLength <= 0),
		// verify at least one byte of budget is available up front without
		// consuming it so an already-dry byte bucket refuses immediately before
		// consuming request tokens or reading the body.
		precheckBytes = 1
		prechargeBytes = 0
	}

	var (
		rejected      bool
		primaryReason string
		tableFull     bool
		byteExceeded  bool
		maxRetry      int
	)
	recordFailure := func(reason string, retry int, isTableFull, isBytes bool) {
		rejected = true
		clampedRetry := max(retry, 1)
		if primaryReason == "" {
			primaryReason = reason
			tableFull = isTableFull
			byteExceeded = isBytes
			maxRetry = clampedRetry
			return
		}
		if tableFull {
			// Preserve the table-full Retry-After ceiling [1, 60] based on
			// oldest idle expiry even if a secondary tier also failed.
			if isTableFull {
				maxRetry = max(maxRetry, clampedRetry)
			}
			return
		}
		maxRetry = max(maxRetry, clampedRetry)
	}

	var existingSubject *subjectQuotaEntry[subjectQuotaKey]
	if checkSubject {
		var fullRetry int
		existingSubject, fullRetry = project.subjects.prepareLocked(subjectKey, now)
		switch {
		case fullRetry > 0:
			recordFailure(rejectReasonSubjectQuota, fullRetry, true, false)
		case existingSubject != nil:
			if existingSubject.requests != nil {
				if ok, retry, _ := existingSubject.requests.check(1, now); !ok {
					recordFailure(rejectReasonSubjectQuota, retry, false, false)
				}
			}
			if existingSubject.bytes != nil && precheckBytes > 0 {
				if ok, retry, _ := existingSubject.bytes.check(precheckBytes, now); !ok {
					recordFailure(rejectReasonSubjectQuota, retry, false, true)
				}
			}
		default:
			if ok, retry := checkFreshBucket(1, project.subjects.spec.requestsPerSec, project.subjects.spec.requestsBurst); !ok {
				recordFailure(rejectReasonSubjectQuota, retry, false, false)
			}
			if precheckBytes > 0 {
				if ok, retry := checkFreshBucket(precheckBytes, project.subjects.spec.bytesPerSec, project.subjects.spec.bytesBurst); !ok {
					recordFailure(rejectReasonSubjectQuota, retry, false, true)
				}
			}
		}
	}

	var existingSession *subjectQuotaEntry[sessionQuotaKey]
	if checkSession {
		var fullRetry int
		existingSession, fullRetry = project.sessions.prepareLocked(sessionKey, now)
		switch {
		case fullRetry > 0:
			recordFailure(rejectReasonSessionQuota, fullRetry, true, false)
		case existingSession != nil:
			if existingSession.requests != nil {
				if ok, retry, _ := existingSession.requests.check(1, now); !ok {
					recordFailure(rejectReasonSessionQuota, retry, false, false)
				}
			}
			if existingSession.bytes != nil && precheckBytes > 0 {
				if ok, retry, _ := existingSession.bytes.check(precheckBytes, now); !ok {
					recordFailure(rejectReasonSessionQuota, retry, false, true)
				}
			}
		default:
			if ok, retry := checkFreshBucket(1, project.sessions.spec.requestsPerSec, project.sessions.spec.requestsBurst); !ok {
				recordFailure(rejectReasonSessionQuota, retry, false, false)
			}
			if precheckBytes > 0 {
				if ok, retry := checkFreshBucket(precheckBytes, project.sessions.spec.bytesPerSec, project.sessions.spec.bytesBurst); !ok {
					recordFailure(rejectReasonSessionQuota, retry, false, true)
				}
			}
		}
	}

	if rejected {
		return nil, subjectQuotaDecision{
			allowed:      false,
			retryAfter:   max(maxRetry, 1),
			reason:       primaryReason,
			tableFull:    tableFull,
			byteExceeded: byteExceeded,
		}
	}

	if checkSubject {
		if existingSubject == nil {
			existingSubject = project.subjects.insertLocked(subjectKey, now)
		}
		if existingSubject.requests != nil {
			existingSubject.requests.consume(1)
		}
		if existingSubject.bytes != nil && prechargeBytes > 0 {
			existingSubject.bytes.consume(prechargeBytes)
		}
		existingSubject.activeStreams++
	}

	if checkSession {
		if existingSession == nil {
			existingSession = project.sessions.insertLocked(sessionKey, now)
		}
		if existingSession.requests != nil {
			existingSession.requests.consume(1)
		}
		if existingSession.bytes != nil && prechargeBytes > 0 {
			existingSession.bytes.consume(prechargeBytes)
		}
		existingSession.activeStreams++
	}

	hasByteBudgets := (existingSubject != nil && existingSubject.bytes != nil) ||
		(existingSession != nil && existingSession.bytes != nil)

	return &subjectQuotaAttempt{
		limiter:        l,
		project:        project,
		subjectEntry:   existingSubject,
		sessionEntry:   existingSession,
		bytesCharged:   prechargeBytes,
		hasByteBudgets: hasByteBudgets,
	}, subjectQuotaDecision{allowed: true}
}

// allowDecoded atomically evaluates subject and session post-decode record
// budgets alongside the shared project rate limiter (allowShared). Over-quota
// subjects/sessions never invoke allowShared, and a rejected shared check never
// debits subject/session decoded buckets.
func (l *subjectQuotaLimiter) allowDecoded(
	projectID string,
	identity *VerifiedIngestIdentity,
	attempt *subjectQuotaAttempt,
	decoded *model.DecodedEnvelope,
	allowShared func() rateLimitDecision,
) (subjectQuotaDecision, rateLimitDecision) {
	runShared := func() rateLimitDecision {
		if allowShared == nil {
			return rateLimitDecision{allowed: true}
		}
		return allowShared()
	}

	if l == nil {
		return subjectQuotaDecision{allowed: true}, runShared()
	}
	project, ok := l.projects[projectID]
	if !ok {
		return subjectQuotaDecision{allowed: true}, runShared()
	}

	if authErr := validateSignedQuotaIdentity(projectID, project.requireSession, identity); authErr != nil {
		return subjectQuotaDecision{
			allowed:   false,
			authError: authErr,
		}, rateLimitDecision{allowed: true}
	}

	if decoded == nil || !project.hasPostDecode {
		return subjectQuotaDecision{allowed: true}, runShared()
	}

	checkSubject := project.subjects != nil && project.subjectPostDecode
	checkSession := project.sessions != nil && project.sessionPostDecode && identity.SessionID != ""
	if !checkSubject && !checkSession {
		return subjectQuotaDecision{allowed: true}, runShared()
	}

	subjectKey := subjectQuotaKey{
		issuer:    identity.Issuer,
		projectID: identity.ProjectID,
		subject:   identity.Subject,
	}
	sessionKey := sessionQuotaKey{
		issuer:    identity.Issuer,
		projectID: identity.ProjectID,
		subject:   identity.Subject,
		sessionID: identity.SessionID,
	}

	metricsCount := int64(len(decoded.Metrics))
	logsCount := int64(len(decoded.Logs))
	eventsCount := int64(len(decoded.Events))
	itemsCount := totalDecodedRecords(decoded)

	// Fixed lock order: project.mu (subjectQuotaLimiter) before shared
	// rateLimiter's per-project leaf mutex inside allowShared().
	project.mu.Lock()
	defer project.mu.Unlock()

	now := l.now()

	var (
		rejected      bool
		primaryReason string
		tableFull     bool
		maxRetry      int
		categories    []string
	)
	recordFailure := func(reason string, retry int, isTableFull bool, category string) {
		rejected = true
		clampedRetry := max(retry, 1)
		if primaryReason == "" {
			primaryReason = reason
			tableFull = isTableFull
			maxRetry = clampedRetry
		} else if tableFull {
			if isTableFull {
				maxRetry = max(maxRetry, clampedRetry)
			}
		} else {
			maxRetry = max(maxRetry, clampedRetry)
		}
		if category != "" && !slices.Contains(categories, category) {
			categories = append(categories, category)
		}
	}

	var subjectEntry *subjectQuotaEntry[subjectQuotaKey]
	if checkSubject {
		if attempt != nil && attempt.project == project && attempt.subjectEntry != nil {
			subjectEntry = attempt.subjectEntry
			subjectEntry.lastSeen = now
			project.subjects.moveToTailLocked(subjectEntry)
		} else {
			var fullRetry int
			subjectEntry, fullRetry = project.subjects.prepareLocked(subjectKey, now)
			if fullRetry > 0 {
				recordFailure(rejectReasonSubjectQuota, fullRetry, true, "")
			}
		}
		if !tableFull {
			checkDecodedQuotaTier(
				subjectEntry,
				project.subjects.spec,
				metricsCount, logsCount, eventsCount, itemsCount,
				now,
				rejectReasonSubjectQuota,
				recordFailure,
			)
		}
	}

	var sessionEntry *subjectQuotaEntry[sessionQuotaKey]
	if checkSession {
		var sessionTableFull bool
		if attempt != nil && attempt.project == project && attempt.sessionEntry != nil {
			sessionEntry = attempt.sessionEntry
			sessionEntry.lastSeen = now
			project.sessions.moveToTailLocked(sessionEntry)
		} else {
			var fullRetry int
			sessionEntry, fullRetry = project.sessions.prepareLocked(sessionKey, now)
			if fullRetry > 0 {
				sessionTableFull = true
				recordFailure(rejectReasonSessionQuota, fullRetry, true, "")
			}
		}
		if !sessionTableFull {
			checkDecodedQuotaTier(
				sessionEntry,
				project.sessions.spec,
				metricsCount, logsCount, eventsCount, itemsCount,
				now,
				rejectReasonSessionQuota,
				recordFailure,
			)
		}
	}

	if rejected {
		return subjectQuotaDecision{
			allowed:    false,
			retryAfter: max(maxRetry, 1),
			reason:     primaryReason,
			categories: categories,
			tableFull:  tableFull,
		}, rateLimitDecision{allowed: true}
	}

	sharedDecision := runShared()
	if !sharedDecision.allowed {
		return subjectQuotaDecision{allowed: true}, sharedDecision
	}

	if checkSubject {
		if subjectEntry == nil {
			subjectEntry = project.subjects.insertLocked(subjectKey, now)
		}
		consumeDecodedQuotaTier(subjectEntry, metricsCount, logsCount, eventsCount, itemsCount)
	}
	if checkSession {
		if sessionEntry == nil {
			sessionEntry = project.sessions.insertLocked(sessionKey, now)
		}
		consumeDecodedQuotaTier(sessionEntry, metricsCount, logsCount, eventsCount, itemsCount)
	}

	return subjectQuotaDecision{allowed: true}, sharedDecision
}

func checkDecodedQuotaTier[K comparable](
	entry *subjectQuotaEntry[K],
	spec subjectQuotaBucketSpec,
	metricsCount, logsCount, eventsCount, itemsCount int64,
	now time.Time,
	reason string,
	recordFailure func(reason string, retry int, isTableFull bool, category string),
) {
	if entry != nil {
		charges := []struct {
			bucket   *tokenBucket
			cost     int64
			category string
		}{
			{entry.metrics, metricsCount, "metric_bucket"},
			{entry.logs, logsCount, "log_item"},
			{entry.events, eventsCount, "error"},
			{entry.items, itemsCount, "transaction"},
		}
		for _, charge := range charges {
			if charge.bucket == nil || charge.cost <= 0 {
				continue
			}
			if ok, retry, _ := charge.bucket.check(charge.cost, now); !ok {
				recordFailure(reason, retry, false, charge.category)
			}
		}
		return
	}

	freshCharges := []struct {
		ratePerSec float64
		capacity   float64
		cost       int64
		category   string
	}{
		{spec.metricsPerSec, spec.metricsPerSec * ingestBurstSeconds, metricsCount, "metric_bucket"},
		{spec.logsPerSec, spec.logsPerSec * ingestBurstSeconds, logsCount, "log_item"},
		{spec.eventsPerMin / 60.0, spec.eventsPerMin, eventsCount, "error"},
		{spec.itemsPerSec, spec.itemsPerSec * ingestBurstSeconds, itemsCount, "transaction"},
	}
	for _, charge := range freshCharges {
		if charge.ratePerSec <= 0 || charge.cost <= 0 {
			continue
		}
		if ok, retry := checkFreshBucket(charge.cost, charge.ratePerSec, charge.capacity); !ok {
			recordFailure(reason, retry, false, charge.category)
		}
	}
}

func consumeDecodedQuotaTier[K comparable](
	entry *subjectQuotaEntry[K],
	metricsCount, logsCount, eventsCount, itemsCount int64,
) {
	if entry.metrics != nil {
		entry.metrics.consume(metricsCount)
	}
	if entry.logs != nil {
		entry.logs.consume(logsCount)
	}
	if entry.events != nil {
		entry.events.consume(eventsCount)
	}
	if entry.items != nil {
		entry.items.consume(itemsCount)
	}
}

func (a *subjectQuotaAttempt) wrapBody(body io.Reader) io.Reader {
	if a == nil || body == nil || !a.hasByteBudgets {
		return body
	}
	return &subjectMeteredReader{
		body:         body,
		attempt:      a,
		bytesCharged: a.bytesCharged,
	}
}

func (a *subjectQuotaAttempt) finish() {
	if a == nil || a.finished {
		return
	}
	a.finished = true
	if a.project == nil || (a.subjectEntry == nil && a.sessionEntry == nil) {
		return
	}

	a.project.mu.Lock()
	defer a.project.mu.Unlock()

	now := a.limiter.now()
	if a.subjectEntry != nil {
		if a.subjectEntry.activeStreams > 0 {
			a.subjectEntry.activeStreams--
		}
		a.subjectEntry.lastSeen = now
		if a.project.subjects != nil {
			a.project.subjects.moveToTailLocked(a.subjectEntry)
		}
	}
	if a.sessionEntry != nil {
		if a.sessionEntry.activeStreams > 0 {
			a.sessionEntry.activeStreams--
		}
		a.sessionEntry.lastSeen = now
		if a.project.sessions != nil {
			a.project.sessions.moveToTailLocked(a.sessionEntry)
		}
	}
}

func (a *subjectQuotaAttempt) reserveWireBytes(want int64) int64 {
	if a == nil || !a.hasByteBudgets || want <= 0 {
		return want
	}
	want = min(want, int64(ingestReadChunkBytes))

	a.project.mu.Lock()
	defer a.project.mu.Unlock()

	now := a.limiter.now()
	if a.subjectEntry != nil {
		a.subjectEntry.lastSeen = now
		if a.project.subjects != nil {
			a.project.subjects.moveToTailLocked(a.subjectEntry)
		}
	}
	if a.sessionEntry != nil {
		a.sessionEntry.lastSeen = now
		if a.project.sessions != nil {
			a.project.sessions.moveToTailLocked(a.sessionEntry)
		}
	}

	available := want
	if a.subjectEntry != nil && a.subjectEntry.bytes != nil {
		available = min(available, bucketAvailableTokens(a.subjectEntry.bytes, now))
	}
	if a.sessionEntry != nil && a.sessionEntry.bytes != nil {
		available = min(available, bucketAvailableTokens(a.sessionEntry.bytes, now))
	}
	if available <= 0 {
		return 0
	}

	if a.subjectEntry != nil && a.subjectEntry.bytes != nil {
		a.subjectEntry.bytes.consume(available)
	}
	if a.sessionEntry != nil && a.sessionEntry.bytes != nil {
		a.sessionEntry.bytes.consume(available)
	}
	return available
}

func (a *subjectQuotaAttempt) refundWireBytes(unused int64) {
	if a == nil || !a.hasByteBudgets || unused <= 0 {
		return
	}

	a.project.mu.Lock()
	defer a.project.mu.Unlock()

	now := a.limiter.now()
	if a.subjectEntry != nil && a.subjectEntry.bytes != nil {
		bucketRefundTokens(a.subjectEntry.bytes, unused, now)
	}
	if a.sessionEntry != nil && a.sessionEntry.bytes != nil {
		bucketRefundTokens(a.sessionEntry.bytes, unused, now)
	}
}

func (a *subjectQuotaAttempt) chargeWireBytes(delta int64) subjectQuotaDecision {
	if a == nil || !a.hasByteBudgets || delta <= 0 {
		return subjectQuotaDecision{allowed: true}
	}

	a.project.mu.Lock()
	defer a.project.mu.Unlock()

	now := a.limiter.now()
	if a.subjectEntry != nil {
		a.subjectEntry.lastSeen = now
		if a.project.subjects != nil {
			a.project.subjects.moveToTailLocked(a.subjectEntry)
		}
	}
	if a.sessionEntry != nil {
		a.sessionEntry.lastSeen = now
		if a.project.sessions != nil {
			a.project.sessions.moveToTailLocked(a.sessionEntry)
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

	if a.subjectEntry != nil && a.subjectEntry.bytes != nil {
		if ok, retry, _ := a.subjectEntry.bytes.check(delta, now); !ok {
			recordFailure(rejectReasonSubjectQuota, retry)
		}
	}
	if a.sessionEntry != nil && a.sessionEntry.bytes != nil {
		if ok, retry, _ := a.sessionEntry.bytes.check(delta, now); !ok {
			recordFailure(rejectReasonSessionQuota, retry)
		}
	}

	if rejected {
		return subjectQuotaDecision{
			allowed:      false,
			retryAfter:   max(maxRetry, 1),
			reason:       primaryReason,
			byteExceeded: true,
		}
	}

	if a.subjectEntry != nil && a.subjectEntry.bytes != nil {
		a.subjectEntry.bytes.consume(delta)
	}
	if a.sessionEntry != nil && a.sessionEntry.bytes != nil {
		a.sessionEntry.bytes.consume(delta)
	}
	return subjectQuotaDecision{allowed: true}
}

// subjectMeteredReader wraps a request body to charge streaming wire bytes as
// they arrive while avoiding double accounting for bytes pre-charged via
// Content-Length.
type subjectMeteredReader struct {
	body         io.Reader
	attempt      *subjectQuotaAttempt
	bytesRead    int64
	bytesCharged int64
	readWindow   int64
	eofSeen      bool
	limitErr     *subjectQuotaLimitError
}

func (r *subjectMeteredReader) Read(p []byte) (int, error) {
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
				r.limitErr = &subjectQuotaLimitError{decision: decision, bytesRead: r.bytesRead}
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

func (t *boundedSubjectTable[K]) prepareLocked(key K, now time.Time) (existing *subjectQuotaEntry[K], tableFullRetry int) {
	if entry, ok := t.entries[key]; ok {
		if entry.activeStreams == 0 && t.isExpired(entry, now) {
			t.removeLocked(entry)
			return nil, 0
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

func (t *boundedSubjectTable[K]) insertLocked(key K, now time.Time) *subjectQuotaEntry[K] {
	entry := &subjectQuotaEntry[K]{
		key:      key,
		lastSeen: now,
	}
	t.resetBucketsLocked(entry, now)
	t.entries[key] = entry
	t.appendTailLocked(entry)
	return entry
}

func (t *boundedSubjectTable[K]) resetBucketsLocked(entry *subjectQuotaEntry[K], now time.Time) {
	if t.spec.requestsPerSec > 0 {
		entry.requests = newTokenBucket(t.spec.requestsPerSec, t.spec.requestsBurst, now)
	} else {
		entry.requests = nil
	}
	if t.spec.bytesPerSec > 0 {
		entry.bytes = newTokenBucket(t.spec.bytesPerSec, t.spec.bytesBurst, now)
	} else {
		entry.bytes = nil
	}
	if t.spec.metricsPerSec > 0 {
		entry.metrics = newBurstBucket(t.spec.metricsPerSec, now)
	} else {
		entry.metrics = nil
	}
	if t.spec.logsPerSec > 0 {
		entry.logs = newBurstBucket(t.spec.logsPerSec, now)
	} else {
		entry.logs = nil
	}
	if t.spec.eventsPerMin > 0 {
		entry.events = newTokenBucket(t.spec.eventsPerMin/60.0, t.spec.eventsPerMin, now)
	} else {
		entry.events = nil
	}
	if t.spec.itemsPerSec > 0 {
		entry.items = newBurstBucket(t.spec.itemsPerSec, now)
	} else {
		entry.items = nil
	}
}

func (t *boundedSubjectTable[K]) isExpired(entry *subjectQuotaEntry[K], now time.Time) bool {
	return t.idleTTL > 0 && now.Sub(entry.lastSeen) >= t.idleTTL
}

func (t *boundedSubjectTable[K]) evictExpiredLocked(now time.Time) {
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

func (t *boundedSubjectTable[K]) retryAfterTableFullLocked(now time.Time) int {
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
		return min(max(seconds, 1), maxSubjectTableFullRetrySeconds)
	}
	return 1
}

func (t *boundedSubjectTable[K]) appendTailLocked(entry *subjectQuotaEntry[K]) {
	entry.prev = t.tail
	entry.next = nil
	if t.tail != nil {
		t.tail.next = entry
	} else {
		t.head = entry
	}
	t.tail = entry
}

func (t *boundedSubjectTable[K]) moveToTailLocked(entry *subjectQuotaEntry[K]) {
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

func (t *boundedSubjectTable[K]) removeLocked(entry *subjectQuotaEntry[K]) {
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

func (l *subjectQuotaLimiter) subjectTableLen(projectID string) int {
	if l == nil {
		return 0
	}
	project := l.projects[projectID]
	if project == nil {
		return 0
	}
	project.mu.Lock()
	defer project.mu.Unlock()
	if project.subjects == nil {
		return 0
	}
	return len(project.subjects.entries)
}

func (l *subjectQuotaLimiter) sessionTableLen(projectID string) int {
	if l == nil {
		return 0
	}
	project := l.projects[projectID]
	if project == nil {
		return 0
	}
	project.mu.Lock()
	defer project.mu.Unlock()
	if project.sessions == nil {
		return 0
	}
	return len(project.sessions.entries)
}

func (l *subjectQuotaLimiter) activeStreamCounts(projectID string) (subjects int, sessions int) {
	if l == nil {
		return 0, 0
	}
	project := l.projects[projectID]
	if project == nil {
		return 0, 0
	}
	project.mu.Lock()
	defer project.mu.Unlock()
	if project.subjects != nil {
		for _, entry := range project.subjects.entries {
			subjects += entry.activeStreams
		}
	}
	if project.sessions != nil {
		for _, entry := range project.sessions.entries {
			sessions += entry.activeStreams
		}
	}
	return subjects, sessions
}

func (s *Server) writeSubjectQuotaRejection(
	w http.ResponseWriter,
	projectID string,
	mode config.IngestPolicyMode,
	rejectedBytes int64,
	decision subjectQuotaDecision,
) {
	if decision.authError != nil {
		s.writeIngestAuthError(w, projectID, mode, rejectedBytes, decision.authError)
		return
	}
	s.droppedOnBackpressure.Add(1)
	s.recordIngestRejection(projectID, decision.reason, rejectedBytes)
	retry := max(decision.retryAfter, 1)
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	w.Header().Set("X-Sentry-Rate-Limits", decision.sentryHeader())
	writeJSONError(w, http.StatusTooManyRequests, decision.message())
}
