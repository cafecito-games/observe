// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_SelfTelemetryDefaultsAndReservedProject(t *testing.T) {
	yamlData := `
server:
  query_token: secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`
	cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.NoError(t, err)

	assert.True(t, cfg.SelfTelemetry.IsEnabled())
	assert.Equal(t, DefaultSelfTelemetryInterval, cfg.SelfTelemetry.Interval)
	assert.Equal(t, DefaultSelfTelemetryInterval, cfg.SelfTelemetry.EffectiveInterval())

	// Reserved system project is synthesized automatically with no ingest keys.
	sysProject, found := cfg.FindProject(SelfTelemetryProjectSlug)
	require.True(t, found)
	assert.Equal(t, SelfTelemetryProjectID, sysProject.ID)
	assert.Equal(t, SelfTelemetryProjectSlug, sysProject.Slug)
	assert.True(t, sysProject.System)
	assert.Empty(t, sysProject.PublicKeys)
	assert.Equal(t, SelfTelemetryProjectID, cfg.ResolveProjectID("observe"))
	assert.Equal(t, SelfTelemetryProjectID, cfg.ResolveProjectID("0"))

	// Re-validating the parsed config remains valid.
	require.NoError(t, cfg.Validate())
}

func TestParse_SelfTelemetryDisabledStillSynthesizesReservedProject(t *testing.T) {
	yamlData := `
server:
  query_token: secret
self_telemetry:
  enabled: false
  interval: 2s
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`
	cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.NoError(t, err)

	assert.False(t, cfg.SelfTelemetry.IsEnabled())
	// Interval below 10s is clamped to the 10s floor (metric rollup bucket width).
	assert.Equal(t, MinSelfTelemetryInterval, cfg.SelfTelemetry.Interval)
	assert.Equal(t, MinSelfTelemetryInterval, cfg.SelfTelemetry.EffectiveInterval())

	sysProject, found := cfg.FindProject(SelfTelemetryProjectID)
	require.True(t, found)
	assert.True(t, sysProject.System)
	assert.Equal(t, SelfTelemetryProjectSlug, sysProject.Slug)
}

func TestParse_SelfTelemetryIntervalValidation(t *testing.T) {
	yamlData := `
server:
  query_token: secret
self_telemetry:
  interval: -5s
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`
	_, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "self_telemetry.interval")
}

func TestParse_RejectsReservedSelfTelemetryProjectDeclarations(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "reserved id 0",
			yaml: `
server:
  query_token: secret
projects:
  - id: "0"
    slug: custom
    public_keys: ["k1"]
`,
			wantErr: `id "0" is reserved`,
		},
		{
			name: "reserved slug observe",
			yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    slug: observe
    public_keys: ["k1"]
`,
			wantErr: `slug "observe" is reserved`,
		},
		{
			name: "reserved slug case insensitive",
			yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    slug: Observe
    public_keys: ["k1"]
`,
			wantErr: `slug "observe" is reserved`,
		},
		{
			name: "reserved id observe becomes slug observe",
			yaml: `
server:
  query_token: secret
projects:
  - id: "observe"
    public_keys: ["k1"]
`,
			wantErr: `slug "observe" is reserved`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
