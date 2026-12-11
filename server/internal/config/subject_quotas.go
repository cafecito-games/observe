// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultSubjectQuotaBurstSeconds scales per-second subject and session
	// pre-decode budgets into burst capacity when an explicit burst is omitted,
	// matching DefaultIngressBurstSeconds and the post-decode limiter's burst window.
	DefaultSubjectQuotaBurstSeconds = DefaultIngressBurstSeconds

	// DefaultSubjectQuotaMaxSubjects bounds how many distinct subject entries
	// are tracked per project when any subject budget is configured and
	// max_subjects is omitted.
	DefaultSubjectQuotaMaxSubjects = 10000

	// DefaultSubjectQuotaMaxSessions bounds how many distinct session entries
	// are tracked per project when any session budget is configured and
	// max_sessions is omitted.
	DefaultSubjectQuotaMaxSessions = 10000

	// DefaultSubjectQuotaIdleTTL is how long an inactive subject or session
	// entry stays tracked before becoming eligible for idle expiry when
	// idle_ttl is omitted.
	DefaultSubjectQuotaIdleTTL = 15 * time.Minute
)

// ProjectSubjectQuotasConfig configures optional bounded per-subject and
// per-session ingestion quotas for a signed project.
type ProjectSubjectQuotasConfig struct {
	// Per-subject (keyed by (issuer, project_id, sub)) pre-decode budgets.
	RequestsPerSec int   `yaml:"requests_per_sec"`
	RequestsBurst  int   `yaml:"requests_burst"`
	BytesPerSec    int64 `yaml:"bytes_per_sec"`
	BytesBurst     int64 `yaml:"bytes_burst"`

	// Per-subject post-decode category record budgets.
	MetricsPerSec int `yaml:"metrics_per_sec"`
	LogsPerSec    int `yaml:"logs_per_sec"`
	EventsPerMin  int `yaml:"events_per_min"`
	ItemsPerSec   int `yaml:"items_per_sec"`

	// Per-session (keyed by (issuer, project_id, sub, sid)) budgets.
	SessionRequestsPerSec int   `yaml:"session_requests_per_sec"`
	SessionRequestsBurst  int   `yaml:"session_requests_burst"`
	SessionBytesPerSec    int64 `yaml:"session_bytes_per_sec"`
	SessionBytesBurst     int64 `yaml:"session_bytes_burst"`
	SessionMetricsPerSec  int   `yaml:"session_metrics_per_sec"`
	SessionLogsPerSec     int   `yaml:"session_logs_per_sec"`
	SessionEventsPerMin   int   `yaml:"session_events_per_min"`
	SessionItemsPerSec    int   `yaml:"session_items_per_sec"`
	RequireSession        bool  `yaml:"require_session"`

	// Bounded in-memory tracking tables.
	MaxSubjects int           `yaml:"max_subjects"`
	MaxSessions int           `yaml:"max_sessions"`
	IdleTTL     time.Duration `yaml:"idle_ttl"`

	explicitlyConfigured bool
}

// markExplicitSubjectQuotasYAML marks projects whose YAML mapping explicitly
// includes a subject_quotas key (including zero-valued, empty, or null blocks
// and keys introduced via YAML merges or aliases) so non-signed projects fail
// closed while leaving standard yaml.v3 decoding (KnownFields, anchors, and
// cross-mapping aliases) untouched.
func markExplicitSubjectQuotasYAML(data []byte, cfg *Config) {
	if cfg == nil {
		return
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return
	}
	root := derefSubjectQuotaYAMLNode(doc.Content[0])
	if root == nil || root.Kind != yaml.MappingNode {
		return
	}
	projectsNode := findSubjectQuotaYAMLValue(root, "projects", make(map[*yaml.Node]bool))
	if projectsNode == nil || projectsNode.Kind != yaml.SequenceNode {
		return
	}
	for index, elem := range projectsNode.Content {
		if index >= len(cfg.Projects) {
			break
		}
		projNode := derefSubjectQuotaYAMLNode(elem)
		if projNode == nil || projNode.Kind != yaml.MappingNode {
			continue
		}
		if hasSubjectQuotaYAMLKey(projNode, "subject_quotas", make(map[*yaml.Node]bool)) {
			cfg.Projects[index].SubjectQuotas.explicitlyConfigured = true
		}
	}
}

func derefSubjectQuotaYAMLNode(node *yaml.Node) *yaml.Node {
	visited := make(map[*yaml.Node]bool)
	for node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		if visited[node] {
			return nil
		}
		visited[node] = true
		node = node.Alias
	}
	return node
}

func findSubjectQuotaYAMLValue(mapping *yaml.Node, key string, visited map[*yaml.Node]bool) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode || visited[mapping] {
		return nil
	}
	visited[mapping] = true

	// Direct keys take precedence over merged keys per YAML merge semantics.
	for idx := 0; idx+1 < len(mapping.Content); idx += 2 {
		k := derefSubjectQuotaYAMLNode(mapping.Content[idx])
		if k != nil && k.Kind == yaml.ScalarNode && k.Value == key && k.Tag != "!!merge" {
			return derefSubjectQuotaYAMLNode(mapping.Content[idx+1])
		}
	}
	for idx := 0; idx+1 < len(mapping.Content); idx += 2 {
		k := derefSubjectQuotaYAMLNode(mapping.Content[idx])
		if k != nil && k.Kind == yaml.ScalarNode && k.Tag == "!!merge" && k.Value == "<<" {
			merged := derefSubjectQuotaYAMLNode(mapping.Content[idx+1])
			if merged == nil {
				continue
			}
			if merged.Kind == yaml.MappingNode {
				if val := findSubjectQuotaYAMLValue(merged, key, visited); val != nil {
					return val
				}
			}
			if merged.Kind == yaml.SequenceNode {
				for _, item := range merged.Content {
					if val := findSubjectQuotaYAMLValue(derefSubjectQuotaYAMLNode(item), key, visited); val != nil {
						return val
					}
				}
			}
		}
	}
	return nil
}

func hasSubjectQuotaYAMLKey(mapping *yaml.Node, key string, visited map[*yaml.Node]bool) bool {
	if mapping == nil || mapping.Kind != yaml.MappingNode || visited[mapping] {
		return false
	}
	visited[mapping] = true

	for idx := 0; idx+1 < len(mapping.Content); idx += 2 {
		k := derefSubjectQuotaYAMLNode(mapping.Content[idx])
		if k == nil {
			continue
		}
		if k.Kind == yaml.ScalarNode && k.Value == key && k.Tag != "!!merge" {
			return true
		}
		if k.Kind == yaml.ScalarNode && k.Tag == "!!merge" && k.Value == "<<" {
			merged := derefSubjectQuotaYAMLNode(mapping.Content[idx+1])
			if merged == nil {
				continue
			}
			if merged.Kind == yaml.MappingNode && hasSubjectQuotaYAMLKey(merged, key, visited) {
				return true
			}
			if merged.Kind == yaml.SequenceNode {
				for _, item := range merged.Content {
					if hasSubjectQuotaYAMLKey(derefSubjectQuotaYAMLNode(item), key, visited) {
						return true
					}
				}
			}
		}
	}
	return false
}

// HasAnySetting reports whether subject_quotas was explicitly configured in
// YAML or has any non-zero field set programmatically.
func (c ProjectSubjectQuotasConfig) HasAnySetting() bool {
	return c.explicitlyConfigured || c != (ProjectSubjectQuotasConfig{})
}

// SubjectPreDecodeConfigured reports whether any per-subject pre-decode budget is enabled.
func (c ProjectSubjectQuotasConfig) SubjectPreDecodeConfigured() bool {
	return c.RequestsPerSec > 0 || c.BytesPerSec > 0
}

// SubjectPostDecodeConfigured reports whether any per-subject post-decode record budget is enabled.
func (c ProjectSubjectQuotasConfig) SubjectPostDecodeConfigured() bool {
	return c.MetricsPerSec > 0 || c.LogsPerSec > 0 || c.EventsPerMin > 0 || c.ItemsPerSec > 0
}

// SubjectConfigured reports whether any per-subject budget is enabled.
func (c ProjectSubjectQuotasConfig) SubjectConfigured() bool {
	return c.SubjectPreDecodeConfigured() || c.SubjectPostDecodeConfigured()
}

// SessionPreDecodeConfigured reports whether any per-session pre-decode budget is enabled.
func (c ProjectSubjectQuotasConfig) SessionPreDecodeConfigured() bool {
	return c.SessionRequestsPerSec > 0 || c.SessionBytesPerSec > 0
}

// SessionPostDecodeConfigured reports whether any per-session post-decode record budget is enabled.
func (c ProjectSubjectQuotasConfig) SessionPostDecodeConfigured() bool {
	return c.SessionMetricsPerSec > 0 || c.SessionLogsPerSec > 0 || c.SessionEventsPerMin > 0 || c.SessionItemsPerSec > 0
}

// SessionConfigured reports whether any per-session budget is enabled.
func (c ProjectSubjectQuotasConfig) SessionConfigured() bool {
	return c.SessionPreDecodeConfigured() || c.SessionPostDecodeConfigured()
}

// BudgetsConfigured reports whether any per-subject or per-session budget is enabled.
func (c ProjectSubjectQuotasConfig) BudgetsConfigured() bool {
	return c.SubjectConfigured() || c.SessionConfigured()
}

// Configured reports whether any subject quota enforcement (budgets or require_session) is enabled.
func (c ProjectSubjectQuotasConfig) Configured() bool {
	return c.BudgetsConfigured() || c.RequireSession
}

// EffectiveRequestsBurst returns the per-subject request burst capacity.
func (c ProjectSubjectQuotasConfig) EffectiveRequestsBurst() int {
	if c.RequestsPerSec <= 0 {
		return 0
	}
	if c.RequestsBurst > 0 {
		return c.RequestsBurst
	}
	return multiplyIntCapped(c.RequestsPerSec, DefaultSubjectQuotaBurstSeconds)
}

// EffectiveBytesBurst returns the per-subject wire-byte burst capacity.
func (c ProjectSubjectQuotasConfig) EffectiveBytesBurst() int64 {
	if c.BytesPerSec <= 0 {
		return 0
	}
	if c.BytesBurst > 0 {
		return c.BytesBurst
	}
	return multiplyInt64Capped(c.BytesPerSec, DefaultSubjectQuotaBurstSeconds)
}

// EffectiveSessionRequestsBurst returns the per-session request burst capacity.
func (c ProjectSubjectQuotasConfig) EffectiveSessionRequestsBurst() int {
	if c.SessionRequestsPerSec <= 0 {
		return 0
	}
	if c.SessionRequestsBurst > 0 {
		return c.SessionRequestsBurst
	}
	return multiplyIntCapped(c.SessionRequestsPerSec, DefaultSubjectQuotaBurstSeconds)
}

// EffectiveSessionBytesBurst returns the per-session wire-byte burst capacity.
func (c ProjectSubjectQuotasConfig) EffectiveSessionBytesBurst() int64 {
	if c.SessionBytesPerSec <= 0 {
		return 0
	}
	if c.SessionBytesBurst > 0 {
		return c.SessionBytesBurst
	}
	return multiplyInt64Capped(c.SessionBytesPerSec, DefaultSubjectQuotaBurstSeconds)
}

// EffectiveMaxSubjects returns the bounded subject-table cap when any subject
// budget is enabled, or 0 when no subject budget is configured.
func (c ProjectSubjectQuotasConfig) EffectiveMaxSubjects() int {
	if !c.SubjectConfigured() {
		return 0
	}
	if c.MaxSubjects > 0 {
		return c.MaxSubjects
	}
	return DefaultSubjectQuotaMaxSubjects
}

// EffectiveMaxSessions returns the bounded session-table cap when any session
// budget is enabled, or 0 when no session budget is configured.
func (c ProjectSubjectQuotasConfig) EffectiveMaxSessions() int {
	if !c.SessionConfigured() {
		return 0
	}
	if c.MaxSessions > 0 {
		return c.MaxSessions
	}
	return DefaultSubjectQuotaMaxSessions
}

// EffectiveIdleTTL returns the idle expiry duration for tracked subject and
// session entries when any budget is enabled, or 0 when no budget is configured.
func (c ProjectSubjectQuotasConfig) EffectiveIdleTTL() time.Duration {
	if !c.BudgetsConfigured() {
		return 0
	}
	if c.IdleTTL > 0 {
		return c.IdleTTL
	}
	return DefaultSubjectQuotaIdleTTL
}

// SubjectQuotaPolicy is the validated, resolved per-subject and per-session
// quota policy for a server instance. Both config validation and server runtime
// enforcement construct this single policy so validation and enforcement never diverge.
type SubjectQuotaPolicy struct {
	Projects map[string]ProjectSubjectQuotaPolicy
}

// Enabled reports whether any project has subject quotas configured.
func (p SubjectQuotaPolicy) Enabled() bool {
	return len(p.Projects) > 0
}

// ProjectSubjectQuotaPolicy is the validated, resolved per-subject and
// per-session quota policy for one signed project.
type ProjectSubjectQuotaPolicy struct {
	ProjectID string

	RequestsPerSec int
	RequestsBurst  int
	BytesPerSec    int64
	BytesBurst     int64
	MetricsPerSec  int
	LogsPerSec     int
	EventsPerMin   int
	ItemsPerSec    int

	SessionRequestsPerSec int
	SessionRequestsBurst  int
	SessionBytesPerSec    int64
	SessionBytesBurst     int64
	SessionMetricsPerSec  int
	SessionLogsPerSec     int
	SessionEventsPerMin   int
	SessionItemsPerSec    int
	RequireSession        bool

	MaxSubjects int
	MaxSessions int
	IdleTTL     time.Duration
}

// SubjectConfigured reports whether any per-subject budget is active.
func (p ProjectSubjectQuotaPolicy) SubjectConfigured() bool {
	return p.RequestsPerSec > 0 || p.BytesPerSec > 0 || p.SubjectPostDecodeConfigured()
}

// SubjectPostDecodeConfigured reports whether any per-subject post-decode record budget is active.
func (p ProjectSubjectQuotaPolicy) SubjectPostDecodeConfigured() bool {
	return p.MetricsPerSec > 0 || p.LogsPerSec > 0 || p.EventsPerMin > 0 || p.ItemsPerSec > 0
}

// SessionConfigured reports whether any per-session budget is active.
func (p ProjectSubjectQuotaPolicy) SessionConfigured() bool {
	return p.SessionRequestsPerSec > 0 || p.SessionBytesPerSec > 0 || p.SessionPostDecodeConfigured()
}

// SessionPostDecodeConfigured reports whether any per-session post-decode record budget is active.
func (p ProjectSubjectQuotaPolicy) SessionPostDecodeConfigured() bool {
	return p.SessionMetricsPerSec > 0 || p.SessionLogsPerSec > 0 || p.SessionEventsPerMin > 0 || p.SessionItemsPerSec > 0
}

// PostDecodeConfigured reports whether any subject or session post-decode record budget is active.
func (p ProjectSubjectQuotaPolicy) PostDecodeConfigured() bool {
	return p.SubjectPostDecodeConfigured() || p.SessionPostDecodeConfigured()
}

// BuildSubjectQuotaPolicy validates all per-project subject_quotas settings and
// returns the resolved enforcement policy. Any invalid or conflicting setting
// fails closed without returning a partial policy.
func (c *Config) BuildSubjectQuotaPolicy() (SubjectQuotaPolicy, error) {
	if c == nil {
		return SubjectQuotaPolicy{}, nil
	}

	var errs []error
	projects := make(map[string]ProjectSubjectQuotaPolicy)

	for index, project := range c.Projects {
		quotas := project.SubjectQuotas
		prefix := fmt.Sprintf("projects[%d] (%s).subject_quotas", index, project.ID)

		if project.System {
			if quotas.HasAnySetting() {
				errs = append(errs, fmt.Errorf("%s cannot be configured on the built-in system project", prefix))
			}
			continue
		}

		if !quotas.HasAnySetting() {
			continue
		}

		if project.EffectiveIngestMode() != IngestPolicyModeSigned {
			errs = append(errs, fmt.Errorf("%s requires ingest_policy.mode: %q", prefix, IngestPolicyModeSigned))
		}

		errs = append(errs, validateProjectSubjectQuotas(prefix, quotas)...)

		if !quotas.Configured() {
			continue
		}

		projects[project.ID] = ProjectSubjectQuotaPolicy{
			ProjectID:             project.ID,
			RequestsPerSec:        quotas.RequestsPerSec,
			RequestsBurst:         quotas.EffectiveRequestsBurst(),
			BytesPerSec:           quotas.BytesPerSec,
			BytesBurst:            quotas.EffectiveBytesBurst(),
			MetricsPerSec:         quotas.MetricsPerSec,
			LogsPerSec:            quotas.LogsPerSec,
			EventsPerMin:          quotas.EventsPerMin,
			ItemsPerSec:           quotas.ItemsPerSec,
			SessionRequestsPerSec: quotas.SessionRequestsPerSec,
			SessionRequestsBurst:  quotas.EffectiveSessionRequestsBurst(),
			SessionBytesPerSec:    quotas.SessionBytesPerSec,
			SessionBytesBurst:     quotas.EffectiveSessionBytesBurst(),
			SessionMetricsPerSec:  quotas.SessionMetricsPerSec,
			SessionLogsPerSec:     quotas.SessionLogsPerSec,
			SessionEventsPerMin:   quotas.SessionEventsPerMin,
			SessionItemsPerSec:    quotas.SessionItemsPerSec,
			RequireSession:        quotas.RequireSession,
			MaxSubjects:           quotas.EffectiveMaxSubjects(),
			MaxSessions:           quotas.EffectiveMaxSessions(),
			IdleTTL:               quotas.EffectiveIdleTTL(),
		}
	}

	if len(errs) > 0 {
		return SubjectQuotaPolicy{}, errors.Join(errs...)
	}

	return SubjectQuotaPolicy{Projects: projects}, nil
}

func validateProjectSubjectQuotas(prefix string, quotas ProjectSubjectQuotasConfig) []error {
	var errs []error

	if quotas.RequestsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.requests_per_sec cannot be negative", prefix))
	}
	if quotas.RequestsBurst < 0 {
		errs = append(errs, fmt.Errorf("%s.requests_burst cannot be negative", prefix))
	}
	if quotas.RequestsPerSec == 0 && quotas.RequestsBurst > 0 {
		errs = append(errs, fmt.Errorf("%s.requests_burst requires %s.requests_per_sec to be set", prefix, prefix))
	}
	if quotas.BytesPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.bytes_per_sec cannot be negative", prefix))
	}
	if quotas.BytesBurst < 0 {
		errs = append(errs, fmt.Errorf("%s.bytes_burst cannot be negative", prefix))
	}
	if quotas.BytesPerSec == 0 && quotas.BytesBurst > 0 {
		errs = append(errs, fmt.Errorf("%s.bytes_burst requires %s.bytes_per_sec to be set", prefix, prefix))
	}
	if quotas.MetricsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.metrics_per_sec cannot be negative", prefix))
	}
	if quotas.LogsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.logs_per_sec cannot be negative", prefix))
	}
	if quotas.EventsPerMin < 0 {
		errs = append(errs, fmt.Errorf("%s.events_per_min cannot be negative", prefix))
	}
	if quotas.ItemsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.items_per_sec cannot be negative", prefix))
	}

	if quotas.SessionRequestsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.session_requests_per_sec cannot be negative", prefix))
	}
	if quotas.SessionRequestsBurst < 0 {
		errs = append(errs, fmt.Errorf("%s.session_requests_burst cannot be negative", prefix))
	}
	if quotas.SessionRequestsPerSec == 0 && quotas.SessionRequestsBurst > 0 {
		errs = append(errs, fmt.Errorf("%s.session_requests_burst requires %s.session_requests_per_sec to be set", prefix, prefix))
	}
	if quotas.SessionBytesPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.session_bytes_per_sec cannot be negative", prefix))
	}
	if quotas.SessionBytesBurst < 0 {
		errs = append(errs, fmt.Errorf("%s.session_bytes_burst cannot be negative", prefix))
	}
	if quotas.SessionBytesPerSec == 0 && quotas.SessionBytesBurst > 0 {
		errs = append(errs, fmt.Errorf("%s.session_bytes_burst requires %s.session_bytes_per_sec to be set", prefix, prefix))
	}
	if quotas.SessionMetricsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.session_metrics_per_sec cannot be negative", prefix))
	}
	if quotas.SessionLogsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.session_logs_per_sec cannot be negative", prefix))
	}
	if quotas.SessionEventsPerMin < 0 {
		errs = append(errs, fmt.Errorf("%s.session_events_per_min cannot be negative", prefix))
	}
	if quotas.SessionItemsPerSec < 0 {
		errs = append(errs, fmt.Errorf("%s.session_items_per_sec cannot be negative", prefix))
	}

	if quotas.MaxSubjects < 0 {
		errs = append(errs, fmt.Errorf("%s.max_subjects cannot be negative", prefix))
	}
	if quotas.MaxSessions < 0 {
		errs = append(errs, fmt.Errorf("%s.max_sessions cannot be negative", prefix))
	}
	if quotas.IdleTTL < 0 {
		errs = append(errs, fmt.Errorf("%s.idle_ttl cannot be negative", prefix))
	}

	if quotas.MaxSubjects > 0 && !quotas.SubjectConfigured() {
		errs = append(errs, fmt.Errorf("%s.max_subjects requires at least one per-subject budget to be set", prefix))
	}
	if quotas.MaxSessions > 0 && !quotas.SessionConfigured() {
		errs = append(errs, fmt.Errorf("%s.max_sessions requires at least one per-session budget to be set", prefix))
	}
	if quotas.IdleTTL > 0 && !quotas.BudgetsConfigured() {
		errs = append(errs, fmt.Errorf("%s.idle_ttl requires at least one per-subject or per-session budget to be set", prefix))
	}

	subjectReqBurst := quotas.EffectiveRequestsBurst()
	sessionReqBurst := quotas.EffectiveSessionRequestsBurst()
	subjectByteBurst := quotas.EffectiveBytesBurst()
	sessionByteBurst := quotas.EffectiveSessionBytesBurst()

	if quotas.RequestsPerSec > 0 && quotas.SessionRequestsPerSec > quotas.RequestsPerSec {
		errs = append(errs, fmt.Errorf(
			"%s.session_requests_per_sec (%d) cannot exceed %s.requests_per_sec (%d)",
			prefix, quotas.SessionRequestsPerSec, prefix, quotas.RequestsPerSec,
		))
	}
	if subjectReqBurst > 0 && sessionReqBurst > subjectReqBurst {
		errs = append(errs, fmt.Errorf(
			"%s.session_requests_burst (%d) cannot exceed %s.requests_burst (%d)",
			prefix, sessionReqBurst, prefix, subjectReqBurst,
		))
	}
	if quotas.BytesPerSec > 0 && quotas.SessionBytesPerSec > quotas.BytesPerSec {
		errs = append(errs, fmt.Errorf(
			"%s.session_bytes_per_sec (%d) cannot exceed %s.bytes_per_sec (%d)",
			prefix, quotas.SessionBytesPerSec, prefix, quotas.BytesPerSec,
		))
	}
	if subjectByteBurst > 0 && sessionByteBurst > subjectByteBurst {
		errs = append(errs, fmt.Errorf(
			"%s.session_bytes_burst (%d) cannot exceed %s.bytes_burst (%d)",
			prefix, sessionByteBurst, prefix, subjectByteBurst,
		))
	}
	if quotas.MetricsPerSec > 0 && quotas.SessionMetricsPerSec > quotas.MetricsPerSec {
		errs = append(errs, fmt.Errorf(
			"%s.session_metrics_per_sec (%d) cannot exceed %s.metrics_per_sec (%d)",
			prefix, quotas.SessionMetricsPerSec, prefix, quotas.MetricsPerSec,
		))
	}
	if quotas.LogsPerSec > 0 && quotas.SessionLogsPerSec > quotas.LogsPerSec {
		errs = append(errs, fmt.Errorf(
			"%s.session_logs_per_sec (%d) cannot exceed %s.logs_per_sec (%d)",
			prefix, quotas.SessionLogsPerSec, prefix, quotas.LogsPerSec,
		))
	}
	if quotas.EventsPerMin > 0 && quotas.SessionEventsPerMin > quotas.EventsPerMin {
		errs = append(errs, fmt.Errorf(
			"%s.session_events_per_min (%d) cannot exceed %s.events_per_min (%d)",
			prefix, quotas.SessionEventsPerMin, prefix, quotas.EventsPerMin,
		))
	}
	if quotas.ItemsPerSec > 0 && quotas.SessionItemsPerSec > quotas.ItemsPerSec {
		errs = append(errs, fmt.Errorf(
			"%s.session_items_per_sec (%d) cannot exceed %s.items_per_sec (%d)",
			prefix, quotas.SessionItemsPerSec, prefix, quotas.ItemsPerSec,
		))
	}

	return errs
}
