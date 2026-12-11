// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func signedProjectBaseYAML(t *testing.T, subjectQuotasBlock string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)

	var sb strings.Builder
	sb.WriteString(`server:
  query_token: test-query-token
projects:
  - id: "2"
    slug: game-client
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth.example.com
          keys:
            - kid: k1
              public_key: `)
	sb.WriteString(pubB64)
	sb.WriteString("\n")
	if subjectQuotasBlock != "" {
		sb.WriteString("    subject_quotas:\n")
		for line := range strings.SplitSeq(strings.TrimRight(subjectQuotasBlock, "\n"), "\n") {
			sb.WriteString("      ")
			sb.WriteString(line)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func TestSubjectQuotas_DefaultsAndValidConfigs(t *testing.T) {
	t.Parallel()

	t.Run("omitted subject_quotas disables policy cleanly", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, "")
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)

		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		assert.False(t, policy.Enabled())
		assert.Empty(t, policy.Projects)
	})

	t.Run("defaults applied for bursts, table caps, and idle_ttl", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, `
requests_per_sec: 10
bytes_per_sec: 262144
metrics_per_sec: 100
logs_per_sec: 50
events_per_min: 30
items_per_sec: 200
session_requests_per_sec: 5
session_bytes_per_sec: 131072
session_metrics_per_sec: 50
session_logs_per_sec: 25
session_events_per_min: 15
session_items_per_sec: 100
require_session: true
`)
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)

		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		require.True(t, policy.Enabled())

		proj, ok := policy.Projects["2"]
		require.True(t, ok)
		assert.Equal(t, 10, proj.RequestsPerSec)
		assert.Equal(t, 100, proj.RequestsBurst)
		assert.Equal(t, int64(262144), proj.BytesPerSec)
		assert.Equal(t, int64(2621440), proj.BytesBurst)
		assert.Equal(t, 100, proj.MetricsPerSec)
		assert.Equal(t, 50, proj.LogsPerSec)
		assert.Equal(t, 30, proj.EventsPerMin)
		assert.Equal(t, 200, proj.ItemsPerSec)

		assert.Equal(t, 5, proj.SessionRequestsPerSec)
		assert.Equal(t, 50, proj.SessionRequestsBurst)
		assert.Equal(t, int64(131072), proj.SessionBytesPerSec)
		assert.Equal(t, int64(1310720), proj.SessionBytesBurst)
		assert.Equal(t, 50, proj.SessionMetricsPerSec)
		assert.Equal(t, 25, proj.SessionLogsPerSec)
		assert.Equal(t, 15, proj.SessionEventsPerMin)
		assert.Equal(t, 100, proj.SessionItemsPerSec)
		assert.True(t, proj.RequireSession)

		assert.Equal(t, config.DefaultSubjectQuotaMaxSubjects, proj.MaxSubjects)
		assert.Equal(t, config.DefaultSubjectQuotaMaxSessions, proj.MaxSessions)
		assert.Equal(t, config.DefaultSubjectQuotaIdleTTL, proj.IdleTTL)
	})

	t.Run("explicit bursts, caps, and idle_ttl are preserved", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, `
requests_per_sec: 10
requests_burst: 20
bytes_per_sec: 262144
bytes_burst: 524288
session_requests_per_sec: 5
session_requests_burst: 10
session_bytes_per_sec: 131072
session_bytes_burst: 262144
max_subjects: 500
max_sessions: 750
idle_ttl: 5m
`)
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)

		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		proj := policy.Projects["2"]
		assert.Equal(t, 20, proj.RequestsBurst)
		assert.Equal(t, int64(524288), proj.BytesBurst)
		assert.Equal(t, 10, proj.SessionRequestsBurst)
		assert.Equal(t, int64(262144), proj.SessionBytesBurst)
		assert.Equal(t, 500, proj.MaxSubjects)
		assert.Equal(t, 750, proj.MaxSessions)
		assert.Equal(t, 5*time.Minute, proj.IdleTTL)
	})

	t.Run("require_session only without budgets is valid and leaves tables disabled", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, `
require_session: true
`)
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)

		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		require.True(t, policy.Enabled())
		proj := policy.Projects["2"]
		assert.True(t, proj.RequireSession)
		assert.False(t, proj.SubjectConfigured())
		assert.False(t, proj.SessionConfigured())
		assert.Zero(t, proj.MaxSubjects)
		assert.Zero(t, proj.MaxSessions)
		assert.Zero(t, proj.IdleTTL)
	})

	t.Run("session-only budgets leave subject table disabled", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, `
session_metrics_per_sec: 25
max_sessions: 200
idle_ttl: 3m
`)
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)

		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		proj := policy.Projects["2"]
		assert.False(t, proj.SubjectConfigured())
		assert.True(t, proj.SessionConfigured())
		assert.Zero(t, proj.MaxSubjects)
		assert.Equal(t, 200, proj.MaxSessions)
		assert.Equal(t, 3*time.Minute, proj.IdleTTL)
	})

	t.Run("burst multiplication caps without integer overflow", func(t *testing.T) {
		t.Parallel()
		quotas := config.ProjectSubjectQuotasConfig{
			RequestsPerSec:        math.MaxInt,
			BytesPerSec:           math.MaxInt64,
			SessionRequestsPerSec: math.MaxInt,
			SessionBytesPerSec:    math.MaxInt64,
		}
		assert.Equal(t, math.MaxInt, quotas.EffectiveRequestsBurst())
		assert.Equal(t, int64(math.MaxInt64), quotas.EffectiveBytesBurst())
		assert.Equal(t, math.MaxInt, quotas.EffectiveSessionRequestsBurst())
		assert.Equal(t, int64(math.MaxInt64), quotas.EffectiveSessionBytesBurst())
	})
}

func TestSubjectQuotas_RejectsNonSignedModesAndSystemProject(t *testing.T) {
	t.Parallel()

	t.Run("rejected on implicit public project", func(t *testing.T) {
		t.Parallel()
		raw := `
server:
  query_token: test-query-token
projects:
  - id: "1"
    slug: web
    public_keys: ["pub-key-1"]
    subject_quotas:
      requests_per_sec: 10
`
		_, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("rejected on explicit public project", func(t *testing.T) {
		t.Parallel()
		raw := `
server:
  query_token: test-query-token
projects:
  - id: "1"
    slug: web
    public_keys: ["pub-key-1"]
    ingest_policy:
      mode: public
    subject_quotas:
      require_session: true
`
		_, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("rejected on private project", func(t *testing.T) {
		t.Parallel()
		raw := `
server:
  query_token: test-query-token
projects:
  - id: "1"
    slug: backend
    ingest_policy:
      mode: private
      private_keys: ["private-key-1"]
    subject_quotas:
      metrics_per_sec: 100
`
		_, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("rejected on built-in system project", func(t *testing.T) {
		t.Parallel()
		sysProj := config.SystemSelfTelemetryProject()
		sysProj.SubjectQuotas.RequestsPerSec = 5
		cfg := &config.Config{
			Projects: []config.ProjectConfig{sysProj},
		}
		_, err := cfg.BuildSubjectQuotaPolicy()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "built-in system project")
	})

	t.Run("explicit zero-valued or empty subject_quotas rejected on public and private modes", func(t *testing.T) {
		t.Parallel()
		blocks := []struct {
			name  string
			block string
		}{
			{"zero requests_per_sec", "      requests_per_sec: 0"},
			{"false require_session", "      require_session: false"},
			{"empty mapping", "    subject_quotas: {}"},
			{"explicit null", "    subject_quotas: null"},
		}
		for _, tc := range blocks {
			t.Run("public_"+tc.name, func(t *testing.T) {
				t.Parallel()
				quotaYAML := "    subject_quotas:\n" + tc.block + "\n"
				if strings.HasPrefix(tc.block, "    subject_quotas:") {
					quotaYAML = tc.block + "\n"
				}
				raw := "server:\n  query_token: test-query-token\nprojects:\n  - id: \"1\"\n    slug: web\n    public_keys: [\"pub-key-1\"]\n" + quotaYAML
				_, err := config.Parse([]byte(raw), func(string) string { return "" })
				require.Error(t, err)
				assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
			})
			t.Run("private_"+tc.name, func(t *testing.T) {
				t.Parallel()
				quotaYAML := "    subject_quotas:\n" + tc.block + "\n"
				if strings.HasPrefix(tc.block, "    subject_quotas:") {
					quotaYAML = tc.block + "\n"
				}
				raw := "server:\n  query_token: test-query-token\nprojects:\n  - id: \"1\"\n    slug: backend\n    ingest_policy:\n      mode: private\n      private_keys: [\"priv-key-1\"]\n" + quotaYAML
				_, err := config.Parse([]byte(raw), func(string) string { return "" })
				require.Error(t, err)
				assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
			})
		}
	})

	t.Run("explicit zero-valued subject_quotas accepted on signed mode with no active limiter", func(t *testing.T) {
		t.Parallel()
		raw := signedProjectBaseYAML(t, "requests_per_sec: 0\nrequire_session: false\n")
		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)
		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		assert.False(t, policy.Enabled())
	})

	t.Run("root-level YAML merge with explicit null subject_quotas rejected on public project", func(t *testing.T) {
		t.Parallel()
		raw := `
server:
  query_token: test-query-token
<<:
  projects:
    - id: "1"
      slug: web
      public_keys: ["pub-key-1"]
      subject_quotas: null
`
		_, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("aliased YAML mapping keys for subject_quotas rejected on public project", func(t *testing.T) {
		t.Parallel()
		raw := `
server:
  query_token: &quota_key subject_quotas
projects:
  - id: "1"
    slug: web
    public_keys: ["pub-key-1"]
    *quota_key: {}
`
		_, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("cross-mapping YAML scalar anchors inside subject_quotas remain supported", func(t *testing.T) {
		t.Parallel()
		pub1, _, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		pub2, _, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)

		raw := fmt.Sprintf(`
server:
  query_token: test-query-token
projects:
  - id: "1"
    slug: game-a
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth.example.com
          keys:
            - kid: k1
              public_key: %s
    subject_quotas:
      requests_per_sec: &shared_rate 7
  - id: "2"
    slug: game-b
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth.example.com
          keys:
            - kid: k1
              public_key: %s
    subject_quotas:
      requests_per_sec: *shared_rate
`, base64.RawURLEncoding.EncodeToString(pub1), base64.RawURLEncoding.EncodeToString(pub2))

		cfg, err := config.Parse([]byte(raw), func(string) string { return "" })
		require.NoError(t, err)
		policy, err := cfg.BuildSubjectQuotaPolicy()
		require.NoError(t, err)
		assert.Equal(t, 7, policy.Projects["1"].RequestsPerSec)
		assert.Equal(t, 7, policy.Projects["2"].RequestsPerSec)
	})
}

func TestSubjectQuotas_RejectsNegativeValues(t *testing.T) {
	t.Parallel()

	fields := []struct {
		yamlField string
		value     string
	}{
		{"requests_per_sec", "-1"},
		{"requests_burst", "-1"},
		{"bytes_per_sec", "-1"},
		{"bytes_burst", "-1"},
		{"metrics_per_sec", "-1"},
		{"logs_per_sec", "-1"},
		{"events_per_min", "-1"},
		{"items_per_sec", "-1"},
		{"session_requests_per_sec", "-1"},
		{"session_requests_burst", "-1"},
		{"session_bytes_per_sec", "-1"},
		{"session_bytes_burst", "-1"},
		{"session_metrics_per_sec", "-1"},
		{"session_logs_per_sec", "-1"},
		{"session_events_per_min", "-1"},
		{"session_items_per_sec", "-1"},
		{"max_subjects", "-1"},
		{"max_sessions", "-1"},
		{"idle_ttl", "-1s"},
	}

	for _, tc := range fields {
		t.Run(tc.yamlField, func(t *testing.T) {
			t.Parallel()
			raw := signedProjectBaseYAML(t, fmt.Sprintf("%s: %s\n", tc.yamlField, tc.value))
			_, err := config.Parse([]byte(raw), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.yamlField)
			assert.Contains(t, err.Error(), "cannot be negative")
		})
	}
}

func TestSubjectQuotas_RejectsBurstWithoutRateAndCapsWithoutBudget(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		block   string
		wantErr string
	}{
		{
			name:    "requests_burst without requests_per_sec",
			block:   "requests_burst: 10",
			wantErr: "requests_burst requires",
		},
		{
			name:    "bytes_burst without bytes_per_sec",
			block:   "bytes_burst: 1024",
			wantErr: "bytes_burst requires",
		},
		{
			name:    "session_requests_burst without session_requests_per_sec",
			block:   "session_requests_burst: 10",
			wantErr: "session_requests_burst requires",
		},
		{
			name:    "session_bytes_burst without session_bytes_per_sec",
			block:   "session_bytes_burst: 1024",
			wantErr: "session_bytes_burst requires",
		},
		{
			name:    "max_subjects without subject budget",
			block:   "session_requests_per_sec: 5\nmax_subjects: 100",
			wantErr: "max_subjects requires at least one per-subject budget",
		},
		{
			name:    "max_sessions without session budget",
			block:   "requests_per_sec: 5\nmax_sessions: 100",
			wantErr: "max_sessions requires at least one per-session budget",
		},
		{
			name:    "idle_ttl without any budget",
			block:   "require_session: true\nidle_ttl: 5m",
			wantErr: "idle_ttl requires at least one per-subject or per-session budget",
		},
		{
			name:    "unknown yaml field rejected",
			block:   "requests_per_sec: 5\nunknown_knob: 1",
			wantErr: "unknown_knob",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := signedProjectBaseYAML(t, tc.block)
			_, err := config.Parse([]byte(raw), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestSubjectQuotas_RejectsSessionExceedingSubjectCeilings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		block   string
		wantErr string
	}{
		{
			name: "session_requests_per_sec exceeds requests_per_sec",
			block: `
requests_per_sec: 10
session_requests_per_sec: 11
`,
			wantErr: "session_requests_per_sec (11) cannot exceed",
		},
		{
			name: "explicit session_requests_burst exceeds explicit requests_burst",
			block: `
requests_per_sec: 10
requests_burst: 15
session_requests_per_sec: 5
session_requests_burst: 16
`,
			wantErr: "session_requests_burst (16) cannot exceed",
		},
		{
			name: "default session_requests_burst exceeds tight explicit requests_burst",
			block: `
requests_per_sec: 10
requests_burst: 15
session_requests_per_sec: 5
`,
			wantErr: "session_requests_burst (50) cannot exceed",
		},
		{
			name: "session_bytes_per_sec exceeds bytes_per_sec",
			block: `
bytes_per_sec: 1000
session_bytes_per_sec: 1001
`,
			wantErr: "session_bytes_per_sec (1001) cannot exceed",
		},
		{
			name: "explicit session_bytes_burst exceeds explicit bytes_burst",
			block: `
bytes_per_sec: 1000
bytes_burst: 2000
session_bytes_per_sec: 500
session_bytes_burst: 2001
`,
			wantErr: "session_bytes_burst (2001) cannot exceed",
		},
		{
			name: "default session_bytes_burst exceeds tight explicit bytes_burst",
			block: `
bytes_per_sec: 1000
bytes_burst: 2000
session_bytes_per_sec: 500
`,
			wantErr: "session_bytes_burst (5000) cannot exceed",
		},
		{
			name: "session_metrics_per_sec exceeds metrics_per_sec",
			block: `
metrics_per_sec: 50
session_metrics_per_sec: 51
`,
			wantErr: "session_metrics_per_sec (51) cannot exceed",
		},
		{
			name: "session_logs_per_sec exceeds logs_per_sec",
			block: `
logs_per_sec: 50
session_logs_per_sec: 51
`,
			wantErr: "session_logs_per_sec (51) cannot exceed",
		},
		{
			name: "session_events_per_min exceeds events_per_min",
			block: `
events_per_min: 20
session_events_per_min: 21
`,
			wantErr: "session_events_per_min (21) cannot exceed",
		},
		{
			name: "session_items_per_sec exceeds items_per_sec",
			block: `
items_per_sec: 100
session_items_per_sec: 101
`,
			wantErr: "session_items_per_sec (101) cannot exceed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := signedProjectBaseYAML(t, tc.block)
			_, err := config.Parse([]byte(raw), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
