// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DefaultIngestAddr          = ":8080"
	DefaultQueryAddr           = "127.0.0.1:8081"
	DefaultMaxEnvelopeBytes    = 20 << 20 // 20 MiB
	DefaultMaxAttachmentBytes  = 10 << 20 // 10 MiB
	DefaultDataDir             = "./data"
	DefaultRetentionDays       = 14
	DefaultMaxSeriesPerProject = 50000
	DefaultFlushInterval       = 500 * time.Millisecond
	DefaultAlertEvalInterval   = 15 * time.Second
	DefaultRepeatInterval      = time.Hour
	DefaultVoxBin              = "vox"
	DefaultNotifierName        = "default"
	DefaultQueueSize           = 2048
	QueryAuthNone              = "none"
)

var notifierNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// IsValidNotifierName reports whether name matches the allowed notifier destination pattern.
func IsValidNotifierName(name string) bool {
	return notifierNamePattern.MatchString(name)
}

// Config is the root configuration for Observe.
type Config struct {
	Server   ServerConfig    `yaml:"server"`
	Storage  StorageConfig   `yaml:"storage"`
	Projects []ProjectConfig `yaml:"projects"`
	Alerts   AlertsConfig    `yaml:"alerts"`
}

// ServerConfig configures the split Ingest and Query HTTP servers.
type ServerConfig struct {
	IngestAddr         string `yaml:"ingest_addr"`
	QueryAddr          string `yaml:"query_addr"`
	QueryToken         string `yaml:"query_token"`
	QueryTokenEnv      string `yaml:"query_token_env"`
	QueryAuth          string `yaml:"query_auth"`
	AdminToken         string `yaml:"admin_token"`
	AdminTokenEnv      string `yaml:"admin_token_env"`
	AdvertiseURL       string `yaml:"advertise_url"`
	TLSCertFile        string `yaml:"tls_cert_file"`
	TLSKeyFile         string `yaml:"tls_key_file"`
	TLSCertFingerprint string `yaml:"tls_cert_fingerprint"`
	MaxEnvelopeBytes   int64  `yaml:"max_envelope_bytes"`
	MaxAttachmentBytes int64  `yaml:"max_attachment_bytes"`
	QueueSize          int    `yaml:"queue_size"`
}

// StorageConfig configures SQLite partitioning, retention, and optional S3 archival.
type StorageConfig struct {
	DataDir             string        `yaml:"data_dir"`
	RetentionDays       int           `yaml:"retention_days"`
	MaxSeriesPerProject int           `yaml:"max_series_per_project"`
	FlushInterval       time.Duration `yaml:"flush_interval"`
	Archive             ArchiveConfig `yaml:"archive"`
}

// ArchiveConfig configures optional zstd archival to S3-compatible Linode Object Storage.
type ArchiveConfig struct {
	Enabled             bool   `yaml:"enabled"`
	Endpoint            string `yaml:"endpoint"`
	Region              string `yaml:"region"`
	Bucket              string `yaml:"bucket"`
	Prefix              string `yaml:"prefix"`
	AccessKey           string `yaml:"access_key"`
	AccessKeyEnv        string `yaml:"access_key_env"`
	SecretKey           string `yaml:"secret_key"`
	SecretKeyEnv        string `yaml:"secret_key_env"`
	RequireBeforeDelete bool   `yaml:"require_before_delete"`
}

// RateLimitConfig specifies optional per-project ingestion budgets.
type RateLimitConfig struct {
	MetricsPerSec int `yaml:"metrics_per_sec"`
	LogsPerSec    int `yaml:"logs_per_sec"`
	EventsPerMin  int `yaml:"events_per_min"`
}

// ProjectConfig defines one Sentry project accepted by Observe.
type ProjectConfig struct {
	ID             string          `yaml:"id"`
	Slug           string          `yaml:"slug"`
	PublicKeys     []string        `yaml:"public_keys"`
	PublicKeysEnv  []string        `yaml:"public_keys_env"`
	StripIP        *bool           `yaml:"strip_ip"`
	AllowedOrigins []string        `yaml:"allowed_origins"`
	RateLimits     RateLimitConfig `yaml:"rate_limits"`
}

// ShouldStripIP reports whether IP scrubbing is enabled for the project (default true).
func (p ProjectConfig) ShouldStripIP() bool {
	if p.StripIP == nil {
		return true
	}
	return *p.StripIP
}

// AlertsConfig configures rule evaluation and Discord notification via vox.
type AlertsConfig struct {
	EvalInterval time.Duration             `yaml:"eval_interval"`
	Notifier     NotifierConfig            `yaml:"notifier"`
	Notifiers    map[string]NotifierConfig `yaml:"notifiers"`
	Rules        []AlertRuleEntry          `yaml:"rules"`

	singularNotifierConflict bool
	singularNotifierApplied  bool
}

// NotifierConfig configures how alert notifications are delivered.
type NotifierConfig struct {
	Type          string `yaml:"type"`            // vox | noop
	Mode          string `yaml:"mode"`            // webhook | bot
	VoxBin        string `yaml:"vox_bin"`         // binary name or path
	WebhookURL    string `yaml:"webhook_url"`     // direct override (tests)
	WebhookURLEnv string `yaml:"webhook_url_env"` // env var carrying DISCORD_WEBHOOK_URL
	BotToken      string `yaml:"bot_token"`       // direct override (tests)
	BotTokenEnv   string `yaml:"bot_token_env"`   // env var carrying DISCORD_BOT_TOKEN
	ChannelID     string `yaml:"channel_id"`      // required in bot mode
	Default       bool   `yaml:"default"`         // marks this destination as the default
}

func (n NotifierConfig) isZero() bool {
	return n == (NotifierConfig{})
}

// AlertRuleEntry defines a single declarative alert rule.
type AlertRuleEntry struct {
	ID             string            `yaml:"id"`
	Type           string            `yaml:"type"`     // metric_threshold | log_rate | new_issue | absence
	Severity       string            `yaml:"severity"` // critical | warning | info
	Project        string            `yaml:"project"`
	Metric         string            `yaml:"metric"`
	Agg            string            `yaml:"agg"`
	Window         time.Duration     `yaml:"window"`
	Where          map[string]string `yaml:"where"`
	GroupBy        []string          `yaml:"group_by"`
	Op             string            `yaml:"op"` // >, >=, <, <=, ==
	Threshold      float64           `yaml:"threshold"`
	Levels         []string          `yaml:"levels"`
	Service        string            `yaml:"service"`
	ServerID       string            `yaml:"server_id"`
	Search         string            `yaml:"q"`
	For            time.Duration     `yaml:"for"`
	RepeatInterval time.Duration     `yaml:"repeat_interval"`
	NotifyResolved bool              `yaml:"notify_resolved"`
	Notify         string            `yaml:"notify"`
	MentionRoleID  string            `yaml:"mention_role_id"`
}

// ApplyAlertRuleDefaults populates default severity, repeat_interval, and window
// on a single alert rule when those fields are unset.
func ApplyAlertRuleDefaults(rule *AlertRuleEntry) {
	if rule == nil {
		return
	}
	if rule.Severity == "" {
		rule.Severity = "warning"
	}
	if rule.RepeatInterval == 0 {
		rule.RepeatInterval = DefaultRepeatInterval
	}
	if rule.Window == 0 && (rule.Type == "metric_threshold" || rule.Type == "log_rate") {
		rule.Window = time.Minute
	}
}

// ValidateAlertRules validates a slice of alert rules. When destinations is
// non-nil, every rule with a non-empty notify field must name one of the
// provided destinations; when destinations is nil, destination existence checks
// are skipped (used by offline CLI validation). qualify, when non-empty, is the
// owning ruleset name included in error messages. When strictRuleIDs is true
// (used for submitted alerts.yaml rule sets), rule IDs must not contain '/' and
// must match the identifier pattern; when false (legacy observe.yaml rules),
// only non-empty and unique IDs are required so existing deployments do not break.
func ValidateAlertRules(rules []AlertRuleEntry, destinations []string, qualify string, strictRuleIDs bool) error {
	var errs []error

	var destSet map[string]struct{}
	var sortedDestinations []string
	if destinations != nil {
		destSet = make(map[string]struct{}, len(destinations))
		for _, dest := range destinations {
			if _, exists := destSet[dest]; !exists {
				destSet[dest] = struct{}{}
				sortedDestinations = append(sortedDestinations, dest)
			}
		}
		slices.Sort(sortedDestinations)
	}

	seenRules := make(map[string]struct{}, len(rules))
	for index, rule := range rules {
		indexLabel := alertRuleIndexLabel(qualify, index)
		if strings.TrimSpace(rule.ID) == "" {
			errs = append(errs, fmt.Errorf("%s: id is required", indexLabel))
			continue
		}
		if strictRuleIDs {
			if strings.Contains(rule.ID, "/") {
				errs = append(errs, fmt.Errorf("%s: rule id %q must not contain '/'", indexLabel, rule.ID))
			} else if !IsValidNotifierName(rule.ID) {
				errs = append(errs, fmt.Errorf("%s: invalid rule id %q (must match %s)", indexLabel, rule.ID, notifierNamePattern.String()))
			}
		}
		if _, exists := seenRules[rule.ID]; exists {
			errs = append(errs, fmt.Errorf("%s: duplicate rule id %q", indexLabel, rule.ID))
		}
		seenRules[rule.ID] = struct{}{}

		label := alertRuleLabel(qualify, rule.ID)
		if destSet != nil && rule.Notify != "" {
			if _, exists := destSet[rule.Notify]; !exists {
				if len(sortedDestinations) > 0 {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (valid: %s)", label, rule.Notify, strings.Join(sortedDestinations, ", ")))
				} else {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (none configured)", label, rule.Notify))
				}
			}
		}

		if rule.Window < 0 {
			errs = append(errs, fmt.Errorf("%s: window must not be negative", label))
		}
		if rule.For < 0 {
			errs = append(errs, fmt.Errorf("%s: for must not be negative", label))
		}
		if rule.RepeatInterval < 0 {
			errs = append(errs, fmt.Errorf("%s: repeat_interval must not be negative", label))
		}

		switch rule.Type {
		case "metric_threshold":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required", label))
			}
			if rule.Agg == "" {
				errs = append(errs, fmt.Errorf("%s: agg is required", label))
			}
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "log_rate":
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "new_issue":
		case "absence":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required for absence rule", label))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unknown rule type %q", label, rule.Type))
		}
	}

	return errors.Join(errs...)
}

func alertRuleIndexLabel(qualify string, index int) string {
	if qualify != "" {
		return fmt.Sprintf("ruleset %q rules[%d]", qualify, index)
	}
	return fmt.Sprintf("alerts.rules[%d]", index)
}

func alertRuleLabel(qualify, ruleID string) string {
	if qualify != "" {
		return fmt.Sprintf("alerts.rules[%s/%s]", qualify, ruleID)
	}
	return fmt.Sprintf("alerts.rules[%s]", ruleID)
}

// Load reads and validates a YAML configuration file, resolving secret env vars.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(data, os.Getenv)
}

// Parse parses YAML bytes, resolves secrets using lookupEnv, applies defaults, and validates.
func Parse(data []byte, lookupEnv func(string) string) (*Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}

	cfg.applyDefaults(lookupEnv)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults(lookupEnv func(string) string) {
	if c.Server.IngestAddr == "" {
		c.Server.IngestAddr = DefaultIngestAddr
	}
	if c.Server.QueryAddr == "" {
		c.Server.QueryAddr = DefaultQueryAddr
	}
	c.Server.QueryToken = strings.TrimSpace(c.Server.QueryToken)
	c.Server.QueryTokenEnv = strings.TrimSpace(c.Server.QueryTokenEnv)
	c.Server.QueryAuth = strings.TrimSpace(c.Server.QueryAuth)
	if c.Server.QueryToken == "" && c.Server.QueryTokenEnv != "" {
		c.Server.QueryToken = strings.TrimSpace(lookupEnv(c.Server.QueryTokenEnv))
	}
	c.Server.AdminToken = strings.TrimSpace(c.Server.AdminToken)
	c.Server.AdminTokenEnv = strings.TrimSpace(c.Server.AdminTokenEnv)
	if c.Server.AdminToken == "" && c.Server.AdminTokenEnv != "" {
		c.Server.AdminToken = strings.TrimSpace(lookupEnv(c.Server.AdminTokenEnv))
	}
	c.Server.AdvertiseURL = strings.TrimSpace(c.Server.AdvertiseURL)
	if normalized, err := NormalizeAdvertiseURL(c.Server.AdvertiseURL); err == nil {
		c.Server.AdvertiseURL = normalized
	}
	c.Server.TLSCertFile = strings.TrimSpace(c.Server.TLSCertFile)
	c.Server.TLSKeyFile = strings.TrimSpace(c.Server.TLSKeyFile)
	c.Server.TLSCertFingerprint = strings.TrimSpace(c.Server.TLSCertFingerprint)
	if normalized, err := NormalizeCertFingerprint(c.Server.TLSCertFingerprint); err == nil {
		c.Server.TLSCertFingerprint = normalized
	}
	if c.Server.MaxEnvelopeBytes <= 0 {
		c.Server.MaxEnvelopeBytes = DefaultMaxEnvelopeBytes
	}
	if c.Server.MaxAttachmentBytes <= 0 {
		c.Server.MaxAttachmentBytes = DefaultMaxAttachmentBytes
	}
	if c.Server.QueueSize <= 0 {
		c.Server.QueueSize = DefaultQueueSize
	}

	if c.Storage.DataDir == "" {
		c.Storage.DataDir = DefaultDataDir
	}
	if c.Storage.RetentionDays <= 0 {
		c.Storage.RetentionDays = DefaultRetentionDays
	}
	if c.Storage.MaxSeriesPerProject <= 0 {
		c.Storage.MaxSeriesPerProject = DefaultMaxSeriesPerProject
	}
	if c.Storage.FlushInterval <= 0 {
		c.Storage.FlushInterval = DefaultFlushInterval
	}
	if c.Storage.Archive.AccessKey == "" && c.Storage.Archive.AccessKeyEnv != "" {
		c.Storage.Archive.AccessKey = strings.TrimSpace(lookupEnv(c.Storage.Archive.AccessKeyEnv))
	}
	if c.Storage.Archive.SecretKey == "" && c.Storage.Archive.SecretKeyEnv != "" {
		c.Storage.Archive.SecretKey = strings.TrimSpace(lookupEnv(c.Storage.Archive.SecretKeyEnv))
	}

	for index := range c.Projects {
		project := &c.Projects[index]
		if project.Slug == "" {
			project.Slug = project.ID
		}
		for _, envName := range project.PublicKeysEnv {
			if value := strings.TrimSpace(lookupEnv(envName)); value != "" {
				if !slices.Contains(project.PublicKeys, value) {
					project.PublicKeys = append(project.PublicKeys, value)
				}
			}
		}
	}

	if c.Alerts.EvalInterval <= 0 {
		c.Alerts.EvalInterval = DefaultAlertEvalInterval
	}
	hasSingularNotifier := !c.Alerts.Notifier.isZero()
	_, hasDefaultKey := c.Alerts.Notifiers[DefaultNotifierName]

	if hasSingularNotifier && hasDefaultKey {
		c.Alerts.singularNotifierConflict = true
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, "vox")
	} else if hasSingularNotifier {
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, "vox")
		c.Alerts.Notifier.Default = true
		if c.Alerts.Notifiers == nil {
			c.Alerts.Notifiers = make(map[string]NotifierConfig, 1)
		}
		c.Alerts.Notifiers[DefaultNotifierName] = c.Alerts.Notifier
		c.Alerts.singularNotifierApplied = true
	} else if len(c.Alerts.Notifiers) == 0 {
		defaultType := "noop"
		if len(c.Alerts.Rules) > 0 {
			defaultType = "vox"
		}
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, defaultType)
		c.Alerts.Notifier.Default = true
		c.Alerts.Notifiers = map[string]NotifierConfig{
			DefaultNotifierName: c.Alerts.Notifier,
		}
		c.Alerts.singularNotifierApplied = true
	}

	for name, notifier := range c.Alerts.Notifiers {
		applyNotifierDefaults(&notifier, lookupEnv, "vox")
		c.Alerts.Notifiers[name] = notifier
	}

	for index := range c.Alerts.Rules {
		ApplyAlertRuleDefaults(&c.Alerts.Rules[index])
	}
}

// Validate checks all configuration invariants and fails closed on errors.
func (c *Config) Validate() error {
	var errs []error

	queryAuth := strings.TrimSpace(c.Server.QueryAuth)
	queryToken := strings.TrimSpace(c.Server.QueryToken)
	queryTokenEnv := strings.TrimSpace(c.Server.QueryTokenEnv)
	switch queryAuth {
	case "":
		if queryToken == "" {
			if queryTokenEnv != "" {
				errs = append(errs, fmt.Errorf("server.query_token_env names %s, which is unset or empty", queryTokenEnv))
			} else {
				errs = append(errs, errors.New("server.query_token or server.query_token_env is required (or set server.query_auth: none to disable query authentication)"))
			}
		}
	case QueryAuthNone:
		if queryToken != "" || queryTokenEnv != "" {
			errs = append(errs, errors.New(`server.query_auth cannot be "none" when server.query_token or server.query_token_env is set`))
		}
	default:
		errs = append(errs, fmt.Errorf("server.query_auth %q must be empty or %q", queryAuth, QueryAuthNone))
	}

	adminToken := strings.TrimSpace(c.Server.AdminToken)
	adminTokenEnv := strings.TrimSpace(c.Server.AdminTokenEnv)
	if adminToken == "" && adminTokenEnv != "" {
		errs = append(errs, fmt.Errorf("server.admin_token_env names %s, which is unset or empty", adminTokenEnv))
	}

	if normalized, err := NormalizeAdvertiseURL(c.Server.AdvertiseURL); err != nil {
		errs = append(errs, fmt.Errorf("server.advertise_url: %w", err))
	} else {
		c.Server.AdvertiseURL = normalized
	}

	certFile := strings.TrimSpace(c.Server.TLSCertFile)
	keyFile := strings.TrimSpace(c.Server.TLSKeyFile)
	if (certFile == "") != (keyFile == "") {
		errs = append(errs, errors.New("server.tls_cert_file and server.tls_key_file must both be set when configuring TLS"))
	}

	if normalized, err := NormalizeCertFingerprint(c.Server.TLSCertFingerprint); err != nil {
		errs = append(errs, fmt.Errorf("server.tls_cert_fingerprint: %w", err))
	} else {
		c.Server.TLSCertFingerprint = normalized
	}

	if len(c.Projects) == 0 {
		errs = append(errs, errors.New("at least one project must be configured"))
	}

	seenIDs := make(map[string]struct{}, len(c.Projects))
	seenSlugs := make(map[string]struct{}, len(c.Projects))
	for index, project := range c.Projects {
		if strings.TrimSpace(project.ID) == "" {
			errs = append(errs, fmt.Errorf("projects[%d]: id is required", index))
			continue
		}
		if _, exists := seenIDs[project.ID]; exists {
			errs = append(errs, fmt.Errorf("projects[%d]: duplicate project id %q", index, project.ID))
		}
		seenIDs[project.ID] = struct{}{}

		if _, exists := seenSlugs[project.Slug]; exists {
			errs = append(errs, fmt.Errorf("projects[%d]: duplicate project slug %q", index, project.Slug))
		}
		seenSlugs[project.Slug] = struct{}{}

		if len(project.PublicKeys) == 0 {
			var envNames []string
			for _, envName := range project.PublicKeysEnv {
				if trimmed := strings.TrimSpace(envName); trimmed != "" {
					envNames = append(envNames, trimmed)
				}
			}
			if len(envNames) > 0 {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): at least one public key is required (public_keys_env %s unset or empty)", index, project.ID, strings.Join(envNames, ", ")))
			} else {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): at least one public key is required", index, project.ID))
			}
		}
	}

	if c.Storage.Archive.Enabled {
		if c.Storage.Archive.Endpoint == "" {
			errs = append(errs, errors.New("storage.archive.endpoint is required when archive is enabled"))
		}
		if c.Storage.Archive.Bucket == "" {
			errs = append(errs, errors.New("storage.archive.bucket is required when archive is enabled"))
		}
		if c.Storage.Archive.AccessKey == "" || c.Storage.Archive.SecretKey == "" {
			errs = append(errs, errors.New("storage.archive credentials are required when archive is enabled"))
		}
	}

	notifiers := c.Alerts.Notifiers
	if c.Alerts.singularNotifierConflict {
		errs = append(errs, errors.New("alerts.notifier and alerts.notifiers.default cannot both be set"))
	} else if !c.Alerts.singularNotifierApplied && !c.Alerts.Notifier.isZero() {
		if _, hasDefault := notifiers[DefaultNotifierName]; hasDefault {
			errs = append(errs, errors.New("alerts.notifier and alerts.notifiers.default cannot both be set"))
		} else {
			merged := make(map[string]NotifierConfig, len(notifiers)+1)
			maps.Copy(merged, notifiers)
			singular := c.Alerts.Notifier
			singular.Default = true
			merged[DefaultNotifierName] = singular
			notifiers = merged
		}
	}

	validNotifierNames := make([]string, 0, len(notifiers))
	if len(notifiers) == 0 {
		errs = append(errs, validateNotifier("alerts.notifier", c.Alerts.Notifier)...)
	} else {
		names := make([]string, 0, len(notifiers))
		for name := range notifiers {
			names = append(names, name)
		}
		slices.Sort(names)

		var defaultNames []string
		for _, name := range names {
			if !IsValidNotifierName(name) {
				errs = append(errs, fmt.Errorf("alerts.notifiers[%q]: invalid notifier name (must match %s)", name, notifierNamePattern.String()))
			} else {
				validNotifierNames = append(validNotifierNames, name)
			}
			notifier := notifiers[name]
			if notifier.Default {
				defaultNames = append(defaultNames, name)
			}
			errs = append(errs, validateNotifier(fmt.Sprintf("alerts.notifiers[%s]", name), notifier)...)
		}
		switch len(defaultNames) {
		case 0:
			errs = append(errs, errors.New("alerts.notifiers: exactly one notifier must have default: true (none configured)"))
		case 1:
		default:
			errs = append(errs, fmt.Errorf("alerts.notifiers: exactly one notifier must have default: true (multiple configured: %s)", strings.Join(defaultNames, ", ")))
		}
	}

	if err := ValidateAlertRules(c.Alerts.Rules, validNotifierNames, "", false); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// FindProject resolves a project by either ID or slug.
func (c *Config) FindProject(idOrSlug string) (ProjectConfig, bool) {
	for _, project := range c.Projects {
		if project.ID == idOrSlug || project.Slug == idOrSlug {
			return project, true
		}
	}
	return ProjectConfig{}, false
}

// ResolveProjectID maps a project slug or ID to its canonical project ID.
func (c *Config) ResolveProjectID(idOrSlug string) string {
	if idOrSlug == "" {
		return ""
	}
	if project, ok := c.FindProject(idOrSlug); ok {
		return project.ID
	}
	return idOrSlug
}

// NormalizeAdvertiseURL validates and normalizes an advertised server URL.
// Empty values are returned unchanged. Non-empty values must be absolute http:// or https://
// URLs with a non-empty hostname and no embedded credentials, query string, or fragment.
func NormalizeAdvertiseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", raw, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("invalid url %q: scheme must be http or https", raw)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid url %q: host is required", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("invalid url %q: embedded userinfo is not allowed", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(trimmed, "?#") {
		return "", fmt.Errorf("invalid url %q: query strings and fragments are not allowed", raw)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return strings.TrimRight(parsed.String(), "/"), nil
}

// NormalizeCertFingerprint validates and canonicalizes a TLS certificate SHA-256 fingerprint
// to lowercase "sha256:<64-hex-chars>". Empty values are returned unchanged.
func NormalizeCertFingerprint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	prefix, rest, found := strings.Cut(trimmed, ":")
	if !found || !strings.EqualFold(prefix, "sha256") {
		return "", fmt.Errorf("invalid fingerprint %q: must use sha256:<hex> format", raw)
	}
	if len(rest) != 64 {
		return "", fmt.Errorf("invalid fingerprint %q: expected 64 hex characters after sha256 prefix", raw)
	}
	decoded, err := hex.DecodeString(rest)
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("invalid fingerprint %q: invalid hex encoding", raw)
	}
	return "sha256:" + hex.EncodeToString(decoded), nil
}

func applyNotifierDefaults(notifier *NotifierConfig, lookupEnv func(string) string, defaultType string) {
	notifier.Type = strings.TrimSpace(notifier.Type)
	notifier.Mode = strings.TrimSpace(notifier.Mode)
	notifier.VoxBin = strings.TrimSpace(notifier.VoxBin)
	notifier.WebhookURL = strings.TrimSpace(notifier.WebhookURL)
	notifier.WebhookURLEnv = strings.TrimSpace(notifier.WebhookURLEnv)
	notifier.BotToken = strings.TrimSpace(notifier.BotToken)
	notifier.BotTokenEnv = strings.TrimSpace(notifier.BotTokenEnv)
	notifier.ChannelID = strings.TrimSpace(notifier.ChannelID)

	if notifier.Type == "" {
		notifier.Type = defaultType
	}
	if notifier.Type == "vox" {
		if notifier.Mode == "" {
			notifier.Mode = "webhook"
		}
		if notifier.VoxBin == "" {
			notifier.VoxBin = DefaultVoxBin
		}
		if notifier.WebhookURL == "" && notifier.WebhookURLEnv != "" {
			notifier.WebhookURL = strings.TrimSpace(lookupEnv(notifier.WebhookURLEnv))
		}
		if notifier.BotToken == "" && notifier.BotTokenEnv != "" {
			notifier.BotToken = strings.TrimSpace(lookupEnv(notifier.BotTokenEnv))
		}
	}
}

func validateNotifier(prefix string, notifier NotifierConfig) []error {
	var errs []error
	switch notifier.Type {
	case "noop":
	case "vox":
		switch notifier.Mode {
		case "webhook":
		case "bot":
			if notifier.ChannelID == "" {
				errs = append(errs, fmt.Errorf("%s.channel_id is required in bot mode", prefix))
			}
		default:
			errs = append(errs, fmt.Errorf("%s.mode %q must be webhook or bot", prefix, notifier.Mode))
		}
		if notifier.WebhookURLEnv != "" && notifier.WebhookURL == "" {
			errs = append(errs, fmt.Errorf("%s.webhook_url_env names %s, which is unset or empty", prefix, notifier.WebhookURLEnv))
		}
		if notifier.BotTokenEnv != "" && notifier.BotToken == "" {
			errs = append(errs, fmt.Errorf("%s.bot_token_env names %s, which is unset or empty", prefix, notifier.BotTokenEnv))
		}
	default:
		errs = append(errs, fmt.Errorf("%s.type %q must be vox or noop", prefix, notifier.Type))
	}
	return errs
}
