// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package publish_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

func assertNoDiskCheckpoint(t *testing.T, cpPath string) {
	t.Helper()
	_, err := os.Stat(cpPath)
	assert.ErrorIs(t, err, os.ErrNotExist, "checkpoint file must not exist before durable flush")
}

func assertDiskCheckpointOffset(t *testing.T, cpPath string, fingerprintBytes int, id checkpoint.Identity, want int64) {
	t.Helper()
	reopened, err := checkpoint.Open(cpPath, fingerprintBytes)
	require.NoError(t, err)
	got, found := reopened.Offset(id)
	require.True(t, found, "expected persisted checkpoint for file identity")
	assert.Equal(t, want, got)
}

func TestLogPublisherTransitions_QueueSaturation(t *testing.T) {
	tests := []struct {
		name               string
		initialSaveFailure bool
		enqueueErrors      []error
		cancelOnSleep      int
		wantHandleErr      error
		wantStateDuring    publish.LogPublisherState
		wantStateAfter     publish.LogPublisherState
		wantSleeps         []time.Duration
		wantPauseEvents    int64
		wantLinesDropped   int64
		wantLogsShipped    int64
		wantDiskOffset     int64 // 0 means checkpoint file must not exist
	}{
		{
			name:            "bounded backoff recovers and flushes batch",
			enqueueErrors:   []error{observe.ErrQueueFull, observe.ErrQueueFull, observe.ErrQueueFull, observe.ErrQueueFull},
			wantStateDuring: publish.LogPublisherStateRetrying,
			wantStateAfter:  publish.LogPublisherStateQueued,
			wantSleeps: []time.Duration{
				10 * time.Millisecond,
				20 * time.Millisecond,
				30 * time.Millisecond,
				30 * time.Millisecond,
			},
			wantPauseEvents: 4,
			wantLogsShipped: 1,
			wantDiskOffset:  100,
		},
		{
			name:            "caller cancel during saturation preserves clean queued state without advancing offset",
			enqueueErrors:   []error{observe.ErrQueueFull, observe.ErrQueueFull},
			cancelOnSleep:   2,
			wantHandleErr:   context.Canceled,
			wantStateDuring: publish.LogPublisherStateRetrying,
			wantStateAfter:  publish.LogPublisherStateQueued,
			wantSleeps: []time.Duration{
				10 * time.Millisecond,
				20 * time.Millisecond,
			},
			wantPauseEvents: 2,
			wantLogsShipped: 0,
			wantDiskOffset:  0,
		},
		{
			name:               "invalid record after saturation returns to delivered_save_pending when save is dirty",
			initialSaveFailure: true,
			enqueueErrors:      []error{observe.ErrQueueFull, observe.ErrInvalidTelemetry},
			wantStateDuring:    publish.LogPublisherStateRetrying,
			wantStateAfter:     publish.LogPublisherStateDeliveredSavePending,
			wantSleeps:         []time.Duration{10 * time.Millisecond},
			wantPauseEvents:    1,
			wantLinesDropped:   1,
			wantLogsShipped:    1,
			wantDiskOffset:     0,
		},
		{
			name:             "closed client during enqueue exits immediately without sleep or offset advance",
			enqueueErrors:    []error{observe.ErrClosed},
			wantHandleErr:    observe.ErrClosed,
			wantStateAfter:   publish.LogPublisherStateQueued,
			wantPauseEvents:  0,
			wantLinesDropped: 0,
			wantLogsShipped:  0,
			wantDiskOffset:   0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			fileStore, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)
			store := &failingSaveStore{inner: fileStore}
			if tc.initialSaveFailure {
				store.failSaves = 1
			}

			var (
				mu             sync.Mutex
				attempt        int
				sleepDurations []time.Duration
				statesInSleep  []publish.LogPublisherState
				pub            *publish.LogPublisher
			)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var injectErrors atomic.Bool
			if !tc.initialSaveFailure {
				injectErrors.Store(true)
			}

			fake := &fakeLogClient{
				logFn: func(_ context.Context, _ observe.LogRecord) error {
					if !injectErrors.Load() {
						return nil
					}
					mu.Lock()
					idx := attempt
					attempt++
					mu.Unlock()
					if idx < len(tc.enqueueErrors) {
						return tc.enqueueErrors[idx]
					}
					return nil
				},
			}

			pub, err = publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:         fake,
				Store:          store,
				BatchSize:      1,
				BackoffInitial: 10 * time.Millisecond,
				BackoffMax:     30 * time.Millisecond,
				WarnFunc:       func(string) {},
				Sleep: func(sleepCtx context.Context, d time.Duration) error {
					mu.Lock()
					sleepDurations = append(sleepDurations, d)
					statesInSleep = append(statesInSleep, pub.State())
					count := len(sleepDurations)
					mu.Unlock()
					if tc.cancelOnSleep > 0 && count == tc.cancelOnSleep {
						cancel()
						return sleepCtx.Err()
					}
					return nil
				},
			})
			require.NoError(t, err)
			assert.Equal(t, publish.LogPublisherStateQueued, pub.State())

			id := testIdentity(400)
			if tc.initialSaveFailure {
				require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "prior-delivered", "info", id, 50)))
				require.Equal(t, publish.LogPublisherStateDeliveredSavePending, pub.State())
				injectErrors.Store(true)
			}

			handleErr := pub.Handle(ctx, makeRecord("app", "api", "target-line", "info", id, 100))
			if tc.wantHandleErr != nil {
				require.ErrorIs(t, handleErr, tc.wantHandleErr)
			} else {
				require.NoError(t, handleErr)
			}

			assert.Equal(t, tc.wantStateAfter, pub.State())
			mu.Lock()
			assert.Equal(t, tc.wantSleeps, sleepDurations)
			if tc.wantStateDuring != 0 || len(tc.wantSleeps) > 0 {
				for _, observed := range statesInSleep {
					assert.Equal(t, tc.wantStateDuring, observed)
				}
			}
			mu.Unlock()

			stats := pub.Stats()
			assert.Equal(t, tc.wantPauseEvents, stats.PauseEvents)
			assert.Equal(t, tc.wantLinesDropped, stats.LinesDropped)
			assert.Equal(t, tc.wantLogsShipped, stats.LogsShipped)

			if tc.wantDiskOffset == 0 {
				assertNoDiskCheckpoint(t, cpPath)
			} else {
				assertDiskCheckpointOffset(t, cpPath, 64, id, tc.wantDiskOffset)
			}
		})
	}
}

func TestLogPublisherTransitions_PartialReenqueue(t *testing.T) {
	tests := []struct {
		name               string
		priorDirtySave     bool
		batchBodies        []string
		batchOffsets       []int64
		firstRetryErrors   map[string]error
		cancelOnBody       string
		secondFlushFails   bool
		wantReenqueueCalls []string // exact Log() bodies recorded across all retries
		wantDelivered      []string
		wantLinesDropped   int64
		wantFinalState     publish.LogPublisherState
		wantDiskOffset     int64
	}{
		{
			name:             "resumes at first unenqueued record without duplicating accepted prefix",
			batchBodies:      []string{"rec-a", "rec-b", "rec-c"},
			batchOffsets:     []int64{100, 200, 300},
			firstRetryErrors: map[string]error{"rec-b": observe.ErrQueueFull},
			cancelOnBody:     "rec-b",
			wantReenqueueCalls: []string{
				"rec-a", "rec-b", // first retry: A succeeds, B blocks and cancels
				"rec-b", "rec-c", // second retry: resumes at B, does not re-enqueue A
			},
			wantDelivered:  []string{"rec-a", "rec-b", "rec-c"},
			wantFinalState: publish.LogPublisherStateQueued,
			wantDiskOffset: 300,
		},
		{
			name:         "drops invalid record once and resumes remaining records",
			batchBodies:  []string{"rec-a", "rec-invalid", "rec-c"},
			batchOffsets: []int64{100, 200, 300},
			firstRetryErrors: map[string]error{
				"rec-invalid": observe.ErrInvalidTelemetry,
				"rec-c":       observe.ErrQueueFull,
			},
			cancelOnBody: "rec-c",
			wantReenqueueCalls: []string{
				"rec-a", "rec-invalid", "rec-c", // A accepted, invalid dropped, C cancels
				"rec-c", // second retry: only C re-enqueued
			},
			wantDelivered:    []string{"rec-a", "rec-c"},
			wantLinesDropped: 1,
			wantFinalState:   publish.LogPublisherStateQueued,
			wantDiskOffset:   300,
		},
		{
			name:           "all invalid records during reenqueue clears batch and saves dirty checkpoint without flush",
			priorDirtySave: true,
			batchBodies:    []string{"bad-1", "bad-2"},
			batchOffsets:   []int64{200, 300},
			firstRetryErrors: map[string]error{
				"bad-1": observe.ErrInvalidTelemetry,
				"bad-2": observe.ErrInvalidTelemetry,
			},
			wantReenqueueCalls: []string{"bad-1", "bad-2"},
			wantDelivered:      []string{"prior-ok"},
			wantLinesDropped:   2,
			wantFinalState:     publish.LogPublisherStateQueued,
			wantDiskOffset:     50, // prior delivered offset only, never 200 or 300
		},
		{
			name:             "terminal failure after partial reenqueue rewinds cursor to zero",
			batchBodies:      []string{"rec-a", "rec-b"},
			batchOffsets:     []int64{100, 200},
			firstRetryErrors: map[string]error{"rec-b": observe.ErrQueueFull},
			cancelOnBody:     "rec-b",
			secondFlushFails: true,
			wantReenqueueCalls: []string{
				"rec-a", "rec-b", // first retry: A accepted, B cancels
				"rec-b",          // second retry: resumes at B, then Flush fails terminally
				"rec-a", "rec-b", // third retry: cursor rewound to 0, full batch re-enqueued
			},
			wantDelivered:  []string{"rec-a", "rec-b"},
			wantFinalState: publish.LogPublisherStateQueued,
			wantDiskOffset: 200,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			fileStore, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)
			store := &failingSaveStore{inner: fileStore}

			var (
				mu             sync.Mutex
				phase          = "initial"
				reenqueueCalls []string
				failFlushOnce  = true
				failSecond     = tc.secondFlushFails
				retryCancel    context.CancelFunc
			)

			fake := &fakeLogClient{
				logFn: func(_ context.Context, record observe.LogRecord) error {
					mu.Lock()
					currentPhase := phase
					cancelFn := retryCancel
					mu.Unlock()

					if currentPhase == "initial" || currentPhase == "prior" {
						return nil
					}
					mu.Lock()
					reenqueueCalls = append(reenqueueCalls, record.Body)
					mu.Unlock()

					if currentPhase == "retry1" {
						if err := tc.firstRetryErrors[record.Body]; err != nil {
							if record.Body == tc.cancelOnBody && cancelFn != nil {
								cancelFn()
							}
							return err
						}
					}
					return nil
				},
				flushFn: func(_ context.Context) error {
					mu.Lock()
					defer mu.Unlock()
					if phase == "prior" {
						return nil
					}
					if failFlushOnce {
						failFlushOnce = false
						return errors.New("http 503 terminal failure")
					}
					if failSecond && phase == "retry2" {
						failSecond = false
						return errors.New("http 502 second terminal failure")
					}
					return nil
				},
			}

			pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:         fake,
				Store:          store,
				BatchSize:      10,
				BackoffInitial: 5 * time.Millisecond,
				BackoffMax:     20 * time.Millisecond,
				WarnFunc:       func(string) {},
				Sleep: func(ctx context.Context, _ time.Duration) error {
					return ctx.Err()
				},
			})
			require.NoError(t, err)

			id := testIdentity(500)
			bg := context.Background()

			if tc.priorDirtySave {
				store.failSaves = 1
				mu.Lock()
				phase = "prior"
				mu.Unlock()
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "prior-ok", "info", id, 50)))
				require.NoError(t, pub.Flush(bg))
				require.Equal(t, publish.LogPublisherStateDeliveredSavePending, pub.State())
				assertNoDiskCheckpoint(t, cpPath)
				mu.Lock()
				phase = "initial"
				mu.Unlock()
			}

			for i, body := range tc.batchBodies {
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", body, "info", id, tc.batchOffsets[i])))
			}

			// Trigger initial terminal failure so the batch enters Retrying with reenqueueFrom == 0.
			require.Error(t, pub.Flush(bg))
			require.Equal(t, publish.LogPublisherStateRetrying, pub.State())
			assertNoDiskCheckpoint(t, cpPath)

			// First retry pass (may partially re-enqueue and cancel, or drop all invalid records).
			retry1Ctx, cancel1 := context.WithCancel(bg)
			mu.Lock()
			phase = "retry1"
			retryCancel = cancel1
			mu.Unlock()

			err = pub.Flush(retry1Ctx)
			cancel1()
			if tc.cancelOnBody != "" {
				require.ErrorIs(t, err, context.Canceled)
				assert.Equal(t, publish.LogPublisherStateRetrying, pub.State())
				assertNoDiskCheckpoint(t, cpPath)

				// Second retry pass resumes from the first unenqueued record.
				mu.Lock()
				phase = "retry2"
				retryCancel = nil
				mu.Unlock()

				err = pub.Flush(bg)
				if tc.secondFlushFails {
					require.Error(t, err)
					assert.Equal(t, publish.LogPublisherStateRetrying, pub.State())
					assertNoDiskCheckpoint(t, cpPath)

					mu.Lock()
					phase = "retry3"
					mu.Unlock()
					require.NoError(t, pub.Flush(bg))
				} else {
					require.NoError(t, err)
				}
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tc.wantFinalState, pub.State())
			assert.Equal(t, tc.wantLinesDropped, pub.Stats().LinesDropped)

			mu.Lock()
			assert.Equal(t, tc.wantReenqueueCalls, reenqueueCalls)
			mu.Unlock()

			delivered := fake.deliveredSnapshot()
			gotBodies := make([]string, len(delivered))
			for i, rec := range delivered {
				gotBodies[i] = rec.Body
			}
			assert.Equal(t, tc.wantDelivered, gotBodies)
			assertDiskCheckpointOffset(t, cpPath, 64, id, tc.wantDiskOffset)
		})
	}
}

func TestLogPublisherTransitions_TerminalDeliveryFailure(t *testing.T) {
	tests := []struct {
		name               string
		flushErr           error
		withResetClient    bool
		resetFailCount     int
		cancelDuringFlush  bool
		wantResetCalls     int
		wantRecoveredFlush bool
		wantSleeps         []time.Duration
		wantDiskOffset     int64
	}{
		{
			name:               "http 503 with reset replaces client and replays batch",
			flushErr:           errors.New("http 503 service unavailable"),
			withResetClient:    true,
			wantResetCalls:     1,
			wantRecoveredFlush: true,
			wantSleeps:         []time.Duration{10 * time.Millisecond},
			wantDiskOffset:     100,
		},
		{
			name:               "sdk internal deadline exceeded while wait ctx healthy is terminal",
			flushErr:           fmt.Errorf("sdk http timeout: %w", context.DeadlineExceeded),
			withResetClient:    true,
			wantResetCalls:     1,
			wantRecoveredFlush: true,
			wantSleeps:         []time.Duration{10 * time.Millisecond},
			wantDiskOffset:     100,
		},
		{
			name:               "reset failures retry with bounded backoff without touching tainted client",
			flushErr:           errors.New("http 500 internal error"),
			withResetClient:    true,
			resetFailCount:     4,
			wantResetCalls:     5,
			wantRecoveredFlush: true,
			wantSleeps: []time.Duration{
				10 * time.Millisecond,
				20 * time.Millisecond,
				30 * time.Millisecond,
				30 * time.Millisecond,
			},
			wantDiskOffset: 100,
		},
		{
			name:               "terminal failure without reset hook reenqueues on same client",
			flushErr:           errors.New("connection refused"),
			withResetClient:    false,
			wantResetCalls:     0,
			wantRecoveredFlush: true,
			wantSleeps:         []time.Duration{10 * time.Millisecond},
			wantDiskOffset:     100,
		},
		{
			name:               "terminal failure racing with caller cancel marks retry and defers reset to shutdown",
			flushErr:           errors.New("http 502 bad gateway"),
			withResetClient:    true,
			cancelDuringFlush:  true,
			wantResetCalls:     1, // deferred until Shutdown recovers
			wantRecoveredFlush: false,
			wantDiskOffset:     100, // persisted once Shutdown recovers
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			store, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)

			var (
				mu                sync.Mutex
				firstFlushFailed  bool
				resetCalls        int
				sleepDurations    []time.Duration
				stateInFlush      []publish.LogPublisherState
				stateInReset      []publish.LogPublisherState
				replacementClient *fakeLogClient
				pub               *publish.LogPublisher
			)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			initialClient := &fakeLogClient{
				flushFn: func(_ context.Context) error {
					mu.Lock()
					stateInFlush = append(stateInFlush, pub.State())
					alreadyFailed := firstFlushFailed
					firstFlushFailed = true
					mu.Unlock()
					if !alreadyFailed {
						if tc.cancelDuringFlush {
							cancel()
						}
						return tc.flushErr
					}
					return nil
				},
			}

			var resetFn func(context.Context) (publish.LogClient, error)
			if tc.withResetClient {
				resetFn = func(_ context.Context) (publish.LogClient, error) {
					mu.Lock()
					resetCalls++
					call := resetCalls
					stateInReset = append(stateInReset, pub.State())
					mu.Unlock()
					if call <= tc.resetFailCount {
						assertNoDiskCheckpoint(t, cpPath)
						return nil, errors.New("temporary reset error")
					}
					next := &fakeLogClient{
						flushFn: func(_ context.Context) error {
							mu.Lock()
							stateInFlush = append(stateInFlush, pub.State())
							mu.Unlock()
							return nil
						},
					}
					mu.Lock()
					replacementClient = next
					mu.Unlock()
					return next, nil
				}
			}

			pub, err = publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:         initialClient,
				Store:          store,
				BatchSize:      1,
				FlushTimeout:   5 * time.Second,
				BackoffInitial: 10 * time.Millisecond,
				BackoffMax:     30 * time.Millisecond,
				WarnFunc:       func(string) {},
				ResetClient:    resetFn,
				Sleep: func(_ context.Context, d time.Duration) error {
					assert.Equal(t, publish.LogPublisherStateRetrying, pub.State())
					assertNoDiskCheckpoint(t, cpPath)
					mu.Lock()
					sleepDurations = append(sleepDurations, d)
					mu.Unlock()
					return nil
				},
			})
			require.NoError(t, err)

			id := testIdentity(200)
			handleErr := pub.Handle(ctx, makeRecord("app", "api", "terminal-line", "error", id, 100))

			if tc.cancelDuringFlush {
				require.ErrorIs(t, handleErr, context.Canceled)
				assert.Equal(t, publish.LogPublisherStateRetrying, pub.State())
				assertNoDiskCheckpoint(t, cpPath)
				// Shutdown recovers via deferred reset + re-enqueue + flush.
				require.NoError(t, pub.Shutdown(context.Background()))
				assert.Equal(t, publish.LogPublisherStateClosed, pub.State())
			} else {
				require.NoError(t, handleErr)
				assert.Equal(t, publish.LogPublisherStateQueued, pub.State())
			}

			mu.Lock()
			assert.Equal(t, tc.wantResetCalls, resetCalls)
			assert.Equal(t, tc.wantSleeps, sleepDurations)
			for _, st := range stateInFlush {
				assert.Equal(t, publish.LogPublisherStateFlushing, st)
			}
			for _, st := range stateInReset {
				assert.Equal(t, publish.LogPublisherStateRetrying, st)
			}
			repl := replacementClient
			mu.Unlock()

			if tc.withResetClient {
				require.NotNil(t, repl)
				assert.Len(t, repl.deliveredSnapshot(), 1)
				initialLogs, _ := initialClient.counts()
				assert.Equal(t, 1, initialLogs, "tainted client must not receive re-enqueued records after reset failures")
			} else {
				assert.Len(t, initialClient.deliveredSnapshot(), 1)
				initialLogs, _ := initialClient.counts()
				assert.Equal(t, 2, initialLogs, "same client should receive initial enqueue plus replay")
			}

			assert.Equal(t, int64(1), pub.Stats().LogsShipped)
			assertDiskCheckpointOffset(t, cpPath, 64, id, tc.wantDiskOffset)
		})
	}
}

func TestLogPublisherTransitions_Timeout(t *testing.T) {
	tests := []struct {
		name              string
		mode              string // "handle_flush_timeout", "direct_flush_deadline", "handle_caller_cancel"
		wantFlushFailures int64
		wantStateAfter    publish.LogPublisherState
		wantFinalState    publish.LogPublisherState
	}{
		{
			name:              "per-attempt flush timeout retries without reset or duplicate reenqueue",
			mode:              "handle_flush_timeout",
			wantFlushFailures: 2,
			wantStateAfter:    publish.LogPublisherStateQueued,
			wantFinalState:    publish.LogPublisherStateClosed,
		},
		{
			name:              "direct Flush caller deadline leaves retrying state without reset or reenqueue",
			mode:              "direct_flush_deadline",
			wantFlushFailures: 1,
			wantStateAfter:    publish.LogPublisherStateRetrying,
			wantFinalState:    publish.LogPublisherStateClosed,
		},
		{
			name:              "caller cancel during Handle flush preserves inflight batch for Shutdown",
			mode:              "handle_caller_cancel",
			wantFlushFailures: 0,
			wantStateAfter:    publish.LogPublisherStateRetrying,
			wantFinalState:    publish.LogPublisherStateClosed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			store, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)

			var (
				mu             sync.Mutex
				flushAttempt   int
				resetCalls     int
				sleepDurations []time.Duration
				pub            *publish.LogPublisher
			)

			handleCtx, cancelHandle := context.WithCancel(context.Background())
			defer cancelHandle()

			// Custom wait-error client that preserves its enqueued records when the
			// caller/flush wait context expires (mirroring sdk/go in-flight wait).
			waitClient := &waitPreservingLogClient{
				onFlush: func(flushCtx context.Context, attempt int) error {
					assert.Equal(t, publish.LogPublisherStateFlushing, pub.State())
					mu.Lock()
					flushAttempt = attempt
					mu.Unlock()
					switch tc.mode {
					case "handle_flush_timeout":
						if attempt <= 2 {
							<-flushCtx.Done()
							return flushCtx.Err()
						}
						return nil
					case "direct_flush_deadline":
						if attempt == 1 {
							<-flushCtx.Done()
							return flushCtx.Err()
						}
						return nil
					case "handle_caller_cancel":
						if attempt == 1 {
							cancelHandle()
							<-flushCtx.Done()
							return flushCtx.Err()
						}
						return nil
					default:
						return nil
					}
				},
			}

			batchSize := 1
			if tc.mode == "direct_flush_deadline" {
				batchSize = 5
			}

			pub, err = publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:         waitClient,
				Store:          store,
				BatchSize:      batchSize,
				FlushTimeout:   15 * time.Millisecond,
				BackoffInitial: 5 * time.Millisecond,
				BackoffMax:     10 * time.Millisecond,
				WarnFunc:       func(string) {},
				ResetClient: func(context.Context) (publish.LogClient, error) {
					mu.Lock()
					resetCalls++
					mu.Unlock()
					return waitClient, nil
				},
				Sleep: func(_ context.Context, d time.Duration) error {
					assert.Equal(t, publish.LogPublisherStateRetrying, pub.State())
					assertNoDiskCheckpoint(t, cpPath)
					mu.Lock()
					sleepDurations = append(sleepDurations, d)
					mu.Unlock()
					return nil
				},
			})
			require.NoError(t, err)

			id := testIdentity(200)
			rec := makeRecord("app", "api", "slow-record", "info", id, 100)

			switch tc.mode {
			case "handle_flush_timeout":
				require.NoError(t, pub.Handle(handleCtx, rec))
				assert.Equal(t, tc.wantStateAfter, pub.State())
				assertDiskCheckpointOffset(t, cpPath, 64, id, 100)
				mu.Lock()
				assert.Equal(t, []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}, sleepDurations)
				assert.Equal(t, 3, flushAttempt)
				mu.Unlock()
				require.NoError(t, pub.Shutdown(context.Background()))

			case "direct_flush_deadline":
				require.NoError(t, pub.Handle(context.Background(), rec))
				timedCtx, cancelTimed := context.WithTimeout(context.Background(), 15*time.Millisecond)
				defer cancelTimed()
				require.ErrorIs(t, pub.Flush(timedCtx), context.DeadlineExceeded)
				assert.Equal(t, tc.wantStateAfter, pub.State())
				assertNoDiskCheckpoint(t, cpPath)
				assert.Zero(t, pub.Stats().LogsShipped)

				// Subsequent Flush succeeds without re-enqueuing or resetting client.
				require.NoError(t, pub.Flush(context.Background()))
				assert.Equal(t, publish.LogPublisherStateQueued, pub.State())
				assertDiskCheckpointOffset(t, cpPath, 64, id, 100)
				require.NoError(t, pub.Shutdown(context.Background()))

			case "handle_caller_cancel":
				require.ErrorIs(t, pub.Handle(handleCtx, rec), context.Canceled)
				assert.Equal(t, tc.wantStateAfter, pub.State())
				assertNoDiskCheckpoint(t, cpPath)
				assert.Zero(t, pub.Stats().LogsShipped)

				// Shutdown completes the in-flight batch without reset or re-enqueue.
				require.NoError(t, pub.Shutdown(context.Background()))
				assertDiskCheckpointOffset(t, cpPath, 64, id, 100)
			}

			assert.Equal(t, tc.wantFinalState, pub.State())
			assert.Equal(t, tc.wantFlushFailures, pub.Stats().FlushFailures)
			assert.Equal(t, int64(1), pub.Stats().LogsShipped)
			assert.Equal(t, 1, waitClient.logCallCount(), "ambiguous timeout must never re-enqueue records")
			assert.Len(t, waitClient.deliveredSnapshot(), 1)
			mu.Lock()
			assert.Zero(t, resetCalls, "ambiguous wait error must never trigger client reset")
			mu.Unlock()
		})
	}
}

func TestLogPublisherTransitions_CheckpointSaveFailure(t *testing.T) {
	tests := []struct {
		name               string
		retryVia           string // "flush", "periodic", "shutdown", "new_batch_fails_on_shutdown"
		failSaves          int
		wantSaveErrors     int64
		wantFinalState     publish.LogPublisherState
		wantDiskOffset     int64
		wantExtraLogCalls  int
		wantExtraFlushes   int
		wantUnflushedCount int64
	}{
		{
			name:              "save-only retry via Flush persists offset without reenqueuing",
			retryVia:          "flush",
			failSaves:         1,
			wantSaveErrors:    1,
			wantFinalState:    publish.LogPublisherStateQueued,
			wantDiskOffset:    100,
			wantExtraLogCalls: 0,
			wantExtraFlushes:  0,
		},
		{
			name:              "save-only retry via periodic Run retries until success without reenqueuing",
			retryVia:          "periodic",
			failSaves:         2,
			wantSaveErrors:    2,
			wantFinalState:    publish.LogPublisherStateQueued,
			wantDiskOffset:    100,
			wantExtraLogCalls: 0,
			wantExtraFlushes:  0,
		},
		{
			name:              "save-only retry via Shutdown persists offset without reenqueuing",
			retryVia:          "shutdown",
			failSaves:         1,
			wantSaveErrors:    1,
			wantFinalState:    publish.LogPublisherStateClosed,
			wantDiskOffset:    100,
			wantExtraLogCalls: 0,
			wantExtraFlushes:  0,
		},
		{
			name:               "subsequent batch failure on Shutdown saves only prior delivered offset",
			retryVia:           "new_batch_fails_on_shutdown",
			failSaves:          1,
			wantSaveErrors:     1,
			wantFinalState:     publish.LogPublisherStateClosed,
			wantDiskOffset:     100, // batch 2 at offset 200 was NOT delivered and must NOT be checkpointed
			wantExtraLogCalls:  1,   // batch 2 record enqueued
			wantExtraFlushes:   1,   // batch 2 shutdown flush attempt
			wantUnflushedCount: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			fileStore, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)
			store := &failingSaveStore{inner: fileStore, failSaves: tc.failSaves}

			var failNextFlush atomic.Bool
			fake := &fakeLogClient{
				flushFn: func(_ context.Context) error {
					if failNextFlush.Load() {
						return errors.New("backend unreachable for batch 2")
					}
					return nil
				},
			}

			batchSize := 1
			if tc.retryVia == "new_batch_fails_on_shutdown" {
				batchSize = 5
			}

			pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:        fake,
				Store:         store,
				BatchSize:     batchSize,
				FlushInterval: 10 * time.Millisecond,
				WarnFunc:      func(string) {},
			})
			require.NoError(t, err)

			id := testIdentity(300)
			ctx := context.Background()

			// Deliver batch 1; Save fails so publisher enters DeliveredSavePending.
			require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "batch-1", "info", id, 100)))
			if batchSize > 1 {
				require.NoError(t, pub.Flush(ctx))
			}

			require.Equal(t, publish.LogPublisherStateDeliveredSavePending, pub.State())
			assert.Equal(t, int64(1), pub.Stats().LogsShipped)
			assert.Equal(t, int64(1), pub.Stats().CheckpointSaveErrors)
			assertNoDiskCheckpoint(t, cpPath)

			logsBeforeRetry, flushesBeforeRetry := fake.counts()

			switch tc.retryVia {
			case "flush":
				require.NoError(t, pub.Flush(ctx))
			case "periodic":
				runCtx, cancelRun := context.WithCancel(ctx)
				runDone := make(chan struct{})
				go func() {
					defer close(runDone)
					pub.Run(runCtx)
				}()
				require.Eventually(t, func() bool {
					return pub.State() == publish.LogPublisherStateQueued
				}, 2*time.Second, 5*time.Millisecond)
				cancelRun()
				<-runDone
			case "shutdown":
				require.NoError(t, pub.Shutdown(ctx))
			case "new_batch_fails_on_shutdown":
				// Queue batch 2 (offset 200) -> state moves to Queued while dirtySave stays true.
				require.NoError(t, pub.Handle(ctx, makeRecord("app", "api", "batch-2-undelivered", "info", id, 200)))
				assert.Equal(t, publish.LogPublisherStateQueued, pub.State())
				failNextFlush.Store(true)
				require.Error(t, pub.Shutdown(ctx))
			}

			logsAfterRetry, flushesAfterRetry := fake.counts()
			assert.Equal(t, tc.wantExtraLogCalls, logsAfterRetry-logsBeforeRetry)
			assert.Equal(t, tc.wantExtraFlushes, flushesAfterRetry-flushesBeforeRetry)
			assert.Equal(t, tc.wantFinalState, pub.State())
			assert.Equal(t, tc.wantSaveErrors, pub.Stats().CheckpointSaveErrors)
			assert.Equal(t, tc.wantUnflushedCount, pub.Stats().UnflushedOnShutdown)
			assertDiskCheckpointOffset(t, cpPath, 64, id, tc.wantDiskOffset)
		})
	}
}

func TestLogPublisherTransitions_RotationWhilePaused(t *testing.T) {
	tests := []struct {
		name     string
		mode     string // "queue_saturation", "flush_timeout", "terminal_failure"
		truncate bool
	}{
		{
			name: "file rotated during queue saturation backoff",
			mode: "queue_saturation",
		},
		{
			name:     "file truncated during flush timeout retry backoff",
			mode:     "flush_timeout",
			truncate: true,
		},
		{
			name: "file rotated during terminal flush failure backoff",
			mode: "terminal_failure",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "service.log")
			cpPath := filepath.Join(dir, "offsets.json")

			initialContent := strings.Repeat("A", 48) + "\n"
			require.NoError(t, os.WriteFile(logPath, []byte(initialContent), 0o600))

			id, ok, err := checkpoint.Identify(logPath, 32)
			require.NoError(t, err)
			require.True(t, ok)

			store, err := checkpoint.Open(cpPath, 32)
			require.NoError(t, err)

			var (
				mu           sync.Mutex
				warnings     []string
				sleepCount   int
				logAttempt   int
				flushAttempt int
			)

			var client publish.LogClient
			switch tc.mode {
			case "queue_saturation":
				client = &fakeLogClient{
					logFn: func(_ context.Context, _ observe.LogRecord) error {
						mu.Lock()
						logAttempt++
						n := logAttempt
						mu.Unlock()
						if n <= 2 {
							return observe.ErrQueueFull
						}
						return nil
					},
				}
			case "flush_timeout":
				client = &waitPreservingLogClient{
					onFlush: func(ctx context.Context, attempt int) error {
						if attempt <= 2 {
							<-ctx.Done()
							return ctx.Err()
						}
						return nil
					},
				}
			case "terminal_failure":
				client = &fakeLogClient{
					flushFn: func(_ context.Context) error {
						mu.Lock()
						flushAttempt++
						n := flushAttempt
						mu.Unlock()
						if n <= 2 {
							return errors.New("http 503 outage")
						}
						return nil
					},
				}
			}

			pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:           client,
				Store:            store,
				BatchSize:        1,
				FlushTimeout:     15 * time.Millisecond,
				BackoffInitial:   5 * time.Millisecond,
				BackoffMax:       10 * time.Millisecond,
				FingerprintBytes: 32,
				WarnFunc: func(msg string) {
					mu.Lock()
					warnings = append(warnings, msg)
					mu.Unlock()
				},
				Sleep: func(_ context.Context, _ time.Duration) error {
					assertNoDiskCheckpoint(t, cpPath)
					mu.Lock()
					sleepCount++
					n := sleepCount
					mu.Unlock()
					if n == 1 {
						if tc.truncate {
							require.NoError(t, os.WriteFile(logPath, []byte(strings.Repeat("A", 36)), 0o600))
						} else {
							require.NoError(t, os.Rename(logPath, logPath+".1"))
							require.NoError(t, os.WriteFile(logPath, []byte(strings.Repeat("B", 48)+"\n"), 0o600))
						}
					}
					return nil
				},
			})
			require.NoError(t, err)

			rec := makeRecord("svc", "api", "paused-record", "info", id, int64(len(initialContent)))
			rec.Path = logPath

			require.NoError(t, pub.Handle(context.Background(), rec))
			assert.Equal(t, publish.LogPublisherStateQueued, pub.State())
			assert.Equal(t, int64(1), pub.Stats().RotatedWhilePaused, "rotation/truncation must be counted once per file")
			assert.Equal(t, int64(1), pub.Stats().LogsShipped)
			assertDiskCheckpointOffset(t, cpPath, 32, id, int64(len(initialContent)))

			mu.Lock()
			var rotationWarnings int
			for _, w := range warnings {
				if strings.Contains(w, "rotated or truncated while delivery was paused") {
					rotationWarnings++
				}
			}
			mu.Unlock()
			assert.Equal(t, 1, rotationWarnings)
		})
	}
}

func TestLogPublisherTransitions_Shutdown(t *testing.T) {
	tests := []struct {
		name            string
		setup           string
		wantShutdownErr bool
		wantLogsShipped int64
		wantUnflushed   int64
		wantResetCalls  int
		wantDiskOffset  int64 // 0 means checkpoint file must not exist
	}{
		{
			name:            "from queued empty transitions cleanly to closed",
			setup:           "queued_empty",
			wantShutdownErr: false,
			wantLogsShipped: 0,
			wantUnflushed:   0,
			wantDiskOffset:  0,
		},
		{
			name:            "from queued buffered flushes and checkpoints once",
			setup:           "queued_buffered_healthy",
			wantShutdownErr: false,
			wantLogsShipped: 2,
			wantUnflushed:   0,
			wantDiskOffset:  200,
		},
		{
			name:            "from queued buffered unreachable counts unflushed without checkpointing",
			setup:           "queued_buffered_unreachable",
			wantShutdownErr: true,
			wantLogsShipped: 0,
			wantUnflushed:   2,
			wantDiskOffset:  0,
		},
		{
			name:            "from retrying after terminal failure resets reenqueues flushes and checkpoints",
			setup:           "retrying_recovers",
			wantShutdownErr: false,
			wantLogsShipped: 2,
			wantUnflushed:   0,
			wantResetCalls:  1,
			wantDiskOffset:  200,
		},
		{
			name:            "from retrying when reset fails counts unflushed without checkpointing",
			setup:           "retrying_reset_fails",
			wantShutdownErr: true,
			wantLogsShipped: 0,
			wantUnflushed:   2,
			wantResetCalls:  1,
			wantDiskOffset:  0,
		},
		{
			name:            "from retrying when partial reenqueue fails counts remaining valid unflushed",
			setup:           "retrying_partial_reenqueue_fails",
			wantShutdownErr: true,
			wantLogsShipped: 0,
			wantUnflushed:   2,
			wantDiskOffset:  0,
		},
		{
			name:            "from delivered_save_pending performs save-only retry and closes",
			setup:           "delivered_save_pending",
			wantShutdownErr: false,
			wantLogsShipped: 1,
			wantUnflushed:   0,
			wantDiskOffset:  100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpPath := filepath.Join(t.TempDir(), "offsets.json")
			fileStore, err := checkpoint.Open(cpPath, 64)
			require.NoError(t, err)
			store := &failingSaveStore{inner: fileStore}

			var (
				mu         sync.Mutex
				resetCalls int
				inShutdown bool
				failFirst  bool
				replClient *fakeLogClient
			)

			client := &fakeLogClient{
				logFn: func(_ context.Context, record observe.LogRecord) error {
					mu.Lock()
					shuttingDown := inShutdown
					mu.Unlock()
					if tc.setup == "retrying_partial_reenqueue_fails" && shuttingDown && record.Body == "rec-2" {
						return observe.ErrClosed
					}
					return nil
				},
				flushFn: func(_ context.Context) error {
					mu.Lock()
					shuttingDown := inShutdown
					first := !failFirst
					failFirst = true
					mu.Unlock()
					switch tc.setup {
					case "queued_buffered_unreachable":
						if shuttingDown {
							return errors.New("backend unreachable")
						}
					case "retrying_recovers", "retrying_reset_fails", "retrying_partial_reenqueue_fails":
						if first {
							return errors.New("terminal flush error before shutdown")
						}
					}
					return nil
				},
			}

			var resetFn func(context.Context) (publish.LogClient, error)
			if tc.setup == "retrying_recovers" || tc.setup == "retrying_reset_fails" {
				resetFn = func(_ context.Context) (publish.LogClient, error) {
					mu.Lock()
					shuttingDown := inShutdown
					if shuttingDown {
						resetCalls++
					}
					mu.Unlock()
					// Fail immediate reset during setup Flush so clientNeedsReset stays true until Shutdown.
					if !shuttingDown || tc.setup == "retrying_reset_fails" {
						return nil, errors.New("reset unavailable")
					}
					next := &fakeLogClient{}
					mu.Lock()
					replClient = next
					mu.Unlock()
					return next, nil
				}
			}

			pub, err := publish.NewLogPublisher(publish.LogPublisherConfig{
				Client:         client,
				Store:          store,
				BatchSize:      10,
				BackoffInitial: 5 * time.Millisecond,
				BackoffMax:     10 * time.Millisecond,
				WarnFunc:       func(string) {},
				ResetClient:    resetFn,
				Sleep:          func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
			})
			require.NoError(t, err)

			id := testIdentity(400)
			bg := context.Background()

			switch tc.setup {
			case "queued_empty":
				require.Equal(t, publish.LogPublisherStateQueued, pub.State())
			case "queued_buffered_healthy", "queued_buffered_unreachable":
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "rec-1", "info", id, 100)))
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "rec-2", "info", id, 200)))
				require.Equal(t, publish.LogPublisherStateQueued, pub.State())
			case "retrying_recovers", "retrying_reset_fails", "retrying_partial_reenqueue_fails":
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "rec-1", "info", id, 100)))
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "rec-2", "info", id, 200)))
				require.Error(t, pub.Flush(bg))
				require.Equal(t, publish.LogPublisherStateRetrying, pub.State())
			case "delivered_save_pending":
				store.failSaves = 1
				require.NoError(t, pub.Handle(bg, makeRecord("app", "api", "rec-1", "info", id, 100)))
				require.NoError(t, pub.Flush(bg))
				require.Equal(t, publish.LogPublisherStateDeliveredSavePending, pub.State())
			}

			logsBefore, flushesBefore := client.counts()
			mu.Lock()
			inShutdown = true
			mu.Unlock()

			shutdownErr := pub.Shutdown(bg)
			if tc.wantShutdownErr {
				require.Error(t, shutdownErr)
			} else {
				require.NoError(t, shutdownErr)
			}

			assert.Equal(t, publish.LogPublisherStateClosed, pub.State())

			// Closed state is terminal: second Shutdown is idempotent, Handle & Flush return ErrClosed.
			require.NoError(t, pub.Shutdown(bg))
			assert.ErrorIs(t, pub.Handle(bg, makeRecord("app", "api", "after-close", "info", id, 300)), observe.ErrClosed)
			assert.ErrorIs(t, pub.Flush(bg), observe.ErrClosed)
			assert.Equal(t, publish.LogPublisherStateClosed, pub.State())

			if tc.setup == "delivered_save_pending" {
				logsAfter, flushesAfter := client.counts()
				assert.Equal(t, logsBefore, logsAfter, "save-only shutdown must not re-enqueue records")
				assert.Equal(t, flushesBefore, flushesAfter, "save-only shutdown must not re-flush records")
			}

			stats := pub.Stats()
			assert.Equal(t, tc.wantLogsShipped, stats.LogsShipped)
			assert.Equal(t, tc.wantUnflushed, stats.UnflushedOnShutdown)

			mu.Lock()
			assert.Equal(t, tc.wantResetCalls, resetCalls)
			repl := replClient
			mu.Unlock()
			if tc.setup == "retrying_recovers" {
				require.NotNil(t, repl)
				assert.Len(t, repl.deliveredSnapshot(), 2)
			}

			if tc.wantDiskOffset == 0 {
				assertNoDiskCheckpoint(t, cpPath)
			} else {
				assertDiskCheckpointOffset(t, cpPath, 64, id, tc.wantDiskOffset)
			}
		})
	}
}

// waitPreservingLogClient models an SDK client whose in-flight queue stays
// intact when a Flush wait context expires (unlike terminal delivery failures
// that drop the batch).
type waitPreservingLogClient struct {
	mu         sync.Mutex
	enqueued   []observe.LogRecord
	delivered  []observe.LogRecord
	logCalls   int
	flushCalls int
	onFlush    func(ctx context.Context, attempt int) error
}

func (c *waitPreservingLogClient) Log(_ context.Context, record observe.LogRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logCalls++
	c.enqueued = append(c.enqueued, record)
	return nil
}

func (c *waitPreservingLogClient) Flush(ctx context.Context) error {
	c.mu.Lock()
	c.flushCalls++
	attempt := c.flushCalls
	fn := c.onFlush
	c.mu.Unlock()

	if fn != nil {
		if err := fn(ctx, attempt); err != nil {
			return err
		}
	}

	c.mu.Lock()
	c.delivered = append(c.delivered, c.enqueued...)
	c.enqueued = nil
	c.mu.Unlock()
	return nil
}

func (c *waitPreservingLogClient) logCallCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.logCalls
}

func (c *waitPreservingLogClient) deliveredSnapshot() []observe.LogRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]observe.LogRecord, len(c.delivered))
	copy(out, c.delivered)
	return out
}
