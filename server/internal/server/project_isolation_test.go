// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func postProjectEnvelope(t *testing.T, handler http.Handler, projectID, publicKey string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/%s/envelope/?sentry_key=%s", projectID, publicKey), bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func buildTimestampedAttachmentEnvelope(eventID string, ts time.Time, attachmentBytes int) []byte {
	var buf bytes.Buffer
	headerJSON, _ := json.Marshal(map[string]any{
		"event_id": eventID,
		"sent_at":  ts.UTC().Format(time.RFC3339),
	})
	buf.Write(headerJSON)
	buf.WriteByte('\n')

	payload := bytes.Repeat([]byte("Q"), attachmentBytes)
	itemHeaderJSON, _ := json.Marshal(map[string]any{
		"type":     "attachment",
		"length":   len(payload),
		"filename": eventID + ".bin",
	})
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payload)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func TestProjectIsolationQueueBudgetBytesIsolatesProjects(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			QueueBudget: config.ProjectQueueBudgetConfig{
				MaxQueuedBytes: 6 << 10, // 6 KiB
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted-api",
			PublicKeys: []string{"key-2"},
		},
	)
	// Long flush interval keeps accepted envelopes buffered in storage's
	// uncommitted writeBatch until Flush() is called.
	cfg.Storage.FlushInterval = 10 * time.Second
	srv, _ := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Project 1 accepts one ~4.5 KiB envelope (within 6 KiB budget).
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope("qbytes-1", 1, 4<<10))
	require.Equal(t, http.StatusOK, rec.Code)

	// Second ~4.5 KiB envelope pushes project 1 over its 6 KiB queue budget and
	// must be shed while the first is still buffered in storage.
	rec = postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope("qbytes-2", 1, 4<<10))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, strconv.Itoa(queueBackpressureRetrySeconds), rec.Header().Get("Retry-After"))
	assert.Equal(t, strconv.Itoa(queueBackpressureRetrySeconds)+"::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Contains(t, rec.Body.String(), "project queue byte budget exhausted")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonProjectQueueBytes])

	// Independent project 2 must continue writing freely.
	rec = postProjectEnvelope(t, handler, "2", "key-2", buildAttachmentEnvelope("qbytes-p2", 1, 16<<10))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Flushing releases project 1's queue reservation so retries succeed.
	require.NoError(t, srv.Flush(context.Background()))
	snap, ok := srv.projectIsolation.snapshot("1")
	require.True(t, ok)
	assert.Zero(t, snap.QueuedBytes)
	assert.Zero(t, snap.OutstandingEnvelopes)

	rec = postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope("qbytes-retry", 1, 4<<10))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(context.Background()))
	snap, _ = srv.projectIsolation.snapshot("1")
	assert.Zero(t, snap.QueuedBytes)
}

func TestProjectIsolationQueueBudgetOutstandingEnvelopesIsolatesProjects(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			QueueBudget: config.ProjectQueueBudgetConfig{
				MaxOutstandingEnvelopes: 2,
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted-api",
			PublicKeys: []string{"key-2"},
		},
	)
	cfg.Storage.FlushInterval = 10 * time.Second
	srv, _ := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	for idx := range 2 {
		rec := postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope(fmt.Sprintf("qenv-%d", idx), "", "ok"))
		require.Equal(t, http.StatusOK, rec.Code)
	}

	// 3rd outstanding envelope for project 1 is shed.
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("qenv-over", "", "over"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, strconv.Itoa(queueBackpressureRetrySeconds), rec.Header().Get("Retry-After"))
	assert.Equal(t, strconv.Itoa(queueBackpressureRetrySeconds)+"::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Contains(t, rec.Body.String(), "project queue envelope budget exhausted")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonProjectQueueEnvelopes])

	// Project 2 writes freely.
	for idx := range 4 {
		rec = postProjectEnvelope(t, handler, "2", "key-2", buildSimpleEventEnvelope(fmt.Sprintf("qenv-p2-%d", idx), "", "ok"))
		assert.Equal(t, http.StatusOK, rec.Code)
	}

	// After flush, project 1 resumes accepting.
	require.NoError(t, srv.Flush(context.Background()))
	snap, ok := srv.projectIsolation.snapshot("1")
	require.True(t, ok)
	assert.Zero(t, snap.OutstandingEnvelopes)

	rec = postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("qenv-after-flush", "", "ok"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestProjectIsolationStorageQuotaShedsOneProjectWhileOtherWritesFreely(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes:    8 << 10, // 8 KiB
				ResumeRetainedBytes: 4 << 10, // 4 KiB
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted-api",
			PublicKeys: []string{"key-2"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes:    64 << 10,
				ResumeRetainedBytes: 32 << 10,
			},
		},
	)
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Fill project 1 to its 8 KiB retained storage quota.
	for idx := range 2 {
		rec := postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope(fmt.Sprintf("sq-p1-%d", idx), 1, 4<<10))
		require.Equal(t, http.StatusOK, rec.Code)
	}
	require.NoError(t, srv.Flush(context.Background()))

	p1Bytes, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.GreaterOrEqual(t, p1Bytes, int64(8<<10))

	// Project 1 is now shed with 429 and retry guidance.
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("sq-p1-shed", "", "should shed"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds), rec.Header().Get("Retry-After"))
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds)+"::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Contains(t, rec.Body.String(), "project storage quota exhausted")
	assert.Zero(t, srv.budget.inflightBytes())

	stats := fetchServerStats(t, srv)
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonProjectStorageQuota])

	// Project 2 is well below its quota and writes freely.
	rec = postProjectEnvelope(t, handler, "2", "key-2", buildAttachmentEnvelope("sq-p2-ok", 1, 16<<10))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(context.Background()))

	p2Bytes, err := store.ProjectRetainedBytes("2")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, p2Bytes, int64(16<<10))
}

func TestProjectIsolationStorageQuotaHysteresisAndRetentionRecovery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes:    10000,
				ResumeRetainedBytes: 5000,
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted-api",
			PublicKeys: []string{"key-2"},
		},
	)
	cfg.Storage.RetentionDays = 5
	today := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
	oldDay := today.AddDate(0, 0, -8) // older than 5-day retention -> pruned by RunMaintenance

	var clockMu sync.Mutex
	clockNow := oldDay
	storeClock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clockNow
	}
	setClock := func(ts time.Time) {
		clockMu.Lock()
		clockNow = ts
		clockMu.Unlock()
	}

	srv, store := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(storeClock)})
	handler := srv.ingestHandler()

	// Seed 6000 bytes on oldDay (while the clock is at oldDay) and 4000 bytes on
	// today (with a deletable log of ~2000 bytes on today so we can test the
	// hysteresis band [5000, 10000)).
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildTimestampedAttachmentEnvelope("old-att", oldDay, 6000))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(ctx))
	setClock(today)

	// Add 2000-byte attachment + ~2200-byte log on today via direct ingest to
	// cross 10000 bytes.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    today,
		Attachments: []model.AttachmentInput{{
			EventID:   "today-att",
			ProjectID: "1",
			Timestamp: today,
			Filename:  "today.bin",
			Data:      bytes.Repeat([]byte("T"), 2000),
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: today,
			Level:     "info",
			Service:   "removable",
			Body:      string(bytes.Repeat([]byte("L"), 2200)),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	totalBefore, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.GreaterOrEqual(t, totalBefore, int64(10000))

	// Over max_retained_bytes -> sheds.
	rec = postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("hyst-shed-1", "", "over max"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Delete the ~2200-byte log -> retained drops to 8000 (inside [5000, 10000)).
	// Hysteresis MUST keep project 1 shedding (no flapping).
	_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "1", Service: "removable"})
	require.NoError(t, err)
	inBand, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Equal(t, int64(8000), inBand)

	rec = postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("hyst-band", "", "inside band"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "must keep shedding while retained bytes remain >= resume_retained_bytes")

	// Run retention maintenance -> oldDay (6000 bytes) is pruned -> retained drops
	// to 2000 (< 5000 resume_retained_bytes) -> project 1 resumes immediately!
	require.NoError(t, store.RunMaintenance(ctx, today, nil))
	afterPrune, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, int64(2000), afterPrune)

	rec = postProjectEnvelope(t, handler, "1", "key-1", buildTimestampedAttachmentEnvelope("recovered", today, 1000))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(ctx))

	// Verify zero counter drift against a fresh reconciliation.
	liveAfter, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledAfter, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, liveAfter, reconciledAfter)
}

func TestProjectIsolationRestartRebuildsQuotaAndRemainsShedding(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	makeCfg := func() *config.Config {
		cfg := newTestConfig(t,
			config.ProjectConfig{
				ID:         "1",
				Slug:       "public-web",
				PublicKeys: []string{"key-1"},
				StorageQuota: config.ProjectStorageQuotaConfig{
					MaxRetainedBytes:    8 << 10,
					ResumeRetainedBytes: 4 << 10,
				},
			},
			config.ProjectConfig{
				ID:         "2",
				Slug:       "trusted-api",
				PublicKeys: []string{"key-2"},
			},
		)
		cfg.Storage.DataDir = dataDir
		return cfg
	}

	// First server instance: fill project 1 past quota, flush, and shut down.
	cfg1 := makeCfg()
	store1, err := storage.Open(cfg1.Storage, cfg1.Projects)
	require.NoError(t, err)
	srv1, err := New(cfg1, store1)
	require.NoError(t, err)
	require.NoError(t, srv1.Start(ctx))

	for idx := range 2 {
		rec := postProjectEnvelope(t, srv1.ingestHandler(), "1", "key-1", buildAttachmentEnvelope(fmt.Sprintf("restart-%d", idx), 1, 4<<10))
		require.Equal(t, http.StatusOK, rec.Code)
	}
	require.NoError(t, srv1.Flush(ctx))
	preRestartBytes, err := store1.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.GreaterOrEqual(t, preRestartBytes, int64(8<<10))

	require.NoError(t, srv1.Shutdown(ctx))
	require.NoError(t, store1.Close())

	// Second server instance after restart: must immediately shed project 1
	// based on rebuilt retained bytes while project 2 writes freely.
	cfg2 := makeCfg()
	store2, err := storage.Open(cfg2.Storage, cfg2.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store2.Close() })
	srv2, err := New(cfg2, store2)
	require.NoError(t, err)
	require.NoError(t, srv2.Start(ctx))
	t.Cleanup(func() { _ = srv2.Shutdown(context.Background()) })

	// Open rebuilds retained byte totals in the background and fails accounting
	// closed until it finishes, so quota enforcement reports exact bytes only
	// once the rebuild has published them.
	require.NoError(t, store2.WaitForProjectUsageWarmup(ctx))

	postRestartBytes, err := store2.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, preRestartBytes, postRestartBytes)

	snap, ok := srv2.projectIsolation.snapshot("1")
	require.True(t, ok)
	assert.True(t, snap.SheddingStorage, "restarted server must immediately mark over-quota project as shedding")

	rec := postProjectEnvelope(t, srv2.ingestHandler(), "1", "key-1", buildSimpleEventEnvelope("after-restart-p1", "", "must shed"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv2.budget.rejectionCounts()[rejectReasonProjectStorageQuota])

	rec = postProjectEnvelope(t, srv2.ingestHandler(), "2", "key-2", buildSimpleEventEnvelope("after-restart-p2", "", "must succeed"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestProjectIsolationConcurrentReservationsNeverExceedCapsAndReleaseCleanly(t *testing.T) {
	t.Parallel()

	t.Run("concurrent queue budget reservations", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t,
			config.ProjectConfig{
				ID:         "1",
				Slug:       "public-web",
				PublicKeys: []string{"key-1"},
				QueueBudget: config.ProjectQueueBudgetConfig{
					MaxQueuedBytes:          32 << 10,
					MaxOutstandingEnvelopes: 4,
				},
			},
			config.ProjectConfig{
				ID:         "2",
				Slug:       "trusted-api",
				PublicKeys: []string{"key-2"},
			},
		)
		cfg.Storage.FlushInterval = 10 * time.Second
		srv, _ := startTestServer(t, cfg)
		handler := srv.ingestHandler()

		var (
			p1Accepted atomic.Int32
			p1Rejected atomic.Int32
			p2Accepted atomic.Int32
			wg         sync.WaitGroup
		)

		for idx := range 24 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				rec := postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope(fmt.Sprintf("conc-q-%d", id), 1, 2<<10))
				switch rec.Code {
				case http.StatusOK:
					p1Accepted.Add(1)
				case http.StatusTooManyRequests:
					p1Rejected.Add(1)
				default:
					t.Errorf("unexpected status for project 1: %d (%s)", rec.Code, rec.Body.String())
				}
			}(idx)
		}
		for idx := range 8 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				rec := postProjectEnvelope(t, handler, "2", "key-2", buildSimpleEventEnvelope(fmt.Sprintf("conc-p2-%d", id), "", "ok"))
				if rec.Code == http.StatusOK {
					p2Accepted.Add(1)
				} else {
					t.Errorf("project 2 should not be affected: %d (%s)", rec.Code, rec.Body.String())
				}
			}(idx)
		}
		wg.Wait()

		assert.Equal(t, int32(4), p1Accepted.Load(), "concurrent admissions must not exceed max_outstanding_envelopes")
		assert.Equal(t, int32(20), p1Rejected.Load())
		assert.Equal(t, int32(8), p2Accepted.Load())

		require.NoError(t, srv.Flush(context.Background()))
		snap, ok := srv.projectIsolation.snapshot("1")
		require.True(t, ok)
		assert.Zero(t, snap.QueuedBytes)
		assert.Zero(t, snap.OutstandingEnvelopes)
		assert.Zero(t, srv.budget.inflightBytes())
	})

	t.Run("concurrent storage quota reservations", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t,
			config.ProjectConfig{
				ID:         "1",
				Slug:       "public-web",
				PublicKeys: []string{"key-1"},
				StorageQuota: config.ProjectStorageQuotaConfig{
					MaxRetainedBytes:    20 << 10, // fits at most 5 x 4 KiB attachments
					ResumeRetainedBytes: 10 << 10,
				},
			},
			config.ProjectConfig{
				ID:         "2",
				Slug:       "trusted-api",
				PublicKeys: []string{"key-2"},
			},
		)
		cfg.Storage.FlushInterval = 10 * time.Second
		srv, store := startTestServer(t, cfg)
		handler := srv.ingestHandler()

		var (
			accepted atomic.Int32
			rejected atomic.Int32
			wg       sync.WaitGroup
		)
		for idx := range 25 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				rec := postProjectEnvelope(t, handler, "1", "key-1", buildAttachmentEnvelope(fmt.Sprintf("conc-sq-%d", id), 1, 4<<10))
				switch rec.Code {
				case http.StatusOK:
					accepted.Add(1)
				case http.StatusTooManyRequests:
					rejected.Add(1)
				default:
					t.Errorf("unexpected status: %d (%s)", rec.Code, rec.Body.String())
				}
			}(idx)
		}
		wg.Wait()

		assert.Equal(t, int32(5), accepted.Load(), "concurrent storage reservations must enforce max_retained_bytes before flush")
		assert.Equal(t, int32(20), rejected.Load())

		require.NoError(t, srv.Flush(context.Background()))
		snap, ok := srv.projectIsolation.snapshot("1")
		require.True(t, ok)
		assert.Zero(t, snap.PendingStorageBytes)
		assert.Zero(t, srv.budget.inflightBytes())

		committed, err := store.ProjectRetainedBytes("1")
		require.NoError(t, err)
		assert.LessOrEqual(t, committed, int64(20<<10))
		require.NoError(t, store.ReconcileProjectUsage(context.Background()))
		reconciled, err := store.ProjectRetainedBytes("1")
		require.NoError(t, err)
		assert.Equal(t, committed, reconciled)
	})
}

func TestProjectIsolationReleasesReservationsOnRefusalAndFailedWrites(t *testing.T) {
	t.Parallel()

	t.Run("global queue full releases isolation reservation", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t, config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			QueueBudget: config.ProjectQueueBudgetConfig{
				MaxQueuedBytes:          64 << 10,
				MaxOutstandingEnvelopes: 1,
			},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: 64 << 10,
			},
		})
		cfg.Server.QueueSize = 1
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		srv.ingestQueue = make(chan queuedEnvelope, 1)
		srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
		srv.pendingIngest = 1

		rec := postProjectEnvelope(t, srv.ingestHandler(), "1", "key-1", buildAttachmentEnvelope("full-q", 1, 2<<10))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonQueueFull])

		snap, ok := srv.projectIsolation.snapshot("1")
		require.True(t, ok)
		assert.Zero(t, snap.QueuedBytes)
		assert.Zero(t, snap.OutstandingEnvelopes)
		assert.Zero(t, snap.PendingStorageBytes)
		assert.Zero(t, srv.budget.inflightBytes())
	})

	t.Run("rate limit rejection releases isolation reservation", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t, config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			RateLimits: config.RateLimitConfig{
				BytesPerSec: 100, // burst = 1000 bytes -> 4 KiB envelope rejected as batch oversize
			},
			QueueBudget: config.ProjectQueueBudgetConfig{
				MaxQueuedBytes:          64 << 10,
				MaxOutstandingEnvelopes: 4,
			},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: 64 << 10,
			},
		})
		srv, _ := startTestServer(t, cfg)

		rec := postProjectEnvelope(t, srv.ingestHandler(), "1", "key-1", buildAttachmentEnvelope("rl-reject", 1, 4<<10))
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

		snap, ok := srv.projectIsolation.snapshot("1")
		require.True(t, ok)
		assert.Zero(t, snap.QueuedBytes)
		assert.Zero(t, snap.OutstandingEnvelopes)
		assert.Zero(t, snap.PendingStorageBytes)
		assert.Zero(t, srv.budget.inflightBytes())
	})

	t.Run("failed storage handoff releases isolation reservation without drift", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t, config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			QueueBudget: config.ProjectQueueBudgetConfig{
				MaxQueuedBytes:          64 << 10,
				MaxOutstandingEnvelopes: 2,
			},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: 64 << 10,
			},
		})
		srv, store := startTestServer(t, cfg)

		// Close storage before ingesting so Store.IngestWithCallback returns ErrReadOnly.
		require.NoError(t, store.Close())

		rec := postProjectEnvelope(t, srv.ingestHandler(), "1", "key-1", buildAttachmentEnvelope("store-closed", 1, 4<<10))
		require.Equal(t, http.StatusOK, rec.Code)
		require.NoError(t, srv.Flush(context.Background()))

		snap, ok := srv.projectIsolation.snapshot("1")
		require.True(t, ok)
		assert.Zero(t, snap.QueuedBytes, "failed storage handoff must release queuedBytes")
		assert.Zero(t, snap.OutstandingEnvelopes, "failed storage handoff must release outstandingEnvelopes")
		assert.Zero(t, snap.PendingStorageBytes, "failed storage handoff must release pendingStorageBytes")
		assert.Zero(t, srv.budget.inflightBytes())

		retained, err := store.ProjectRetainedBytes("1")
		require.NoError(t, err)
		assert.Zero(t, retained, "failed write must not increment retained bytes")
	})
}

func TestProjectIsolationAccountingUnavailableFailsClosedAndRecovers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes:    64 << 10,
				ResumeRetainedBytes: 32 << 10,
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted-api",
			PublicKeys: []string{"key-2"},
		},
	)
	cfg.Storage.DataDir = dataDir

	// Drop a corrupt partition file before opening the store so startup usage
	// rebuild fails and marks accounting unavailable.
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "partitions"), 0o700))
	corruptPath := filepath.Join(dataDir, "partitions", "2026-12-01.db")
	require.NoError(t, os.WriteFile(corruptPath, []byte("corrupt sqlite header"), 0o600))

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.ErrorIs(t, store.WaitForProjectUsageWarmup(ctx), storage.ErrProjectUsageUnavailable)
	require.True(t, store.IsProjectUsageUnavailable())

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	handler := srv.ingestHandler()

	// Quota-enforced project 1 must fail closed with 429 and retry guidance.
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("unavail-p1", "", "must fail closed"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds), rec.Header().Get("Retry-After"))
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds)+"::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Contains(t, rec.Body.String(), "project storage quota accounting unavailable")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonProjectStorageAccountingUnavailable])
	assert.Zero(t, srv.budget.inflightBytes())

	// Unquota'd project 2 must continue writing freely.
	rec = postProjectEnvelope(t, handler, "2", "key-2", buildSimpleEventEnvelope("unavail-p2", "", "unconstrained project succeeds"))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(ctx))

	// Repair the corrupt partition and reconcile -> project 1 recovers.
	require.NoError(t, os.Remove(corruptPath))
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	assert.False(t, store.IsProjectUsageUnavailable())

	rec = postProjectEnvelope(t, handler, "1", "key-1", buildSimpleEventEnvelope("recovered-p1", "", "recovers after reconcile"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestProjectIsolationGlobalDiskBudgetTakesPrecedence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: 100 << 20, // 100 MiB (project is at ~0 bytes)
			},
		},
	)
	cfg.Storage.MaxDiskBytes = 200 << 20
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Set global disk budget below current data_dir size so global guard trips
	// even though project 1 is well below its own quota.
	baseUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)
	cfg.Storage.MaxDiskBytes = baseUsage + (64 << 10)
	cfg.Storage.ResumeDiskBytes = baseUsage + (32 << 10)
	cfg.Projects[0].StorageQuota.MaxRetainedBytes = cfg.Storage.MaxDiskBytes
	cfg.Projects[0].StorageQuota.ResumeRetainedBytes = cfg.Storage.ResumeDiskBytes

	srv, err := New(cfg, store, WithDiskSampleInterval(time.Hour))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	writeFillerAttachment(t, cfg.Storage.DataDir, time.Now().UTC().Format("2006-01-02")+"/global-fill.bin", 128<<10)
	srv.sampleDiskBudget(ctx)
	require.True(t, srv.diskBudgetExceeded())

	rec := postProjectEnvelope(t, srv.ingestHandler(), "1", "key-1", buildSimpleEventEnvelope("global-precedence", "", "global guard wins"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Body.String(), "disk budget exhausted")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonDiskBudget])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectStorageQuota])
}

func TestProjectIsolationRejectsInvalidConfigInServerNew(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		mutate  func(*config.Config)
		wantErr string
	}{
		{
			name: "negative queue bytes",
			mutate: func(cfg *config.Config) {
				cfg.Projects[0].QueueBudget.MaxQueuedBytes = -1
			},
			wantErr: "queue_budget.max_queued_bytes cannot be negative",
		},
		{
			name: "resume exceeds max retained",
			mutate: func(cfg *config.Config) {
				cfg.Projects[0].StorageQuota.MaxRetainedBytes = 1000
				cfg.Projects[0].StorageQuota.ResumeRetainedBytes = 1001
			},
			wantErr: "storage_quota.resume_retained_bytes (1001) cannot exceed storage_quota.max_retained_bytes (1000)",
		},
		{
			name: "project queue bytes exceeds global storage.max_queued_bytes",
			mutate: func(cfg *config.Config) {
				cfg.Storage.MaxQueuedBytes = 1024
				cfg.Projects[0].QueueBudget.MaxQueuedBytes = 2048
			},
			wantErr: "queue_budget.max_queued_bytes (2048) cannot exceed storage.max_queued_bytes (1024)",
		},
		{
			name: "project retained quota exceeds global storage.max_disk_bytes",
			mutate: func(cfg *config.Config) {
				cfg.Storage.MaxDiskBytes = 4096
				cfg.Projects[0].StorageQuota.MaxRetainedBytes = 8192
			},
			wantErr: "storage_quota.max_retained_bytes (8192) cannot exceed storage.max_disk_bytes (4096)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := newTestConfig(t)
			tc.mutate(cfg)
			store, err := storage.Open(cfg.Storage, cfg.Projects)
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })

			srv, err := New(cfg, store)
			require.Error(t, err)
			assert.Nil(t, srv)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestProjectIsolationLegacyUnconfiguredBehavior(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)

	_, configured := srv.projectIsolation.snapshot("1")
	assert.False(t, configured, "unconfigured projects must not activate isolation policies")

	rec := postProjectEnvelope(t, srv.ingestHandler(), "1", "key-primary", buildAttachmentEnvelope("legacy-1", 1, 16<<10))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(context.Background()))
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectQueueBytes])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectQueueEnvelopes])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectStorageQuota])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectStorageAccountingUnavailable])
}

func buildMixedAttachmentAndMetricEnvelope(eventID string, ts time.Time, attachmentBytes int, metricName string) []byte {
	var buf bytes.Buffer
	headerJSON, _ := json.Marshal(map[string]any{
		"event_id": eventID,
		"sent_at":  ts.UTC().Format(time.RFC3339),
	})
	buf.Write(headerJSON)
	buf.WriteByte('\n')

	payload := bytes.Repeat([]byte("M"), attachmentBytes)
	attHeaderJSON, _ := json.Marshal(map[string]any{
		"type":     "attachment",
		"length":   len(payload),
		"filename": eventID + ".bin",
	})
	buf.Write(attHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payload)
	buf.WriteByte('\n')

	metricPayload, _ := json.Marshal(map[string]any{
		"items": []map[string]any{{
			"timestamp": float64(ts.UTC().Unix()),
			"name":      metricName,
			"type":      "counter",
			"value":     1.0,
		}},
	})
	metricHeaderJSON, _ := json.Marshal(map[string]any{
		"type":       "trace_metric",
		"item_count": 1,
		"length":     len(metricPayload),
	})
	buf.Write(metricHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(metricPayload)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func TestProjectIsolationMixedEnvelopeReleasesBatchStorageWithoutDoubleCounting(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t, config.ProjectConfig{
		ID:         "1",
		Slug:       "public-web",
		PublicKeys: []string{"key-1"},
		QueueBudget: config.ProjectQueueBudgetConfig{
			MaxQueuedBytes:          64 << 10,
			MaxOutstandingEnvelopes: 4,
		},
		StorageQuota: config.ProjectStorageQuotaConfig{
			MaxRetainedBytes:    10000,
			ResumeRetainedBytes: 5000,
		},
	})
	// Fast writeBatch flush commits the attachment well before the 2s metric flush period.
	cfg.Storage.FlushInterval = 25 * time.Millisecond
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	now := time.Now().UTC()
	rec := postProjectEnvelope(t, handler, "1", "key-1", buildMixedAttachmentAndMetricEnvelope("mixed-1", now, 6000, "web.mixed_counter"))
	require.Equal(t, http.StatusOK, rec.Code)

	// Wait until the 6000-byte attachment commits via writeBatch while the
	// 64-byte counter metric is still pending in metric accumulators.
	require.Eventually(t, func() bool {
		committed, err := store.ProjectRetainedBytes("1")
		if err != nil || committed < 6000 {
			return false
		}
		snap, ok := srv.projectIsolation.snapshot("1")
		return ok && snap.PendingStorageBytes < 6000
	}, 2*time.Second, 15*time.Millisecond, "committed batch storage must be released from pendingStorageBytes before metric flush")

	snap, ok := srv.projectIsolation.snapshot("1")
	require.True(t, ok)
	assert.LessOrEqual(t, snap.PendingStorageBytes, int64(64), "only the pending metric storage bytes should remain reserved")

	// A 1000-byte attachment must be admitted (6000 committed + <=64 pending + 1000 <= 10000).
	rec = postProjectEnvelope(t, handler, "1", "key-1", buildTimestampedAttachmentEnvelope("mixed-followup", now, 1000))
	assert.Equal(t, http.StatusOK, rec.Code, "committed attachment bytes must not be double-counted against pending storage")

	require.NoError(t, srv.Flush(ctx))
	snap, _ = srv.projectIsolation.snapshot("1")
	assert.Zero(t, snap.PendingStorageBytes)
	assert.Zero(t, snap.OutstandingEnvelopes)
	assert.Zero(t, snap.QueuedBytes)

	committed, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, int64(7064), committed)
}

func TestProjectIsolationRestartPreservesHysteresisInBand(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	makeCfg := func() *config.Config {
		cfg := newTestConfig(t, config.ProjectConfig{
			ID:         "1",
			Slug:       "public-web",
			PublicKeys: []string{"key-1"},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes:    10000,
				ResumeRetainedBytes: 5000,
			},
		})
		cfg.Storage.DataDir = dataDir
		return cfg
	}

	// Instance 1: exceed max_retained_bytes (10000), enter shedding, then delete
	// logs so retained bytes land inside the hysteresis band [5000, 10000).
	cfg1 := makeCfg()
	store1, err := storage.Open(cfg1.Storage, cfg1.Projects)
	require.NoError(t, err)
	srv1, err := New(cfg1, store1)
	require.NoError(t, err)
	require.NoError(t, srv1.Start(ctx))

	now := time.Now().UTC()
	require.NoError(t, store1.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Attachments: []model.AttachmentInput{{
			EventID:   "keep-att",
			ProjectID: "1",
			Timestamp: now,
			Filename:  "keep.bin",
			Data:      bytes.Repeat([]byte("K"), 8000),
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: now,
			Level:     "info",
			Service:   "trim-me",
			Body:      string(bytes.Repeat([]byte("X"), 2200)),
		}},
	}))
	require.NoError(t, store1.Flush(ctx))

	// Shedding is active at >= 10000 bytes.
	rec := postProjectEnvelope(t, srv1.ingestHandler(), "1", "key-1", buildSimpleEventEnvelope("inband-before", "", "shed"))
	require.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Delete logs -> usage drops to 8000 (inside [5000, 10000)). Must stay shedding.
	_, err = store1.DeleteLogs(ctx, model.LogDeleteFilter{Project: "1", Service: "trim-me"})
	require.NoError(t, err)
	inBand, err := store1.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Equal(t, int64(8000), inBand)

	require.NoError(t, srv1.Shutdown(ctx))
	require.NoError(t, store1.Close())

	// Instance 2 after restart: hysteresis shedding MUST be preserved at 8000 bytes.
	cfg2 := makeCfg()
	store2, err := storage.Open(cfg2.Storage, cfg2.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store2.Close() })
	srv2, err := New(cfg2, store2)
	require.NoError(t, err)
	require.NoError(t, srv2.Start(ctx))
	t.Cleanup(func() { _ = srv2.Shutdown(context.Background()) })

	// Usage is rebuilt in the background after Open, so hysteresis state is
	// restored from exact totals once the rebuild publishes them. Until then the
	// project fails closed because accounting is unavailable.
	require.NoError(t, store2.WaitForProjectUsageWarmup(ctx))

	snap, ok := srv2.projectIsolation.snapshot("1")
	require.True(t, ok)
	assert.True(t, snap.SheddingStorage, "restart must preserve shedding state while usage remains >= resume_retained_bytes")

	rec = postProjectEnvelope(t, srv2.ingestHandler(), "1", "key-1", buildTimestampedAttachmentEnvelope("inband-after-restart", now, 1000))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "project must remain shed after restart until retained usage drops below resume_retained_bytes")
}

func TestProjectIsolationStorageQuotaRespectsDisabledSpanMetrics(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	startUnix := float64(now.Add(-50*time.Millisecond).UnixNano()) / 1e9
	endUnix := float64(now.UnixNano()) / 1e9

	buildTransactionEnvelope := func(eventID string) []byte {
		return fmt.Appendf(nil,
			"{\"event_id\":%q}\n{\"type\":\"transaction\"}\n{\"event_id\":%q,\"type\":\"transaction\",\"transaction\":\"GET /health\",\"start_timestamp\":%.6f,\"timestamp\":%.6f,\"tags\":{\"service\":\"api\"},\"contexts\":{\"trace\":{\"trace_id\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\",\"span_id\":\"bbbbbbbbbbbbbbbb\",\"op\":\"http.server\",\"status\":\"ok\"}},\"spans\":[]}\n",
			eventID, eventID, startUnix, endUnix,
		)
	}

	probeBody := buildTransactionEnvelope("11111111111111111111111111111111")
	decodedProbe, err := protocol.DecodeEnvelopeAt(
		config.ProjectConfig{ID: "1", Slug: "disabled", PublicKeys: []string{"key-1"}},
		probeBody,
		"",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		protocol.EnvelopeLimits{},
		now,
	)
	require.NoError(t, err)

	disabledEstimate := storage.EstimateEnvelopeRetainedBytesForConfig(decodedProbe, config.SpanMetricsConfig{Enabled: new(false)})
	enabledEstimate := storage.EstimateEnvelopeRetainedBytesForConfig(decodedProbe, config.SpanMetricsConfig{Enabled: new(true)})
	require.Less(t, disabledEstimate, enabledEstimate, "enabled span metrics must reserve additional derived bucket bytes")

	// Tight quota sits strictly between transaction-only bytes and transaction+derived bytes.
	tightQuota := disabledEstimate + 1
	require.Less(t, tightQuota, enabledEstimate)

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:          "1",
			Slug:        "span-disabled",
			PublicKeys:  []string{"key-1"},
			SpanMetrics: config.SpanMetricsConfig{Enabled: new(false)},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: tightQuota,
			},
		},
		config.ProjectConfig{
			ID:          "2",
			Slug:        "span-enabled-tight",
			PublicKeys:  []string{"key-2"},
			SpanMetrics: config.SpanMetricsConfig{Enabled: new(true)},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: tightQuota,
			},
		},
		config.ProjectConfig{
			ID:          "3",
			Slug:        "span-enabled-exact",
			PublicKeys:  []string{"key-3"},
			SpanMetrics: config.SpanMetricsConfig{Enabled: new(true)},
			StorageQuota: config.ProjectStorageQuotaConfig{
				MaxRetainedBytes: enabledEstimate,
			},
		},
	)
	cfg.Storage.FlushInterval = 10 * time.Second
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Project 1 (span_metrics.enabled: false) admits the transaction under tightQuota.
	rec1 := postProjectEnvelope(t, handler, "1", "key-1", buildTransactionEnvelope("11111111111111111111111111111111"))
	require.Equal(t, http.StatusOK, rec1.Code)

	// Project 2 (span_metrics.enabled: true) rejects with 429 because derived
	// metric bytes push the reservation above tightQuota.
	rec2 := postProjectEnvelope(t, handler, "2", "key-2", buildTransactionEnvelope("22222222222222222222222222222222"))
	assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "project storage quota exhausted")

	// Project 3 (span_metrics.enabled: true) admits when quota covers transaction + derived bytes.
	rec3 := postProjectEnvelope(t, handler, "3", "key-3", buildTransactionEnvelope("33333333333333333333333333333333"))
	require.Equal(t, http.StatusOK, rec3.Code)

	require.NoError(t, srv.Flush(ctx))

	// Pending storage reservations must drain cleanly back to zero for all projects.
	for _, projectID := range []string{"1", "2", "3"} {
		snap, ok := srv.projectIsolation.snapshot(projectID)
		require.True(t, ok)
		assert.Zero(t, snap.PendingStorageBytes, "project %s pending storage bytes must return to 0 after flush", projectID)
		assert.Zero(t, snap.QueuedBytes, "project %s queued bytes must return to 0 after flush", projectID)
	}

	// Project 1 stored the transaction and derived zero metrics; Project 3 derived both.
	p1Names, err := store.ListMetricNames(ctx, "1")
	require.NoError(t, err)
	assert.Empty(t, p1Names)

	p3Names, err := store.ListMetricNames(ctx, "3")
	require.NoError(t, err)
	assert.Len(t, p3Names, 2)
}
