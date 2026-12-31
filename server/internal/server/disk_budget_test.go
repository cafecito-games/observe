// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type testDiskArchiver struct {
	mu       sync.Mutex
	fail     bool
	uploaded []string
}

func (a *testDiskArchiver) UploadPartition(_ context.Context, day, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail {
		return errors.New("upload unavailable")
	}
	a.uploaded = append(a.uploaded, day)
	return nil
}

func (a *testDiskArchiver) UploadAttachments(_ context.Context, _, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail {
		return errors.New("upload unavailable")
	}
	return nil
}

func (a *testDiskArchiver) UploadRollup(_ context.Context, _, _, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail {
		return errors.New("upload unavailable")
	}
	return nil
}

func (a *testDiskArchiver) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (a *testDiskArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (a *testDiskArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func fetchServerStats(t *testing.T, srv *Server) model.ServerStats {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer "+srv.cfg.Server.QueryToken)
	rec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var stats model.ServerStats
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &stats))
	return stats
}

func writeFillerAttachment(t *testing.T, dataDir, relPath string, sizeBytes int) string {
	t.Helper()
	fullPath := filepath.Join(dataDir, "attachments", relPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
	require.NoError(t, os.WriteFile(fullPath, bytes.Repeat([]byte("x"), sizeBytes), 0o600))
	return fullPath
}

func TestDiskBudgetStateMachineHysteresis(t *testing.T) {
	t.Parallel()

	t.Run("disabled when maxBytes is zero", func(t *testing.T) {
		budget := newDiskBudget(0, 0)
		assert.False(t, budget.enabled())
		assert.False(t, budget.isShedding())
		shedding, changed := budget.observe(1 << 40)
		assert.False(t, shedding)
		assert.False(t, changed)
		assert.False(t, budget.isShedding())
	})

	t.Run("fails open before first sample and enforces hysteresis", func(t *testing.T) {
		budget := newDiskBudget(1000, 950)
		assert.True(t, budget.enabled())
		assert.False(t, budget.sampled.Load())
		assert.False(t, budget.isShedding(), "must fail open before first sample")

		// Below high-water mark stays accepting.
		shedding, changed := budget.observe(999)
		assert.False(t, shedding)
		assert.False(t, changed)
		assert.True(t, budget.sampled.Load())

		// Reaching high-water mark starts shedding.
		shedding, changed = budget.observe(1000)
		assert.True(t, shedding)
		assert.True(t, changed)
		assert.True(t, budget.isShedding())

		// Dropping into [resume, max) stays shedding (no flapping).
		shedding, changed = budget.observe(999)
		assert.True(t, shedding)
		assert.False(t, changed)

		shedding, changed = budget.observe(950)
		assert.True(t, shedding)
		assert.False(t, changed)

		// Strictly below resume mark exits shedding.
		shedding, changed = budget.observe(949)
		assert.False(t, shedding)
		assert.True(t, changed)
		assert.False(t, budget.isShedding())

		// Rising back into [resume, max) stays accepting (no flapping).
		shedding, changed = budget.observe(950)
		assert.False(t, shedding)
		assert.False(t, changed)

		shedding, changed = budget.observe(999)
		assert.False(t, shedding)
		assert.False(t, changed)

		// Crossing max trips shedding again.
		shedding, changed = budget.observe(1001)
		assert.True(t, shedding)
		assert.True(t, changed)
	})

	t.Run("tiny budget with zero resume clears at zero", func(t *testing.T) {
		budget := newDiskBudget(1, 0)
		shedding, changed := budget.observe(1)
		assert.True(t, shedding)
		assert.True(t, changed)

		shedding, changed = budget.observe(0)
		assert.False(t, shedding)
		assert.True(t, changed)
	})
}

func TestDiskBudgetUnsetNeverSheds(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	require.Zero(t, cfg.Storage.MaxDiskBytes)
	srv, _ := startTestServer(t, cfg)

	writeFillerAttachment(t, cfg.Storage.DataDir, "2026-12-10/big.bin", 256<<10)
	srv.sampleDiskBudget(context.Background())

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("unset-1", "", "accepted with no budget"))
	assert.Equal(t, http.StatusOK, rec.Code)

	stats := fetchServerStats(t, srv)
	assert.Zero(t, stats.IngestRejections[rejectReasonDiskBudget])
}

func TestDiskBudgetFailsOpenBeforeFirstSample(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Storage.MaxDiskBytes = 1024
	cfg.Storage.ResumeDiskBytes = 512

	// Use a long sample interval so the background ticker has not fired yet.
	srv, _ := startTestServer(t, cfg, WithDiskSampleInterval(time.Hour))

	// Data dir already holds meta.db (> 1 KiB), yet before the first sample
	// arrives the server must fail open and accept ingest.
	assert.False(t, srv.diskBudget.sampled.Load())
	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("pre-sample-1", "", "accepted before first sample"))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Once the first sample runs, usage exceeds max_disk_bytes and ingest sheds.
	srv.sampleDiskBudget(context.Background())
	assert.True(t, srv.diskBudget.sampled.Load())

	rec = postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("post-sample-1", "", "shed after sample"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
}

func TestDiskBudgetShedsIngestWhileQueriesStatsAlertsAndPruningKeepWorking(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Alerts = config.AlertsConfig{
		EvalInterval: time.Hour,
		Rules: []config.AlertRuleEntry{{
			ID:        "test-new-issue",
			Type:      "new_issue",
			Severity:  "warning",
			Project:   "1",
			Notify:    config.DefaultNotifierName,
			Threshold: 1,
		}},
	}
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Seed an initial event before enabling shedding so queries have data to read.
	baselineNow := time.Now().UTC()
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{{
			EventID:   "seed-event-1",
			GroupID:   "grp-seed-1",
			ProjectID: "1",
			Timestamp: baselineNow,
			Level:     "error",
			Title:     "seed error",
			Service:   "gameserver",
		}},
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: baselineNow,
			Level:     "error",
			Service:   "gameserver",
			Body:      "seed log entry",
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))

	baseUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	cfg.Storage.MaxDiskBytes = baseUsage + (64 << 10)
	cfg.Storage.ResumeDiskBytes = baseUsage + (32 << 10)

	notifier := &recordingNotifier{}
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, alerts.NewSingleNotifierRegistry(notifier))

	srv, err := New(cfg, store, WithEvaluator(evaluator), WithDiskSampleInterval(time.Hour))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	// Drive usage above max_disk_bytes.
	writeFillerAttachment(t, cfg.Storage.DataDir, baselineNow.Format("2006-01-02")+"/pressure.bin", 128<<10)
	srv.sampleDiskBudget(context.Background())

	// Ingest must reject with 429, Retry-After, and X-Sentry-Rate-Limits.
	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("shed-1", "", "should shed"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds), rec.Header().Get("Retry-After"))
	assert.Equal(t, strconv.Itoa(diskBackpressureRetrySeconds)+"::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Contains(t, rec.Body.String(), "disk budget exhausted")
	assert.Zero(t, srv.budget.inflightBytes(), "shed request must release its inflight reservation")

	// /v1/stats must keep working and report disk_budget rejection + TotalDiskBytes.
	stats := fetchServerStats(t, srv)
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonDiskBudget])
	assert.GreaterOrEqual(t, stats.DroppedOnBackpress, int64(1))
	assert.GreaterOrEqual(t, stats.TotalDiskBytes, cfg.Storage.MaxDiskBytes)

	// Log queries must keep working while shedding.
	logReq := httptest.NewRequest(http.MethodGet, "/v1/logs?project=1", nil)
	logReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	logRec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(logRec, logReq)
	assert.Equal(t, http.StatusOK, logRec.Code)
	assert.Contains(t, logRec.Body.String(), "seed log entry")

	// Alert evaluation must keep working while shedding.
	require.NoError(t, evaluator.EvaluateOnce(context.Background()))

	// Retention pruning must keep working while shedding.
	oldDay := baselineNow.AddDate(0, 0, -(cfg.Storage.RetentionDays + 5))
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: oldDay,
			Level:     "info",
			Body:      "expired partition log",
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))
	require.NoError(t, store.RunMaintenance(context.Background(), baselineNow, nil))
	_, statErr := os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", oldDay.Format("2006-01-02")+".db"))
	assert.True(t, os.IsNotExist(statErr), "retention pruning must continue working while shedding")
}

func TestDiskBudgetHysteresisNoFlappingOverHTTP(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	baseUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	// Leave room for hysteresis band:
	//   baseUsage + 60 KiB = resume_disk_bytes
	//   baseUsage + 120 KiB = max_disk_bytes
	cfg.Storage.ResumeDiskBytes = baseUsage + (60 << 10)
	cfg.Storage.MaxDiskBytes = baseUsage + (120 << 10)

	srv, err := New(cfg, store, WithDiskSampleInterval(time.Hour))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	handler := srv.ingestHandler()
	today := time.Now().UTC().Format("2006-01-02")

	// 1. Push usage above max_disk_bytes (+150 KiB) -> sheds.
	fillerPath := writeFillerAttachment(t, cfg.Storage.DataDir, today+"/hysteresis.bin", 150<<10)
	srv.sampleDiskBudget(context.Background())
	rec := postEnvelope(t, handler, buildSimpleEventEnvelope("hyst-1", "", "over max"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// 2. Drop usage into the hysteresis band (+90 KiB: between +60 and +120 KiB) -> MUST keep shedding.
	require.NoError(t, os.WriteFile(fillerPath, bytes.Repeat([]byte("x"), 90<<10), 0o600))
	srv.sampleDiskBudget(context.Background())
	rec = postEnvelope(t, handler, buildSimpleEventEnvelope("hyst-2", "", "inside band while shedding"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "must not flap while usage stays at or above resume_disk_bytes")

	// 3. Drop usage below resume_disk_bytes (remove filler) -> resumes accepting.
	require.NoError(t, os.Remove(fillerPath))
	srv.sampleDiskBudget(context.Background())
	rec = postEnvelope(t, handler, buildSimpleEventEnvelope("hyst-3", "", "below resume"))
	assert.Equal(t, http.StatusOK, rec.Code)

	// 4. Grow usage back into the hysteresis band (+80 KiB) -> MUST keep accepting.
	require.NoError(t, os.WriteFile(fillerPath, bytes.Repeat([]byte("x"), 80<<10), 0o600))
	srv.sampleDiskBudget(context.Background())
	rec = postEnvelope(t, handler, buildSimpleEventEnvelope("hyst-4", "", "inside band while accepting"))
	assert.Equal(t, http.StatusOK, rec.Code, "must stay accepting until usage reaches max_disk_bytes again")

	// 5. Push usage back over max_disk_bytes (+160 KiB) -> sheds again.
	require.NoError(t, os.WriteFile(fillerPath, bytes.Repeat([]byte("x"), 160<<10), 0o600))
	srv.sampleDiskBudget(context.Background())
	rec = postEnvelope(t, handler, buildSimpleEventEnvelope("hyst-5", "", "over max again"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
}

func TestDiskBudgetFlushesAlreadyAcceptedEnvelopesAfterSheddingBegins(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	// Long flush interval ensures the accepted envelope is still buffered when
	// shedding begins, proving that shedding applies only at admission.
	cfg.Storage.FlushInterval = 10 * time.Second
	cfg.Storage.MaxDiskBytes = 1024
	cfg.Storage.ResumeDiskBytes = 512

	srv, store := startTestServer(t, cfg, WithDiskSampleInterval(time.Hour))
	handler := srv.ingestHandler()

	// Accepted before the first sample runs.
	rec := postEnvelope(t, handler, buildSimpleEventEnvelope("accepted-before-shed", "", "must still be flushed"))
	require.Equal(t, http.StatusOK, rec.Code)

	// Immediately trigger shedding before the buffered envelope is flushed.
	srv.sampleDiskBudget(context.Background())
	require.True(t, srv.diskBudgetExceeded())

	// Subsequent envelope must be rejected.
	rec = postEnvelope(t, handler, buildSimpleEventEnvelope("rejected-during-shed", "", "must not be stored"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Flush must still persist the already-accepted envelope.
	require.NoError(t, srv.Flush(context.Background()))

	event, err := store.GetEvent(context.Background(), "accepted-before-shed")
	require.NoError(t, err)
	assert.Equal(t, "accepted-before-shed", event.EventID)

	_, err = store.GetEvent(context.Background(), "rejected-during-shed")
	assert.ErrorIs(t, err, storage.ErrNotFound)
}

func TestDiskBudgetReliefValvePrunesEarlyAndRecovers(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	dayOld := now.AddDate(0, 0, -2)
	dayYesterday := now.AddDate(0, 0, -1)

	cfg := newTestConfig(t)
	cfg.Storage.RetentionDays = 30

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Seed today first so we can size the budget above today alone, then add
	// past days within RetentionDays that push total usage above max_disk_bytes.
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: now,
			Level:     "info",
			Body:      "today active log",
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))
	todayOnlyBytes, err := store.DiskUsageBytes()
	require.NoError(t, err)

	for _, ts := range []time.Time{dayOld, dayYesterday} {
		day := ts.Format("2006-01-02")
		require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{{
				ProjectID: "1",
				Timestamp: ts,
				Level:     "info",
				Body:      "past day log " + day,
			}},
			Attachments: []model.AttachmentInput{{
				EventID:   "evt-" + day,
				ProjectID: "1",
				Timestamp: ts,
				Filename:  "blob.bin",
				Data:      bytes.Repeat([]byte("a"), 128<<10),
			}},
		}))
	}
	require.NoError(t, store.Flush(context.Background()))

	totalBefore, err := store.DiskUsageBytes()
	require.NoError(t, err)
	require.Greater(t, totalBefore, todayOnlyBytes+(200<<10))

	// Budget sits well above today-only usage, but below total with both past days.
	cfg.Storage.MaxDiskBytes = todayOnlyBytes + (100 << 10)
	cfg.Storage.ResumeDiskBytes = todayOnlyBytes + (80 << 10)

	srv, err := New(cfg, store, WithDiskSampleInterval(20*time.Millisecond))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	// Wait for the background disk budget ticker to sample, prune past days, and
	// drop usage back below resume_disk_bytes.
	require.Eventually(t, func() bool {
		if !srv.diskBudget.sampled.Load() || srv.diskBudgetExceeded() {
			return false
		}
		_, errOld := os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", dayOld.Format("2006-01-02")+".db"))
		_, errYesterday := os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", dayYesterday.Format("2006-01-02")+".db"))
		return os.IsNotExist(errOld) && os.IsNotExist(errYesterday)
	}, 5*time.Second, 20*time.Millisecond, "relief valve should prune past days and clear shedding")

	// Today's partition must remain intact and ingest must be accepted again.
	_, err = os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", now.Format("2006-01-02")+".db"))
	require.NoError(t, err)

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("recovered-1", "", "accepted after relief prune"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestDiskBudgetReliefValveRespectsRequireBeforeDelete(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	past := now.AddDate(0, 0, -2)

	cfg := newTestConfig(t)
	cfg.Storage.RetentionDays = 30
	cfg.Storage.Archive.RequireBeforeDelete = true

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: now,
			Level:     "info",
			Body:      "today log",
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))
	todayOnlyBytes, err := store.DiskUsageBytes()
	require.NoError(t, err)

	pastDay := past.Format("2006-01-02")
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: past,
			Level:     "info",
			Body:      "past log",
		}},
		Attachments: []model.AttachmentInput{{
			EventID:   "evt-" + pastDay,
			ProjectID: "1",
			Timestamp: past,
			Filename:  "blob.bin",
			Data:      bytes.Repeat([]byte("b"), 384<<10),
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))

	// Leave enough headroom above todayOnlyBytes for the active-period 1h and 1d
	// coarse rollup databases created when pastDay is sealed.
	cfg.Storage.MaxDiskBytes = todayOnlyBytes + (300 << 10)
	cfg.Storage.ResumeDiskBytes = todayOnlyBytes + (256 << 10)

	archiver := &testDiskArchiver{fail: true}
	srv, err := New(cfg, store, WithArchiver(archiver), WithDiskSampleInterval(time.Hour))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	// While uploads fail, RequireBeforeDelete prevents deletion and shedding stays active.
	srv.sampleDiskBudget(context.Background())
	assert.True(t, srv.diskBudgetExceeded())
	_, err = os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", pastDay+".db"))
	require.NoError(t, err, "unarchived partition must not be deleted when RequireBeforeDelete is true")

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("still-shedding", "", "cannot delete yet"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Once uploads succeed, the next sample archives and prunes the past day and resumes ingest.
	archiver.mu.Lock()
	archiver.fail = false
	archiver.mu.Unlock()

	srv.sampleDiskBudget(context.Background())
	assert.False(t, srv.diskBudgetExceeded(), "shedding should clear after successful archive and prune")
	_, err = os.Stat(filepath.Join(cfg.Storage.DataDir, "partitions", pastDay+".db"))
	assert.True(t, os.IsNotExist(err))

	rec = postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("resumed-after-archive", "", "accepted"))
	assert.Equal(t, http.StatusOK, rec.Code)
}
