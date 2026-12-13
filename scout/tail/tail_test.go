// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

const testFingerprintBytes = 64

type recordCollector struct {
	mu      sync.Mutex
	records []Record
}

func (c *recordCollector) handle(_ context.Context, rec Record) error {
	c.mu.Lock()
	c.records = append(c.records, rec)
	c.mu.Unlock()
	return nil
}

func (c *recordCollector) snapshot() []Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Record, len(c.records))
	copy(out, c.records)
	return out
}

type warningCollector struct {
	mu       sync.Mutex
	warnings []string
}

func (w *warningCollector) warn(msg string) {
	w.mu.Lock()
	w.warnings = append(w.warnings, msg)
	w.mu.Unlock()
}

func (w *warningCollector) snapshot() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, len(w.warnings))
	copy(out, w.warnings)
	return out
}

func padHeader(prefix string, minBytes int) string {
	line := prefix + " " + strings.Repeat("h", max(1, minBytes-len(prefix)-2)) + "\n"
	return line
}

func appendBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, file.Close())
	}()
	_, err = file.Write(data)
	require.NoError(t, err)
}

func startTestWatcher(t *testing.T, cfg WatcherConfig, handler Handler) (*Watcher, context.CancelFunc, func() error) {
	t.Helper()
	if cfg.FingerprintBytes == 0 {
		cfg.FingerprintBytes = testFingerprintBytes
	}
	if cfg.RescanInterval == 0 {
		cfg.RescanInterval = 20 * time.Millisecond
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 15 * time.Millisecond
	}
	if cfg.MultilineFlushTimeout == 0 {
		cfg.MultilineFlushTimeout = 60 * time.Millisecond
	}

	watcher, err := NewWatcher(cfg, handler)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = watcher.Run(ctx)
	}()

	wait := func() error {
		<-done
		return runErr
	}

	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
			assert.NoError(t, runErr)
		case <-time.After(3 * time.Second):
			t.Error("watcher did not exit within cleanup timeout")
		}
	})

	return watcher, cancel, wait
}

func TestSuccessAppendAndSplitWrites(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")

	header := padHeader("header-alpha", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(header+"line-1\nline-2\r\n"), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:            "app",
			Paths:           []string{filepath.Join(dir, "*.log")},
			Service:         "api",
			Format:          "plain",
			DefaultSeverity: "info",
		}},
		WarnFunc: warnings.warn,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 3
	}, 2*time.Second, 10*time.Millisecond)

	// Write a line split across two separate write calls.
	appendBytes(t, logPath, []byte("split-first-"))
	time.Sleep(60 * time.Millisecond)
	assert.Len(t, collector.snapshot(), 3, "partial line must not be emitted before newline")

	appendBytes(t, logPath, []byte("second-half\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, strings.TrimSuffix(header, "\n"), recs[0].Body)
	assert.Equal(t, int64(len(header)), recs[0].Offset)
	assert.Equal(t, "line-1", recs[1].Body)
	assert.Equal(t, int64(len(header)+len("line-1\n")), recs[1].Offset)
	assert.Equal(t, "line-2", recs[2].Body)
	assert.Equal(t, int64(len(header)+len("line-1\nline-2\r\n")), recs[2].Offset)
	assert.Equal(t, "split-first-second-half", recs[3].Body)
	assert.Equal(t, int64(len(header)+len("line-1\nline-2\r\nsplit-first-second-half\n")), recs[3].Offset)

	// Verify metadata and strictly increasing offsets for one identity.
	for i, rec := range recs {
		assert.Equal(t, "app", rec.Source)
		assert.Equal(t, "api", rec.Service)
		assert.Equal(t, logPath, rec.Path)
		assert.Equal(t, "info", rec.Severity)
		assert.NotEmpty(t, rec.Identity.Fingerprint)
		if i > 0 {
			assert.Greater(t, rec.Offset, recs[i-1].Offset)
		}
	}
	assert.Empty(t, warnings.snapshot())
}

func TestPartialLineAtEOFNeverEmittedUntilNewline(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "partial.log")

	header := padHeader("partial-header", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(header+"incomplete-without-newline"), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "partial",
			Paths: []string{logPath},
		}},
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 1
	}, 2*time.Second, 10*time.Millisecond)

	// Wait multiple poll cycles; the partial line must NOT be emitted and
	// reported offset must stay strictly at end of header.
	time.Sleep(80 * time.Millisecond)
	recs := collector.snapshot()
	require.Len(t, recs, 1)
	assert.Equal(t, int64(len(header)), recs[0].Offset)

	// Now finish the line with a newline.
	appendBytes(t, logPath, []byte("\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	recs = collector.snapshot()
	require.Len(t, recs, 2)
	assert.Equal(t, "incomplete-without-newline", recs[1].Body)
	assert.Equal(t, int64(len(header)+len("incomplete-without-newline\n")), recs[1].Offset)
}

func TestRotationDrainsOldFileBeforeNewFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")

	oldHeader := padHeader("old-generation", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(oldHeader+"old-line-1\n"), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		// Use a slightly slower poll so we can append + rotate + recreate atomically
		// between polls and verify the old handle is drained before the new file.
		PollInterval: 60 * time.Millisecond,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Append trailing lines to old file, rename it away, and create a new file
	// with a distinct prefix and new lines.
	appendBytes(t, logPath, []byte("old-trailing-1\nold-trailing-2\n"))
	require.NoError(t, os.Rename(logPath, rotatedPath))

	newHeader := padHeader("new-generation", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(newHeader+"new-line-1\n"), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 6
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	bodies := make([]string, len(recs))
	for i, r := range recs {
		bodies[i] = r.Body
	}
	assert.Equal(t, []string{
		strings.TrimSuffix(oldHeader, "\n"),
		"old-line-1",
		"old-trailing-1",
		"old-trailing-2",
		strings.TrimSuffix(newHeader, "\n"),
		"new-line-1",
	}, bodies)

	// Old records share one fingerprint; new records share a different fingerprint.
	assert.Equal(t, recs[0].Identity.Fingerprint, recs[2].Identity.Fingerprint)
	assert.Equal(t, recs[0].Identity.Fingerprint, recs[3].Identity.Fingerprint)
	assert.NotEqual(t, recs[3].Identity.Fingerprint, recs[4].Identity.Fingerprint)
	assert.Equal(t, recs[4].Identity.Fingerprint, recs[5].Identity.Fingerprint)
}

func TestRotationWithIdenticalFingerprintSwitchesToNewFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")

	sharedHeader := padHeader("shared-banner", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(sharedHeader+"old-1\n"), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		PollInterval: 50 * time.Millisecond,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Append one trailing line to the old file, rotate it away, and create a
	// larger replacement file sharing the exact same opening fingerprint_bytes.
	appendBytes(t, logPath, []byte("old-trailing\n"))
	require.NoError(t, os.Rename(logPath, rotatedPath))

	replacement := sharedHeader + "new-line-1\nnew-line-2\nnew-line-3\n"
	require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 7
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	bodies := make([]string, len(recs))
	for i, r := range recs {
		bodies[i] = r.Body
	}
	assert.Equal(t, []string{
		strings.TrimSuffix(sharedHeader, "\n"),
		"old-1",
		"old-trailing",
		strings.TrimSuffix(sharedHeader, "\n"),
		"new-line-1",
		"new-line-2",
		"new-line-3",
	}, bodies)
}

func TestSamePrefixRotationIgnoresStaleCheckpoint(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	sharedHeader := padHeader("stale-banner", testFingerprintBytes)
	initial := sharedHeader + "gen1-a\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:        store,
		PollInterval: 40 * time.Millisecond,
	}, func(ctx context.Context, rec Record) error {
		store.Record(rec.Identity, rec.Offset)
		return collector.handle(ctx, rec)
	})

	// Generation 1 reaches size len(initial) and records (F, len(initial)) -> len(initial).
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Generation 1 grows further.
	appendBytes(t, logPath, []byte("gen1-b\ngen1-c\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	// Rotate generation 1 away and create generation 2 with the exact same
	// prefix and exact same byte length as generation 1's earlier checkpoint!
	require.NoError(t, os.Rename(logPath, rotatedPath))
	replacement := sharedHeader + "gen2-a\n"
	require.Equal(t, len(initial), len(replacement))
	require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

	// Generation 2 must be read from offset 0 (not skipped via stale checkpoint).
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 6
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, strings.TrimSuffix(sharedHeader, "\n"), recs[4].Body)
	assert.Equal(t, "gen2-a", recs[5].Body)
}

func TestSamePrefixRotationWithGapIgnoresStaleCheckpoint(t *testing.T) {
	for _, withAnchor := range []bool{false, true} {
		name := "record"
		if withAnchor {
			name = "record-with-anchor"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "app.log")
			rotatedPath := filepath.Join(dir, "app.log.1")
			checkpointPath := filepath.Join(dir, "offsets.json")

			store, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
			require.NoError(t, err)

			sharedHeader := padHeader("stale-gap-banner", testFingerprintBytes)
			initial := sharedHeader + "gen1-a\n"
			require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

			collector := &recordCollector{}
			warnings := &warningCollector{}
			watcher, _, _ := startTestWatcher(t, WatcherConfig{
				Sources: []SourceConfig{{
					Name:  "app",
					Paths: []string{logPath},
				}},
				Store:          store,
				RescanInterval: 15 * time.Millisecond,
				PollInterval:   15 * time.Millisecond,
				WarnFunc:       warnings.warn,
			}, func(ctx context.Context, rec Record) error {
				if withAnchor {
					store.RecordWithAnchor(rec.Identity, rec.Offset, rec.AnchorHash)
				} else {
					store.Record(rec.Identity, rec.Offset)
				}
				return collector.handle(ctx, rec)
			})

			require.Eventually(t, func() bool {
				return len(collector.snapshot()) == 2
			}, 2*time.Second, 10*time.Millisecond)

			appendBytes(t, logPath, []byte("gen1-b\ngen1-c\n"))
			require.Eventually(t, func() bool {
				return len(collector.snapshot()) == 4
			}, 2*time.Second, 10*time.Millisecond)

			// Rotate gen 1 away and leave the path absent long enough for both the
			// active reader to exit and the watcher scan to observe zero matches.
			require.NoError(t, os.Rename(logPath, rotatedPath))
			require.Eventually(t, func() bool {
				watcher.mu.Lock()
				activeCount := len(watcher.activeReaders)
				watcher.mu.Unlock()
				return activeCount == 0 && watcher.Stats().ZeroMatchScans["app"] >= 1
			}, 2*time.Second, 10*time.Millisecond)

			replacement := sharedHeader + "gen2-a\n"
			require.Equal(t, len(initial), len(replacement))
			require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

			require.Eventually(t, func() bool {
				return len(collector.snapshot()) == 6
			}, 2*time.Second, 10*time.Millisecond)

			recs := collector.snapshot()
			assert.Equal(t, strings.TrimSuffix(sharedHeader, "\n"), recs[4].Body)
			assert.Equal(t, "gen2-a", recs[5].Body)
		})
	}
}

func TestSamePrefixRotationViaShortFileIgnoresStaleCheckpoint(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	sharedHeader := padHeader("stale-short-banner", testFingerprintBytes)
	initial := sharedHeader + "gen1-a\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:          store,
		RescanInterval: 15 * time.Millisecond,
		PollInterval:   15 * time.Millisecond,
		WarnFunc:       warnings.warn,
	}, func(ctx context.Context, rec Record) error {
		store.Record(rec.Identity, rec.Offset)
		return collector.handle(ctx, rec)
	})

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	appendBytes(t, logPath, []byte("gen1-b\ngen1-c\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	// Simulate logrotate create: rename old file away and create an empty
	// replacement file (< fingerprint_bytes) so the old reader exits first.
	require.NoError(t, os.Rename(logPath, rotatedPath))
	require.NoError(t, os.WriteFile(logPath, nil, 0o600))
	require.Eventually(t, func() bool {
		watcher.mu.Lock()
		defer watcher.mu.Unlock()
		return len(watcher.activeReaders) == 0
	}, 2*time.Second, 10*time.Millisecond)

	replacement := sharedHeader + "gen2-a\n"
	require.Equal(t, len(initial), len(replacement))
	require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 6
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, strings.TrimSuffix(sharedHeader, "\n"), recs[4].Body)
	assert.Equal(t, "gen2-a", recs[5].Body)
}

func TestTruncationBelowFingerprintWindowIgnoresStaleCheckpoint(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "trunc-stale.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	sharedHeader := padHeader("trunc-stale-banner", testFingerprintBytes)
	initial := sharedHeader + "gen1-a\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "trunc-stale",
			Paths: []string{logPath},
		}},
		Store:          store,
		RescanInterval: 15 * time.Millisecond,
		PollInterval:   15 * time.Millisecond,
		WarnFunc:       warnings.warn,
	}, func(ctx context.Context, rec Record) error {
		store.Record(rec.Identity, rec.Offset)
		return collector.handle(ctx, rec)
	})

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	appendBytes(t, logPath, []byte("gen1-b\ngen1-c\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	// Truncate to 0 and let the reader detect the truncation and exit before
	// new bytes matching the earlier checkpoint's (Fingerprint, Size) arrive.
	require.NoError(t, os.Truncate(logPath, 0))
	require.Eventually(t, func() bool {
		watcher.mu.Lock()
		defer watcher.mu.Unlock()
		return len(watcher.activeReaders) == 0
	}, 2*time.Second, 10*time.Millisecond)

	replacement := sharedHeader + "gen2-a\n"
	require.Equal(t, len(initial), len(replacement))
	require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 6
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, strings.TrimSuffix(sharedHeader, "\n"), recs[4].Body)
	assert.Equal(t, "gen2-a", recs[5].Body)

	foundTruncWarn := false
	for _, msg := range warnings.snapshot() {
		if strings.Contains(msg, "truncated") {
			foundTruncWarn = true
			break
		}
	}
	assert.True(t, foundTruncWarn, "expected truncation warning, got %v", warnings.snapshot())
}

func TestUnreadableFileRecoveryStillResumesFromCheckpoint(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses chmod 000")
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "perm.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	header := padHeader("perm-resume-banner", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(header+"before-chmod\n"), 0o600))
	t.Cleanup(func() {
		_ = os.Chmod(logPath, 0o600)
	})

	collector := &recordCollector{}
	warnings := &warningCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "perm",
			Paths: []string{logPath},
		}},
		Store:          store,
		RescanInterval: 15 * time.Millisecond,
		PollInterval:   15 * time.Millisecond,
		WarnFunc:       warnings.warn,
	}, func(ctx context.Context, rec Record) error {
		store.RecordWithAnchor(rec.Identity, rec.Offset, rec.AnchorHash)
		return collector.handle(ctx, rec)
	})

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Make the file unreadable transiently until the reader exits.
	require.NoError(t, os.Chmod(logPath, 0o000))
	require.Eventually(t, func() bool {
		watcher.mu.Lock()
		defer watcher.mu.Unlock()
		return len(watcher.activeReaders) == 0
	}, 2*time.Second, 10*time.Millisecond)

	// Restore permissions and wait for the reader to resume from the checkpoint
	// without replaying already-emitted records.
	require.NoError(t, os.Chmod(logPath, 0o600))
	require.Eventually(t, func() bool {
		watcher.mu.Lock()
		defer watcher.mu.Unlock()
		return len(watcher.activeReaders) == 1
	}, 2*time.Second, 10*time.Millisecond)

	appendBytes(t, logPath, []byte("after-chmod\n"))
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 3
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	require.Len(t, recs, 3)
	assert.Equal(t, "before-chmod", recs[1].Body)
	assert.Equal(t, "after-chmod", recs[2].Body)
}

func TestSamePrefixSameSizeRotationSwitchesToNewFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")

	sharedHeader := padHeader("equal-size-banner", testFingerprintBytes)
	gen1 := sharedHeader + "alpha-1\n"
	gen2 := sharedHeader + "bravo-2\n"
	require.Equal(t, len(gen1), len(gen2))

	require.NoError(t, os.WriteFile(logPath, []byte(gen1), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		PollInterval: 30 * time.Millisecond,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Rotate to a new file with identical fingerprint AND identical byte size.
	require.NoError(t, os.Rename(logPath, rotatedPath))
	require.NoError(t, os.WriteFile(logPath, []byte(gen2), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, "alpha-1", recs[1].Body)
	assert.Equal(t, "bravo-2", recs[3].Body)
}

func TestTruncationFlushesPendingMultilineRecord(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "multiline-trunc.log")

	header := "2026-12-08 " + strings.Repeat("m", testFingerprintBytes) + "\n"
	initial := header +
		"2026-12-08 panic: before truncation\n" +
		"\tframe-1()\n" +
		"\tframe-2()\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:                  "ml-trunc",
			Paths:                 []string{logPath},
			MultilineStartPattern: `^\d{4}-\d{2}-\d{2} `,
		}},
		// Flush timeout much longer than poll interval so the panic record is
		// still buffered in the multiline assembler when truncation happens.
		PollInterval:          15 * time.Millisecond,
		MultilineFlushTimeout: 5 * time.Second,
		WarnFunc:              warnings.warn,
	}, collector.handle)

	// Header is flushed as soon as the panic start line is read.
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 1
	}, 2*time.Second, 10*time.Millisecond)

	// Truncate and write shorter replacement content keeping the same prefix
	// plus a new start line so the post-truncation header also flushes.
	replacement := header + "2026-12-08 after\n"
	require.Less(t, len(replacement), len(initial))
	require.NoError(t, os.Truncate(logPath, 0))
	require.NoError(t, os.WriteFile(logPath, []byte(replacement), 0o600))

	// Expect:
	// 0: initial header
	// 1: pending multiline panic record flushed before truncation reset
	// 2: post-truncation header (flushed by "2026-12-08 after")
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 3
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, "2026-12-08 panic: before truncation\n\tframe-1()\n\tframe-2()", recs[1].Body)
	assert.Equal(t, strings.TrimSuffix(header, "\n"), recs[2].Body)
}

func TestTruncationResetsOffsetToZeroWithWarning(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "trunc.log")

	header := padHeader("trunc-shared-prefix", testFingerprintBytes)
	initial := header + "before-1\nbefore-2\nbefore-3\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "trunc",
			Paths: []string{logPath},
		}},
		WarnFunc: warnings.warn,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 4
	}, 2*time.Second, 10*time.Millisecond)

	// Truncate the file in-place and write shorter content keeping the same
	// opening prefix so identity fingerprint is unchanged while size < offset.
	afterTrunc := header + "after-1\n"
	require.Less(t, len(afterTrunc), len(initial))
	require.NoError(t, os.Truncate(logPath, 0))
	require.NoError(t, os.WriteFile(logPath, []byte(afterTrunc), 0o600))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 6
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, "after-1", recs[5].Body)
	assert.Equal(t, int64(len(afterTrunc)), recs[5].Offset)

	foundTruncWarn := false
	for _, msg := range warnings.snapshot() {
		if strings.Contains(msg, "truncated") {
			foundTruncWarn = true
			break
		}
	}
	assert.True(t, foundTruncWarn, "expected truncation warning, got %v", warnings.snapshot())
}

func TestDeletionDrainsAndExitsCleanlyWithoutLeak(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ephemeral.log")

	header := padHeader("ephemeral", testFingerprintBytes)
	require.NoError(t, os.WriteFile(logPath, []byte(header+"first\n"), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	watcher, cancel, wait := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "ephemeral",
			Paths: []string{logPath},
		}},
		PollInterval: 50 * time.Millisecond,
		WarnFunc:     warnings.warn,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Append a trailing line and delete the file immediately.
	appendBytes(t, logPath, []byte("last-before-delete\n"))
	require.NoError(t, os.Remove(logPath))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 3
	}, 2*time.Second, 10*time.Millisecond)

	assert.Equal(t, "last-before-delete", collector.snapshot()[2].Body)

	// Reader must remove itself from activeReaders cleanly.
	require.Eventually(t, func() bool {
		watcher.mu.Lock()
		defer watcher.mu.Unlock()
		return len(watcher.activeReaders) == 0
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, wait())
}

func TestOversizedLineDroppedCountedLoggedAndMemoryBounded(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "long.log")

	const capBytes = 1024
	header := padHeader("long-line-header", testFingerprintBytes)
	oversized := strings.Repeat("Z", capBytes*10) + "\n"
	validAfter := "valid-line-after-oversized\n"

	require.NoError(t, os.WriteFile(logPath, []byte(header+oversized+validAfter), 0o600))

	collector := &recordCollector{}
	warnings := &warningCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "long",
			Paths: []string{logPath},
		}},
		MaxLineBytes: capBytes,
		WarnFunc:     warnings.warn,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, strings.TrimSuffix(header, "\n"), recs[0].Body)
	assert.Equal(t, "valid-line-after-oversized", recs[1].Body)
	assert.Equal(t, int64(len(header)+len(oversized)+len(validAfter)), recs[1].Offset)

	stats := watcher.Stats()
	assert.Equal(t, int64(1), stats.LinesDropped)

	// Warning must include source name and byte offset of the dropped line.
	expectedOffset := fmt.Sprintf("offset %d", len(header))
	foundWarn := false
	for _, msg := range warnings.snapshot() {
		if strings.Contains(msg, "long") && strings.Contains(msg, expectedOffset) {
			foundWarn = true
			break
		}
	}
	assert.True(t, foundWarn, "expected drop warning with source and %s, got %v", expectedOffset, warnings.snapshot())

	// Also verify bounded memory directly on a very long single line (20x cap)
	// split across many small reads without retaining the line in memory.
	hugePath := filepath.Join(dir, "huge.log")
	hugeLine := strings.Repeat("A", capBytes*200) + "\n"
	require.NoError(t, os.WriteFile(hugePath, []byte(header+hugeLine+"after-huge\n"), 0o600))

	r, err := newFileReader(compiledSource{
		name:            "huge",
		format:          formatPlain,
		defaultSeverity: "info",
	}, hugePath, watcher, true)
	require.NoError(t, err)
	defer r.closeHandle()

	require.NoError(t, r.drainCurrentHandle(context.Background()))
	assert.LessOrEqual(t, cap(r.partial), capBytes*2, "partial buffer must stay bounded near MaxLineBytes")
}

func TestParsingAndBlankLinesAndInvalidUTF8EndToEnd(t *testing.T) {
	dir := t.TempDir()

	jsonPath := filepath.Join(dir, "json.log")
	jsonContent := strings.Join([]string{
		`{"level":"info","msg":"` + strings.Repeat("a", testFingerprintBytes) + `"}`,
		`{"severity":"WARNING","msg":"warn-msg"}`,
		`{"level":"unknown-level","msg":"fallback"}`,
		`not valid json at all`,
		`   `,
		"",
		"{\"msg\":\"invalid-\xff\xfe-utf8\",\"level\":\"error\"}",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(jsonPath, []byte(jsonContent), 0o600))

	logfmtPath := filepath.Join(dir, "logfmt.log")
	logfmtContent := strings.Join([]string{
		`level=debug msg="` + strings.Repeat("b", testFingerprintBytes) + `"`,
		`severity=err msg="boom"`,
		`level=mystery msg="fallback"`,
		`msg="unterminated`,
		"\t  ",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(logfmtPath, []byte(logfmtContent), 0o600))

	collector := &recordCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{
			{Name: "json-src", Paths: []string{jsonPath}, Format: "json", DefaultSeverity: "info"},
			{Name: "logfmt-src", Paths: []string{logfmtPath}, Format: "logfmt", DefaultSeverity: "warn"},
		},
	}, collector.handle)

	// 5 non-blank JSON lines + 4 non-blank logfmt lines = 9 records.
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 9
	}, 2*time.Second, 10*time.Millisecond)

	var jsonRecs, logfmtRecs []Record
	for _, rec := range collector.snapshot() {
		assert.NotEmpty(t, strings.TrimSpace(rec.Body), "blank lines must never be emitted")
		switch rec.Source {
		case "json-src":
			jsonRecs = append(jsonRecs, rec)
		case "logfmt-src":
			logfmtRecs = append(logfmtRecs, rec)
		}
	}

	require.Len(t, jsonRecs, 5)
	assert.Equal(t, "info", jsonRecs[0].Severity)
	assert.Equal(t, "warn", jsonRecs[1].Severity)
	assert.Equal(t, "info", jsonRecs[2].Severity)
	assert.Equal(t, "info", jsonRecs[3].Severity)
	assert.Equal(t, "not valid json at all", jsonRecs[3].Body)
	assert.Equal(t, "error", jsonRecs[4].Severity)

	require.Len(t, logfmtRecs, 4)
	assert.Equal(t, "debug", logfmtRecs[0].Severity)
	assert.Equal(t, "error", logfmtRecs[1].Severity)
	assert.Equal(t, "warn", logfmtRecs[2].Severity)
	assert.Equal(t, "warn", logfmtRecs[3].Severity)
	assert.Equal(t, `msg="unterminated`, logfmtRecs[3].Body)

	// Parse failures: 2 in JSON (unknown-level + malformed) + 2 in logfmt (mystery + unterminated) = 4.
	assert.Equal(t, int64(4), watcher.Stats().ParseFailures)
}

func TestMultilineEndToEndWithFlushTimeout(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "panic.log")

	content := strings.Join([]string{
		"  orphan continuation before start " + strings.Repeat("p", testFingerprintBytes),
		"2026-12-08 panic: boom",
		"goroutine 7 [running]:",
		"\tmain.run()",
		"2026-12-08 info healthy",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(content), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:                  "app",
			Paths:                 []string{logPath},
			Format:                "plain",
			DefaultSeverity:       "error",
			MultilineStartPattern: `^\d{4}-\d{2}-\d{2} `,
		}},
		MultilineFlushTimeout: 50 * time.Millisecond,
	}, collector.handle)

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 3
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.True(t, strings.HasPrefix(recs[0].Body, "  orphan continuation before start"))
	assert.Equal(t, "2026-12-08 panic: boom\ngoroutine 7 [running]:\n\tmain.run()", recs[1].Body)
	assert.Equal(t, "2026-12-08 info healthy", recs[2].Body)
}

func TestShortFileDeferredUntilFingerprintWindowReached(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "short.log")

	require.NoError(t, os.WriteFile(logPath, []byte("tiny\n"), 0o600))

	collector := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "short",
			Paths: []string{logPath},
		}},
	}, collector.handle)

	// Wait across several scans; file is shorter than testFingerprintBytes so
	// nothing may be read yet.
	time.Sleep(100 * time.Millisecond)
	assert.Empty(t, collector.snapshot())

	// Grow the file past testFingerprintBytes.
	extra := padHeader("now-large-enough", testFingerprintBytes)
	appendBytes(t, logPath, []byte(extra))

	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	recs := collector.snapshot()
	assert.Equal(t, "tiny", recs[0].Body)
	assert.Equal(t, strings.TrimSuffix(extra, "\n"), recs[1].Body)
}

func TestLoudSilenceZeroMatchAndUnreadableFileAndInvalidPath(t *testing.T) {
	dir := t.TempDir()

	// Create a directory matching a glob and a symlink loop matching a glob.
	subDir := filepath.Join(dir, "dir.log")
	require.NoError(t, os.Mkdir(subDir, 0o700))

	loopA := filepath.Join(dir, "loopA.log")
	loopB := filepath.Join(dir, "loopB.log")
	require.NoError(t, os.Symlink(loopB, loopA))
	require.NoError(t, os.Symlink(loopA, loopB))

	warnings := &warningCollector{}
	collector := &recordCollector{}
	watcher, _, _ := startTestWatcher(t, WatcherConfig{
		Sources: []SourceConfig{
			{Name: "empty-source", Paths: []string{filepath.Join(dir, "missing-*.log")}},
			{Name: "bad-paths", Paths: []string{subDir, loopA}},
		},
		RescanInterval: 20 * time.Millisecond,
		WarnFunc:       warnings.warn,
	}, collector.handle)

	// Zero-match glob must warn on EVERY scan, not once.
	require.Eventually(t, func() bool {
		return watcher.Stats().ZeroMatchScans["empty-source"] >= 3
	}, 2*time.Second, 10*time.Millisecond)

	stats := watcher.Stats()
	assert.Equal(t, 0, stats.SourcesMatched["empty-source"])
	assert.GreaterOrEqual(t, stats.ZeroMatchScans["empty-source"], int64(3))
	assert.GreaterOrEqual(t, stats.ReadErrors, int64(2))

	zeroWarnCount := 0
	for _, msg := range warnings.snapshot() {
		if strings.Contains(msg, "empty-source") && strings.Contains(msg, "matched zero files") {
			zeroWarnCount++
		}
	}
	assert.GreaterOrEqual(t, zeroWarnCount, 3, "zero-match source must warn on every scan")

	// Unreadable file (chmod 000): skip when running as root since root bypasses mode 000.
	if os.Geteuid() != 0 {
		unreadablePath := filepath.Join(dir, "secret.log")
		require.NoError(t, os.WriteFile(unreadablePath, []byte(padHeader("secret", testFingerprintBytes)), 0o600))
		require.NoError(t, os.Chmod(unreadablePath, 0o000))
		t.Cleanup(func() {
			_ = os.Chmod(unreadablePath, 0o600)
		})

		unreadableWarnings := &warningCollector{}
		unreadableCollector := &recordCollector{}
		unreadableWatcher, _, _ := startTestWatcher(t, WatcherConfig{
			Sources: []SourceConfig{{
				Name:  "restricted",
				Paths: []string{unreadablePath},
			}},
			RescanInterval: 20 * time.Millisecond,
			WarnFunc:       unreadableWarnings.warn,
		}, unreadableCollector.handle)

		require.Eventually(t, func() bool {
			return unreadableWatcher.Stats().UnreadableFiles >= 2
		}, 2*time.Second, 10*time.Millisecond)

		assert.Equal(t, 1, unreadableWatcher.Stats().CurrentUnreadableFiles)
		assert.NotEmpty(t, unreadableWarnings.snapshot())

		// Restore permissions and confirm the retry picks up the file.
		require.NoError(t, os.Chmod(unreadablePath, 0o600))
		require.Eventually(t, func() bool {
			return len(unreadableCollector.snapshot()) == 1
		}, 2*time.Second, 10*time.Millisecond)
	}
}

func TestRestartFromStoredCheckpointResumesWithoutSkipOrReplay(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "resume.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	header := padHeader("resume-header", testFingerprintBytes)
	line1 := "line-one\n"
	line2 := "line-two\n"
	line3 := "line-three\n"
	require.NoError(t, os.WriteFile(logPath, []byte(header+line1+line2+line3), 0o600))

	store1, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	// First watcher reads 2 records (header + line1), records checkpoint, and stops mid-file.
	var firstMu sync.Mutex
	var firstRecs []Record
	ctx1, cancel1 := context.WithCancel(context.Background())
	watcher1, err := NewWatcher(WatcherConfig{
		Sources:          []SourceConfig{{Name: "resume", Paths: []string{logPath}}},
		Store:            store1,
		FingerprintBytes: testFingerprintBytes,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     15 * time.Millisecond,
	}, func(_ context.Context, rec Record) error {
		firstMu.Lock()
		firstRecs = append(firstRecs, rec)
		count := len(firstRecs)
		firstMu.Unlock()

		store1.Record(rec.Identity, rec.Offset)
		if count == 2 {
			cancel1()
			return context.Canceled
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, watcher1.Run(ctx1))
	require.Len(t, firstRecs, 2)
	require.NoError(t, store1.Save())

	// Second watcher loads persisted checkpoint and resumes from offset after line1.
	store2, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	collector2 := &recordCollector{}
	startTestWatcher(t, WatcherConfig{
		Sources:          []SourceConfig{{Name: "resume", Paths: []string{logPath}}},
		Store:            store2,
		FingerprintBytes: testFingerprintBytes,
	}, collector2.handle)

	require.Eventually(t, func() bool {
		return len(collector2.snapshot()) == 2
	}, 2*time.Second, 10*time.Millisecond)

	recs2 := collector2.snapshot()
	assert.Equal(t, "line-two", recs2[0].Body)
	assert.Equal(t, "line-three", recs2[1].Body)
}

func TestConcurrencyMultipleSourcesAndNoGoroutineLeak(t *testing.T) {
	dir := t.TempDir()

	// Allow any prior test goroutines to settle before measuring baseline.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	const numSources = 3
	const filesPerSource = 3
	const linesPerFile = 10

	sources := make([]SourceConfig, 0, numSources)
	for s := range numSources {
		srcDir := filepath.Join(dir, fmt.Sprintf("src-%d", s))
		require.NoError(t, os.Mkdir(srcDir, 0o700))
		for f := range filesPerSource {
			p := filepath.Join(srcDir, fmt.Sprintf("file-%d.log", f))
			var b strings.Builder
			b.WriteString(padHeader(fmt.Sprintf("s%d-f%d", s, f), testFingerprintBytes))
			for l := range linesPerFile {
				_, _ = fmt.Fprintf(&b, "s%d-f%d-l%d\n", s, f, l)
			}
			require.NoError(t, os.WriteFile(p, []byte(b.String()), 0o600))
		}
		sources = append(sources, SourceConfig{
			Name:  fmt.Sprintf("source-%d", s),
			Paths: []string{filepath.Join(srcDir, "*.log")},
		})
	}

	collector := &recordCollector{}
	watcher, cancel, wait := startTestWatcher(t, WatcherConfig{
		Sources: sources,
	}, collector.handle)

	expectedTotal := numSources * filesPerSource * (linesPerFile + 1)
	require.Eventually(t, func() bool {
		return len(collector.snapshot()) == expectedTotal
	}, 3*time.Second, 10*time.Millisecond)

	assert.Equal(t, int64(expectedTotal), watcher.Stats().RecordsEmitted)

	cancel()
	require.NoError(t, wait())

	// Confirm no goroutine leak after cancellation.
	require.Eventually(t, func() bool {
		return runtime.NumGoroutine() <= baseline+2
	}, 2*time.Second, 20*time.Millisecond, "goroutine count did not return near baseline %d (got %d)", baseline, runtime.NumGoroutine())
}

func TestNewWatcherValidation(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, Record) error { return nil }

	_, err := NewWatcher(WatcherConfig{}, nil)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{FingerprintBytes: -1}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{MaxLineBytes: -1}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{RescanInterval: -time.Second}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{PollInterval: -time.Second}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{MultilineFlushTimeout: -time.Second}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{MultilineMaxBytes: -1}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "", Paths: []string{"*.log"}}},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{
			{Name: "dup", Paths: []string{"*.log"}},
			{Name: "dup", Paths: []string{"*.log"}},
		},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "a", Paths: nil}},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "a", Paths: []string{"["}}},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "a", Paths: []string{"*.log"}, Format: "xml"}},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "a", Paths: []string{"*.log"}, DefaultSeverity: "bogus"}},
	}, noop)
	assert.Error(t, err)

	_, err = NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{Name: "a", Paths: []string{"*.log"}, MultilineStartPattern: "["}},
	}, noop)
	assert.Error(t, err)
}

func TestFreshOnReopenMapIsBounded(t *testing.T) {
	t.Parallel()

	store, err := checkpoint.Open(filepath.Join(t.TempDir(), "offsets.json"), testFingerprintBytes)
	require.NoError(t, err)

	watcher, err := NewWatcher(WatcherConfig{
		Store:            store,
		FingerprintBytes: testFingerprintBytes,
	}, func(context.Context, Record) error { return nil })
	require.NoError(t, err)

	total := maxFreshOnReopenEntries + 50
	watcher.mu.Lock()
	for index := range total {
		watcher.markFreshOnReopenLocked(readerKey{
			source: "app",
			path:   fmt.Sprintf("/var/log/ephemeral-%d.log", index),
		})
	}
	count := len(watcher.freshOnReopen)
	_, oldestPresent := watcher.freshOnReopen[readerKey{source: "app", path: "/var/log/ephemeral-0.log"}]
	_, newestPresent := watcher.freshOnReopen[readerKey{source: "app", path: fmt.Sprintf("/var/log/ephemeral-%d.log", total-1)}]
	watcher.mu.Unlock()

	assert.Equal(t, maxFreshOnReopenEntries, count)
	assert.False(t, oldestPresent, "oldest entries must be evicted once cap is reached")
	assert.True(t, newestPresent, "most recent entries must be retained")
}

type rotatingLookupStore struct {
	*checkpoint.FileStore
	onLookup func()
}

func (s *rotatingLookupStore) OffsetForOpenFile(file *os.File, id checkpoint.Identity) (int64, bool) {
	if s.onLookup != nil {
		hook := s.onLookup
		s.onLookup = nil
		hook()
	}
	return s.FileStore.OffsetForOpenFile(file, id)
}

func TestOpenHandleVerifiesOpenDescriptorAcrossRotation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	checkpointPath := filepath.Join(dir, "offsets.json")

	sharedHeader := padHeader("descriptor-toctou-banner", testFingerprintBytes)
	gen1 := sharedHeader + "gen1-a\n"
	gen2 := sharedHeader + "gen2-a\n"
	require.Equal(t, len(gen1), len(gen2))
	require.NoError(t, os.WriteFile(logPath, []byte(gen1), 0o600))

	gen1ID, ok, err := checkpoint.Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	baseStore, err := checkpoint.Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	baseStore.RecordForFile(logPath, gen1ID, int64(len(gen1)))

	// Simulate rotation to a same-prefix, same-size generation 2 right after
	// openHandle has opened and identified generation 1, before anchor
	// verification runs.
	hookedStore := &rotatingLookupStore{
		FileStore: baseStore,
		onLookup: func() {
			require.NoError(t, os.Rename(logPath, rotatedPath))
			require.NoError(t, os.WriteFile(logPath, []byte(gen2), 0o600))
		},
	}

	collector := &recordCollector{}
	watcher, err := NewWatcher(WatcherConfig{
		Sources: []SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:            hookedStore,
		FingerprintBytes: testFingerprintBytes,
		PollInterval:     15 * time.Millisecond,
	}, collector.handle)
	require.NoError(t, err)

	reader, err := newFileReader(compiledSource{
		name:            "app",
		format:          formatPlain,
		defaultSeverity: "info",
	}, logPath, watcher, true)
	require.NoError(t, err)
	defer reader.closeHandle()

	// Generation 1 must resume at its stored offset (EOF) rather than replaying
	// from byte 0 despite path already pointing at generation 2.
	assert.Equal(t, int64(len(gen1)), reader.readOffset)
	require.NoError(t, reader.drainCurrentHandle(context.Background()))
	assert.Empty(t, collector.snapshot(), "generation 1 must not be replayed")

	// The next poll detects the detached handle and reads generation 2 from 0.
	done, resetOnReopen, pollErr := reader.poll(context.Background())
	require.NoError(t, pollErr)
	assert.False(t, done)
	assert.False(t, resetOnReopen)

	records := collector.snapshot()
	require.Len(t, records, 2)
	assert.Equal(t, strings.TrimSuffix(sharedHeader, "\n"), records[0].Body)
	assert.Equal(t, "gen2-a", records[1].Body)
}

func TestNoForbiddenImports(t *testing.T) {
	t.Parallel()

	forbidden := []string{
		"github.com/cafecito-games/observe/sdk/go",
		"github.com/cafecito-games/observe/scout/config",
		"net/http",
	}

	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, err)
		checked++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			for _, bad := range forbidden {
				assert.False(t, path == bad || strings.HasPrefix(path, bad+"/"),
					"file %q imports forbidden package %q", name, path)
			}
		}
	}
	assert.Greater(t, checked, 0)
}
