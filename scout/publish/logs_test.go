// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package publish_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail"
	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

type fakeLogClient struct {
	mu         sync.Mutex
	enqueued   []observe.LogRecord
	delivered  []observe.LogRecord
	logFn      func(ctx context.Context, record observe.LogRecord) error
	flushFn    func(ctx context.Context) error
	logCalls   int
	flushCalls int
	closed     bool
}

func (f *fakeLogClient) Log(ctx context.Context, record observe.LogRecord) error {
	f.mu.Lock()
	f.logCalls++
	fn := f.logFn
	closed := f.closed
	f.mu.Unlock()

	if closed {
		return observe.ErrClosed
	}
	if fn != nil {
		if err := fn(ctx, record); err != nil {
			return err
		}
	}

	f.mu.Lock()
	f.enqueued = append(f.enqueued, record)
	f.mu.Unlock()
	return nil
}

func (f *fakeLogClient) Flush(ctx context.Context) error {
	f.mu.Lock()
	f.flushCalls++
	fn := f.flushFn
	f.mu.Unlock()

	if fn != nil {
		if err := fn(ctx); err != nil {
			// Mirror sdk/go behavior: failed delivery drops pending records.
			f.mu.Lock()
			f.enqueued = nil
			f.mu.Unlock()
			return err
		}
	}

	f.mu.Lock()
	f.delivered = append(f.delivered, f.enqueued...)
	f.enqueued = nil
	f.mu.Unlock()
	return nil
}

func (f *fakeLogClient) deliveredSnapshot() []observe.LogRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]observe.LogRecord, len(f.delivered))
	copy(out, f.delivered)
	return out
}

func (f *fakeLogClient) counts() (logs, flushes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logCalls, f.flushCalls
}

type failingSaveStore struct {
	inner     *checkpoint.FileStore
	mu        sync.Mutex
	failSaves int
	saveCalls int
	onSave    func() error
}

func (s *failingSaveStore) Offset(id checkpoint.Identity) (int64, bool) {
	return s.inner.Offset(id)
}

func (s *failingSaveStore) Record(id checkpoint.Identity, offset int64) {
	s.inner.Record(id, offset)
}

func (s *failingSaveStore) Prune(seen []checkpoint.Identity) {
	s.inner.Prune(seen)
}

func (s *failingSaveStore) Save() error {
	s.mu.Lock()
	s.saveCalls++
	onSave := s.onSave
	shouldFail := s.failSaves > 0
	if shouldFail {
		s.failSaves--
	}
	s.mu.Unlock()

	if onSave != nil {
		return onSave()
	}
	if shouldFail {
		return errors.New("simulated disk full on checkpoint save")
	}
	return s.inner.Save()
}

func testIdentity(size int64) checkpoint.Identity {
	return checkpoint.Identity{
		Fingerprint: strings.Repeat("a", 64),
		Size:        size,
	}
}

func makeRecord(source, service, body, severity string, id checkpoint.Identity, offset int64) tail.Record {
	return tail.Record{
		Source:    source,
		Service:   service,
		Identity:  id,
		Offset:    offset,
		Body:      body,
		Severity:  severity,
		Timestamp: time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC),
	}
}

func parseLogsFromEnvelopes(t *testing.T, envelopes [][]byte) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, raw := range envelopes {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		if !scanner.Scan() {
			continue
		}
		for scanner.Scan() {
			headerLine := scanner.Bytes()
			var itemHeader struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(headerLine, &itemHeader))
			require.True(t, scanner.Scan(), "missing payload line for item %q", itemHeader.Type)
			payloadLine := scanner.Bytes()
			if itemHeader.Type != "log" {
				continue
			}
			var container struct {
				Items []map[string]any `json:"items"`
			}
			require.NoError(t, json.Unmarshal(payloadLine, &container))
			records = append(records, container.Items...)
		}
		require.NoError(t, scanner.Err())
	}
	return records
}

func TestNewLogPublisherValidation(t *testing.T) {
	fake := &fakeLogClient{}

	_, err := publish.NewLogPublisher(publish.LogPublisherConfig{})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, BatchSize: -1})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, FlushInterval: -time.Second})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, FlushTimeout: -time.Second})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, BackoffInitial: -time.Second})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, BackoffMax: -time.Second})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         fake,
		BackoffInitial: 5 * time.Second,
		BackoffMax:     1 * time.Second,
	})
	require.Error(t, err)

	_, err = publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake, FingerprintBytes: -1})
	require.Error(t, err)

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{Client: fake})
	require.NoError(t, err)
	require.NotNil(t, pub)
}

func TestLogPublisherSuccessAndCheckpointAfterFlush(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	fake := &fakeLogClient{}
	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:    fake,
		Store:     store,
		BatchSize: 3,
	})
	require.NoError(t, err)

	id := testIdentity(300)
	ctx := context.Background()

	// Records 1 and 2 are enqueued but batch size (3) is not reached yet.
	// Flush must NOT have run and checkpoint file must NOT exist yet.
	require.NoError(t, pub.Handle(ctx, makeRecord("nginx", "nginx", "line 1", "info", id, 100)))
	require.NoError(t, pub.Handle(ctx, makeRecord("nginx", "nginx", "line 2", "warn", id, 200)))

	_, flushes := fake.counts()
	assert.Zero(t, flushes, "flush must not run before batch size is reached")
	_, statErr := os.Stat(cpPath)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "checkpoint must not be written before flush")

	// Record 3 completes the batch -> Flush runs -> checkpoint advances to 300.
	require.NoError(t, pub.Handle(ctx, makeRecord("nginx", "nginx", "line 3", "error", id, 300)))

	_, flushes = fake.counts()
	assert.Equal(t, 1, flushes)
	assert.Equal(t, int64(3), pub.Stats().LogsShipped)

	delivered := fake.deliveredSnapshot()
	require.Len(t, delivered, 3)
	assert.Equal(t, observe.LogInfo, delivered[0].Level)
	assert.Equal(t, observe.LogWarn, delivered[1].Level)
	assert.Equal(t, observe.LogError, delivered[2].Level)
	assert.Equal(t, "nginx", delivered[0].Attributes["source"])
	assert.Equal(t, "nginx", delivered[0].Attributes["service"])

	// Reopen checkpoint from disk and assert persisted offset exactly covers delivered records.
	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(300), offset)
}

func TestLogPublisherPeriodicFlushInterval(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	fake := &fakeLogClient{}
	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:        fake,
		Store:         store,
		BatchSize:     10,
		FlushInterval: 20 * time.Millisecond,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		pub.Run(ctx)
	}()

	id := testIdentity(128)
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "partial batch line", "info", id, 128)))

	require.Eventually(t, func() bool {
		return pub.Stats().LogsShipped == 1
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	<-runDone

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(128), offset)
}

func TestLogPublisherFlushFailureNeverCheckpointsAndBoundedBackoff(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	var (
		mu             sync.Mutex
		sleepDurations []time.Duration
		warnings       []string
		failRemaining  = 6
	)

	fake := &fakeLogClient{
		flushFn: func(_ context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			if failRemaining > 0 {
				failRemaining--
				// Verify checkpoint file still does NOT exist during every failing flush.
				_, statErr := os.Stat(cpPath)
				assert.ErrorIs(t, statErr, os.ErrNotExist)
				return errors.New("server 500 internal error")
			}
			return nil
		},
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         fake,
		Store:          store,
		BatchSize:      2,
		BackoffInitial: 100 * time.Millisecond,
		BackoffMax:     500 * time.Millisecond,
		WarnFunc: func(msg string) {
			mu.Lock()
			warnings = append(warnings, msg)
			mu.Unlock()
		},
		Sleep: func(_ context.Context, d time.Duration) error {
			mu.Lock()
			sleepDurations = append(sleepDurations, d)
			mu.Unlock()
			return nil
		},
	})
	require.NoError(t, err)

	id := testIdentity(200)
	ctx := context.Background()
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "line 1", "info", id, 100)))
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "line 2", "info", id, 200)))

	stats := pub.Stats()
	assert.Equal(t, int64(6), stats.FlushFailures)
	assert.Equal(t, int64(2), stats.LogsShipped)
	assert.Len(t, warnings, 6)

	// Assert exponential growth capped at BackoffMax (no busy loop).
	assert.Equal(t, []time.Duration{
		100 * time.Millisecond,
		200 * time.Millisecond,
		400 * time.Millisecond,
		500 * time.Millisecond,
		500 * time.Millisecond,
		500 * time.Millisecond,
	}, sleepDurations)

	// After recovery, both lines were delivered and checkpoint advanced to 200.
	delivered := fake.deliveredSnapshot()
	require.Len(t, delivered, 2)
	assert.Equal(t, "line 1", delivered[0].Body)
	assert.Equal(t, "line 2", delivered[1].Body)

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(200), offset)
}

func TestLogPublisherAmbiguousFlushTimeoutReplaysWithDuplicates(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	var (
		mu           sync.Mutex
		serverSaw    []string
		attemptCount int
	)

	fake := &fakeLogClient{}
	fake.flushFn = func(_ context.Context) error {
		mu.Lock()
		attemptCount++
		attempt := attemptCount
		mu.Unlock()

		// Simulate server persisting the batch on attempt 1, but response timing out
		// (ambiguous network failure).
		fake.mu.Lock()
		for _, rec := range fake.enqueued {
			mu.Lock()
			serverSaw = append(serverSaw, rec.Body)
			mu.Unlock()
		}
		fake.mu.Unlock()

		if attempt == 1 {
			_, statErr := os.Stat(cpPath)
			assert.ErrorIs(t, statErr, os.ErrNotExist)
			return context.DeadlineExceeded
		}
		return nil
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         fake,
		Store:          store,
		BatchSize:      2,
		BackoffInitial: time.Millisecond,
		BackoffMax:     2 * time.Millisecond,
		WarnFunc:       func(string) {},
		Sleep:          func(context.Context, time.Duration) error { return nil },
	})
	require.NoError(t, err)

	id := testIdentity(200)
	require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "alpha", "info", id, 100)))
	require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "beta", "info", id, 200)))

	// Server saw the batch twice (at-least-once replay after ambiguous timeout).
	assert.Equal(t, []string{"alpha", "beta", "alpha", "beta"}, serverSaw)
	assert.Equal(t, int64(1), pub.Stats().FlushFailures)
	assert.Equal(t, int64(2), pub.Stats().LogsShipped)

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(200), offset)
}

func TestLogPublisherQueueFullPausesWithoutDropOrOffsetAdvance(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	var (
		mu             sync.Mutex
		acceptedBefore = 2
		fullResponses  = 3
		sleeps         int
	)

	fake := &fakeLogClient{
		logFn: func(_ context.Context, _ observe.LogRecord) error {
			mu.Lock()
			defer mu.Unlock()
			if acceptedBefore > 0 {
				acceptedBefore--
				return nil
			}
			if fullResponses > 0 {
				fullResponses--
				// While paused on ErrQueueFull, checkpoint must not have advanced.
				_, statErr := os.Stat(cpPath)
				assert.ErrorIs(t, statErr, os.ErrNotExist)
				return observe.ErrQueueFull
			}
			return nil
		},
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         fake,
		Store:          store,
		BatchSize:      4,
		BackoffInitial: 10 * time.Millisecond,
		BackoffMax:     50 * time.Millisecond,
		Sleep: func(_ context.Context, _ time.Duration) error {
			mu.Lock()
			sleeps++
			mu.Unlock()
			return nil
		},
	})
	require.NoError(t, err)

	id := testIdentity(400)
	ctx := context.Background()
	for i := 1; i <= 4; i++ {
		rec := makeRecord("app", "api", fmt.Sprintf("msg-%d", i), "info", id, int64(i*100))
		require.NoError(t, pub.Handle(ctx, rec))
	}

	stats := pub.Stats()
	assert.Equal(t, int64(3), stats.PauseEvents)
	assert.Equal(t, 3, sleeps)
	assert.Zero(t, stats.LinesDropped)
	assert.Equal(t, int64(4), stats.LogsShipped)

	delivered := fake.deliveredSnapshot()
	require.Len(t, delivered, 4)
	for i := 1; i <= 4; i++ {
		assert.Equal(t, fmt.Sprintf("msg-%d", i), delivered[i-1].Body)
	}

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(400), offset)
}

func TestLogPublisherValidationErrorDropsSingleRecordAndContinues(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	var warnings []string
	fake := &fakeLogClient{
		logFn: func(_ context.Context, record observe.LogRecord) error {
			if strings.TrimSpace(record.Body) == "" {
				return fmt.Errorf("%w: empty body", observe.ErrInvalidTelemetry)
			}
			return nil
		},
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:    fake,
		Store:     store,
		BatchSize: 2,
		WarnFunc:  func(msg string) { warnings = append(warnings, msg) },
	})
	require.NoError(t, err)

	id := testIdentity(300)
	ctx := context.Background()
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "good-1", "info", id, 100)))
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "   ", "info", id, 200)))
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "good-2", "info", id, 300)))

	stats := pub.Stats()
	assert.Equal(t, int64(1), stats.LinesDropped)
	assert.Equal(t, int64(2), stats.LogsShipped)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "dropped invalid log record")

	delivered := fake.deliveredSnapshot()
	require.Len(t, delivered, 2)
	assert.Equal(t, "good-1", delivered[0].Body)
	assert.Equal(t, "good-2", delivered[1].Body)

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(300), offset)
}

func TestLogPublisherCheckpointSaveFailureCountsWarnsAndContinues(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	fileStore, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	store := &failingSaveStore{inner: fileStore, failSaves: 1}

	var warnings []string
	fake := &fakeLogClient{}
	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:    fake,
		Store:     store,
		BatchSize: 1,
		WarnFunc:  func(msg string) { warnings = append(warnings, msg) },
	})
	require.NoError(t, err)

	id := testIdentity(200)
	ctx := context.Background()

	// Batch 1: Flush succeeds, Save fails -> counted, warned, delivery continues.
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "line-1", "info", id, 100)))
	assert.Equal(t, int64(1), pub.Stats().LogsShipped)
	assert.Equal(t, int64(1), pub.Stats().CheckpointSaveErrors)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "checkpoint save failed")

	// Checkpoint file on disk still does not exist after failed save.
	_, statErr := os.Stat(cpPath)
	assert.ErrorIs(t, statErr, os.ErrNotExist)

	// Batch 2: Flush succeeds, Save succeeds -> offset 200 persisted on disk.
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "line-2", "info", id, 200)))
	assert.Equal(t, int64(2), pub.Stats().LogsShipped)
	assert.Equal(t, int64(1), pub.Stats().CheckpointSaveErrors)

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(200), offset)
}

// TestRegressionIssue32_CrashBetweenFlushAndSaveReplaysWithZeroLoss verifies
// that a crash occurring after sdk.Flush succeeds but before checkpoint.Save
// completes re-delivers that batch on restart with duplicates and zero loss.
func TestRegressionIssue32_CrashBetweenFlushAndSaveReplaysWithZeroLoss(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	cpPath := filepath.Join(dir, "offsets.json")

	// Write 4 lines (size > fingerprint_bytes=32).
	content := strings.Join([]string{
		"line-1-padding-for-fingerprint-length",
		"line-2-padding-for-fingerprint-length",
		"line-3-padding-for-fingerprint-length",
		"line-4-padding-for-fingerprint-length",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(content), 0o600))

	// Run 1: batch 1 (lines 1-2) flushes and saves cleanly; batch 2 (lines 3-4)
	// flushes, then crashes BEFORE checkpoint.Save completes.
	fileStore1, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	ctx1, cancel1 := context.WithCancel(context.Background())
	var saveCount atomic.Int32
	crashStore := &failingSaveStore{
		inner: fileStore1,
		onSave: func() error {
			n := saveCount.Add(1)
			if n == 1 {
				return fileStore1.Save()
			}
			// Simulate process crash between Flush and Save on batch 2.
			cancel1()
			return errors.New("simulated process kill before save")
		},
	}

	fake := &fakeLogClient{}
	pub1, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		Store:            crashStore,
		BatchSize:        2,
		FlushInterval:    time.Hour,
		FingerprintBytes: 32,
		WarnFunc:         func(string) {},
	})
	require.NoError(t, err)

	watcher1, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:            crashStore,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, pub1.Handle)
	require.NoError(t, err)

	require.NoError(t, watcher1.Run(ctx1))
	require.Len(t, fake.deliveredSnapshot(), 4, "both batches flushed before crash")

	// Run 2 (restart): reopen checkpoint store from disk; batch 2 must replay
	// (duplicates for lines 3-4, zero loss, no duplicates for lines 1-2).
	fileStore2, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	ctx2, cancel2 := context.WithCancel(context.Background())
	pub2, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		Store:            fileStore2,
		BatchSize:        2,
		FlushInterval:    time.Hour,
		FingerprintBytes: 32,
		WarnFunc:         func(string) {},
	})
	require.NoError(t, err)

	watcher2, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:            fileStore2,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, pub2.Handle)
	require.NoError(t, err)

	run2Done := make(chan error, 1)
	go func() { run2Done <- watcher2.Run(ctx2) }()

	require.Eventually(t, func() bool {
		return pub2.Stats().LogsShipped == 2
	}, 2*time.Second, 10*time.Millisecond)
	cancel2()
	require.NoError(t, <-run2Done)

	delivered := fake.deliveredSnapshot()
	bodies := make([]string, len(delivered))
	for i, rec := range delivered {
		bodies[i] = rec.Body
	}
	assert.Equal(t, []string{
		"line-1-padding-for-fingerprint-length",
		"line-2-padding-for-fingerprint-length",
		"line-3-padding-for-fingerprint-length",
		"line-4-padding-for-fingerprint-length",
		"line-3-padding-for-fingerprint-length",
		"line-4-padding-for-fingerprint-length",
	}, bodies)
}

// TestRegressionIssue32_CrashBeforeFlushReplaysWithZeroLoss verifies that a
// crash occurring after enqueue but before sdk.Flush re-delivers from the last
// checkpoint with zero loss and no duplicates.
func TestRegressionIssue32_CrashBeforeFlushReplaysWithZeroLoss(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	cpPath := filepath.Join(dir, "offsets.json")

	content := strings.Join([]string{
		"line-1-padding-for-fingerprint-length",
		"line-2-padding-for-fingerprint-length",
		"line-3-padding-for-fingerprint-length",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(content), 0o600))

	fileStore1, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	ctx1, cancel1 := context.WithCancel(context.Background())
	fake := &fakeLogClient{}
	fake.logFn = func(_ context.Context, record observe.LogRecord) error {
		if record.Body == "line-3-padding-for-fingerprint-length" {
			// Simulate process kill after line 3 is enqueued, before Flush runs.
			cancel1()
		}
		return nil
	}

	pub1, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		Store:            fileStore1,
		BatchSize:        2,
		FlushInterval:    time.Hour,
		FingerprintBytes: 32,
		WarnFunc:         func(string) {},
	})
	require.NoError(t, err)

	watcher1, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:            fileStore1,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, pub1.Handle)
	require.NoError(t, err)

	require.NoError(t, watcher1.Run(ctx1))
	// Only lines 1-2 flushed; line 3 was enqueued but never flushed.
	require.Len(t, fake.deliveredSnapshot(), 2)

	// Clear fake's in-memory queue to simulate process death and restart.
	fake.mu.Lock()
	fake.enqueued = nil
	fake.logFn = nil
	fake.mu.Unlock()

	fileStore2, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	ctx2, cancel2 := context.WithCancel(context.Background())
	pub2, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		Store:            fileStore2,
		BatchSize:        1,
		FlushInterval:    time.Hour,
		FingerprintBytes: 32,
		WarnFunc:         func(string) {},
	})
	require.NoError(t, err)

	watcher2, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:  "app",
			Paths: []string{logPath},
		}},
		Store:            fileStore2,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, pub2.Handle)
	require.NoError(t, err)

	run2Done := make(chan error, 1)
	go func() { run2Done <- watcher2.Run(ctx2) }()

	require.Eventually(t, func() bool {
		return pub2.Stats().LogsShipped == 1
	}, 2*time.Second, 10*time.Millisecond)
	cancel2()
	require.NoError(t, <-run2Done)

	delivered := fake.deliveredSnapshot()
	bodies := make([]string, len(delivered))
	for i, rec := range delivered {
		bodies[i] = rec.Body
	}
	assert.Equal(t, []string{
		"line-1-padding-for-fingerprint-length",
		"line-2-padding-for-fingerprint-length",
		"line-3-padding-for-fingerprint-length",
	}, bodies)
}

func TestLogPublisherShutdownHealthyAndUnreachable(t *testing.T) {
	t.Run("healthy server flushes, checkpoints, and is idempotent", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		fake := &fakeLogClient{}
		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:    fake,
			Store:     store,
			BatchSize: 10,
		})
		require.NoError(t, err)

		id := testIdentity(200)
		require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "mid-batch-1", "info", id, 100)))
		require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "mid-batch-2", "info", id, 200)))

		require.NoError(t, pub.Shutdown(context.Background()))
		// Second Shutdown must be idempotent and not double-flush.
		require.NoError(t, pub.Shutdown(context.Background()))

		_, flushes := fake.counts()
		assert.Equal(t, 1, flushes)
		assert.Equal(t, int64(2), pub.Stats().LogsShipped)
		assert.Zero(t, pub.Stats().UnflushedOnShutdown)

		reopened, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)
		offset, found := reopened.Offset(id)
		require.True(t, found)
		assert.Equal(t, int64(200), offset)
	})

	t.Run("unreachable server exits within budget without checkpointing", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		var warnings []string
		fake := &fakeLogClient{
			flushFn: func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}
		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:    fake,
			Store:     store,
			BatchSize: 10,
			WarnFunc:  func(msg string) { warnings = append(warnings, msg) },
		})
		require.NoError(t, err)

		id := testIdentity(200)
		require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "unflushed-1", "info", id, 100)))
		require.NoError(t, pub.Handle(context.Background(), makeRecord("app", "api", "unflushed-2", "info", id, 200)))

		start := time.Now()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		err = pub.Shutdown(shutdownCtx)
		elapsed := time.Since(start)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, elapsed, 500*time.Millisecond)
		assert.Equal(t, int64(2), pub.Stats().UnflushedOnShutdown)
		assert.Zero(t, pub.Stats().LogsShipped)
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], "2 log record(s) left unflushed")

		// Checkpoint file must NOT have been written.
		_, statErr := os.Stat(cpPath)
		assert.ErrorIs(t, statErr, os.ErrNotExist)
	})
}

func TestLogPublisherRotationWhilePausedCountsAndWarns(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	initialContent := strings.Repeat("A", 40) + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initialContent), 0o600))

	id, ok, err := checkpoint.Identify(logPath, 32)
	require.NoError(t, err)
	require.True(t, ok)

	var (
		mu       sync.Mutex
		warnings []string
		paused   = make(chan struct{}, 1)
		resume   = make(chan struct{})
		attempts int
	)

	fake := &fakeLogClient{
		logFn: func(_ context.Context, _ observe.LogRecord) error {
			mu.Lock()
			attempts++
			attempt := attempts
			mu.Unlock()
			if attempt == 1 {
				return observe.ErrQueueFull
			}
			return nil
		},
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		BatchSize:        1,
		FingerprintBytes: 32,
		WarnFunc: func(msg string) {
			mu.Lock()
			warnings = append(warnings, msg)
			mu.Unlock()
		},
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case paused <- struct{}{}:
			default:
			}
			select {
			case <-resume:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	require.NoError(t, err)

	rec := tail.Record{
		Source:   "app",
		Service:  "api",
		Path:     logPath,
		Identity: id,
		Offset:   int64(len(initialContent)),
		Body:     strings.Repeat("A", 40),
		Severity: "info",
	}

	done := make(chan error, 1)
	go func() {
		done <- pub.Handle(context.Background(), rec)
	}()

	<-paused

	// Rotate the file away while the publisher is paused.
	require.NoError(t, os.Remove(logPath))
	require.NoError(t, os.WriteFile(logPath, []byte(strings.Repeat("B", 40)+"\n"), 0o600))
	close(resume)

	require.NoError(t, <-done)

	stats := pub.Stats()
	assert.Equal(t, int64(1), stats.PauseEvents)
	assert.Equal(t, int64(1), stats.RotatedWhilePaused)
	assert.Equal(t, int64(1), stats.LogsShipped)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "rotated or truncated while delivery was paused")
}

func TestLogPublisherRotationWhilePausedTracksAllFilesInBatch(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.log")
	pathB := filepath.Join(dir, "b.log")
	contentA := strings.Repeat("A", 40) + "\n"
	contentB := strings.Repeat("B", 40) + "\n"
	require.NoError(t, os.WriteFile(pathA, []byte(contentA), 0o600))
	require.NoError(t, os.WriteFile(pathB, []byte(contentB), 0o600))

	idA, ok, err := checkpoint.Identify(pathA, 32)
	require.NoError(t, err)
	require.True(t, ok)
	idB, ok, err := checkpoint.Identify(pathB, 32)
	require.NoError(t, err)
	require.True(t, ok)

	var (
		mu       sync.Mutex
		warnings []string
		paused   = make(chan struct{}, 1)
		resume   = make(chan struct{})
		flushes  int
	)

	fake := &fakeLogClient{
		flushFn: func(_ context.Context) error {
			mu.Lock()
			flushes++
			attempt := flushes
			mu.Unlock()
			if attempt == 1 {
				return errors.New("temporary outage")
			}
			return nil
		},
	}

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           fake,
		BatchSize:        2,
		FingerprintBytes: 32,
		WarnFunc: func(msg string) {
			mu.Lock()
			warnings = append(warnings, msg)
			mu.Unlock()
		},
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case paused <- struct{}{}:
			default:
			}
			select {
			case <-resume:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	require.NoError(t, err)

	recA := tail.Record{
		Source:   "src-a",
		Service:  "shared",
		Path:     pathA,
		Identity: idA,
		Offset:   int64(len(contentA)),
		Body:     strings.Repeat("A", 40),
		Severity: "info",
	}
	recB := tail.Record{
		Source:   "src-b",
		Service:  "shared",
		Path:     pathB,
		Identity: idB,
		Offset:   int64(len(contentB)),
		Body:     strings.Repeat("B", 40),
		Severity: "info",
	}

	// File A is first in batch; file B triggers the failing flush.
	require.NoError(t, pub.Handle(context.Background(), recA))

	done := make(chan error, 1)
	go func() {
		done <- pub.Handle(context.Background(), recB)
	}()

	<-paused

	// Copy-truncate file A while file B stays untouched.
	require.NoError(t, os.WriteFile(pathA, []byte("short\n"), 0o600))
	close(resume)

	require.NoError(t, <-done)

	stats := pub.Stats()
	assert.Equal(t, int64(1), stats.FlushFailures)
	assert.Equal(t, int64(1), stats.RotatedWhilePaused)
	assert.Equal(t, int64(2), stats.LogsShipped)

	mu.Lock()
	joinedWarnings := strings.Join(warnings, "\n")
	mu.Unlock()
	assert.Contains(t, joinedWarnings, pathA)
	assert.Contains(t, joinedWarnings, "rotated or truncated while delivery was paused")
}

func TestLogPublisherSimulatedOutageRecoveryWithRealSDKAndWatcher(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "service.log")
	cpPath := filepath.Join(dir, "offsets.json")

	var (
		mu         sync.Mutex
		serverDown atomic.Bool
		envelopes  [][]byte
	)
	serverDown.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serverDown.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer func() { _ = gz.Close() }()
			reader = gz
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		envelopes = append(envelopes, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	newSDKClient := func() (*observe.Client, error) {
		return observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      4,
			FlushInterval:  20 * time.Millisecond,
			RequestTimeout: 500 * time.Millisecond,
			MaxAttempts:    1,
		})
	}

	var clientMu sync.Mutex
	activeClient, err := newSDKClient()
	require.NoError(t, err)
	t.Cleanup(func() {
		clientMu.Lock()
		c := activeClient
		clientMu.Unlock()
		if c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.Shutdown(ctx)
		}
	})

	store, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           activeClient,
		Store:            store,
		BatchSize:        2,
		FlushInterval:    30 * time.Millisecond,
		BackoffInitial:   20 * time.Millisecond,
		BackoffMax:       50 * time.Millisecond,
		FingerprintBytes: 32,
		WarnFunc:         func(string) {},
		ResetClient: func(ctx context.Context) (publish.LogClient, error) {
			next, err := newSDKClient()
			if err != nil {
				return nil, err
			}
			clientMu.Lock()
			prev := activeClient
			activeClient = next
			clientMu.Unlock()
			if prev != nil {
				shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
				_ = prev.Shutdown(shutdownCtx)
				cancel()
			}
			return next, nil
		},
	})
	require.NoError(t, err)

	// Write 6 lines before starting while server is returning 500.
	var expectedBodies []string
	var buf strings.Builder
	for i := 1; i <= 6; i++ {
		line := fmt.Sprintf("outage-log-line-%02d-with-padding-to-exceed-32-bytes", i)
		expectedBodies = append(expectedBodies, line)
		buf.WriteString(line + "\n")
	}
	require.NoError(t, os.WriteFile(logPath, []byte(buf.String()), 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { pub.Run(ctx) })

	watcher, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:    "service",
			Service: "api",
			Paths:   []string{logPath},
		}},
		Store:            store,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, pub.Handle)
	require.NoError(t, err)
	wg.Go(func() { _ = watcher.Run(ctx) })

	// Wait for multiple flush failures while server is down.
	require.Eventually(t, func() bool {
		return pub.Stats().FlushFailures >= 3
	}, 3*time.Second, 10*time.Millisecond)

	// Checkpoint file must NOT exist during outage.
	_, statErr := os.Stat(cpPath)
	assert.ErrorIs(t, statErr, os.ErrNotExist)

	// Recover the server; all 6 lines must now be delivered and checkpointed.
	serverDown.Store(false)

	require.Eventually(t, func() bool {
		return pub.Stats().LogsShipped >= 6
	}, 5*time.Second, 20*time.Millisecond)

	cancel()
	wg.Wait()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	require.NoError(t, pub.Shutdown(shutdownCtx))

	mu.Lock()
	rawEnvelopes := append([][]byte(nil), envelopes...)
	mu.Unlock()

	logItems := parseLogsFromEnvelopes(t, rawEnvelopes)
	seen := make(map[string]bool, len(expectedBodies))
	for _, item := range logItems {
		if body, ok := item["body"].(string); ok {
			seen[body] = true
		}
	}
	for _, want := range expectedBodies {
		assert.True(t, seen[want], "missing delivered log line %q after outage recovery", want)
	}

	id, ok, err := checkpoint.Identify(logPath, 32)
	require.NoError(t, err)
	require.True(t, ok)
	reopened, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(buf.Len()), offset)
}

func TestMixedMetricAndLogLoadQueueFullAsymmetry(t *testing.T) {
	release := make(chan struct{})
	var (
		mu        sync.Mutex
		envelopes [][]byte
		blocked   atomic.Bool
	)
	blocked.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blocked.Load() {
			<-release
		}
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer func() { _ = gz.Close() }()
			reader = gz
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		envelopes = append(envelopes, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// Tiny QueueSize=2 shared between metrics Adapter and LogPublisher.
	client, err := observe.New(observe.Config{
		Endpoint:      server.URL,
		ProjectID:     "2",
		ProjectKey:    "test-key-123",
		Service:       "host",
		QueueSize:     2,
		BatchSize:     1,
		FlushInterval: 20 * time.Millisecond,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})

	metricAdapter, err := publish.NewAdapter(client)
	require.NoError(t, err)

	logPub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         client,
		BatchSize:      5,
		FlushInterval:  time.Hour,
		BackoffInitial: 5 * time.Millisecond,
		BackoffMax:     20 * time.Millisecond,
		WarnFunc:       func(string) {},
	})
	require.NoError(t, err)

	// Saturate the shared queue with metrics first while the HTTP handler is blocked.
	for i := range 20 {
		metricAdapter.Gauge("host.cpu.utilization", float64(i), publish.UnitPercent, nil)
	}
	require.Positive(t, metricAdapter.QueueFullDrops(), "metrics must drop on ErrQueueFull")

	// Start delivering 5 log records concurrently; they must pause without dropping.
	id := testIdentity(500)
	logDone := make(chan error, 1)
	go func() {
		for i := 1; i <= 5; i++ {
			rec := makeRecord("syslog", "host", fmt.Sprintf("mixed-log-%d", i), "info", id, int64(i*100))
			if handleErr := logPub.Handle(context.Background(), rec); handleErr != nil {
				logDone <- handleErr
				return
			}
		}
		logDone <- nil
	}()

	// Wait until log delivery has observed at least one queue-full pause.
	require.Eventually(t, func() bool {
		return logPub.Stats().PauseEvents > 0
	}, 2*time.Second, 5*time.Millisecond)

	// Unblock the server and verify every log record arrives with zero log drops.
	blocked.Store(false)
	close(release)

	require.NoError(t, <-logDone)
	require.NoError(t, logPub.Shutdown(context.Background()))

	assert.Positive(t, metricAdapter.QueueFullDrops(), "metrics should have dropped under saturation")
	assert.Positive(t, logPub.Stats().PauseEvents, "logs should have paused under saturation")
	assert.Zero(t, logPub.Stats().LinesDropped, "logs must not drop on ErrQueueFull")
	assert.Equal(t, int64(5), logPub.Stats().LogsShipped)

	mu.Lock()
	rawEnvelopes := append([][]byte(nil), envelopes...)
	mu.Unlock()
	logItems := parseLogsFromEnvelopes(t, rawEnvelopes)
	require.Len(t, logItems, 5)
}

func TestLogPublisherNoGoroutineLeaksAfterShutdown(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "leak.log")
	cpPath := filepath.Join(dir, "offsets.json")
	require.NoError(t, os.WriteFile(logPath, []byte(strings.Repeat("x", 40)+"\n"), 0o600))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// Allow any background runtime goroutines to settle before taking baseline.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	client, err := observe.New(observe.Config{
		Endpoint:      server.URL,
		ProjectID:     "2",
		ProjectKey:    "test-key-123",
		FlushInterval: 20 * time.Millisecond,
	})
	require.NoError(t, err)

	store, err := checkpoint.Open(cpPath, 32)
	require.NoError(t, err)

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           client,
		Store:            store,
		BatchSize:        1,
		FlushInterval:    20 * time.Millisecond,
		FingerprintBytes: 32,
	})
	require.NoError(t, err)

	watcher, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{{
			Name:  "leak",
			Paths: []string{logPath},
		}},
		Store:            store,
		FingerprintBytes: 32,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     10 * time.Millisecond,
	}, pub.Handle)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { pub.Run(ctx) })
	wg.Go(func() { _ = watcher.Run(ctx) })

	require.Eventually(t, func() bool {
		return pub.Stats().LogsShipped == 1
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	wg.Wait()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	require.NoError(t, pub.Shutdown(shutdownCtx))
	require.NoError(t, client.Shutdown(shutdownCtx))
	server.Close()

	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseline+2
	}, 2*time.Second, 20*time.Millisecond, "goroutine count did not return near baseline (%d)", baseline)
}

func readEnvelopeRequestBody(r *http.Request) ([]byte, error) {
	var reader io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}
	return io.ReadAll(reader)
}

func TestLogPublisherHTTPTimeoutRecoversWithRealSDK(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	serverDone := make(chan struct{})
	var (
		mu           sync.Mutex
		requestCount int
		envelopes    [][]byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := readEnvelopeRequestBody(r)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requestCount++
		attempt := requestCount
		envelopes = append(envelopes, body)
		mu.Unlock()

		if attempt == 1 {
			// Hold the first response until the SDK attempt times out so the
			// server has received the batch while the SDK retains a failure
			// wrapping context.DeadlineExceeded.
			select {
			case <-r.Context().Done():
			case <-serverDone:
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		close(serverDone)
		server.Close()
	})

	newSDKClient := func() (*observe.Client, error) {
		return observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      1,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 25 * time.Millisecond,
			MaxAttempts:    1,
		})
	}

	var (
		clientMu       sync.Mutex
		activeClient   *observe.Client
		resetCalls     int
		sleepDurations []time.Duration
	)
	activeClient, err = newSDKClient()
	require.NoError(t, err)
	t.Cleanup(func() {
		clientMu.Lock()
		c := activeClient
		clientMu.Unlock()
		if c != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.Shutdown(shutdownCtx)
		}
	})

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         activeClient,
		Store:          store,
		BatchSize:      1,
		FlushTimeout:   5 * time.Second,
		BackoffInitial: 10 * time.Millisecond,
		BackoffMax:     40 * time.Millisecond,
		WarnFunc:       func(string) {},
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			sleepDurations = append(sleepDurations, d)
			mu.Unlock()
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		ResetClient: func(ctx context.Context) (publish.LogClient, error) {
			next, createErr := newSDKClient()
			if createErr != nil {
				return nil, createErr
			}
			clientMu.Lock()
			resetCalls++
			prev := activeClient
			activeClient = next
			clientMu.Unlock()
			if prev != nil {
				shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
				_ = prev.Shutdown(shutdownCtx)
				cancel()
			}
			return next, nil
		},
	})
	require.NoError(t, err)

	id := testIdentity(200)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Batch 1 hits the SDK HTTP timeout on attempt 1, resets the client once,
	// backs off, replays on the replacement client, and checkpoints offset 100.
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "first-batch-line", "info", id, 100)))

	clientMu.Lock()
	resetsAfterFirst := resetCalls
	clientMu.Unlock()
	mu.Lock()
	reqsAfterFirst := requestCount
	sleepsAfterFirst := append([]time.Duration(nil), sleepDurations...)
	mu.Unlock()

	assert.Equal(t, 1, resetsAfterFirst, "client should be reset once after retained SDK timeout")
	assert.Equal(t, 2, reqsAfterFirst, "batch 1 should recover in two HTTP requests")
	assert.Equal(t, []time.Duration{10 * time.Millisecond}, sleepsAfterFirst)
	assert.Equal(t, int64(1), pub.Stats().FlushFailures)
	assert.Equal(t, int64(1), pub.Stats().LogsShipped)

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(100), offset)

	// Batch 2 delivers cleanly on the recovered client without another reset.
	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "second-batch-line", "info", id, 200)))

	clientMu.Lock()
	resetsAfterSecond := resetCalls
	clientMu.Unlock()
	mu.Lock()
	reqsAfterSecond := requestCount
	rawEnvelopes := append([][]byte(nil), envelopes...)
	mu.Unlock()

	assert.Equal(t, 1, resetsAfterSecond)
	assert.Equal(t, 3, reqsAfterSecond)
	assert.Equal(t, int64(1), pub.Stats().FlushFailures)
	assert.Equal(t, int64(2), pub.Stats().LogsShipped)

	reopened, err = checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found = reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(200), offset)

	logItems := parseLogsFromEnvelopes(t, rawEnvelopes)
	bodies := make([]string, 0, len(logItems))
	for _, item := range logItems {
		if body, ok := item["body"].(string); ok {
			bodies = append(bodies, body)
		}
	}
	assert.Contains(t, bodies, "first-batch-line")
	assert.Contains(t, bodies, "second-batch-line")

	require.NoError(t, pub.Shutdown(ctx))
}

func TestLogPublisherAmbiguousFlushTimeoutNoResetLoopOrPrematureCheckpoint(t *testing.T) {
	t.Run("slow response succeeds after expired flush waits without reset loop", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		releaseFirst := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }

		var (
			mu             sync.Mutex
			requestCount   int
			resetCalls     int
			sleepDurations []time.Duration
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr := readEnvelopeRequestBody(r)
			if readErr != nil {
				http.Error(w, readErr.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requestCount++
			attempt := requestCount
			mu.Unlock()
			if attempt == 1 {
				<-releaseFirst
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(func() {
			release()
			server.Close()
		})

		sdkClient, err := observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      1,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			release()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = sdkClient.Shutdown(shutdownCtx)
		})

		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:         sdkClient,
			Store:          store,
			BatchSize:      1,
			FlushTimeout:   20 * time.Millisecond,
			BackoffInitial: 10 * time.Millisecond,
			BackoffMax:     30 * time.Millisecond,
			WarnFunc:       func(string) {},
			Sleep: func(ctx context.Context, d time.Duration) error {
				mu.Lock()
				sleepDurations = append(sleepDurations, d)
				mu.Unlock()
				select {
				case <-time.After(d):
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			ResetClient: func(context.Context) (publish.LogClient, error) {
				mu.Lock()
				resetCalls++
				mu.Unlock()
				return sdkClient, nil
			},
		})
		require.NoError(t, err)

		id := testIdentity(200)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		done := make(chan error, 1)
		go func() {
			done <- pub.Handle(ctx, makeRecord("app", "api", "slow-first-line", "info", id, 100))
		}()

		require.Eventually(t, func() bool {
			return pub.Stats().FlushFailures >= 2
		}, 2*time.Second, 5*time.Millisecond)

		// While flush waits are timing out, no reset loop, no duplicate requests,
		// and no premature checkpoint advancement may occur.
		mu.Lock()
		assert.Zero(t, resetCalls)
		assert.Equal(t, 1, requestCount)
		mu.Unlock()
		assert.Zero(t, pub.Stats().LogsShipped)
		_, statErr := os.Stat(cpPath)
		assert.ErrorIs(t, statErr, os.ErrNotExist)

		release()
		require.NoError(t, <-done)

		mu.Lock()
		assert.Zero(t, resetCalls)
		assert.Equal(t, 1, requestCount)
		require.GreaterOrEqual(t, len(sleepDurations), 2)
		assert.Equal(t, 10*time.Millisecond, sleepDurations[0])
		assert.Equal(t, 20*time.Millisecond, sleepDurations[1])
		for _, d := range sleepDurations {
			assert.LessOrEqual(t, d, 30*time.Millisecond)
		}
		mu.Unlock()
		assert.Equal(t, int64(1), pub.Stats().LogsShipped)

		reopened, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)
		offset, found := reopened.Offset(id)
		require.True(t, found)
		assert.Equal(t, int64(100), offset)

		require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "second-line", "info", id, 200)))
		reopened, err = checkpoint.Open(cpPath, 64)
		require.NoError(t, err)
		offset, found = reopened.Offset(id)
		require.True(t, found)
		assert.Equal(t, int64(200), offset)
		require.NoError(t, pub.Shutdown(ctx))
	})

	t.Run("ambiguous flush waits followed by SDK timeout recover once", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		serverDone := make(chan struct{})
		var (
			mu           sync.Mutex
			requestCount int
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr := readEnvelopeRequestBody(r)
			if readErr != nil {
				http.Error(w, readErr.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requestCount++
			attempt := requestCount
			mu.Unlock()
			if attempt == 1 {
				select {
				case <-r.Context().Done():
				case <-serverDone:
				}
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(func() {
			close(serverDone)
			server.Close()
		})

		newSDKClient := func() (*observe.Client, error) {
			return observe.New(observe.Config{
				Endpoint:       server.URL,
				ProjectID:      "2",
				ProjectKey:     "test-key-123",
				Service:        "api",
				BatchSize:      1,
				FlushInterval:  10 * time.Millisecond,
				RequestTimeout: 120 * time.Millisecond,
				MaxAttempts:    1,
			})
		}

		var (
			clientMu     sync.Mutex
			activeClient *observe.Client
			resetCalls   int
		)
		activeClient, err = newSDKClient()
		require.NoError(t, err)
		t.Cleanup(func() {
			clientMu.Lock()
			c := activeClient
			clientMu.Unlock()
			if c != nil {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = c.Shutdown(shutdownCtx)
			}
		})

		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:         activeClient,
			Store:          store,
			BatchSize:      1,
			FlushTimeout:   20 * time.Millisecond,
			BackoffInitial: 10 * time.Millisecond,
			BackoffMax:     20 * time.Millisecond,
			WarnFunc:       func(string) {},
			ResetClient: func(ctx context.Context) (publish.LogClient, error) {
				next, createErr := newSDKClient()
				if createErr != nil {
					return nil, createErr
				}
				clientMu.Lock()
				resetCalls++
				prev := activeClient
				activeClient = next
				clientMu.Unlock()
				if prev != nil {
					shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
					_ = prev.Shutdown(shutdownCtx)
					cancel()
				}
				return next, nil
			},
		})
		require.NoError(t, err)

		id := testIdentity(200)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "eventually-timed-out", "info", id, 100)))

		clientMu.Lock()
		assert.Equal(t, 1, resetCalls, "should reset exactly once after SDK marks the timed-out attempt terminal")
		clientMu.Unlock()
		mu.Lock()
		assert.Equal(t, 2, requestCount)
		mu.Unlock()
		assert.GreaterOrEqual(t, pub.Stats().FlushFailures, int64(2))
		assert.Equal(t, int64(1), pub.Stats().LogsShipped)

		require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "next-batch", "info", id, 200)))
		reopened, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)
		offset, found := reopened.Offset(id)
		require.True(t, found)
		assert.Equal(t, int64(200), offset)
		require.NoError(t, pub.Shutdown(ctx))
	})
}

func TestLogPublisherCancellationDuringFlushNoCheckpointOrReset(t *testing.T) {
	t.Run("caller cancellation exits without checkpoint or reset and shutdown completes in-flight batch", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		requestStarted := make(chan struct{})
		releaseServer := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseServer) }) }

		var (
			mu           sync.Mutex
			requestCount int
			resetCalls   int
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr := readEnvelopeRequestBody(r)
			if readErr != nil {
				http.Error(w, readErr.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requestCount++
			attempt := requestCount
			mu.Unlock()
			if attempt == 1 {
				close(requestStarted)
				<-releaseServer
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(func() {
			release()
			server.Close()
		})

		sdkClient, err := observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      1,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			release()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = sdkClient.Shutdown(shutdownCtx)
		})

		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:       sdkClient,
			Store:        store,
			BatchSize:    1,
			FlushTimeout: 5 * time.Second,
			WarnFunc:     func(string) {},
			ResetClient: func(context.Context) (publish.LogClient, error) {
				mu.Lock()
				resetCalls++
				mu.Unlock()
				return sdkClient, nil
			},
		})
		require.NoError(t, err)

		id := testIdentity(100)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- pub.Handle(ctx, makeRecord("app", "api", "canceled-inflight", "info", id, 100))
		}()

		<-requestStarted
		cancel()

		err = <-done
		require.ErrorIs(t, err, context.Canceled)

		mu.Lock()
		assert.Zero(t, resetCalls)
		assert.Equal(t, 1, requestCount)
		mu.Unlock()
		assert.Zero(t, pub.Stats().FlushFailures)
		assert.Zero(t, pub.Stats().LogsShipped)
		_, statErr := os.Stat(cpPath)
		assert.ErrorIs(t, statErr, os.ErrNotExist)

		// Unblock the in-flight request; Shutdown should finish waiting for it
		// without duplicating the record or resetting the client.
		release()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutdownCancel()
		require.NoError(t, pub.Shutdown(shutdownCtx))

		mu.Lock()
		assert.Zero(t, resetCalls)
		assert.Equal(t, 1, requestCount)
		mu.Unlock()
		assert.Equal(t, int64(1), pub.Stats().LogsShipped)

		reopened, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)
		offset, found := reopened.Offset(id)
		require.True(t, found)
		assert.Equal(t, int64(100), offset)
	})

	t.Run("caller deadline after ambiguous flush waits exits without checkpoint or reset loop", func(t *testing.T) {
		cpPath := filepath.Join(t.TempDir(), "offsets.json")
		store, err := checkpoint.Open(cpPath, 64)
		require.NoError(t, err)

		releaseServer := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseServer) }) }

		var (
			mu           sync.Mutex
			requestCount int
			resetCalls   int
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr := readEnvelopeRequestBody(r)
			if readErr != nil {
				http.Error(w, readErr.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requestCount++
			mu.Unlock()
			select {
			case <-releaseServer:
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(func() {
			release()
			server.Close()
		})

		sdkClient, err := observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      1,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			release()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = sdkClient.Shutdown(shutdownCtx)
		})

		pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
			Client:         sdkClient,
			Store:          store,
			BatchSize:      1,
			FlushTimeout:   15 * time.Millisecond,
			BackoffInitial: 5 * time.Millisecond,
			BackoffMax:     15 * time.Millisecond,
			WarnFunc:       func(string) {},
			ResetClient: func(context.Context) (publish.LogClient, error) {
				mu.Lock()
				resetCalls++
				mu.Unlock()
				return sdkClient, nil
			},
		})
		require.NoError(t, err)

		id := testIdentity(100)
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()

		err = pub.Handle(ctx, makeRecord("app", "api", "deadline-during-ambiguous-wait", "info", id, 100))
		require.ErrorIs(t, err, context.DeadlineExceeded)

		mu.Lock()
		assert.Zero(t, resetCalls)
		assert.Equal(t, 1, requestCount)
		mu.Unlock()
		assert.GreaterOrEqual(t, pub.Stats().FlushFailures, int64(2))
		assert.Zero(t, pub.Stats().LogsShipped)
		_, statErr := os.Stat(cpPath)
		assert.ErrorIs(t, statErr, os.ErrNotExist)
	})
}

func TestLogPublisherResetFailureRetriesWithBoundedBackoff(t *testing.T) {
	cpPath := filepath.Join(t.TempDir(), "offsets.json")
	store, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)

	serverDone := make(chan struct{})
	var (
		mu             sync.Mutex
		requestCount   int
		sleepDurations []time.Duration
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, readErr := readEnvelopeRequestBody(r)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requestCount++
		attempt := requestCount
		mu.Unlock()
		if attempt == 1 {
			select {
			case <-r.Context().Done():
			case <-serverDone:
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		close(serverDone)
		server.Close()
	})

	newSDKClient := func() (*observe.Client, error) {
		return observe.New(observe.Config{
			Endpoint:       server.URL,
			ProjectID:      "2",
			ProjectKey:     "test-key-123",
			Service:        "api",
			BatchSize:      1,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 25 * time.Millisecond,
			MaxAttempts:    1,
		})
	}

	var (
		clientMu     sync.Mutex
		activeClient *observe.Client
		resetCalls   int
	)
	activeClient, err = newSDKClient()
	require.NoError(t, err)
	t.Cleanup(func() {
		clientMu.Lock()
		c := activeClient
		clientMu.Unlock()
		if c != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.Shutdown(shutdownCtx)
		}
	})

	pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         activeClient,
		Store:          store,
		BatchSize:      1,
		FlushTimeout:   5 * time.Second,
		BackoffInitial: 10 * time.Millisecond,
		BackoffMax:     30 * time.Millisecond,
		WarnFunc:       func(string) {},
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			sleepDurations = append(sleepDurations, d)
			mu.Unlock()
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		ResetClient: func(ctx context.Context) (publish.LogClient, error) {
			clientMu.Lock()
			resetCalls++
			call := resetCalls
			clientMu.Unlock()
			if call <= 3 {
				_, statErr := os.Stat(cpPath)
				assert.ErrorIs(t, statErr, os.ErrNotExist)
				return nil, errors.New("temporary reset failure")
			}
			next, createErr := newSDKClient()
			if createErr != nil {
				return nil, createErr
			}
			clientMu.Lock()
			prev := activeClient
			activeClient = next
			clientMu.Unlock()
			if prev != nil {
				shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
				_ = prev.Shutdown(shutdownCtx)
				cancel()
			}
			return next, nil
		},
	})
	require.NoError(t, err)

	id := testIdentity(200)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "recover-after-reset-error", "info", id, 100)))

	clientMu.Lock()
	assert.Equal(t, 4, resetCalls)
	clientMu.Unlock()
	mu.Lock()
	assert.Equal(t, 2, requestCount, "should not re-enqueue onto tainted client while reset fails")
	assert.Equal(t, []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 30 * time.Millisecond}, sleepDurations)
	mu.Unlock()

	reopened, err := checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found := reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(100), offset)

	require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "next-after-reset-error", "info", id, 200)))
	reopened, err = checkpoint.Open(cpPath, 64)
	require.NoError(t, err)
	offset, found = reopened.Offset(id)
	require.True(t, found)
	assert.Equal(t, int64(200), offset)
	require.NoError(t, pub.Shutdown(ctx))
}
