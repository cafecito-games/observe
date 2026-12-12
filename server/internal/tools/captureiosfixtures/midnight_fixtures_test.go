// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMidnightLogContractFixturesMatchLiveServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	generatedDir := t.TempDir()
	httpClient := &http.Client{Timeout: 10 * time.Second}
	require.NoError(t, captureMidnightLogFixtures(ctx, httpClient, filepath.Join(t.TempDir(), "data"), generatedDir))

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "resolve test file path")
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile)))))
	committedDir := filepath.Join(repoRoot, "ios", "Sources", "ObserveTestKit", "Fixtures", "populated")

	for _, name := range []string{
		"logs_midnight.json",
		"logs_midnight_page_1.json",
		"logs_midnight_page_2.json",
	} {
		generated, err := os.ReadFile(filepath.Join(generatedDir, name))
		require.NoError(t, err, "read generated %s", name)
		committed, err := os.ReadFile(filepath.Join(committedDir, name))
		require.NoError(t, err, "read committed %s", name)
		assert.Equal(t, string(committed), string(generated),
			"fixture %s drifted from live observe-server output; refresh with `go run ./internal/tools/captureiosfixtures --only-midnight --out ../ios/Sources/ObserveTestKit/Fixtures`",
			name)
	}
}
