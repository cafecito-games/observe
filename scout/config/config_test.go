// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, err)

	assert.Equal(t, DefaultService, cfg.Observe.Service)
	assert.Equal(t, "edge-box-01", cfg.Observe.ServerID)
	assert.Equal(t, DefaultMetricsInterval, cfg.Metrics.Interval)
	assert.Equal(t, ValidCollectors(), cfg.Metrics.Collectors)
	assert.Equal(t, DefaultDiskIgnoreFSTypes(), cfg.Metrics.Disk.IgnoreFSTypes)
	assert.Equal(t, DefaultNetworkIgnoreInterfaces(), cfg.Metrics.Network.IgnoreInterfaces)
	assert.Equal(t, DefaultCheckpointPath, cfg.Logs.CheckpointPath)
	assert.Equal(t, DefaultFingerprintBytes, cfg.Logs.FingerprintBytes)

	sdkCfg := cfg.SDKConfig()
	assert.Equal(t, "https://observe.internal:8080", sdkCfg.Endpoint)
	assert.Equal(t, "2", sdkCfg.ProjectID)
	assert.Equal(t, testProjectKey, sdkCfg.ProjectKey)
	assert.Equal(t, DefaultService, sdkCfg.Service)
	assert.Equal(t, "edge-box-01", sdkCfg.ServerID)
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
	require.NoError(t, err)

	assert.Equal(t, "custom-host", cfg.Observe.Service)
	assert.Equal(t, "web-01.internal", cfg.Observe.ServerID)
	assert.Equal(t, "prod", cfg.Observe.Environment)
	assert.Equal(t, "1.2.3", cfg.Observe.Release)
	assert.Equal(t, 30*time.Second, cfg.Metrics.Interval)
	require.Len(t, cfg.Metrics.Scrape, 1)
	assert.Equal(t, 15*time.Second, cfg.Metrics.Scrape[0].Interval)
	require.Len(t, cfg.Logs.Sources, 2)
	assert.Equal(t, DefaultLogFormat, cfg.Logs.Sources[1].Format)
	assert.Equal(t, DefaultLogSeverity, cfg.Logs.Sources[1].DefaultSeverity)
}

func TestValidateStandaloneWithoutLoadingFile(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_STANDALONE_KEY", testProjectKey)

	cfg := DefaultConfig()
	cfg.Observe.Endpoint = "https://observe.internal:8080"
	cfg.Observe.ProjectID = "7"
	cfg.Observe.ProjectKeyEnv = "OBSERVE_SCOUT_STANDALONE_KEY"

	require.NoError(t, cfg.Validate())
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
			require.Error(t, err)
			assert.ErrorContains(t, err, "observe.project_key_env")
			assert.ErrorContains(t, err, "OBSERVE_SCOUT_MISSING_KEY")
		})
	}
}

func TestLoadMissingAndUnreadablePath(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	_, err := Load(missingPath)
	require.Error(t, err)
	assert.ErrorContains(t, err, missingPath)

	_, err = Load("")
	require.Error(t, err)
	assert.ErrorContains(t, err, "--config")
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
			require.Error(t, err)
			for _, want := range tc.wantText {
				assert.ErrorContains(t, err, want)
			}
			assert.NotContains(t, err.Error(), testProjectKey, "error leaked project key")
		})
	}
}

func TestCheckCheckpointDirReadOnly(t *testing.T) {
	base := t.TempDir()
	missingDir := filepath.Join(base, "nonexistent")
	cfg := DefaultConfig()
	cfg.Logs.CheckpointPath = filepath.Join(missingDir, "offsets.json")
	cfg.Logs.Sources = []LogSourceConfig{{Name: "app", Paths: []string{"/tmp/*.log"}, Format: "plain"}}

	err := cfg.CheckCheckpointDir()
	require.Error(t, err)
	assert.ErrorContains(t, err, "logs.checkpoint_path")

	// Verify read-only: directory must not have been created.
	_, err = os.Stat(missingDir)
	require.ErrorIs(t, err, os.ErrNotExist, "CheckCheckpointDir must not create directories")

	// Unwritable existing directory.
	roDir := filepath.Join(base, "readonly")
	require.NoError(t, os.Mkdir(roDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	cfg.Logs.CheckpointPath = filepath.Join(roDir, "offsets.json")
	require.Error(t, cfg.CheckCheckpointDir())

	// Writable directory succeeds without creating files.
	rwDir := filepath.Join(base, "writable")
	require.NoError(t, os.Mkdir(rwDir, 0o755))
	cfg.Logs.CheckpointPath = filepath.Join(rwDir, "offsets.json")
	require.NoError(t, cfg.CheckCheckpointDir())
	entries, err := os.ReadDir(rwDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "CheckCheckpointDir created unexpected files")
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
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "future-app")
	assert.Contains(t, warnings[0], "zero files")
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
	require.NoError(t, err)

	jsonBytes, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NotContains(t, string(jsonBytes), testProjectKey, "project key leaked into JSON serialization")

	yamlBytes, err := yaml.Marshal(cfg)
	require.NoError(t, err)
	require.NotContains(t, string(yamlBytes), testProjectKey, "project key leaked into YAML serialization")
}

func TestValidateNetworkIgnoreInterfacesGlobs(t *testing.T) {
	env := stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	})

	cases := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "invalid glob syntax",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  network:
    ignore_interfaces: ["lo", "[unclosed"]
`,
			wantError: "metrics.network.ignore_interfaces[1]",
		},
		{
			name: "empty pattern",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  network:
    ignore_interfaces: ["   "]
`,
			wantError: "metrics.network.ignore_interfaces[0]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), env, stubHostname("host-1"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestLogsDeliveryDefaultsAndValidation(t *testing.T) {
	env := stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	})

	minimal := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`)
	cfg, err := Parse(minimal, env, stubHostname("host-1"))
	require.NoError(t, err)
	assert.Equal(t, DefaultLogBatchSize, cfg.Logs.BatchSize)
	assert.Equal(t, DefaultLogFlushInterval, cfg.Logs.FlushInterval)
	assert.Equal(t, DefaultLogBackoffInitial, cfg.Logs.BackoffInitial)
	assert.Equal(t, DefaultLogBackoffMax, cfg.Logs.BackoffMax)

	custom := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  batch_size: 25
  flush_interval: 2s
  backoff_initial: 100ms
  backoff_max: 10s
`)
	cfg, err = Parse(custom, env, stubHostname("host-1"))
	require.NoError(t, err)
	assert.Equal(t, 25, cfg.Logs.BatchSize)
	assert.Equal(t, 2*time.Second, cfg.Logs.FlushInterval)
	assert.Equal(t, 100*time.Millisecond, cfg.Logs.BackoffInitial)
	assert.Equal(t, 10*time.Second, cfg.Logs.BackoffMax)

	invalidCases := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "zero batch size",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  batch_size: 0
`,
			wantError: "logs.batch_size",
		},
		{
			name: "zero flush interval",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  flush_interval: 0s
`,
			wantError: "logs.flush_interval",
		},
		{
			name: "zero backoff initial",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  backoff_initial: 0s
`,
			wantError: "logs.backoff_initial",
		},
		{
			name: "backoff max less than initial",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  backoff_initial: 5s
  backoff_max: 1s
`,
			wantError: "logs.backoff_max",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), env, stubHostname("host-1"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestScoutCollectorCannotBeDisabledInConfig(t *testing.T) {
	env := stubEnv(map[string]string{"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey})

	for _, rawEntry := range []string{"!scout", "-scout", "~scout", "no-scout", "scout"} {
		t.Run(rawEntry, func(t *testing.T) {
			raw := []byte(`
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: [cpu, "` + rawEntry + `"]
`)
			_, err := Parse(raw, env, stubHostname("host-1"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "scout")
			assert.Contains(t, err.Error(), "cannot be disabled")
		})
	}
}
