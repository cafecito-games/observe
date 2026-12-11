// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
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
		parsed, err := parseStrictRFC3339UTC(control.PauseUntil)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: incident_control.pause_until %q must be a valid RFC3339 timestamp", prefix, control.PauseUntil))
		} else {
			control.hasPauseUntil = true
			control.parsedPauseUntil = parsed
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
			parsed, err := parseStrictRFC3339UTC(rule.Until)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s.until %q must be a valid RFC3339 timestamp", rulePrefix, rule.Until))
			} else {
				rule.parsedUntil = parsed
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

var strictRFC3339Pattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$`)

// parseStrictRFC3339UTC enforces RFC 3339 section 5.6 syntax strictly
// (uppercase T/Z, period-only fractional seconds up to nanoseconds, and
// timezone offsets within 00..23 hours and 00..59 minutes) so Go's time.Parse
// fallback parser cannot accept comma fractions or out-of-range offsets.
func parseStrictRFC3339UTC(raw string) (time.Time, error) {
	if !strictRFC3339Pattern.MatchString(raw) {
		return time.Time{}, fmt.Errorf("invalid RFC3339 timestamp %q", raw)
	}
	if raw[len(raw)-1] != 'Z' {
		suffix := raw[len(raw)-6:]
		hour := int(suffix[1]-'0')*10 + int(suffix[2]-'0')
		minute := int(suffix[4]-'0')*10 + int(suffix[5]-'0')
		if hour > 23 || minute > 59 {
			return time.Time{}, fmt.Errorf("out-of-range RFC3339 timezone offset in %q", raw)
		}
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

// validateIncidentControlYAML inspects the raw YAML AST for
// projects[].incident_control so explicitly empty or null pause_until values
// (e.g. `pause_until: ""` or `pause_until: null`) fail closed rather than
// silently degrading a time-bounded pause into an indefinite pause.
func validateIncidentControlYAML(data []byte) error {
	var doc yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("parse config yaml: %w", err)
	}

	root := derefYAMLAlias(&doc)
	if root == nil {
		return nil
	}
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil
		}
		root = derefYAMLAlias(root.Content[0])
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}

	projectsNode, ok := lookupYAMLMappingValue(root, "projects", make(map[*yaml.Node]struct{}))
	if !ok {
		return nil
	}
	projectsNode = derefYAMLAlias(projectsNode)
	if projectsNode == nil || projectsNode.Kind != yaml.SequenceNode {
		return nil
	}

	var errs []error
	for projectIndex, rawProject := range projectsNode.Content {
		projectNode := derefYAMLAlias(rawProject)
		if projectNode == nil || projectNode.Kind != yaml.MappingNode {
			continue
		}

		controlNode, present := lookupYAMLMappingValue(projectNode, "incident_control", make(map[*yaml.Node]struct{}))
		if !present {
			continue
		}
		controlNode = derefYAMLAlias(controlNode)
		if controlNode == nil || controlNode.Kind != yaml.MappingNode {
			continue
		}

		pauseUntilNode, hasPauseUntil := lookupYAMLMappingValue(controlNode, "pause_until", make(map[*yaml.Node]struct{}))
		if !hasPauseUntil {
			continue
		}
		pauseUntilNode = derefYAMLAlias(pauseUntilNode)
		if pauseUntilNode == nil ||
			pauseUntilNode.Kind != yaml.ScalarNode ||
			pauseUntilNode.ShortTag() == "!!null" ||
			pauseUntilNode.Value == "" {
			errs = append(errs, fmt.Errorf(
				"projects[%d]: incident_control.pause_until must be a non-empty valid RFC3339 timestamp when set (omit pause_until for an indefinite pause)",
				projectIndex,
			))
		}
	}

	return errors.Join(errs...)
}

func hasControlChars(value string) bool {
	return strings.ContainsFunc(value, unicode.IsControl)
}
