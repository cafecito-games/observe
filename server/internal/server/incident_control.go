// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
)

const (
	defaultProjectPauseRetrySeconds = 60
	minProjectPauseRetrySeconds     = 1
	maxProjectPauseRetrySeconds     = 300

	projectPausedMessage = "project ingestion is paused"
	senderBlockedMessage = "sender is temporarily blocked"
)

// WithIncidentControlClock overrides the clock used for incident-control pause
// and blocked-sender expiry evaluation (primarily for deterministic tests).
func WithIncidentControlClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.incidentControlClock = clock
		}
	}
}

type blockedSenderKey struct {
	issuer  string
	subject string
}

type compiledProjectIncidentControl struct {
	projectID       string
	paused          bool
	hasPauseUntil   bool
	pauseUntil      time.Time
	pauseReason     string
	blockedSubjects map[blockedSenderKey]time.Time
}

type projectPauseDecision struct {
	retryAfter int
}

type incidentController struct {
	clock    func() time.Time
	order    []string
	projects map[string]compiledProjectIncidentControl
}

func newIncidentController(cfg *config.Config, clock func() time.Time) (*incidentController, error) {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if cfg == nil {
		return &incidentController{
			clock:    clock,
			projects: make(map[string]compiledProjectIncidentControl),
		}, nil
	}

	var errs []error
	projects := make(map[string]compiledProjectIncidentControl)
	var order []string
	for index := range cfg.Projects {
		projectCopy := cfg.Projects[index]
		projectCopy.IncidentControl.BlockedSubjects = slices.Clone(projectCopy.IncidentControl.BlockedSubjects)

		prefix := fmt.Sprintf("projects[%d] (%s)", index, projectCopy.ID)
		if validationErrs := config.ValidateIncidentControl(prefix, &projectCopy); len(validationErrs) > 0 {
			errs = append(errs, validationErrs...)
			continue
		}

		control := projectCopy.IncidentControl
		if !control.Configured() {
			continue
		}

		pauseUntil, hasPauseUntil := control.ParsedPauseUntil()
		compiled := compiledProjectIncidentControl{
			projectID:     projectCopy.ID,
			paused:        control.Paused,
			hasPauseUntil: hasPauseUntil,
			pauseUntil:    pauseUntil,
			pauseReason:   control.PauseReason,
		}
		if len(control.BlockedSubjects) > 0 {
			compiled.blockedSubjects = make(map[blockedSenderKey]time.Time, len(control.BlockedSubjects))
			for _, rule := range control.BlockedSubjects {
				key := blockedSenderKey{
					issuer:  rule.Issuer,
					subject: rule.Subject,
				}
				compiled.blockedSubjects[key] = rule.ParsedUntil()
			}
		}

		projects[projectCopy.ID] = compiled
		order = append(order, projectCopy.ID)
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &incidentController{
		clock:    clock,
		order:    order,
		projects: projects,
	}, nil
}

func (c *incidentController) checkProjectPaused(projectID string) (projectPauseDecision, bool) {
	if c == nil {
		return projectPauseDecision{}, false
	}
	rule, ok := c.projects[projectID]
	if !ok || !rule.paused {
		return projectPauseDecision{}, false
	}
	now := c.clock().UTC()
	if rule.hasPauseUntil && !now.Before(rule.pauseUntil) {
		return projectPauseDecision{}, false
	}
	return projectPauseDecision{
		retryAfter: projectPauseRetryAfter(now, rule.pauseUntil, rule.hasPauseUntil),
	}, true
}

func (c *incidentController) isSenderBlocked(projectID string, identity *VerifiedIngestIdentity) bool {
	if c == nil || identity == nil || identity.Mode != config.IngestPolicyModeSigned {
		return false
	}
	rule, ok := c.projects[projectID]
	if !ok || len(rule.blockedSubjects) == 0 {
		return false
	}
	until, blocked := rule.blockedSubjects[blockedSenderKey{
		issuer:  identity.Issuer,
		subject: identity.Subject,
	}]
	if !blocked {
		return false
	}
	return c.clock().UTC().Before(until)
}

func (c *incidentController) logStartupAudit(logger *slog.Logger) {
	if c == nil || logger == nil || len(c.order) == 0 {
		return
	}
	now := c.clock().UTC()
	for _, projectID := range c.order {
		rule, ok := c.projects[projectID]
		if !ok {
			continue
		}
		pauseActive := rule.paused && (!rule.hasPauseUntil || now.Before(rule.pauseUntil))
		activeBlocked := 0
		expiredBlocked := 0
		for _, until := range rule.blockedSubjects {
			if now.Before(until) {
				activeBlocked++
			} else {
				expiredBlocked++
			}
		}

		// Never log raw Subject strings, tokens, Authorization headers, or client IPs.
		attrs := make([]any, 0, 12)
		attrs = append(attrs,
			"project_id", projectID,
			"paused", pauseActive,
		)
		if rule.hasPauseUntil {
			attrs = append(attrs, "pause_until", rule.pauseUntil.Format(time.RFC3339Nano))
		}
		if rule.pauseReason != "" {
			attrs = append(attrs, "pause_reason", rule.pauseReason)
		}
		attrs = append(attrs,
			"active_blocked_subjects", activeBlocked,
			"expired_blocked_subjects", expiredBlocked,
		)

		if pauseActive || activeBlocked > 0 {
			logger.Warn("project incident control active", attrs...)
		} else {
			logger.Info("project incident control configured with expired rules only", attrs...)
		}
	}
}

func projectPauseRetryAfter(now, pauseUntil time.Time, hasPauseUntil bool) int {
	if !hasPauseUntil {
		return defaultProjectPauseRetrySeconds
	}
	remaining := pauseUntil.Sub(now)
	if remaining <= 0 {
		return minProjectPauseRetrySeconds
	}
	if remaining >= maxProjectPauseRetrySeconds*time.Second {
		return maxProjectPauseRetrySeconds
	}
	seconds := int((remaining + time.Second - 1) / time.Second)
	if seconds < minProjectPauseRetrySeconds {
		return minProjectPauseRetrySeconds
	}
	if seconds > maxProjectPauseRetrySeconds {
		return maxProjectPauseRetrySeconds
	}
	return seconds
}

func (s *Server) writeProjectPausedRejection(w http.ResponseWriter, projectID string, rejectedBytes int64, decision projectPauseDecision) {
	s.recordIngestRejection(projectID, rejectReasonProjectPaused, rejectedBytes)
	// Never log credentials, subjects, headers, query parameters, or client IP addresses.
	if s.logger != nil {
		s.logger.Debug(
			"rejected ingest request for paused project",
			"project_id", projectID,
			"reason", rejectReasonProjectPaused,
			"status", http.StatusServiceUnavailable,
			"retry_after", decision.retryAfter,
		)
	}
	retry := strconv.Itoa(decision.retryAfter)
	w.Header().Set("Retry-After", retry)
	w.Header().Set("X-Sentry-Rate-Limits", retry+"::project")
	writeJSONError(w, http.StatusServiceUnavailable, projectPausedMessage)
}

func (s *Server) writeSenderBlockedRejection(w http.ResponseWriter, projectID string, rejectedBytes int64) {
	s.recordIngestRejection(projectID, rejectReasonSenderBlocked, rejectedBytes)
	// Never log raw Subject strings, tokens, Authorization headers, or client IP addresses.
	if s.logger != nil {
		s.logger.Debug(
			"rejected ingest request for blocked verified sender",
			"project_id", projectID,
			"reason", rejectReasonSenderBlocked,
			"status", http.StatusForbidden,
		)
	}
	writeJSONError(w, http.StatusForbidden, senderBlockedMessage)
}
