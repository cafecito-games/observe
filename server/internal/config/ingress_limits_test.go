// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_IngressLimitsValidAndDefaults(t *testing.T) {
	t.Parallel()

	yamlData := `
server:
  query_auth: none
  ingest_ingress:
    requests_per_sec: 200
    bytes_per_sec: 10485760
    trusted_proxies:
      - "127.0.0.1"
      - "10.0.0.0/8"
      - "2001:db8::/32"
      - "::ffff:192.0.2.10"
      - "10.0.0.0/8"
projects:
  - id: "1"
    slug: public-client
    public_keys: ["pub-key"]
    ingress_limits:
      requests_per_sec: 100
      bytes_per_sec: 4194304
      source_requests_per_sec: 10
      source_bytes_per_sec: 262144
  - id: "2"
    slug: explicit-burst
    public_keys: ["pub-key-2"]
    ingress_limits:
      requests_per_sec: 50
      requests_burst: 75
      bytes_per_sec: 2097152
      bytes_burst: 3145728
      source_requests_per_sec: 5
      source_requests_burst: 15
      source_bytes_per_sec: 131072
      source_bytes_burst: 262144
      max_sources: 2048
      source_idle_ttl: 5m
  - id: "3"
    slug: legacy-unconfigured
    public_keys: ["pub-key-3"]
`

	cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.NoError(t, err)

	policy, err := cfg.BuildIngressPolicy()
	require.NoError(t, err)
	assert.True(t, policy.Enabled())
	assert.Equal(t, 200, policy.InstanceRequestsPerSec)
	assert.Equal(t, 200*DefaultIngressBurstSeconds, policy.InstanceRequestsBurst)
	assert.Equal(t, int64(10485760), policy.InstanceBytesPerSec)
	assert.Equal(t, int64(10485760)*DefaultIngressBurstSeconds, policy.InstanceBytesBurst)
	assert.Equal(t, []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("192.0.2.10/32"),
	}, policy.TrustedProxies)

	p1, ok := policy.Projects["1"]
	require.True(t, ok)
	assert.Equal(t, 100, p1.RequestsPerSec)
	assert.Equal(t, 100*DefaultIngressBurstSeconds, p1.RequestsBurst)
	assert.Equal(t, int64(4194304), p1.BytesPerSec)
	assert.Equal(t, int64(4194304)*DefaultIngressBurstSeconds, p1.BytesBurst)
	assert.Equal(t, 10, p1.SourceRequestsPerSec)
	assert.Equal(t, 10*DefaultIngressBurstSeconds, p1.SourceRequestsBurst)
	assert.Equal(t, int64(262144), p1.SourceBytesPerSec)
	assert.Equal(t, int64(262144)*DefaultIngressBurstSeconds, p1.SourceBytesBurst)
	assert.Equal(t, DefaultIngressMaxSources, p1.MaxSources)
	assert.Equal(t, DefaultIngressSourceIdleTTL, p1.SourceIdleTTL)

	p2, ok := policy.Projects["2"]
	require.True(t, ok)
	assert.Equal(t, 75, p2.RequestsBurst)
	assert.Equal(t, int64(3145728), p2.BytesBurst)
	assert.Equal(t, 15, p2.SourceRequestsBurst)
	assert.Equal(t, int64(262144), p2.SourceBytesBurst)
	assert.Equal(t, 2048, p2.MaxSources)
	assert.Equal(t, 5*time.Minute, p2.SourceIdleTTL)

	_, hasLegacy := policy.Projects["3"]
	assert.False(t, hasLegacy, "unconfigured projects must not activate a pre-decode policy")
}

func TestParse_IngressLimitsOmittedPreservesLegacyDisabledPolicy(t *testing.T) {
	t.Parallel()

	yamlData := `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
`
	cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.NoError(t, err)

	policy, err := cfg.BuildIngressPolicy()
	require.NoError(t, err)
	assert.False(t, policy.Enabled())
	assert.Empty(t, policy.TrustedProxies)
	assert.Empty(t, policy.Projects)
}

func TestParse_IngressLimitsValidationFailures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "negative instance requests_per_sec",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    requests_per_sec: -1
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "server.ingest_ingress.requests_per_sec cannot be negative",
		},
		{
			name: "instance requests_burst without requests_per_sec",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    requests_burst: 10
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "server.ingest_ingress.requests_burst requires server.ingest_ingress.requests_per_sec",
		},
		{
			name: "instance bytes_burst without bytes_per_sec",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    bytes_burst: 1024
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "server.ingest_ingress.bytes_burst requires server.ingest_ingress.bytes_per_sec",
		},
		{
			name: "project negative source_bytes_per_sec",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      source_bytes_per_sec: -5
`,
			wantErr: "source_bytes_per_sec cannot be negative",
		},
		{
			name: "project orphaned max_sources",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      requests_per_sec: 10
      max_sources: 100
`,
			wantErr: "max_sources requires source_requests_per_sec or source_bytes_per_sec",
		},
		{
			name: "project orphaned source_idle_ttl",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      source_idle_ttl: 1m
`,
			wantErr: "source_idle_ttl requires source_requests_per_sec or source_bytes_per_sec",
		},
		{
			name: "project negative source_idle_ttl",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      source_requests_per_sec: 5
      source_idle_ttl: -1s
`,
			wantErr: "source_idle_ttl cannot be negative",
		},
		{
			name: "project requests exceed instance requests",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    requests_per_sec: 10
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      requests_per_sec: 20
`,
			wantErr: "cannot exceed server.ingest_ingress.requests_per_sec",
		},
		{
			name: "project burst exceeds instance burst",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    requests_per_sec: 100
    requests_burst: 50
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      requests_per_sec: 50
      requests_burst: 60
`,
			wantErr: "cannot exceed server.ingest_ingress.requests_burst",
		},
		{
			name: "project bytes exceed instance bytes",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    bytes_per_sec: 1000
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      bytes_per_sec: 2000
`,
			wantErr: "cannot exceed server.ingest_ingress.bytes_per_sec",
		},
		{
			name: "source requests exceed project requests",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      requests_per_sec: 10
      source_requests_per_sec: 20
`,
			wantErr: "source_requests_per_sec (20) cannot exceed",
		},
		{
			name: "source bytes burst exceeds project bytes burst",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      bytes_per_sec: 1000
      bytes_burst: 2000
      source_bytes_per_sec: 500
      source_bytes_burst: 3000
`,
			wantErr: "source_bytes_burst (3000) cannot exceed",
		},
		{
			name: "source bytes exceed instance bytes",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    bytes_per_sec: 1000
projects:
  - id: "1"
    public_keys: ["k1"]
    ingress_limits:
      source_bytes_per_sec: 2000
`,
			wantErr: "cannot exceed server.ingest_ingress.bytes_per_sec",
		},
		{
			name: "trusted_proxies empty entry",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: [" "]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "trusted_proxies[0] must be a non-empty IP address or CIDR prefix",
		},
		{
			name: "trusted_proxies hostname rejected",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: ["proxy.internal"]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "must be a valid IP address or CIDR prefix",
		},
		{
			name: "trusted_proxies non-canonical CIDR rejected",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: ["10.0.0.5/24"]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "non-canonical CIDR prefix; use 10.0.0.0/24",
		},
		{
			name: "trusted_proxies wildcard ipv4 rejected",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: ["0.0.0.0/0"]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "wildcard /0 prefixes are not allowed",
		},
		{
			name: "trusted_proxies wildcard ipv6 rejected",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: ["::/0"]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "wildcard /0 prefixes are not allowed",
		},
		{
			name: "trusted_proxies zone id rejected",
			yaml: `
server:
  query_auth: none
  ingest_ingress:
    trusted_proxies: ["fe80::1%eth0"]
projects:
  - id: "1"
    public_keys: ["k1"]
`,
			wantErr: "zone identifiers are not allowed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tc.yaml), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestExampleConfigParsesAndValidates(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
	require.NoError(t, err)

	env := map[string]string{
		"OBSERVE_QUERY_TOKEN":        "query-secret",
		"OBSERVE_KEY_GAME_SERVER":    "k-game-server",
		"OBSERVE_KEY_GAME_CLIENT":    "k-game-client",
		"OBSERVE_KEY_WEB_APP":        "k-web-app",
		"OBSERVE_KEY_ADMIN_API":      "k-admin-api",
		"DISCORD_WEBHOOK_URL":        "https://discord.com/api/webhooks/1/2",
		"OBSERVE_ARCHIVE_ACCESS_KEY": "ak",
		"OBSERVE_ARCHIVE_SECRET_KEY": "sk",
	}
	cfg, err := Parse(raw, func(key string) string { return env[key] })
	require.NoError(t, err)

	policy, err := cfg.BuildIngressPolicy()
	require.NoError(t, err)
	assert.True(t, policy.Enabled(), "example.yaml should demonstrate valid pre-decode ingress limits")
	assert.Equal(t, 1000, policy.InstanceRequestsPerSec)
	assert.Equal(t, 2000, policy.InstanceRequestsBurst)
	gameClient, ok := policy.Projects["2"]
	require.True(t, ok, "example.yaml game-client project should configure ingress_limits")
	assert.Equal(t, 200, gameClient.RequestsPerSec)
	assert.Equal(t, 10, gameClient.SourceRequestsPerSec)
	assert.Equal(t, 10000, gameClient.MaxSources)
	assert.Equal(t, 15*time.Minute, gameClient.SourceIdleTTL)
}
