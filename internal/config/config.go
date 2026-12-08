// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"os"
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
	DefaultQueueSize           = 2048
	QueryAuthNone              = "none"
)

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
	EvalInterval time.Duration    `yaml:"eval_interval"`
	Notifier     NotifierConfig   `yaml:"notifier"`
	Rules        []AlertRuleEntry `yaml:"rules"`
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
	MentionRoleID  string            `yaml:"mention_role_id"`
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
	if c.Alerts.Notifier.Type == "" {
		if len(c.Alerts.Rules) > 0 {
			c.Alerts.Notifier.Type = "vox"
		} else {
			c.Alerts.Notifier.Type = "noop"
		}
	}
	if c.Alerts.Notifier.Type == "vox" {
		if c.Alerts.Notifier.Mode == "" {
			c.Alerts.Notifier.Mode = "webhook"
		}
		if c.Alerts.Notifier.VoxBin == "" {
			c.Alerts.Notifier.VoxBin = DefaultVoxBin
		}
		if c.Alerts.Notifier.WebhookURL == "" && c.Alerts.Notifier.WebhookURLEnv != "" {
			c.Alerts.Notifier.WebhookURL = strings.TrimSpace(lookupEnv(c.Alerts.Notifier.WebhookURLEnv))
		}
		if c.Alerts.Notifier.BotToken == "" && c.Alerts.Notifier.BotTokenEnv != "" {
			c.Alerts.Notifier.BotToken = strings.TrimSpace(lookupEnv(c.Alerts.Notifier.BotTokenEnv))
		}
	}

	for index := range c.Alerts.Rules {
		rule := &c.Alerts.Rules[index]
		if rule.Severity == "" {
			rule.Severity = "warning"
		}
		if rule.RepeatInterval <= 0 {
			rule.RepeatInterval = DefaultRepeatInterval
		}
		if rule.Window <= 0 && (rule.Type == "metric_threshold" || rule.Type == "log_rate") {
			rule.Window = time.Minute
		}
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

	switch c.Alerts.Notifier.Type {
	case "noop":
	case "vox":
		switch c.Alerts.Notifier.Mode {
		case "webhook":
		case "bot":
			if c.Alerts.Notifier.ChannelID == "" {
				errs = append(errs, errors.New("alerts.notifier.channel_id is required in bot mode"))
			}
		default:
			errs = append(errs, fmt.Errorf("alerts.notifier.mode %q must be webhook or bot", c.Alerts.Notifier.Mode))
		}
	default:
		errs = append(errs, fmt.Errorf("alerts.notifier.type %q must be vox or noop", c.Alerts.Notifier.Type))
	}

	seenRules := make(map[string]struct{}, len(c.Alerts.Rules))
	for index, rule := range c.Alerts.Rules {
		if rule.ID == "" {
			errs = append(errs, fmt.Errorf("alerts.rules[%d]: id is required", index))
			continue
		}
		if _, exists := seenRules[rule.ID]; exists {
			errs = append(errs, fmt.Errorf("alerts.rules[%d]: duplicate rule id %q", index, rule.ID))
		}
		seenRules[rule.ID] = struct{}{}

		switch rule.Type {
		case "metric_threshold":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("alerts.rules[%s]: metric is required", rule.ID))
			}
			if rule.Agg == "" {
				errs = append(errs, fmt.Errorf("alerts.rules[%s]: agg is required", rule.ID))
			}
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("alerts.rules[%s]: invalid op %q", rule.ID, rule.Op))
			}
		case "log_rate":
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("alerts.rules[%s]: invalid op %q", rule.ID, rule.Op))
			}
		case "new_issue":
		case "absence":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("alerts.rules[%s]: metric is required for absence rule", rule.ID))
			}
		default:
			errs = append(errs, fmt.Errorf("alerts.rules[%s]: unknown rule type %q", rule.ID, rule.Type))
		}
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
