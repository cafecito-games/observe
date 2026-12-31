// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// seedUsageDays ingests one attachment per supplied day so each becomes its own
// daily partition that a usage rebuild must scan.
func seedUsageDays(t *testing.T, store *Store, projectID string, days ...time.Time) {
	t.Helper()
	for index, day := range days {
		require.NoError(t, store.Ingest(t.Context(), &model.DecodedEnvelope{
			ProjectID: projectID,
			SentAt:    day,
			Attachments: []model.AttachmentInput{{
				EventID:   "seed-" + day.Format(dayLayout),
				ProjectID: projectID,
				Timestamp: day,
				Filename:  "seed.bin",
				Data:      bytes.Repeat([]byte("S"), 1024*(index+1)),
			}},
		}))
	}
	require.NoError(t, store.Flush(t.Context()))
}

func TestOpenRebuildsProjectUsageInBackgroundAndFailsClosedUntilReady(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	seed := openTestUsageStore(t, dataDir, 14, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	seedUsageDays(t, seed, "1",
		time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC),
	)
	expected, err := seed.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Positive(t, expected)
	require.NoError(t, seed.Close())

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}
	projects := []config.ProjectConfig{{ID: "1", Slug: "public-a", PublicKeys: []string{"key-a"}}}

	store, err := Open(cfg, projects)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	// Accounting must fail closed from the moment the store opens: reporting
	// the partially rebuilt totals as exact would let a quota-enforced project
	// over-ingest on every restart.
	require.True(t, store.IsProjectUsageUnavailable())
	_, err = store.ProjectRetainedBytes("1")
	require.ErrorIs(t, err, ErrProjectUsageUnavailable)

	require.NoError(t, store.WaitForProjectUsageWarmup(t.Context()))

	rebuilt, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, expected, rebuilt, "background rebuild must reproduce exact retained bytes")

	warmup := store.ProjectUsageWarmup()
	assert.Equal(t, model.ProjectUsageWarmupReady, warmup.State)
	assert.Equal(t, 3, warmup.PartitionsTotal)
	assert.Equal(t, 3, warmup.PartitionsComplete)
	assert.Empty(t, warmup.Error)
}

func TestBackgroundProjectUsageRebuildStaysExactUnderConcurrentIngest(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	today := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
	seed := openTestUsageStore(t, dataDir, 14, fixedClock(today))
	seedUsageDays(t, seed, "1",
		today.AddDate(0, 0, -2),
		today.AddDate(0, 0, -1),
		today,
	)
	seededBytes, err := seed.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.Positive(t, seededBytes, "seed partitions must populate retained bytes before rebuild")
	require.NoError(t, seed.Close())

	store := openTestUsageStoreWithoutWarmupWait(t, dataDir, 14, fixedClock(today))
	defer func() { _ = store.Close() }()

	// Write into the current partition while the rebuild is scanning. A
	// snapshot invalidated by these writes must be rescanned, not installed, so
	// the rebuilt totals stay exact.
	for index := range 8 {
		require.NoError(t, store.Ingest(t.Context(), &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    today,
			Logs: []model.LogRecord{{
				ProjectID: "1",
				Timestamp: today,
				Level:     "info",
				Service:   "concurrent",
				Body:      string(bytes.Repeat([]byte("C"), 512*(index+1))),
			}},
		}))
	}
	require.NoError(t, store.Flush(t.Context()))
	require.NoError(t, store.WaitForProjectUsageWarmup(t.Context()))

	afterWarmup, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)

	// A full reconcile behind the writer barrier is the exact reference.
	require.NoError(t, store.ReconcileProjectUsage(t.Context()))
	reference, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)

	assert.Greater(t, reference, seededBytes, "concurrent ingest must add bytes beyond the seeded partitions")
	assert.Equal(t, reference, afterWarmup,
		"background rebuild racing concurrent ingest must match a barriered reconcile byte-for-byte")
}

func TestCloseDuringProjectUsageRebuildDoesNotHang(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	seed := openTestUsageStore(t, dataDir, 14, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	seedUsageDays(t, seed, "1",
		time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	)
	require.NoError(t, seed.Close())

	store := openTestUsageStoreWithoutWarmupWait(t, dataDir, 14)

	closed := make(chan error, 1)
	go func() { closed <- store.Close() }()

	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("Close did not return while the background project usage rebuild was running")
	}
}

func TestOpenWithoutProjectUsageWarmupSkipsRebuild(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	seed := openTestUsageStore(t, dataDir, 14, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	seedUsageDays(t, seed, "1", time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	require.NoError(t, seed.Close())

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}
	store, err := Open(cfg, []config.ProjectConfig{{ID: "1", Slug: "public-a", PublicKeys: []string{"key-a"}}}, WithoutProjectUsageWarmup())
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	require.ErrorIs(t, store.WaitForProjectUsageWarmup(t.Context()), ErrProjectUsageUnavailable)
	assert.True(t, store.IsProjectUsageUnavailable())
	assert.Equal(t, model.ProjectUsageWarmupUnavailable, store.ProjectUsageWarmup().State)
}

func TestReplaceDayIfUnchangedRejectsSnapshotsInvalidatedByConcurrentWrites(t *testing.T) {
	t.Parallel()

	tracker := newProjectUsageTracker()
	const day = "2026-12-10"

	generation := tracker.generationForDay(day)

	// A write lands on the day while the rebuild is still scanning it.
	tracker.applyDayDelta(day, map[string]int64{"1": 500})

	_, _, applied := tracker.replaceDayIfUnchanged(day, map[string]int64{"1": 1000}, &generation)
	assert.False(t, applied, "a snapshot sampled before a concurrent write must not be installed")

	totals, err := tracker.snapshot()
	require.NoError(t, err)
	assert.Equal(t, int64(500), totals["1"], "the rejected snapshot must leave live delta accounting untouched")

	// Rescanning samples the new generation and now installs cleanly.
	generation = tracker.generationForDay(day)
	_, _, applied = tracker.replaceDayIfUnchanged(day, map[string]int64{"1": 1500}, &generation)
	assert.True(t, applied)

	totals, err = tracker.snapshot()
	require.NoError(t, err)
	assert.Equal(t, int64(1500), totals["1"])
}
