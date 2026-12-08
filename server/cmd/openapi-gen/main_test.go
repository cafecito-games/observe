// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/server"
)

func TestOpenAPIGenOutAndCheck(t *testing.T) {
	t.Parallel()

	expected, err := server.QueryOpenAPIYAML()
	require.NoError(t, err)

	tempDirectory := t.TempDir()
	specPath := filepath.Join(tempDirectory, "nested", "openapi.yaml")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := run([]string{"-out", specPath}, &stdout, &stderr)
	assert.Equal(t, 0, exitCode, "stderr=%s", stderr.String())
	assert.Empty(t, stderr.String())

	written, err := os.ReadFile(specPath)
	require.NoError(t, err)
	assert.Equal(t, expected, written)

	stdout.Reset()
	stderr.Reset()
	exitCode = run([]string{"-check", specPath}, &stdout, &stderr)
	assert.Equal(t, 0, exitCode, "stderr=%s", stderr.String())
	assert.Empty(t, stderr.String())

	corrupted := bytes.Replace(written, []byte("openapi: 3.1.0"), []byte("openapi: 3.0.0"), 1)
	require.NoError(t, os.WriteFile(specPath, corrupted, 0o644))

	stdout.Reset()
	stderr.Reset()
	exitCode = run([]string{"-check", specPath}, &stdout, &stderr)
	assert.Equal(t, 1, exitCode)
	assert.Contains(t, stderr.String(), "out of date")
	assert.Contains(t, stderr.String(), "task openapi:gen")
	assert.Contains(t, stderr.String(), "openapi: 3.0.0")
	assert.Contains(t, stderr.String(), "openapi: 3.1.0")
}

func TestOpenAPIGenFlagValidation(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{},
		{"-out", "a.yaml", "-check", "b.yaml"},
		{"-out", "a.yaml", "extra"},
		{"-unknown-flag"},
	} {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := run(args, &stdout, &stderr)
		assert.Equal(t, 2, exitCode, "args=%v", args)
		assert.NotEmpty(t, stderr.String())
	}
}
