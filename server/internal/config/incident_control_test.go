// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func generateTestEd25519RawKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(pub)
}

func TestIncidentControlValidConfigurations(t *testing.T) {
	t.Parallel()

	pubKeyA := generateTestEd25519RawKey(t)
	pubKeyB := generateTestEd25519RawKey(t)
	maxReason := strings.Repeat("r", config.MaxIncidentControlReasonBytes)
	maxSubject := strings.Repeat("s", config.MaxIncidentControlSubjectBytes)

	rawYAML := `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    slug: public-paused-indefinite
    public_keys: ["pub-key-1"]
    incident_control:
      paused: true
      pause_reason: "` + maxReason + `"
  - id: "2"
    slug: public-paused-until
    public_keys: ["pub-key-2"]
    incident_control:
      paused: true
      pause_until: "2026-12-12T02:00:00.5+02:00"
      pause_reason: "incident-42"
  - id: "3"
    slug: signed-blocked
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth-a.example.com
          keys:
            - kid: k1
              public_key: "` + pubKeyA + `"
        - id: auth-b.example.com
          keys:
            - kid: k2
              public_key: "` + pubKeyB + `"
    incident_control:
      paused: false
      blocked_subjects:
        - issuer: auth-a.example.com
          subject: "user 12345"
          until: "2026-12-12T03:30:00+02:00"
          reason: "` + maxReason + `"
        - issuer: auth-b.example.com
          subject: "user 12345"
          until: "2020-01-01T00:00:00Z"
        - issuer: auth-a.example.com
          subject: "` + maxSubject + `"
          until: "2026-12-12T04:00:00.123456789Z"
  - id: "4"
    slug: private-paused-expired
    ingest_policy:
      mode: private
      private_keys: ["priv-key-4"]
    incident_control:
      paused: true
      pause_until: "0001-01-01T00:00:00Z"
  - id: "5"
    slug: legacy-unconfigured
    public_keys: ["pub-key-5"]
`

	cfg, err := config.Parse([]byte(rawYAML), func(string) string { return "" })
	require.NoError(t, err)

	p1, ok := cfg.FindProject("1")
	require.True(t, ok)
	assert.True(t, p1.IncidentControl.Configured())
	assert.True(t, p1.IncidentControl.Paused)
	_, hasPauseUntil := p1.IncidentControl.ParsedPauseUntil()
	assert.False(t, hasPauseUntil)
	assert.Equal(t, maxReason, p1.IncidentControl.PauseReason)

	p2, ok := cfg.FindProject("2")
	require.True(t, ok)
	pauseUntil, hasPauseUntil := p2.IncidentControl.ParsedPauseUntil()
	assert.True(t, hasPauseUntil)
	assert.Equal(t, time.Date(2026, 12, 12, 0, 0, 0, 500_000_000, time.UTC), pauseUntil)
	assert.Equal(t, time.UTC, pauseUntil.Location())

	p3, ok := cfg.FindProject("3")
	require.True(t, ok)
	assert.True(t, p3.IncidentControl.Configured())
	assert.False(t, p3.IncidentControl.Paused)
	require.Len(t, p3.IncidentControl.BlockedSubjects, 3)
	assert.Equal(t, time.Date(2026, 12, 12, 1, 30, 0, 0, time.UTC), p3.IncidentControl.BlockedSubjects[0].ParsedUntil())
	assert.Equal(t, time.UTC, p3.IncidentControl.BlockedSubjects[0].ParsedUntil().Location())
	// Already-expired valid RFC3339 timestamp must be accepted cleanly on load.
	assert.Equal(t, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), p3.IncidentControl.BlockedSubjects[1].ParsedUntil())
	assert.Equal(t, time.Date(2026, 12, 12, 4, 0, 0, 123_456_789, time.UTC), p3.IncidentControl.BlockedSubjects[2].ParsedUntil())

	p4, ok := cfg.FindProject("4")
	require.True(t, ok)
	// Year 0001-01-01T00:00:00Z is valid RFC3339 and must still distinguish hasPauseUntil=true from unset.
	p4Until, p4HasUntil := p4.IncidentControl.ParsedPauseUntil()
	assert.True(t, p4HasUntil)
	assert.True(t, p4Until.IsZero())

	p5, ok := cfg.FindProject("5")
	require.True(t, ok)
	assert.False(t, p5.IncidentControl.Configured())
}

func TestIncidentControlFailClosedValidation(t *testing.T) {
	t.Parallel()

	pubKey := generateTestEd25519RawKey(t)

	signedProjectPrefix := `
server:
  query_token: "test-query-token"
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
              public_key: "` + pubKey + `"
`

	cases := []struct {
		name           string
		yaml           string
		expectContains string
		mustNotContain string
	}{
		{
			name: "pause_until without paused true",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: false
      pause_until: "2026-12-12T00:00:00Z"
`,
			expectContains: "incident_control.pause_until requires incident_control.paused to be true",
		},
		{
			name: "pause_reason without paused true",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      pause_reason: "incident-42"
`,
			expectContains: "incident_control.pause_reason requires incident_control.paused to be true",
		},
		{
			name: "malformed pause_until date only",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: "2026-12-12"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed pause_until whitespace padded",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: " 2026-12-12T00:00:00Z "
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed pause_until out-of-range offset +24:00",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: "2026-12-12T12:00:00+24:00"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed pause_until out-of-range offset -24:00",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: "2026-12-12T12:00:00-24:00"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed pause_until out-of-range offset +00:60",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: "2026-12-12T12:00:00+00:60"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed pause_until comma fractional seconds",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: "2026-12-12T12:00:00,5Z"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "explicitly empty pause_until fails closed",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: ""
`,
			expectContains: "incident_control.pause_until must be a non-empty valid RFC3339 timestamp when set",
		},
		{
			name: "explicitly null pause_until fails closed",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_until: null
`,
			expectContains: "incident_control.pause_until must be a non-empty valid RFC3339 timestamp when set",
		},
		{
			name: "oversized pause_reason",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_reason: "` + strings.Repeat("x", config.MaxIncidentControlReasonBytes+1) + `"
`,
			expectContains: "incident_control.pause_reason exceeds maximum length of 128 bytes",
		},
		{
			name: "pause_reason with control character",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      pause_reason: "incident\n42"
`,
			expectContains: "incident_control.pause_reason must not contain control characters",
		},
		{
			name: "blocked_subjects on implicit public project",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: `incident_control.blocked_subjects requires ingest_policy.mode: "signed"`,
		},
		{
			name: "blocked_subjects on explicit public project",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    ingest_policy:
      mode: public
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: `incident_control.blocked_subjects requires ingest_policy.mode: "signed"`,
		},
		{
			name: "blocked_subjects on private project",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    ingest_policy:
      mode: private
      private_keys: ["priv-1"]
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: `incident_control.blocked_subjects requires ingest_policy.mode: "signed"`,
		},
		{
			name: "empty issuer",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: ""
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].issuer is required",
		},
		{
			name: "issuer with whitespace",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: " auth.example.com "
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].issuer must not contain whitespace or control characters",
		},
		{
			name: "unknown issuer",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: typo.example.com
          subject: user-1
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: `blocked_subjects[0].issuer "typo.example.com" is not a configured ingest_policy issuer on this project`,
		},
		{
			name: "empty subject",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: ""
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].subject is required",
		},
		{
			name: "oversized subject",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: "` + strings.Repeat("u", config.MaxIncidentControlSubjectBytes+1) + `"
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].subject exceeds maximum length of 256 bytes",
		},
		{
			name: "subject with leading whitespace",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: " user-1"
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].subject must not have leading or trailing whitespace",
		},
		{
			name: "subject with trailing whitespace",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: "user-1 "
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].subject must not have leading or trailing whitespace",
		},
		{
			name: "subject with control character",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: "user\x00-1"
          until: "2026-12-12T00:00:00Z"
`,
			expectContains: "blocked_subjects[0].subject must not contain control characters",
		},
		{
			name: "missing until",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
`,
			expectContains: "blocked_subjects[0].until is required",
		},
		{
			name: "malformed until",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12 00:00:00"
`,
			expectContains: "blocked_subjects[0].until",
		},
		{
			name: "malformed until out-of-range offset +24:00",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T12:00:00+24:00"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed until out-of-range offset +00:60",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T12:00:00+00:60"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "malformed until comma fractional seconds",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T12:00:00,5Z"
`,
			expectContains: "must be a valid RFC3339 timestamp",
		},
		{
			name: "duplicate issuer and subject with different until",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: "sensitive-user-dup-999"
          until: "2026-12-12T01:00:00Z"
        - issuer: auth.example.com
          subject: "sensitive-user-dup-999"
          until: "2026-12-12T02:00:00Z"
`,
			expectContains: "blocked_subjects[1]: duplicate (issuer, subject) rule",
			mustNotContain: "sensitive-user-dup-999",
		},
		{
			name: "oversized blocked subject reason",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T01:00:00Z"
          reason: "` + strings.Repeat("b", config.MaxIncidentControlReasonBytes+1) + `"
`,
			expectContains: "blocked_subjects[0].reason exceeds maximum length of 128 bytes",
		},
		{
			name: "blocked subject reason with control character",
			yaml: signedProjectPrefix + `
    incident_control:
      blocked_subjects:
        - issuer: auth.example.com
          subject: user-1
          until: "2026-12-12T01:00:00Z"
          reason: "bad\tloop"
`,
			expectContains: "blocked_subjects[0].reason must not contain control characters",
		},
		{
			name: "unknown field in incident_control rejected by KnownFields",
			yaml: `
server:
  query_token: "test-query-token"
projects:
  - id: "1"
    public_keys: ["pub-1"]
    incident_control:
      paused: true
      unknown_flag: true
`,
			expectContains: "field unknown_flag not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Parse([]byte(tc.yaml), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.expectContains)
			if tc.mustNotContain != "" {
				assert.NotContains(t, err.Error(), tc.mustNotContain)
			}
		})
	}
}

func TestIncidentControlRejectedOnSystemProject(t *testing.T) {
	t.Parallel()

	sysProject := config.SystemSelfTelemetryProject()
	sysProject.IncidentControl = config.ProjectIncidentControlConfig{
		Paused: true,
	}

	cfg := &config.Config{
		Server: config.ServerConfig{
			QueryToken: "test-query-token",
		},
		Projects: []config.ProjectConfig{
			{
				ID:         "1",
				Slug:       "app",
				PublicKeys: []string{"pub-1"},
			},
			sysProject,
		},
	}

	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "incident_control cannot be configured on the reserved system project")
}
