// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootHelpListsSubcommands(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		var stdout, stderr bytes.Buffer
		code := runToolsCLI(args, &stdout, &stderr)
		assert.Equal(t, exitCodeOK, code, "args=%v", args)
		assert.Empty(t, stderr.String())
		for _, cmdName := range []string{"integration", "log", "trace", "delivery", "span-metrics"} {
			assert.Contains(t, stdout.String(), cmdName)
		}
	}
}

func TestSubcommandHelp(t *testing.T) {
	t.Parallel()

	for _, cmdName := range []string{"integration", "log", "trace", "delivery", "span-metrics"} {
		for _, args := range [][]string{{cmdName, "--help"}, {"help", cmdName}} {
			var stdout, stderr bytes.Buffer
			code := runToolsCLI(args, &stdout, &stderr)
			assert.Equal(t, exitCodeOK, code, "args=%v", args)
			assert.Empty(t, stderr.String())
			assert.Contains(t, stdout.String(), "Usage: tools "+cmdName)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "missing subcommand", args: nil, wantErr: "Usage: tools"},
		{name: "unknown subcommand", args: []string{"nope"}, wantErr: `unknown command "nope"`},
		{name: "unknown help subcommand", args: []string{"help", "nope"}, wantErr: `unknown command "nope"`},
		{name: "unknown root flag", args: []string{"--bogus"}, wantErr: "flag provided but not defined"},
		{name: "unknown subcommand flag", args: []string{"log", "--bogus"}, wantErr: "flag provided but not defined"},
		{name: "unexpected positional arg", args: []string{"trace", "extra"}, wantErr: "unexpected arguments"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := runToolsCLI(tc.args, &stdout, &stderr)
			assert.Equal(t, exitCodeUsage, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tc.wantErr)
		})
	}
}

func TestMissingEnvConfigReturnsFailure(t *testing.T) {
	t.Setenv("OBSERVE_LOG_PROBE_CONFIG", "")
	t.Setenv("OBSERVE_TRACE_PROBE_CONFIG", "")
	t.Setenv("OBSERVE_DELIVERY_PROBE_CONFIG", "")
	t.Setenv("OBSERVE_SPAN_METRICS_PROBE_CONFIG", "")

	for _, tc := range []struct {
		cmd     string
		wantErr string
	}{
		{cmd: "log", wantErr: "OBSERVE_LOG_PROBE_CONFIG is required"},
		{cmd: "trace", wantErr: "OBSERVE_TRACE_PROBE_CONFIG is required"},
		{cmd: "delivery", wantErr: "OBSERVE_DELIVERY_PROBE_CONFIG is required"},
		{cmd: "span-metrics", wantErr: "OBSERVE_SPAN_METRICS_PROBE_CONFIG is required"},
	} {
		var stdout, stderr bytes.Buffer
		code := runToolsCLI([]string{tc.cmd}, &stdout, &stderr)
		assert.Equal(t, exitCodeFailure, code, "cmd=%s", tc.cmd)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), tc.wantErr)
	}
}

func TestPollSpanMetricProbeIncludesMetricAndWindowOnTimeout(t *testing.T) {
	t.Parallel()

	windowFrom := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	windowTo := windowFrom.Add(2 * time.Minute)

	err := pollSpanMetricProbe(context.Background(), 20*time.Millisecond, "span.duration", func() (time.Time, time.Time, error) {
		return windowFrom, windowTo, errors.New("not yet visible")
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "span.duration")
	assert.Contains(t, err.Error(), windowFrom.Format(time.RFC3339))
	assert.Contains(t, err.Error(), windowTo.Format(time.RFC3339))
	assert.Contains(t, err.Error(), "not yet visible")
}
