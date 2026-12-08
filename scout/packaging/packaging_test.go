// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package packaging_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	if err != nil {
		t.Fatalf("read observe-scout.yaml: %v", err)
	}

	// Must fail closed when OBSERVE_SCOUT_PROJECT_KEY is unset or whitespace-only.
	for name, val := range map[string]string{"unset": "", "whitespace": "  \t\n"} {
		t.Run("missing_key_"+name, func(t *testing.T) {
			_, parseErr := config.Parse(raw, func(string) string { return val }, func() (string, error) {
				return "test-host", nil
			})
			if parseErr == nil {
				t.Fatal("expected default config without project key to fail closed, got nil")
			}
			if !strings.Contains(parseErr.Error(), expectedKeyEnv) {
				t.Errorf("error %q should name %s", parseErr.Error(), expectedKeyEnv)
			}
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
	if err != nil {
		t.Fatalf("default observe-scout.yaml failed validation with key set: %v", err)
	}

	defaults := config.DefaultConfig()
	if cfg.Observe.ProjectKeyEnv != expectedKeyEnv {
		t.Errorf("observe.project_key_env = %q, want %q", cfg.Observe.ProjectKeyEnv, expectedKeyEnv)
	}
	if cfg.Observe.Service != defaults.Observe.Service {
		t.Errorf("observe.service = %q, want %q", cfg.Observe.Service, defaults.Observe.Service)
	}
	if cfg.Metrics.Interval != defaults.Metrics.Interval {
		t.Errorf("metrics.interval = %s, want %s", cfg.Metrics.Interval, defaults.Metrics.Interval)
	}
	if !slices.Equal(cfg.Metrics.Collectors, defaults.Metrics.Collectors) {
		t.Errorf("metrics.collectors = %v, want %v", cfg.Metrics.Collectors, defaults.Metrics.Collectors)
	}
	if !slices.Equal(cfg.Metrics.Disk.IgnoreFSTypes, defaults.Metrics.Disk.IgnoreFSTypes) {
		t.Errorf("metrics.disk.ignore_fs_types = %v, want %v", cfg.Metrics.Disk.IgnoreFSTypes, defaults.Metrics.Disk.IgnoreFSTypes)
	}
	if !slices.Equal(cfg.Metrics.Network.IgnoreInterfaces, defaults.Metrics.Network.IgnoreInterfaces) {
		t.Errorf("metrics.network.ignore_interfaces = %v, want %v", cfg.Metrics.Network.IgnoreInterfaces, defaults.Metrics.Network.IgnoreInterfaces)
	}
	if cfg.Logs.CheckpointPath != defaults.Logs.CheckpointPath {
		t.Errorf("logs.checkpoint_path = %q, want %q", cfg.Logs.CheckpointPath, defaults.Logs.CheckpointPath)
	}
	if cfg.Logs.FingerprintBytes != defaults.Logs.FingerprintBytes {
		t.Errorf("logs.fingerprint_bytes = %d, want %d", cfg.Logs.FingerprintBytes, defaults.Logs.FingerprintBytes)
	}
}

func TestEnvFileContainsNoSecrets(t *testing.T) {
	raw, err := os.ReadFile("observe-scout.env")
	if err != nil {
		t.Fatalf("read observe-scout.env: %v", err)
	}

	content := string(raw)
	if !strings.Contains(content, expectedKeyEnv) {
		t.Errorf("observe-scout.env should document %s", expectedKeyEnv)
	}

	for lineNum, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		t.Errorf("observe-scout.env line %d has active non-comment content %q; shipped env file must contain no secrets or active assignments", lineNum+1, trimmed)
	}
}

func TestSystemdUnitHardeningAndPaths(t *testing.T) {
	raw, err := os.ReadFile("observe-scout.service")
	if err != nil {
		t.Fatalf("read observe-scout.service: %v", err)
	}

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
		if strings.HasPrefix(trimmed, "SupplementaryGroups=") {
			t.Errorf("observe-scout.service must not hardcode %q because adm may be absent on some distributions; manage group membership in preinstall.sh", trimmed)
		}
	}

	for _, directive := range requiredDirectives {
		if !lines[directive] {
			t.Errorf("observe-scout.service missing required directive %q", directive)
		}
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
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			content := string(raw)
			for _, want := range sc.contains {
				if !strings.Contains(content, want) {
					t.Errorf("%s missing expected content %q", path, want)
				}
			}
		})
	}
}
