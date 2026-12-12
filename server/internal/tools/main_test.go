// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRootCommandHelpListsSubcommands(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := runToolsCLI(context.Background(), []string{"--help"}, &stdout, &stderr)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "capture-ios-fixtures")
	assert.Contains(t, stdout.String(), "storage-bench")
}

func TestSubcommandHelpFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		wantFlags []string
	}{
		{
			name:      "capture-ios-fixtures",
			args:      []string{"capture-ios-fixtures", "--help"},
			wantFlags: []string{"--out", "--only-midnight"},
		},
		{
			name: "storage-bench",
			args: []string{"storage-bench", "--help"},
			wantFlags: []string{
				"--profile",
				"--count",
				"--benchtime",
				"--warmup",
				"--bench",
				"--timeout",
				"--out",
				"--raw-out",
				"--server-dir",
				"compare",
			},
		},
		{
			name: "storage-bench compare",
			args: []string{"storage-bench", "compare", "--help"},
			wantFlags: []string{
				"--baseline",
				"--candidate",
				"--out",
				"--summary-out",
				"--warn-threshold-pct",
				"--noise-multiplier",
				"--min-noise-floor-pct",
				"--high-variance-cv-pct",
				"--enforce",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := runToolsCLI(context.Background(), tc.args, &stdout, &stderr)
			assert.Equal(t, 0, code)
			assert.Empty(t, stderr.String())
			for _, flagName := range tc.wantFlags {
				assert.Contains(t, stdout.String(), flagName)
			}
		})
	}
}

func TestUnknownSubcommandAndInvalidProfileFail(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := runToolsCLI(context.Background(), []string{"does-not-exist"}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "unknown command")

	stdout.Reset()
	stderr.Reset()
	code = runToolsCLI(context.Background(), []string{"storage-bench", "--profile", "invalid"}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "invalid --profile")
}
