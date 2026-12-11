// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"log/slog"
	"net/http"
	"strconv"
	"sync"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

// Rejection reasons reported by per-project queue budget and retained storage
// quota enforcement.
const (
	rejectReasonProjectQueueBytes                   = "project_queue_bytes"
	rejectReasonProjectQueueEnvelopes               = "project_queue_envelopes"
	rejectReasonProjectStorageQuota                 = "project_storage_quota"
	rejectReasonProjectStorageAccountingUnavailable = "project_storage_accounting_unavailable"
)

type projectUsageProvider interface {
	ProjectRetainedBytes(projectID string) (int64, error)
}

type projectIsolationPolicy struct {
	projectID               string
	maxQueuedBytes          int64
	maxOutstandingEnvelopes int
	maxRetainedBytes        int64
	resumeRetainedBytes     int64
}

func (p projectIsolationPolicy) hasQueueBudget() bool {
	return p.maxQueuedBytes > 0 || p.maxOutstandingEnvelopes > 0
}

func (p projectIsolationPolicy) hasStorageQuota() bool {
	return p.maxRetainedBytes > 0
}

func (p projectIsolationPolicy) configured() bool {
	return p.hasQueueBudget() || p.hasStorageQuota()
}

type projectIsolationState struct {
	policy projectIsolationPolicy

	mu                   sync.Mutex
	queuedBytes          int64
	outstandingEnvelopes int
	pendingStorageBytes  int64
	sheddingStorage      bool
}

// projectIsolationSnapshot reports a point-in-time view of one project's
// isolation policy and live reservations for diagnostics and tests.
type projectIsolationSnapshot struct {
	Policy               projectIsolationPolicy
	QueuedBytes          int64
	OutstandingEnvelopes int
	PendingStorageBytes  int64
	SheddingStorage      bool
}

// projectIsolationReservation holds an active claim against a single project's
// queue budget and/or retained storage quota. Its release method is idempotent
// and safe to invoke from any exit path (enqueue failure, failed storage write,
// successful flush, or shutdown drain).
type projectIsolationReservation struct {
	state        *projectIsolationState
	queueBytes   int64
	envelopes    int
	storageBytes int64
	once         sync.Once
}

func (r *projectIsolationReservation) release() {
	if r == nil || r.state == nil {
		return
	}
	r.once.Do(func() {
		state := r.state
		state.mu.Lock()
		state.queuedBytes -= r.queueBytes
		if state.queuedBytes < 0 {
			state.queuedBytes = 0
		}
		state.outstandingEnvelopes -= r.envelopes
		if state.outstandingEnvelopes < 0 {
			state.outstandingEnvelopes = 0
		}
		state.pendingStorageBytes -= r.storageBytes
		if state.pendingStorageBytes < 0 {
			state.pendingStorageBytes = 0
		}
		state.mu.Unlock()
	})
}

// projectIsolationManager enforces per-project queue budgets and retained
// storage quotas using one validated policy per project. Unconfigured projects
// are absent from projects and incur zero locking overhead.
type projectIsolationManager struct {
	projects map[string]*projectIsolationState
	usage    projectUsageProvider
	logger   *slog.Logger
}

func newProjectIsolationManager(
	cfg *config.Config,
	usage projectUsageProvider,
	logger *slog.Logger,
) (*projectIsolationManager, error) {
	if cfg == nil {
		return &projectIsolationManager{
			projects: map[string]*projectIsolationState{},
			usage:    usage,
			logger:   slog.Default(),
		}, nil
	}
	if err := cfg.ValidateProjectIsolation(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}

	projects := make(map[string]*projectIsolationState)
	for _, project := range cfg.Projects {
		if project.System {
			continue
		}
		policy := projectIsolationPolicy{
			projectID:               project.ID,
			maxQueuedBytes:          project.QueueBudget.MaxQueuedBytes,
			maxOutstandingEnvelopes: project.QueueBudget.MaxOutstandingEnvelopes,
			maxRetainedBytes:        project.StorageQuota.MaxRetainedBytes,
			resumeRetainedBytes:     project.StorageQuota.EffectiveResumeRetainedBytes(),
		}
		if !policy.configured() {
			continue
		}
		projects[project.ID] = &projectIsolationState{policy: policy}
	}

	return &projectIsolationManager{
		projects: projects,
		usage:    usage,
		logger:   logger,
	}, nil
}

// ObserveCommitted updates a project's storage quota hysteresis state from its
// latest committed retained byte count.
func (m *projectIsolationManager) ObserveCommitted(projectID string, committedBytes int64) {
	if m == nil {
		return
	}
	state, ok := m.projects[projectID]
	if !ok || !state.policy.hasStorageQuota() {
		return
	}

	state.mu.Lock()
	shedding, changed := state.observeCommittedLocked(committedBytes)
	policy := state.policy
	state.mu.Unlock()

	if changed {
		m.logStorageTransition(policy, committedBytes, shedding)
	}
}

// refreshAll re-evaluates storage quota hysteresis for every quota-configured
// project from current committed usage.
func (m *projectIsolationManager) refreshAll() {
	if m == nil || m.usage == nil {
		return
	}
	for projectID, state := range m.projects {
		if !state.policy.hasStorageQuota() {
			continue
		}
		committedBytes, err := m.usage.ProjectRetainedBytes(projectID)
		if err != nil {
			continue
		}
		m.ObserveCommitted(projectID, committedBytes)
	}
}

func (m *projectIsolationManager) reserve(
	projectID string,
	queueBytes int64,
	storageBytes int64,
) (*projectIsolationReservation, string) {
	if m == nil {
		return nil, ""
	}
	state, ok := m.projects[projectID]
	if !ok {
		return nil, ""
	}
	if queueBytes < 0 {
		queueBytes = 0
	}
	if storageBytes < 0 {
		storageBytes = 0
	}

	state.mu.Lock()

	var (
		transitionLogged  bool
		transitionShed    bool
		transitionCurrent int64
	)

	if state.policy.hasStorageQuota() {
		if m.usage == nil {
			state.mu.Unlock()
			return nil, rejectReasonProjectStorageAccountingUnavailable
		}
		committedBytes, err := m.usage.ProjectRetainedBytes(projectID)
		if err != nil {
			state.mu.Unlock()
			return nil, rejectReasonProjectStorageAccountingUnavailable
		}
		shedding, changed := state.observeCommittedLocked(committedBytes)
		if changed {
			transitionLogged = true
			transitionShed = shedding
			transitionCurrent = committedBytes
		}
		if shedding {
			policy := state.policy
			state.mu.Unlock()
			if transitionLogged {
				m.logStorageTransition(policy, transitionCurrent, transitionShed)
			}
			return nil, rejectReasonProjectStorageQuota
		}
		if committedBytes+state.pendingStorageBytes >= state.policy.maxRetainedBytes ||
			committedBytes+state.pendingStorageBytes+storageBytes > state.policy.maxRetainedBytes {
			policy := state.policy
			state.mu.Unlock()
			if transitionLogged {
				m.logStorageTransition(policy, transitionCurrent, transitionShed)
			}
			return nil, rejectReasonProjectStorageQuota
		}
	}

	if state.policy.maxOutstandingEnvelopes > 0 && state.outstandingEnvelopes+1 > state.policy.maxOutstandingEnvelopes {
		policy := state.policy
		state.mu.Unlock()
		if transitionLogged {
			m.logStorageTransition(policy, transitionCurrent, transitionShed)
		}
		return nil, rejectReasonProjectQueueEnvelopes
	}
	if state.policy.maxQueuedBytes > 0 && state.queuedBytes+queueBytes > state.policy.maxQueuedBytes {
		policy := state.policy
		state.mu.Unlock()
		if transitionLogged {
			m.logStorageTransition(policy, transitionCurrent, transitionShed)
		}
		return nil, rejectReasonProjectQueueBytes
	}

	reservation := &projectIsolationReservation{state: state}
	if state.policy.hasQueueBudget() {
		state.queuedBytes += queueBytes
		state.outstandingEnvelopes++
		reservation.queueBytes = queueBytes
		reservation.envelopes = 1
	}
	if state.policy.hasStorageQuota() {
		state.pendingStorageBytes += storageBytes
		reservation.storageBytes = storageBytes
	}
	policy := state.policy
	state.mu.Unlock()

	if transitionLogged {
		m.logStorageTransition(policy, transitionCurrent, transitionShed)
	}
	return reservation, ""
}

func (m *projectIsolationManager) snapshot(projectID string) (projectIsolationSnapshot, bool) {
	if m == nil {
		return projectIsolationSnapshot{}, false
	}
	state, ok := m.projects[projectID]
	if !ok {
		return projectIsolationSnapshot{}, false
	}
	state.mu.Lock()
	snap := projectIsolationSnapshot{
		Policy:               state.policy,
		QueuedBytes:          state.queuedBytes,
		OutstandingEnvelopes: state.outstandingEnvelopes,
		PendingStorageBytes:  state.pendingStorageBytes,
		SheddingStorage:      state.sheddingStorage,
	}
	state.mu.Unlock()
	return snap, true
}

func (s *projectIsolationState) observeCommittedLocked(committedBytes int64) (shedding bool, changed bool) {
	if !s.policy.hasStorageQuota() {
		return false, false
	}
	if committedBytes < 0 {
		committedBytes = 0
	}
	wasShedding := s.sheddingStorage
	nextShedding := wasShedding
	switch {
	case !wasShedding && committedBytes >= s.policy.maxRetainedBytes:
		nextShedding = true
	case wasShedding && (committedBytes < s.policy.resumeRetainedBytes || committedBytes == 0):
		nextShedding = false
	}
	s.sheddingStorage = nextShedding
	return nextShedding, nextShedding != wasShedding
}

func (m *projectIsolationManager) logStorageTransition(policy projectIsolationPolicy, retainedBytes int64, shedding bool) {
	if m.logger == nil {
		return
	}
	if shedding {
		m.logger.Warn("project storage quota exhausted; shedding project ingest",
			"project_id", policy.projectID,
			"retained_bytes", retainedBytes,
			"max_retained_bytes", policy.maxRetainedBytes,
			"resume_retained_bytes", policy.resumeRetainedBytes,
		)
		return
	}
	m.logger.Info("project retained usage below resume threshold; resuming project ingest",
		"project_id", policy.projectID,
		"retained_bytes", retainedBytes,
		"max_retained_bytes", policy.maxRetainedBytes,
		"resume_retained_bytes", policy.resumeRetainedBytes,
	)
}

func (s *Server) reserveProjectIsolation(
	w http.ResponseWriter,
	projectID string,
	decoded *model.DecodedEnvelope,
	envelopeBytes int64,
) (*projectIsolationReservation, bool) {
	if s.projectIsolation == nil {
		return nil, true
	}
	queueBytes := max(envelopeBytes, storage.EnvelopeQueueBytes(decoded))
	storageBytes := storage.EstimateEnvelopeRetainedBytes(decoded)

	reservation, reason := s.projectIsolation.reserve(projectID, queueBytes, storageBytes)
	if reason == "" {
		return reservation, true
	}

	s.droppedOnBackpressure.Add(1)
	s.rejectEnvelope(reason)
	writeProjectIsolationRejection(w, reason)
	return nil, false
}

func (s *Server) refreshProjectStorageQuotas() {
	if s == nil || s.projectIsolation == nil {
		return
	}
	s.projectIsolation.refreshAll()
}

func writeProjectIsolationRejection(w http.ResponseWriter, reason string) {
	retrySeconds := queueBackpressureRetrySeconds
	message := "project queue budget exhausted"
	switch reason {
	case rejectReasonProjectQueueBytes:
		retrySeconds = queueBackpressureRetrySeconds
		message = "project queue byte budget exhausted"
	case rejectReasonProjectQueueEnvelopes:
		retrySeconds = queueBackpressureRetrySeconds
		message = "project queue envelope budget exhausted"
	case rejectReasonProjectStorageQuota:
		retrySeconds = diskBackpressureRetrySeconds
		message = "project storage quota exhausted"
	case rejectReasonProjectStorageAccountingUnavailable:
		retrySeconds = diskBackpressureRetrySeconds
		message = "project storage quota accounting unavailable"
	}

	retryHeader := strconv.Itoa(retrySeconds)
	w.Header().Set("Retry-After", retryHeader)
	w.Header().Set("X-Sentry-Rate-Limits", retryHeader+"::project")
	writeJSONError(w, http.StatusTooManyRequests, message)
}
