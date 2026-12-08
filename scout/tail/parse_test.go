// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseJSON(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 8, 1, 2, 3, 456000000, time.UTC)

	tests := []struct {
		name            string
		defaultSeverity string
		body            string
		wantSeverity    string
		wantTimestamp   time.Time
		wantParseFailed bool
	}{
		{
			name:            "level key and rfc3339 timestamp",
			defaultSeverity: "info",
			body:            `{"ts":"2026-12-08T01:02:03.456Z","level":"error","msg":"db failed"}`,
			wantSeverity:    "error",
			wantTimestamp:   ts,
			wantParseFailed: false,
		},
		{
			name:            "severity key uppercase warning",
			defaultSeverity: "info",
			body:            `{"severity":"WARNING","message":"disk warm"}`,
			wantSeverity:    "warn",
			wantParseFailed: false,
		},
		{
			name:            "lvl key critical maps to fatal",
			defaultSeverity: "info",
			body:            `{"lvl":"critical","msg":"oom"}`,
			wantSeverity:    "fatal",
			wantParseFailed: false,
		},
		{
			name:            "unix millisecond timestamp",
			defaultSeverity: "info",
			body:            `{"time":1796691723456,"level":"debug","msg":"tick"}`,
			wantSeverity:    "debug",
			wantTimestamp:   ts,
			wantParseFailed: false,
		},
		{
			name:            "missing level uses default without parse failure",
			defaultSeverity: "warn",
			body:            `{"msg":"no level field"}`,
			wantSeverity:    "warn",
			wantParseFailed: false,
		},
		{
			name:            "unknown level falls back and counts parse failure",
			defaultSeverity: "info",
			body:            `{"level":"banana","msg":"weird"}`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "non-string level falls back and counts parse failure",
			defaultSeverity: "info",
			body:            `{"level":42,"msg":"numeric"}`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "malformed json falls back and counts parse failure",
			defaultSeverity: "warn",
			body:            `{"level":"error", truncated`,
			wantSeverity:    "warn",
			wantParseFailed: true,
		},
		{
			name:            "malformed trailing garbage after json object counts parse failure",
			defaultSeverity: "info",
			body:            `{"level":"fatal"}oops`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "second json object trailing counts parse failure",
			defaultSeverity: "info",
			body:            `{"level":"fatal"}{"extra":true}`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "non-object json array counts parse failure",
			defaultSeverity: "info",
			body:            `["a","b"]`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "invalid utf8 inside malformed json never panics",
			defaultSeverity: "info",
			body:            "{\"msg\":\"bad\xff\xfe",
			wantSeverity:    "info",
			wantParseFailed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := parseRecord(formatJSON, tc.defaultSeverity, tc.body)
			assert.Equal(t, tc.wantSeverity, got.severity)
			assert.Equal(t, tc.wantParseFailed, got.parseFailed)
			if tc.wantTimestamp.IsZero() {
				assert.True(t, got.timestamp.IsZero())
			} else {
				assert.True(t, tc.wantTimestamp.Equal(got.timestamp), "got %v want %v", got.timestamp, tc.wantTimestamp)
			}
		})
	}
}

func TestParseLogfmt(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC)

	tests := []struct {
		name            string
		defaultSeverity string
		body            string
		wantSeverity    string
		wantTimestamp   time.Time
		wantParseFailed bool
	}{
		{
			name:            "level key and timestamp",
			defaultSeverity: "info",
			body:            `ts=2026-12-08T01:02:03Z level=error msg="connection refused"`,
			wantSeverity:    "error",
			wantTimestamp:   ts,
			wantParseFailed: false,
		},
		{
			name:            "severity key quoted with escapes",
			defaultSeverity: "info",
			body:            `severity="WARN" msg="quoted \"value\" \\ ok"`,
			wantSeverity:    "warn",
			wantParseFailed: false,
		},
		{
			name:            "lvl key trace",
			defaultSeverity: "info",
			body:            `lvl=trc component=http`,
			wantSeverity:    "trace",
			wantParseFailed: false,
		},
		{
			name:            "unknown level falls back and counts parse failure",
			defaultSeverity: "info",
			body:            `level=verbose msg="nope"`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "malformed unterminated quote counts parse failure",
			defaultSeverity: "info",
			body:            `level=error msg="unterminated`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
		{
			name:            "plain text without key=value counts parse failure",
			defaultSeverity: "warn",
			body:            `just some plain prose`,
			wantSeverity:    "warn",
			wantParseFailed: true,
		},
		{
			name:            "empty key before equals counts parse failure",
			defaultSeverity: "info",
			body:            `=value level=error`,
			wantSeverity:    "info",
			wantParseFailed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := parseRecord(formatLogfmt, tc.defaultSeverity, tc.body)
			assert.Equal(t, tc.wantSeverity, got.severity)
			assert.Equal(t, tc.wantParseFailed, got.parseFailed)
			if tc.wantTimestamp.IsZero() {
				assert.True(t, got.timestamp.IsZero())
			} else {
				assert.True(t, tc.wantTimestamp.Equal(got.timestamp), "got %v want %v", got.timestamp, tc.wantTimestamp)
			}
		})
	}
}

func TestParsePlainAndInvalidUTF8(t *testing.T) {
	t.Parallel()

	invalid := string([]byte{'o', 'k', ' ', 0xff, 0xfe, ' ', 'e', 'n', 'd'})
	got := parseRecord(formatPlain, "warn", invalid)
	assert.Equal(t, "warn", got.severity)
	assert.False(t, got.parseFailed)
	assert.True(t, got.timestamp.IsZero())
}

func TestMultilineAssembler(t *testing.T) {
	t.Parallel()

	pattern := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} `)

	t.Run("joins go panic stack trace into one record", func(t *testing.T) {
		t.Parallel()
		asm := newMultilineAssembler(pattern, 4096)

		ev, dropped := asm.Push("2026-12-08 panic: runtime error: nil pointer", 45, "hash-45")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev, dropped = asm.Push("goroutine 1 [running]:", 68, "hash-68")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev, dropped = asm.Push("\tmain.handle(0x0)", 86, "hash-86")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		// Next start line flushes the previous stack trace.
		ev, dropped = asm.Push("2026-12-08 info recovered", 112, "hash-112")
		require.NotNil(t, ev)
		assert.Zero(t, dropped)
		assert.Equal(t, int64(86), ev.offset)
		assert.Equal(t, "hash-86", ev.anchorHash)
		assert.Equal(t, "2026-12-08 panic: runtime error: nil pointer\ngoroutine 1 [running]:\n\tmain.handle(0x0)", ev.body)

		// Flush remaining buffered record.
		ev = asm.Flush()
		require.NotNil(t, ev)
		assert.Equal(t, int64(112), ev.offset)
		assert.Equal(t, "hash-112", ev.anchorHash)
		assert.Equal(t, "2026-12-08 info recovered", ev.body)
	})

	t.Run("continuation line before start line is not lost or merged into next start", func(t *testing.T) {
		t.Parallel()
		asm := newMultilineAssembler(pattern, 4096)

		ev, dropped := asm.Push("  orphan line 1", 16, "hash-16")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev, dropped = asm.Push("  orphan line 2", 32, "hash-32")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev, dropped = asm.Push("2026-12-08 fresh start", 55, "hash-55")
		require.NotNil(t, ev)
		assert.Zero(t, dropped)
		assert.Equal(t, "  orphan line 1\n  orphan line 2", ev.body)
		assert.Equal(t, int64(32), ev.offset)
		assert.Equal(t, "hash-32", ev.anchorHash)

		ev = asm.Flush()
		require.NotNil(t, ev)
		assert.Equal(t, "2026-12-08 fresh start", ev.body)
		assert.Equal(t, int64(55), ev.offset)
		assert.Equal(t, "hash-55", ev.anchorHash)
	})

	t.Run("multiline exceeding cap emits within-cap prefix and counts remainder drops", func(t *testing.T) {
		t.Parallel()
		asm := newMultilineAssembler(pattern, 60)

		ev, dropped := asm.Push("2026-12-08 start line", 22, "hash-22")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev, dropped = asm.Push("  fits in cap", 36, "hash-36")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		// This continuation pushes total over 60 bytes -> emits buffered prefix, drops this line.
		ev, dropped = asm.Push(strings.Repeat("x", 40), 77, "hash-77")
		require.NotNil(t, ev)
		assert.Equal(t, int64(1), dropped)
		assert.Equal(t, "2026-12-08 start line\n  fits in cap", ev.body)
		assert.Equal(t, int64(36), ev.offset)
		assert.Equal(t, "hash-36", ev.anchorHash)

		// Subsequent continuation lines for the same overflowed record are also dropped.
		ev, dropped = asm.Push("  still overflowing", 97, "hash-97")
		assert.Nil(t, ev)
		assert.Equal(t, int64(1), dropped)

		// Next start line resumes cleanly.
		ev, dropped = asm.Push("2026-12-08 next ok", 116, "hash-116")
		assert.Nil(t, ev)
		assert.Zero(t, dropped)

		ev = asm.Flush()
		require.NotNil(t, ev)
		assert.Equal(t, "2026-12-08 next ok", ev.body)
		assert.Equal(t, int64(116), ev.offset)
		assert.Equal(t, "hash-116", ev.anchorHash)
	})
}
