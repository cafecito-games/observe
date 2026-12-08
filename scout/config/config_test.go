// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const testProjectKey = "scout-secret-key-do-not-leak-9f8e7d"

func stubEnv(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func stubHostname(name string) func() (string, error) {
	return func() (string, error) {
		return name, nil
	}
}

func TestParseMinimalValidConfigAppliesDefaults(t *testing.T) {
	raw := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`)

	cfg, err := Parse(raw, stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	}), stubHostname("edge-box-01"))
	if err != nil {
		t.Fatalf("Parse minimal config failed: %v", err)
	}

	if cfg.Observe.Service != DefaultService {
		t.Errorf("Observe.Service = %q, want %q", cfg.Observe.Service, DefaultService)
	}
	if cfg.Observe.ServerID != "edge-box-01" {
		t.Errorf("Observe.ServerID = %q, want %q", cfg.Observe.ServerID, "edge-box-01")
	}
	if cfg.Metrics.Interval != DefaultMetricsInterval {
		t.Errorf("Metrics.Interval = %s, want %s", cfg.Metrics.Interval, DefaultMetricsInterval)
	}
	if !slices.Equal(cfg.Metrics.Collectors, ValidCollectors()) {
		t.Errorf("Metrics.Collectors = %v, want %v", cfg.Metrics.Collectors, ValidCollectors())
	}
	if !slices.Equal(cfg.Metrics.Disk.IgnoreFSTypes, DefaultDiskIgnoreFSTypes()) {
		t.Errorf("Metrics.Disk.IgnoreFSTypes = %v, want %v", cfg.Metrics.Disk.IgnoreFSTypes, DefaultDiskIgnoreFSTypes())
	}
	if !slices.Equal(cfg.Metrics.Network.IgnoreInterfaces, DefaultNetworkIgnoreInterfaces()) {
		t.Errorf("Metrics.Network.IgnoreInterfaces = %v, want %v", cfg.Metrics.Network.IgnoreInterfaces, DefaultNetworkIgnoreInterfaces())
	}
	if cfg.Logs.CheckpointPath != DefaultCheckpointPath {
		t.Errorf("Logs.CheckpointPath = %q, want %q", cfg.Logs.CheckpointPath, DefaultCheckpointPath)
	}
	if cfg.Logs.FingerprintBytes != DefaultFingerprintBytes {
		t.Errorf("Logs.FingerprintBytes = %d, want %d", cfg.Logs.FingerprintBytes, DefaultFingerprintBytes)
	}

	sdkCfg := cfg.SDKConfig()
	if sdkCfg.Endpoint != "https://observe.internal:8080" || sdkCfg.ProjectID != "2" || sdkCfg.ProjectKey != testProjectKey {
		t.Errorf("SDKConfig() did not propagate observe fields: endpoint=%q project_id=%q", sdkCfg.Endpoint, sdkCfg.ProjectID)
	}
	if sdkCfg.Service != DefaultService || sdkCfg.ServerID != "edge-box-01" {
		t.Errorf("SDKConfig() metadata mismatch: service=%q server_id=%q", sdkCfg.Service, sdkCfg.ServerID)
	}
}

func TestParseFullyPopulatedConfig(t *testing.T) {
	raw := []byte(`
observe:
  endpoint: https://observe.internal:8080/ingest
  project_id: "42"
  project_key_env: CUSTOM_SCOUT_KEY
  environment: prod
  release: "1.2.3"
  service: custom-host
  server_id: web-01.internal

metrics:
  interval: 30s
  collectors: [cpu, memory]
  disk:
    ignore_fs_types: [tmpfs]
  network:
    ignore_interfaces: [lo]
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      service: postgres
      interval: 15s
      allow:
        - pg_up
        - pg_stat_database_numbackends
      keep_labels: [datname, state]

logs:
  checkpoint_path: /tmp/offsets.json
  fingerprint_bytes: 2048
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      service: nginx
      format: json
      default_severity: warn
      multiline_start_pattern: "^\\{"
    - name: app
      paths: [/var/log/app.log]
`)

	cfg, err := Parse(raw, stubEnv(map[string]string{
		"CUSTOM_SCOUT_KEY": testProjectKey,
	}), stubHostname("ignored-host"))
	if err != nil {
		t.Fatalf("Parse full config failed: %v", err)
	}

	if cfg.Observe.Service != "custom-host" || cfg.Observe.ServerID != "web-01.internal" {
		t.Errorf("unexpected observe identity: service=%q server_id=%q", cfg.Observe.Service, cfg.Observe.ServerID)
	}
	if cfg.Observe.Environment != "prod" || cfg.Observe.Release != "1.2.3" {
		t.Errorf("unexpected observe metadata: env=%q release=%q", cfg.Observe.Environment, cfg.Observe.Release)
	}
	if cfg.Metrics.Interval != 30*time.Second {
		t.Errorf("Metrics.Interval = %s, want 30s", cfg.Metrics.Interval)
	}
	if len(cfg.Metrics.Scrape) != 1 || cfg.Metrics.Scrape[0].Interval != 15*time.Second {
		t.Errorf("unexpected scrape config: %+v", cfg.Metrics.Scrape)
	}
	if len(cfg.Logs.Sources) != 2 {
		t.Fatalf("expected 2 log sources, got %d", len(cfg.Logs.Sources))
	}
	if cfg.Logs.Sources[1].Format != DefaultLogFormat {
		t.Errorf("second log source default format = %q, want %q", cfg.Logs.Sources[1].Format, DefaultLogFormat)
	}
	if cfg.Logs.Sources[1].DefaultSeverity != DefaultLogSeverity {
		t.Errorf("second log source default severity = %q, want %q", cfg.Logs.Sources[1].DefaultSeverity, DefaultLogSeverity)
	}
}

func TestValidateStandaloneWithoutLoadingFile(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_STANDALONE_KEY", testProjectKey)

	cfg := DefaultConfig()
	cfg.Observe.Endpoint = "https://observe.internal:8080"
	cfg.Observe.ProjectID = "7"
	cfg.Observe.ProjectKeyEnv = "OBSERVE_SCOUT_STANDALONE_KEY"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() on valid in-memory Config failed: %v", err)
	}
}

// TestRegressionIssue8_UnsetProjectKeyEnvFailsClosed guards against the fail-open
// defect fixed in issue #8, where an unset secret env var silently disabled auth.
func TestRegressionIssue8_UnsetProjectKeyEnvFailsClosed(t *testing.T) {
	raw := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_MISSING_KEY
`)

	for name, envVal := range map[string]string{
		"unset":      "",
		"whitespace": "   \t\n  ",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(raw, stubEnv(map[string]string{
				"OBSERVE_SCOUT_MISSING_KEY": envVal,
			}), stubHostname("host-1"))
			if err == nil {
				t.Fatal("expected error for unset/empty project_key_env, got nil")
			}
			msg := err.Error()
			if !strings.Contains(msg, "observe.project_key_env") || !strings.Contains(msg, "OBSERVE_SCOUT_MISSING_KEY") {
				t.Errorf("error %q should name observe.project_key_env and OBSERVE_SCOUT_MISSING_KEY", msg)
			}
		})
	}
}

func TestLoadMissingAndUnreadablePath(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	_, err := Load(missingPath)
	if err == nil {
		t.Fatal("expected error for missing config path")
	}
	if !strings.Contains(err.Error(), missingPath) {
		t.Errorf("error %q should name missing path %q", err.Error(), missingPath)
	}

	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "--config") {
		t.Errorf("expected error naming --config for empty path, got %v", err)
	}
}

func TestFailClosedTable(t *testing.T) {
	env := stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	})

	cases := []struct {
		name     string
		yaml     string
		wantText []string
	}{
		{
			name: "malformed yaml includes line number",
			yaml: "observe:\n  endpoint: [\n",
			wantText: []string{
				"line",
			},
		},
		{
			name: "unknown yaml field rejected",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  bogus_typo_field: true
`,
			wantText: []string{"bogus_typo_field"},
		},
		{
			name: "inlined project_key rejected as unknown field",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key: inline-secret-should-fail
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantText: []string{"project_key"},
		},
		{
			name: "observe.endpoint empty",
			yaml: `
observe:
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantText: []string{"observe.endpoint"},
		},
		{
			name: "observe.endpoint not absolute http/https",
			yaml: `
observe:
  endpoint: ftp://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantText: []string{"observe.endpoint"},
		},
		{
			name: "observe.project_id empty",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantText: []string{"observe.project_id"},
		},
		{
			name: "observe.project_key_env empty",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
`,
			wantText: []string{"observe.project_key_env"},
		},
		{
			name: "metrics.interval zero",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  interval: 0s
`,
			wantText: []string{"metrics.interval"},
		},
		{
			name: "metrics.interval negative",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  interval: -5s
`,
			wantText: []string{"metrics.interval"},
		},
		{
			name: "unknown collector lists valid names",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: [cpu, gpu]
`,
			wantText: []string{"metrics.collectors", "gpu", "cpu", "memory", "load", "disk", "network", "host"},
		},
		{
			name: "empty collectors scrape and logs sources",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: []
`,
			wantText: []string{"metrics.collectors", "metrics.scrape", "logs.sources"},
		},
		{
			name: "scrape allow absent",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
`,
			wantText: []string{"metrics.scrape", "allow"},
		},
		{
			name: "scrape allow empty",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: []
`,
			wantText: []string{"metrics.scrape", "allow"},
		},
		{
			name: "duplicate scrape name",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: [pg_up]
    - name: postgres
      url: http://127.0.0.1:9188/metrics
      allow: [pg_up]
`,
			wantText: []string{"metrics.scrape", "duplicate", "postgres"},
		},
		{
			name: "duplicate log source name",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: nginx
      paths: [/var/log/nginx/a.log]
    - name: nginx
      paths: [/var/log/nginx/b.log]
`,
			wantText: []string{"logs.sources", "duplicate", "nginx"},
		},
		{
			name: "log source paths empty",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: nginx
      paths: []
`,
			wantText: []string{"logs.sources", "paths"},
		},
		{
			name: "log source invalid format",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      format: xml
`,
			wantText: []string{"logs.sources", "format", "xml"},
		},
		{
			name: "log source invalid default_severity",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      default_severity: warning
`,
			wantText: []string{"logs.sources", "default_severity", "warning"},
		},
		{
			name: "log source invalid multiline_start_pattern",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      multiline_start_pattern: "["
`,
			wantText: []string{"logs.sources", "multiline_start_pattern"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), env, stubHostname("host-1"))
			if err == nil {
				t.Fatalf("expected error for %q, got nil", tc.name)
			}
			msg := err.Error()
			for _, want := range tc.wantText {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q missing expected substring %q", msg, want)
				}
			}
			if strings.Contains(msg, testProjectKey) {
				t.Errorf("error leaked project key: %q", msg)
			}
		})
	}
}

func TestCheckCheckpointDirReadOnly(t *testing.T) {
	base := t.TempDir()
	missingDir := filepath.Join(base, "nonexistent")
	cfg := DefaultConfig()
	cfg.Logs.CheckpointPath = filepath.Join(missingDir, "offsets.json")
	cfg.Logs.Sources = []LogSourceConfig{{Name: "app", Paths: []string{"/tmp/*.log"}, Format: "plain"}}

	if err := cfg.CheckCheckpointDir(); err == nil {
		t.Fatal("expected error for non-existent checkpoint directory")
	} else if !strings.Contains(err.Error(), "logs.checkpoint_path") {
		t.Errorf("error %q should name logs.checkpoint_path", err.Error())
	}

	// Verify read-only: directory must not have been created.
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("CheckCheckpointDir must not create directories, stat err=%v", err)
	}

	// Unwritable existing directory.
	roDir := filepath.Join(base, "readonly")
	if err := os.Mkdir(roDir, 0o555); err != nil {
		t.Fatalf("mkdir readonly: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	cfg.Logs.CheckpointPath = filepath.Join(roDir, "offsets.json")
	if err := cfg.CheckCheckpointDir(); err == nil {
		t.Fatal("expected error for read-only checkpoint directory")
	}

	// Writable directory succeeds without creating files.
	rwDir := filepath.Join(base, "writable")
	if err := os.Mkdir(rwDir, 0o755); err != nil {
		t.Fatalf("mkdir writable: %v", err)
	}
	cfg.Logs.CheckpointPath = filepath.Join(rwDir, "offsets.json")
	if err := cfg.CheckCheckpointDir(); err != nil {
		t.Fatalf("expected writable checkpoint directory to pass, got: %v", err)
	}
	entries, err := os.ReadDir(rwDir)
	if err != nil {
		t.Fatalf("readdir writable: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("CheckCheckpointDir created unexpected files: %v", entries)
	}
}

func TestCheckLogGlobsZeroMatchesWarns(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.Logs.Sources = []LogSourceConfig{
		{
			Name:   "future-app",
			Paths:  []string{filepath.Join(dir, "*.log")},
			Format: "plain",
		},
	}

	warnings := cfg.CheckLogGlobs()
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning for zero glob matches, got %v", warnings)
	}
	if !strings.Contains(warnings[0], "future-app") || !strings.Contains(warnings[0], "zero files") {
		t.Errorf("unexpected warning: %q", warnings[0])
	}
}

func TestSecretNeverSerialized(t *testing.T) {
	raw := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`)
	cfg, err := Parse(raw, stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	}), stubHostname("host-1"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	jsonBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if strings.Contains(string(jsonBytes), testProjectKey) {
		t.Fatalf("project key leaked into JSON serialization")
	}

	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("yaml.Marshal failed: %v", err)
	}
	if strings.Contains(string(yamlBytes), testProjectKey) {
		t.Fatalf("project key leaked into YAML serialization")
	}
}
