// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	// MaxIncidentControlReasonBytes bounds incident_control.pause_reason and
	// incident_control.blocked_subjects[].reason.
	MaxIncidentControlReasonBytes = 128

	// MaxIncidentControlSubjectBytes bounds incident_control.blocked_subjects[].subject,
	// matching signed ingest token subject validation.
	MaxIncidentControlSubjectBytes = 256
)

// ProjectIncidentControlConfig configures operator pause and temporary
// verified-sender blocks for a single project.
type ProjectIncidentControlConfig struct {
	Paused          bool                 `yaml:"paused"`
	PauseUntil      string               `yaml:"pause_until"`
	PauseReason     string               `yaml:"pause_reason"`
	BlockedSubjects []BlockedSubjectRule `yaml:"blocked_subjects"`

	hasPauseUntil    bool
	parsedPauseUntil time.Time
}

// BlockedSubjectRule temporarily blocks a verified (issuer, subject) sender on
// a signed project until Until (RFC3339).
type BlockedSubjectRule struct {
	Issuer  string `yaml:"issuer"`
	Subject string `yaml:"subject"`
	Until   string `yaml:"until"`
	Reason  string `yaml:"reason"`

	parsedUntil time.Time
}

// Configured reports whether any incident_control field is populated.
func (c ProjectIncidentControlConfig) Configured() bool {
	return c.Paused ||
		c.PauseUntil != "" ||
		c.PauseReason != "" ||
		len(c.BlockedSubjects) > 0
}

// ParsedPauseUntil returns the parsed UTC pause_until timestamp and whether
// pause_until was configured.
func (c ProjectIncidentControlConfig) ParsedPauseUntil() (time.Time, bool) {
	return c.parsedPauseUntil, c.hasPauseUntil
}

// ParsedUntil returns the parsed UTC expiry timestamp for the blocked sender rule.
func (r BlockedSubjectRule) ParsedUntil() time.Time {
	return r.parsedUntil
}

// ValidateIncidentControl validates a project's incident_control settings and
// parses RFC3339 timestamps normalized to UTC. Already-expired valid RFC3339
// timestamps are accepted so a server restart after an incident block expires
// boots cleanly and resumes normal admission.
func ValidateIncidentControl(prefix string, project *ProjectConfig) []error {
	if project == nil {
		return nil
	}

	control := &project.IncidentControl
	control.hasPauseUntil = false
	control.parsedPauseUntil = time.Time{}

	if project.System {
		if control.Configured() {
			return []error{fmt.Errorf("%s: incident_control cannot be configured on the reserved system project", prefix)}
		}
		return nil
	}

	var errs []error

	if control.PauseUntil != "" {
		if !control.Paused {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_until requires incident_control.paused to be true", prefix))
		}
		parsed, err := time.Parse(time.RFC3339Nano, control.PauseUntil)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_until %q must be a valid RFC3339 timestamp", prefix, control.PauseUntil))
		} else {
			control.hasPauseUntil = true
			control.parsedPauseUntil = parsed.UTC()
		}
	}

	if control.PauseReason != "" {
		if !control.Paused {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_reason requires incident_control.paused to be true", prefix))
		}
		if len(control.PauseReason) > MaxIncidentControlReasonBytes {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_reason exceeds maximum length of %d bytes", prefix, MaxIncidentControlReasonBytes))
		}
		if hasControlChars(control.PauseReason) {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_reason must not contain control characters", prefix))
		}
	}

	if len(control.BlockedSubjects) == 0 {
		return errs
	}

	mode := project.EffectiveIngestMode()
	if mode != IngestPolicyModeSigned {
		errs = append(errs, fmt.Errorf("%s: incident_control.blocked_subjects requires ingest_policy.mode: %q", prefix, IngestPolicyModeSigned))
	}

	configuredIssuers := make(map[string]struct{}, len(project.IngestPolicy.Issuers))
	for _, issuer := range project.IngestPolicy.Issuers {
		if id := strings.TrimSpace(issuer.ID); id != "" {
			configuredIssuers[id] = struct{}{}
		}
	}

	type blockedSubjectKey struct {
		issuer  string
		subject string
	}
	seenSubjects := make(map[blockedSubjectKey]struct{}, len(control.BlockedSubjects))

	for index := range control.BlockedSubjects {
		rule := &control.BlockedSubjects[index]
		rule.parsedUntil = time.Time{}
		rulePrefix := fmt.Sprintf("%s: incident_control.blocked_subjects[%d]", prefix, index)

		if strings.TrimSpace(rule.Issuer) == "" {
			errs = append(errs, fmt.Errorf("%s.issuer is required", rulePrefix))
		} else if hasWhitespaceOrControl(rule.Issuer) {
			errs = append(errs, fmt.Errorf("%s.issuer must not contain whitespace or control characters", rulePrefix))
		} else if mode == IngestPolicyModeSigned {
			if _, ok := configuredIssuers[rule.Issuer]; !ok {
				errs = append(errs, fmt.Errorf("%s.issuer %q is not a configured ingest_policy issuer on this project", rulePrefix, rule.Issuer))
			}
		}

		if rule.Subject == "" {
			errs = append(errs, fmt.Errorf("%s.subject is required", rulePrefix))
		} else {
			if len(rule.Subject) > MaxIncidentControlSubjectBytes {
				errs = append(errs, fmt.Errorf("%s.subject exceeds maximum length of %d bytes", rulePrefix, MaxIncidentControlSubjectBytes))
			}
			if strings.TrimSpace(rule.Subject) != rule.Subject {
				errs = append(errs, fmt.Errorf("%s.subject must not have leading or trailing whitespace", rulePrefix))
			}
			if hasControlChars(rule.Subject) {
				errs = append(errs, fmt.Errorf("%s.subject must not contain control characters", rulePrefix))
			}
		}

		if rule.Issuer != "" && rule.Subject != "" {
			key := blockedSubjectKey{
				issuer:  rule.Issuer,
				subject: rule.Subject,
			}
			if _, exists := seenSubjects[key]; exists {
				errs = append(errs, fmt.Errorf("%s: duplicate (issuer, subject) rule for issuer %q", rulePrefix, rule.Issuer))
			}
			seenSubjects[key] = struct{}{}
		}

		if rule.Until == "" {
			errs = append(errs, fmt.Errorf("%s.until is required", rulePrefix))
		} else {
			parsed, err := time.Parse(time.RFC3339Nano, rule.Until)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s.until %q must be a valid RFC3339 timestamp", rulePrefix, rule.Until))
			} else {
				rule.parsedUntil = parsed.UTC()
			}
		}

		if rule.Reason != "" {
			if len(rule.Reason) > MaxIncidentControlReasonBytes {
				errs = append(errs, fmt.Errorf("%s.reason exceeds maximum length of %d bytes", rulePrefix, MaxIncidentControlReasonBytes))
			}
			if hasControlChars(rule.Reason) {
				errs = append(errs, fmt.Errorf("%s.reason must not contain control characters", rulePrefix))
			}
		}
	}

	return errs
}

func hasControlChars(value string) bool {
	return strings.ContainsFunc(value, unicode.IsControl)
}
