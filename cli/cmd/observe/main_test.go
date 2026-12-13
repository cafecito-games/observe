// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	tempDir, err := os.MkdirTemp("", "observe-cli-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create isolated test home: %v\n", err)
		os.Exit(1)
	}

	configDir := filepath.Join(tempDir, "config")
	for key, value := range map[string]string{
		"HOME":                   tempDir,
		"XDG_CONFIG_HOME":        configDir,
		"AppData":                configDir,
		envObserveConfigFile:     "",
		envObserveProfile:        "",
		envObserveURL:            "",
		envObserveToken:          "",
		envObserveAdminToken:     "",
		envObserveDIFUploadToken: "",
		envObserveDSN:            "",
		envSentryDSN:             "",
	} {
		if setErr := os.Setenv(key, value); setErr != nil {
			_ = os.RemoveAll(tempDir)
			fmt.Fprintf(os.Stderr, "set test env %s: %v\n", key, setErr)
			os.Exit(1)
		}
	}

	code := m.Run()
	_ = os.RemoveAll(tempDir)
	os.Exit(code)
}
