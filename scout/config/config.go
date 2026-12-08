// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package config loads, applies defaults to, and fail-closed validates
// observe-scout YAML configuration files and environment-referenced secrets.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail"
)

// Default configuration values. These are the single source of truth referenced
// by the loader, CLI, tests, and documentation.
const (
	DefaultService               = "host"
	DefaultMetricsInterval       = 10 * time.Second
	DefaultCheckpointPath        = "/var/lib/observe-scout/offsets.json"
	DefaultFingerprintBytes      = tail.DefaultFingerprintBytes
	DefaultLogFormat             = "plain"
	DefaultLogSeverity           = "info"
	DefaultLogBatchSize          = publish.DefaultLogBatchSize
	DefaultLogFlushInterval      = publish.DefaultLogFlushInterval
	DefaultLogBackoffInitial     = publish.DefaultLogBackoffInitial
	DefaultLogBackoffMax         = publish.DefaultLogBackoffMax
	DefaultShutdownTimeout       = 10 * time.Second
	DefaultMaxLineBytes          = tail.DefaultMaxLineBytes
	DefaultRescanInterval        = tail.DefaultRescanInterval
	DefaultPollInterval          = tail.DefaultPollInterval
	DefaultMultilineFlushTimeout = tail.DefaultMultilineFlushTimeout
	DefaultMultilineMaxBytes     = tail.DefaultMultilineMaxBytes
)

// ValidCollectors returns the canonical set of supported host metric collector
// names from scout/collect, which is the single authoritative definition.
func ValidCollectors() []string {
	return collect.ValidCollectorNames()
}

// ValidLogFormats returns the supported log source parser formats.
func ValidLogFormats() []string {
	return []string{"plain", "json", "logfmt"}
}

// ValidLogSeverities returns the supported log severity levels accepted by sdk/go.
func ValidLogSeverities() []string {
	return []string{"trace", "debug", "info", "warn", "error", "fatal"}
}

// DefaultDiskIgnoreFSTypes returns the default filesystem types excluded from
// disk metric collection.
func DefaultDiskIgnoreFSTypes() []string {
	return []string{"tmpfs", "devtmpfs", "overlay", "squashfs"}
}

// DefaultNetworkIgnoreInterfaces returns the default interface glob patterns
// excluded from network metric collection.
func DefaultNetworkIgnoreInterfaces() []string {
	return []string{"lo", "veth*", "docker*"}
}

// Config is the root configuration for observe-scout.
type Config struct {
	Observe ObserveConfig `yaml:"observe"`
	Metrics MetricsConfig `yaml:"metrics"`
	Logs    LogsConfig    `yaml:"logs"`

	// projectKey holds the secret resolved from Observe.ProjectKeyEnv.
	// It is unexported so it is never serialized to YAML or JSON.
	projectKey string

	// checkpointPathExplicit records whether logs.checkpoint_path was
	// explicitly set to a non-default value.
	checkpointPathExplicit bool
}

// ObserveConfig configures the connection and common metadata sent to Observe.
type ObserveConfig struct {
	Endpoint      string `yaml:"endpoint"`
	ProjectID     string `yaml:"project_id"`
	ProjectKeyEnv string `yaml:"project_key_env"`
	Environment   string `yaml:"environment"`
	Release       string `yaml:"release"`
	Service       string `yaml:"service"`
	ServerID      string `yaml:"server_id"`
}

// MetricsConfig configures host metric collection and Prometheus scraping.
type MetricsConfig struct {
	Interval   time.Duration  `yaml:"interval"`
	Collectors []string       `yaml:"collectors"`
	Disk       DiskConfig     `yaml:"disk"`
	Network    NetworkConfig  `yaml:"network"`
	Scrape     []ScrapeConfig `yaml:"scrape"`
}

// DiskConfig configures disk collector filtering.
type DiskConfig struct {
	IgnoreFSTypes []string `yaml:"ignore_fs_types"`
}

// NetworkConfig configures network collector filtering.
type NetworkConfig struct {
	IgnoreInterfaces []string `yaml:"ignore_interfaces"`
}

// ScrapeConfig configures a single Prometheus /metrics scrape target.
type ScrapeConfig struct {
	Name       string        `yaml:"name"`
	URL        string        `yaml:"url"`
	Service    string        `yaml:"service"`
	Interval   time.Duration `yaml:"interval"`
	Allow      []string      `yaml:"allow"`
	KeepLabels []string      `yaml:"keep_labels"`
}

// LogsConfig configures log file tailing, delivery batching, and checkpoint persistence.
type LogsConfig struct {
	CheckpointPath   string            `yaml:"checkpoint_path"`
	FingerprintBytes int               `yaml:"fingerprint_bytes"`
	BatchSize        int               `yaml:"batch_size"`
	FlushInterval    time.Duration     `yaml:"flush_interval"`
	BackoffInitial   time.Duration     `yaml:"backoff_initial"`
	BackoffMax       time.Duration     `yaml:"backoff_max"`
	Sources          []LogSourceConfig `yaml:"sources"`
}

// LogSourceConfig configures a single log file tail source.
type LogSourceConfig struct {
	Name                  string   `yaml:"name"`
	Paths                 []string `yaml:"paths"`
	Service               string   `yaml:"service"`
	Format                string   `yaml:"format"`
	DefaultSeverity       string   `yaml:"default_severity"`
	MultilineStartPattern string   `yaml:"multiline_start_pattern"`
}

// DefaultConfig returns a Config pre-populated with all default values.
func DefaultConfig() Config {
	return Config{
		Observe: ObserveConfig{
			Service: DefaultService,
		},
		Metrics: MetricsConfig{
			Interval:   DefaultMetricsInterval,
			Collectors: ValidCollectors(),
			Disk: DiskConfig{
				IgnoreFSTypes: DefaultDiskIgnoreFSTypes(),
			},
			Network: NetworkConfig{
				IgnoreInterfaces: DefaultNetworkIgnoreInterfaces(),
			},
		},
		Logs: LogsConfig{
			CheckpointPath:   DefaultCheckpointPath,
			FingerprintBytes: DefaultFingerprintBytes,
			BatchSize:        DefaultLogBatchSize,
			FlushInterval:    DefaultLogFlushInterval,
			BackoffInitial:   DefaultLogBackoffInitial,
			BackoffMax:       DefaultLogBackoffMax,
		},
	}
}

// Load reads a YAML configuration file from path, applies defaults, resolves
// secrets from the process environment, and validates fail-closed.
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("--config path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	cfg, err := Parse(data, os.Getenv, os.Hostname)
	if err != nil {
		return nil, fmt.Errorf("config %q: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes YAML bytes with strict unknown-field rejection, applies
// defaults, resolves secrets using lookupEnv, and validates fail-closed.
func Parse(data []byte, lookupEnv func(string) string, hostname func() (string, error)) (*Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	if hostname == nil {
		hostname = os.Hostname
	}

	cfg := DefaultConfig()
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("parse config yaml: file is empty")
		}
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("parse config yaml: multiple YAML documents are not supported")
		}
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}

	if err := cfg.applyDefaults(hostname); err != nil {
		return nil, err
	}
	if err := cfg.ValidateWithEnv(lookupEnv); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults(hostname func() (string, error)) error {
	if strings.TrimSpace(c.Observe.Service) == "" {
		c.Observe.Service = DefaultService
	}
	if strings.TrimSpace(c.Observe.ServerID) == "" {
		host, err := hostname()
		if err != nil {
			return fmt.Errorf("resolve default observe.server_id from hostname: %w", err)
		}
		c.Observe.ServerID = strings.TrimSpace(host)
	}

	for i := range c.Metrics.Scrape {
		if c.Metrics.Scrape[i].Interval == 0 {
			c.Metrics.Scrape[i].Interval = c.Metrics.Interval
		}
	}

	if c.Logs.CheckpointPath != DefaultCheckpointPath {
		c.checkpointPathExplicit = true
	}

	for i := range c.Logs.Sources {
		if strings.TrimSpace(c.Logs.Sources[i].Format) == "" {
			c.Logs.Sources[i].Format = DefaultLogFormat
		}
		if strings.TrimSpace(c.Logs.Sources[i].DefaultSeverity) == "" {
			c.Logs.Sources[i].DefaultSeverity = DefaultLogSeverity
		}
	}

	return nil
}

// Validate checks the configuration fail-closed using the process environment
// to resolve observe.project_key_env. It is usable directly on an in-memory
// Config without loading a file.
func (c *Config) Validate() error {
	return c.ValidateWithEnv(os.Getenv)
}

// ValidateWithEnv checks the configuration fail-closed using lookupEnv to
// resolve observe.project_key_env.
func (c *Config) ValidateWithEnv(lookupEnv func(string) string) error {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}

	keyEnv := strings.TrimSpace(c.Observe.ProjectKeyEnv)
	if keyEnv == "" {
		return errors.New("observe.project_key_env must not be empty")
	}
	projectKey := strings.TrimSpace(lookupEnv(keyEnv))
	if projectKey == "" {
		return fmt.Errorf("observe.project_key_env: environment variable %q is unset or empty", keyEnv)
	}

	// Delegate transport field validation (endpoint, project_id, project_key)
	// to sdk/go's Config.Validate as the single source of truth.
	if err := c.sdkConfigWithKey(projectKey).Validate(); err != nil {
		return wrapSDKConfigError(keyEnv, err)
	}

	if c.Metrics.Interval <= 0 {
		return fmt.Errorf("metrics.interval must be greater than 0, got %s", c.Metrics.Interval)
	}

	validCollectors := ValidCollectors()
	seenCollectors := make(map[string]struct{}, len(c.Metrics.Collectors))
	for _, name := range c.Metrics.Collectors {
		trimmed := strings.TrimSpace(name)
		switch trimmed {
		case "!" + collect.ScoutCollectorName,
			"-" + collect.ScoutCollectorName,
			"~" + collect.ScoutCollectorName,
			"no-" + collect.ScoutCollectorName:
			return fmt.Errorf("metrics.collectors: %q self-observability collector is always enabled and cannot be disabled", collect.ScoutCollectorName)
		case collect.ScoutCollectorName:
			return fmt.Errorf("metrics.collectors: %q self-observability collector is always enabled and cannot be disabled or configured", collect.ScoutCollectorName)
		}
		if !slices.Contains(validCollectors, trimmed) {
			return fmt.Errorf("metrics.collectors: unknown collector %q (valid: %s)", name, strings.Join(validCollectors, ", "))
		}
		if _, dup := seenCollectors[trimmed]; dup {
			return fmt.Errorf("metrics.collectors: duplicate collector %q", trimmed)
		}
		seenCollectors[trimmed] = struct{}{}
	}

	if len(c.Metrics.Collectors) == 0 && len(c.Metrics.Scrape) == 0 && len(c.Logs.Sources) == 0 {
		return errors.New("configuration would publish nothing: at least one of metrics.collectors, metrics.scrape, or logs.sources must be non-empty")
	}

	if err := validateNetworkConfig(c.Metrics.Network); err != nil {
		return err
	}

	if err := validateScrapeTargets(c.Metrics.Scrape); err != nil {
		return err
	}

	if err := validateLogsConfig(c.Logs); err != nil {
		return err
	}

	c.projectKey = projectKey
	return nil
}

func wrapSDKConfigError(keyEnv string, err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Endpoint"):
		return fmt.Errorf("observe.endpoint: %w", err)
	case strings.Contains(msg, "ProjectID"):
		return fmt.Errorf("observe.project_id: %w", err)
	case strings.Contains(msg, "ProjectKey"):
		return fmt.Errorf("observe.project_key_env (%s): %w", keyEnv, err)
	default:
		return fmt.Errorf("observe: %w", err)
	}
}

func validateNetworkConfig(network NetworkConfig) error {
	for i, pattern := range network.IgnoreInterfaces {
		if strings.TrimSpace(pattern) == "" {
			return fmt.Errorf("metrics.network.ignore_interfaces[%d] must not be empty", i)
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("metrics.network.ignore_interfaces[%d]: invalid glob pattern %q: %w", i, pattern, err)
		}
	}
	return nil
}

func validateScrapeTargets(targets []ScrapeConfig) error {
	seenNames := make(map[string]struct{}, len(targets))
	for i, target := range targets {
		name := strings.TrimSpace(target.Name)
		if name == "" {
			return fmt.Errorf("metrics.scrape[%d].name must not be empty", i)
		}
		if _, dup := seenNames[name]; dup {
			return fmt.Errorf("metrics.scrape: duplicate target name %q", name)
		}
		seenNames[name] = struct{}{}

		rawURL := strings.TrimSpace(target.URL)
		if rawURL == "" {
			return fmt.Errorf("metrics.scrape[%d].url (%s) must not be empty", i, name)
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("metrics.scrape[%d].url (%s) must be an absolute http or https URL", i, name)
		}

		if target.Interval < 0 {
			return fmt.Errorf("metrics.scrape[%d].interval (%s) must not be negative", i, name)
		}

		if len(target.Allow) == 0 {
			return fmt.Errorf("metrics.scrape[%d].allow (%s) must not be empty; implicit scrape-all is not allowed", i, name)
		}
		for j, metricName := range target.Allow {
			trimmed := strings.TrimSpace(metricName)
			if trimmed == "" {
				return fmt.Errorf("metrics.scrape[%d].allow[%d] (%s) must not be empty", i, j, name)
			}
			if strings.ContainsRune(trimmed, '*') {
				return fmt.Errorf("metrics.scrape[%d].allow[%d] (%s) must not contain wildcards: %q", i, j, name, metricName)
			}
		}
		for j, labelName := range target.KeepLabels {
			trimmed := strings.TrimSpace(labelName)
			if trimmed == "" {
				return fmt.Errorf("metrics.scrape[%d].keep_labels[%d] (%s) must not be empty", i, j, name)
			}
			if strings.ContainsRune(trimmed, '*') {
				return fmt.Errorf("metrics.scrape[%d].keep_labels[%d] (%s) must not contain wildcards: %q", i, j, name, labelName)
			}
			if collect.IsReservedSemanticAttribute(trimmed) {
				return fmt.Errorf("metrics.scrape[%d].keep_labels[%d] (%s) must not include reserved semantic attribute %q", i, j, name, trimmed)
			}
		}
	}
	return nil
}

func validateLogsConfig(logs LogsConfig) error {
	if logs.FingerprintBytes <= 0 {
		return fmt.Errorf("logs.fingerprint_bytes must be greater than 0, got %d", logs.FingerprintBytes)
	}
	if logs.BatchSize <= 0 {
		return fmt.Errorf("logs.batch_size must be greater than 0, got %d", logs.BatchSize)
	}
	if logs.FlushInterval <= 0 {
		return fmt.Errorf("logs.flush_interval must be greater than 0, got %s", logs.FlushInterval)
	}
	if logs.BackoffInitial <= 0 {
		return fmt.Errorf("logs.backoff_initial must be greater than 0, got %s", logs.BackoffInitial)
	}
	if logs.BackoffMax < logs.BackoffInitial {
		return fmt.Errorf("logs.backoff_max (%s) must be greater than or equal to logs.backoff_initial (%s)", logs.BackoffMax, logs.BackoffInitial)
	}
	if len(logs.Sources) > 0 && strings.TrimSpace(logs.CheckpointPath) == "" {
		return errors.New("logs.checkpoint_path must not be empty when logs.sources is configured")
	}

	validFormats := ValidLogFormats()
	validSeverities := ValidLogSeverities()
	seenNames := make(map[string]struct{}, len(logs.Sources))
	for i, source := range logs.Sources {
		name := strings.TrimSpace(source.Name)
		if name == "" {
			return fmt.Errorf("logs.sources[%d].name must not be empty", i)
		}
		if _, dup := seenNames[name]; dup {
			return fmt.Errorf("logs.sources: duplicate source name %q", name)
		}
		seenNames[name] = struct{}{}

		if len(source.Paths) == 0 {
			return fmt.Errorf("logs.sources[%d].paths (%s) must not be empty", i, name)
		}
		for j, pattern := range source.Paths {
			if strings.TrimSpace(pattern) == "" {
				return fmt.Errorf("logs.sources[%d].paths[%d] (%s) must not be empty", i, j, name)
			}
			if _, err := filepath.Match(pattern, ""); err != nil {
				return fmt.Errorf("logs.sources[%d].paths[%d] (%s) invalid glob pattern %q: %w", i, j, name, pattern, err)
			}
		}

		format := strings.TrimSpace(source.Format)
		if !slices.Contains(validFormats, format) {
			return fmt.Errorf("logs.sources[%d].format (%s) must be one of %s, got %q", i, name, strings.Join(validFormats, ", "), source.Format)
		}

		severity := strings.TrimSpace(source.DefaultSeverity)
		if !slices.Contains(validSeverities, severity) {
			return fmt.Errorf("logs.sources[%d].default_severity (%s) must be one of %s, got %q", i, name, strings.Join(validSeverities, ", "), source.DefaultSeverity)
		}

		if source.MultilineStartPattern != "" {
			if _, err := regexp.Compile(source.MultilineStartPattern); err != nil {
				return fmt.Errorf("logs.sources[%d].multiline_start_pattern (%s) is not a valid regexp: %w", i, name, err)
			}
		}
	}
	return nil
}

// SDKConfig returns the observe.Config mapped from this scout configuration,
// including the resolved project key.
func (c *Config) SDKConfig() observe.Config {
	key := c.projectKey
	if key == "" && strings.TrimSpace(c.Observe.ProjectKeyEnv) != "" {
		key = strings.TrimSpace(os.Getenv(strings.TrimSpace(c.Observe.ProjectKeyEnv)))
	}
	return c.sdkConfigWithKey(key)
}

func (c *Config) sdkConfigWithKey(projectKey string) observe.Config {
	return observe.Config{
		Endpoint:    c.Observe.Endpoint,
		ProjectID:   c.Observe.ProjectID,
		ProjectKey:  projectKey,
		Service:     c.Observe.Service,
		ServerID:    c.Observe.ServerID,
		Environment: c.Observe.Environment,
		Release:     c.Observe.Release,
	}
}

// CheckCheckpointDir verifies without creating any files or directories that
// the parent directory of logs.checkpoint_path exists and is writable.
// When no log sources are configured and logs.checkpoint_path was left at its
// default value, CheckCheckpointDir returns nil.
func (c *Config) CheckCheckpointDir() error {
	if len(c.Logs.Sources) == 0 && !c.checkpointPathExplicit {
		return nil
	}
	path := strings.TrimSpace(c.Logs.CheckpointPath)
	if path == "" {
		return errors.New("logs.checkpoint_path must not be empty")
	}
	dir := filepath.Dir(path)
	if err := checkDirWritable(dir); err != nil {
		return fmt.Errorf("logs.checkpoint_path directory %q is not writable: %w", dir, err)
	}
	return nil
}

// CheckLogGlobs evaluates configured log source glob patterns and returns
// non-fatal warnings for any pattern that currently matches zero files.
func (c *Config) CheckLogGlobs() []string {
	var warnings []string
	for _, source := range c.Logs.Sources {
		for _, pattern := range source.Paths {
			matches, err := filepath.Glob(pattern)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("logs.sources[%s]: glob %q failed: %v", source.Name, pattern, err))
				continue
			}
			if len(matches) == 0 {
				warnings = append(warnings, fmt.Sprintf("logs.sources[%s]: glob %q matched zero files", source.Name, pattern))
			}
		}
	}
	return warnings
}
