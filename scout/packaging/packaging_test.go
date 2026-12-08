// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package packaging_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/config"
)

const (
	expectedConfigDir  = "/etc/observe-scout"
	expectedConfigPath = "/etc/observe-scout/observe-scout.yaml"
	expectedEnvPath    = "/etc/observe-scout/observe-scout.env"
	expectedKeyEnv     = "OBSERVE_SCOUT_PROJECT_KEY"
	expectedUser       = "observe-scout"
)

func TestDefaultConfigMatchesSchemaAndFailsClosedWithoutKey(t *testing.T) {
	raw, err := os.ReadFile("observe-scout.yaml")
	require.NoError(t, err)

	// Must fail closed when OBSERVE_SCOUT_PROJECT_KEY is unset or whitespace-only.
	for name, val := range map[string]string{"unset": "", "whitespace": "  \t\n"} {
		t.Run("missing_key_"+name, func(t *testing.T) {
			_, parseErr := config.Parse(raw, func(string) string { return val }, func() (string, error) {
				return "test-host", nil
			})
			require.Error(t, parseErr, "default config without project key must fail closed")
			assert.Contains(t, parseErr.Error(), expectedKeyEnv)
		})
	}

	// Must parse cleanly and stay aligned with config.DefaultConfig() when key is set.
	cfg, err := config.Parse(raw, func(k string) string {
		if k == expectedKeyEnv {
			return "test-project-key-12345"
		}
		return ""
	}, func() (string, error) {
		return "test-host", nil
	})
	require.NoError(t, err)

	defaults := config.DefaultConfig()
	assert.Equal(t, expectedKeyEnv, cfg.Observe.ProjectKeyEnv)
	assert.Equal(t, defaults.Observe.Service, cfg.Observe.Service)
	assert.Equal(t, defaults.Metrics.Interval, cfg.Metrics.Interval)
	assert.Equal(t, defaults.Metrics.Collectors, cfg.Metrics.Collectors)
	assert.Equal(t, defaults.Metrics.Disk.IgnoreFSTypes, cfg.Metrics.Disk.IgnoreFSTypes)
	assert.Equal(t, defaults.Metrics.Network.IgnoreInterfaces, cfg.Metrics.Network.IgnoreInterfaces)
	assert.Equal(t, defaults.Logs.CheckpointPath, cfg.Logs.CheckpointPath)
	assert.Equal(t, defaults.Logs.FingerprintBytes, cfg.Logs.FingerprintBytes)
}

func TestEnvFileContainsNoSecrets(t *testing.T) {
	raw, err := os.ReadFile("observe-scout.env")
	require.NoError(t, err)

	content := string(raw)
	assert.Contains(t, content, expectedKeyEnv)

	for lineNum, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		assert.Failf(t, "unexpected active env assignment",
			"observe-scout.env line %d has active non-comment content %q; shipped env file must contain no secrets or active assignments",
			lineNum+1, trimmed)
	}
}

func TestSystemdUnitHardeningAndPaths(t *testing.T) {
	raw, err := os.ReadFile("observe-scout.service")
	require.NoError(t, err)

	stateDir := filepath.Dir(config.DefaultCheckpointPath)
	requiredDirectives := []string{
		"User=" + expectedUser,
		"Group=" + expectedUser,
		"EnvironmentFile=" + expectedEnvPath,
		"ExecStartPre=/usr/bin/observe-scout validate --config " + expectedConfigPath,
		"ExecStart=/usr/bin/observe-scout run --config " + expectedConfigPath,
		"Restart=always",
		"RestartSec=5s",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ProtectHome=yes",
		"PrivateTmp=yes",
		"ReadWritePaths=" + stateDir,
		"RestrictAddressFamilies=AF_INET AF_INET6",
	}

	lines := make(map[string]bool)
	for rawLine := range strings.SplitSeq(string(raw), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines[trimmed] = true
		assert.False(t, strings.HasPrefix(trimmed, "SupplementaryGroups="),
			"observe-scout.service must not hardcode %q because adm may be absent on some distributions; manage group membership in preinstall.sh",
			trimmed)
	}

	for _, directive := range requiredDirectives {
		assert.True(t, lines[directive], "observe-scout.service missing required directive %q", directive)
	}
}

func TestMaintainerScriptsPresentAndConsistent(t *testing.T) {
	stateDir := filepath.Dir(config.DefaultCheckpointPath)

	scripts := []struct {
		name     string
		contains []string
	}{
		{
			name:     "preinstall.sh",
			contains: []string{"#!/bin/sh", "set -eu", expectedUser, stateDir, "adm"},
		},
		{
			name:     "postinstall.sh",
			contains: []string{"#!/bin/sh", "set -eu", expectedUser, stateDir, expectedEnvPath, "daemon-reload"},
		},
		{
			name:     "preremove.sh",
			contains: []string{"#!/bin/sh", "set -eu", "remove|0", "systemctl stop", "systemctl disable"},
		},
		{
			name:     "postremove.sh",
			contains: []string{"#!/bin/sh", "set -eu", "purge", expectedConfigDir, stateDir, expectedUser},
		},
	}

	for _, sc := range scripts {
		t.Run(sc.name, func(t *testing.T) {
			path := filepath.Join("scripts", sc.name)
			raw, err := os.ReadFile(path)
			require.NoError(t, err)

			content := string(raw)
			for _, want := range sc.contains {
				assert.Contains(t, content, want)
			}
		})
	}
}
