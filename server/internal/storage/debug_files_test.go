// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openTestDebugFileStore(t *testing.T, retentionDays int) *Store {
	t.Helper()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: retentionDays,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "uzir-client", PublicKeys: []string{"key-1"}},
		{ID: "2", Slug: "uzir-server", PublicKeys: []string{"key-2"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

func writeDummySymcacheFile(t *testing.T, dataDir, relPath string) string {
	t.Helper()
	fullPath := filepath.Join(dataDir, filepath.FromSlash(relPath))
	require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
	require.NoError(t, os.WriteFile(fullPath, []byte("OBSVSYMC-dummy"), 0o600))
	return fullPath
}

func TestDebugFileUpsertLookupListAndConfirm(t *testing.T) {
	store := openTestDebugFileStore(t, 14)
	ctx := context.Background()

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	record := model.DebugFile{
		DebugID:         "11111111-2222-3333-4444-555555555555",
		ProjectID:       "1",
		CodeID:          "abcdef1234",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "uzir.dSYM",
		Release:         "1.2.3",
		OriginalSize:    1024 * 1024,
		OriginalSHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		SymcacheRelPath: "symcaches/11/11111111-2222-3333-4444-555555555555.v1.symc",
		SymcacheBytes:   4096,
		SymcacheVersion: 1,
		UploadedAt:      now,
	}

	// Insert new row.
	created, err := store.UpsertDebugFile(ctx, record)
	require.NoError(t, err)
	assert.Equal(t, DebugFileCreated, created.Outcome)
	assert.Equal(t, record.DebugID, created.Record.DebugID)

	// Lookup by debug_id.
	got, err := store.GetDebugFile(ctx, record.DebugID)
	require.NoError(t, err)
	assert.Equal(t, record, *got)

	// Re-upload at the same symcache_version with different original_sha256 replaces
	// metadata in place while preserving project ownership.
	sameVersionReplace := record
	sameVersionReplace.ProjectID = "2" // Different project uploading same debug_id preserves owning project.
	sameVersionReplace.OriginalSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sameVersionReplace.OriginalSize = 2 * 1024 * 1024
	sameVersionReplace.SymcacheBytes = 4200
	sameVersionReplace.Release = "" // Empty release preserves existing release.
	sameVersionReplace.UploadedAt = now.Add(time.Hour)
	sameVerRes, err := store.UpsertDebugFile(ctx, sameVersionReplace)
	require.NoError(t, err)
	assert.Equal(t, DebugFileReplaced, sameVerRes.Outcome)
	assert.Equal(t, "1", sameVerRes.Record.ProjectID)
	assert.Equal(t, sameVersionReplace.OriginalSHA256, sameVerRes.Record.OriginalSHA256)
	assert.Equal(t, sameVersionReplace.OriginalSize, sameVerRes.Record.OriginalSize)
	assert.Equal(t, sameVersionReplace.SymcacheBytes, sameVerRes.Record.SymcacheBytes)
	assert.Equal(t, "1.2.3", sameVerRes.Record.Release)
	assert.Equal(t, now.Add(time.Hour), sameVerRes.Record.UploadedAt)

	// Confirm archive key.
	confirmed, err := store.ConfirmDebugFileArchive(ctx, record.DebugID, "prod/debug-files/"+record.DebugID)
	require.NoError(t, err)
	assert.Equal(t, "prod/debug-files/"+record.DebugID, confirmed.ArchiveKey)

	// Confirm archive key on missing debug_id returns ErrNotFound.
	_, err = store.ConfirmDebugFileArchive(ctx, "99999999-9999-9999-9999-999999999999", "prod/debug-files/missing")
	require.ErrorIs(t, err, ErrNotFound)

	// Newer symcache_version atomically replaces row, updates original_sha256, and preserves archive_key.
	upgraded := record
	upgraded.OriginalSHA256 = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	upgraded.SymcacheVersion = 2
	upgraded.SymcacheRelPath = "symcaches/11/11111111-2222-3333-4444-555555555555.v2.symc"
	upgraded.SymcacheBytes = 5120
	upgraded.UploadedAt = now.Add(2 * time.Hour)
	replaced, err := store.UpsertDebugFile(ctx, upgraded)
	require.NoError(t, err)
	assert.Equal(t, DebugFileReplaced, replaced.Outcome)
	assert.Equal(t, record.SymcacheRelPath, replaced.PreviousRelPath)
	assert.Equal(t, 2, replaced.Record.SymcacheVersion)
	assert.Equal(t, upgraded.OriginalSHA256, replaced.Record.OriginalSHA256)
	assert.Equal(t, "prod/debug-files/"+record.DebugID, replaced.Record.ArchiveKey)

	// Older symcache_version rejected once version 2 is stored (even with a different original_sha256).
	downgrade := record
	downgrade.OriginalSHA256 = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	_, err = store.UpsertDebugFile(ctx, downgrade)
	require.ErrorIs(t, err, ErrDebugFileVersionConflict)

	// ListDebugFiles filters by project slug, release, object_kind, and arch.
	listed, err := store.ListDebugFiles(ctx, model.DebugFileQuery{
		Project:    "uzir-client",
		Release:    "1.2.3",
		ObjectKind: "macho",
		Arch:       "arm64",
	})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, record.DebugID, listed[0].DebugID)

	emptyList, err := store.ListDebugFiles(ctx, model.DebugFileQuery{Project: "uzir-server"})
	require.NoError(t, err)
	assert.Empty(t, emptyList)
}

func TestListDebugFilesFilterByExactDebugID(t *testing.T) {
	store := openTestDebugFileStore(t, 14)
	ctx := context.Background()

	baseTime := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	targetID := "00000000-1111-2222-3333-444444444444"
	_, err := store.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         targetID,
		ProjectID:       "1",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "oldest-target.dSYM",
		Release:         "1.0.0",
		OriginalSize:    1024,
		OriginalSHA256:  strings.Repeat("a", 64),
		SymcacheRelPath: "symcaches/00/" + targetID + ".v1.symc",
		SymcacheBytes:   512,
		SymcacheVersion: 1,
		UploadedAt:      baseTime,
	})
	require.NoError(t, err)

	// Insert many newer records (more than defaultDebugFileListLimit) so an unfiltered
	// listing would not include targetID.
	for i := 1; i <= defaultDebugFileListLimit+5; i++ {
		newerID := fmt.Sprintf("11111111-2222-3333-4444-%012x", i)
		_, upsertErr := store.UpsertDebugFile(ctx, model.DebugFile{
			DebugID:         newerID,
			ProjectID:       "1",
			ObjectKind:      "macho",
			Arch:            "arm64",
			ObjectName:      fmt.Sprintf("newer-%d.dSYM", i),
			Release:         "1.1.0",
			OriginalSize:    1024,
			OriginalSHA256:  strings.Repeat("b", 64),
			SymcacheRelPath: "symcaches/11/" + newerID + ".v1.symc",
			SymcacheBytes:   512,
			SymcacheVersion: 1,
			UploadedAt:      baseTime.Add(time.Duration(i) * time.Second),
		})
		require.NoError(t, upsertErr)
	}

	// Default unfiltered list does not reach the oldest target record.
	unfiltered, err := store.ListDebugFiles(ctx, model.DebugFileQuery{})
	require.NoError(t, err)
	require.Len(t, unfiltered, defaultDebugFileListLimit)
	for _, rec := range unfiltered {
		assert.NotEqual(t, targetID, rec.DebugID)
	}

	// Exact debug_id filter returns the target record even with Limit: 1 and uppercase input.
	exact, err := store.ListDebugFiles(ctx, model.DebugFileQuery{
		DebugID: strings.ToUpper(targetID),
		Limit:   1,
	})
	require.NoError(t, err)
	require.Len(t, exact, 1)
	assert.Equal(t, targetID, exact[0].DebugID)
	assert.Equal(t, "oldest-target.dSYM", exact[0].ObjectName)

	// Non-matching debug_id returns empty slice.
	missing, err := store.ListDebugFiles(ctx, model.DebugFileQuery{
		DebugID: "ffffffff-ffff-ffff-ffff-ffffffffffff",
	})
	require.NoError(t, err)
	assert.Empty(t, missing)
}

func TestPruneDebugFilesRetentionAndOrphans(t *testing.T) {
	store := openTestDebugFileStore(t, 14)
	ctx := context.Background()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	oldTime := now.AddDate(0, 0, -20)
	recentTime := now.AddDate(0, 0, -2)

	// 1. Expired debug file with no retained events -> should be pruned.
	expiredID := "aaaa1111-1111-1111-1111-111111111111"
	expiredRel := "symcaches/aa/" + expiredID + ".v1.symc"
	expiredFile := writeDummySymcacheFile(t, store.DataDir(), expiredRel)
	_, err := store.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         expiredID,
		ProjectID:       "1",
		ObjectKind:      "elf",
		Arch:            "arm64",
		ObjectName:      "libold.so.debug",
		Release:         "0.9.0",
		OriginalSize:    100,
		OriginalSHA256:  "1111111111111111111111111111111111111111111111111111111111111111",
		SymcacheRelPath: expiredRel,
		SymcacheBytes:   14,
		SymcacheVersion: 1,
		UploadedAt:      oldTime,
	})
	require.NoError(t, err)

	// 2. Old debug file whose release STILL has a retained event -> must be KEPT.
	keptReleaseID := "bbbb2222-2222-2222-2222-222222222222"
	keptReleaseRel := "symcaches/bb/" + keptReleaseID + ".v1.symc"
	keptReleaseFile := writeDummySymcacheFile(t, store.DataDir(), keptReleaseRel)
	_, err = store.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         keptReleaseID,
		ProjectID:       "1",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "uzir-active.dSYM",
		Release:         "1.0.0-active",
		OriginalSize:    200,
		OriginalSHA256:  "2222222222222222222222222222222222222222222222222222222222222222",
		SymcacheRelPath: keptReleaseRel,
		SymcacheBytes:   14,
		SymcacheVersion: 1,
		UploadedAt:      oldTime,
	})
	require.NoError(t, err)

	// Ingest a retained event for release "1.0.0-active".
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{
			{
				EventID:    "evt-active-release",
				GroupID:    "grp-active-release",
				Timestamp:  recentTime,
				ProjectID:  "1",
				Level:      "error",
				Release:    "1.0.0-active",
				Title:      "SIGSEGV",
				RawPayload: []byte(`{"event_id":"evt-active-release"}`),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// 3. Recent debug file -> must be KEPT.
	recentID := "cccc3333-3333-3333-3333-333333333333"
	recentRel := "symcaches/cc/" + recentID + ".v1.symc"
	recentFile := writeDummySymcacheFile(t, store.DataDir(), recentRel)
	_, err = store.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         recentID,
		ProjectID:       "1",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "uzir-recent.dSYM",
		Release:         "1.1.0",
		OriginalSize:    300,
		OriginalSHA256:  "3333333333333333333333333333333333333333333333333333333333333333",
		SymcacheRelPath: recentRel,
		SymcacheBytes:   14,
		SymcacheVersion: 1,
		UploadedAt:      recentTime,
	})
	require.NoError(t, err)

	// 4. Orphan row (row in DB without file on disk) -> row must be removed.
	orphanRowID := "dddd4444-4444-4444-4444-444444444444"
	_, err = store.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         orphanRowID,
		ProjectID:       "1",
		ObjectKind:      "elf",
		Arch:            "arm64",
		ObjectName:      "missing-file.so.debug",
		OriginalSize:    400,
		OriginalSHA256:  "4444444444444444444444444444444444444444444444444444444444444444",
		SymcacheRelPath: "symcaches/dd/" + orphanRowID + ".v1.symc",
		SymcacheBytes:   14,
		SymcacheVersion: 1,
		UploadedAt:      recentTime,
	})
	require.NoError(t, err)

	// 5. Orphan file (file on disk without row in DB) -> file must be removed.
	orphanFileRel := "symcaches/ee/eeee5555-5555-5555-5555-555555555555.v1.symc"
	orphanFilePath := writeDummySymcacheFile(t, store.DataDir(), orphanFileRel)

	// First pass: prunes expired, keeps active release & recent, removes both orphan directions.
	report, err := store.PruneDebugFiles(ctx, now)
	require.NoError(t, err)
	assert.Equal(t, []string{expiredID}, report.ExpiredPruned)
	assert.Equal(t, []string{keptReleaseID}, report.KeptForRetainedEvents)
	assert.Equal(t, []string{orphanRowID}, report.OrphanRowsRemoved)
	assert.Equal(t, []string{orphanFileRel}, report.OrphanFilesRemoved)

	_, err = os.Stat(expiredFile)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = store.GetDebugFile(ctx, expiredID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = os.Stat(keptReleaseFile)
	require.NoError(t, err)
	_, err = store.GetDebugFile(ctx, keptReleaseID)
	require.NoError(t, err)

	_, err = os.Stat(recentFile)
	require.NoError(t, err)
	_, err = store.GetDebugFile(ctx, recentID)
	require.NoError(t, err)

	_, err = store.GetDebugFile(ctx, orphanRowID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = os.Stat(orphanFilePath)
	require.ErrorIs(t, err, os.ErrNotExist)

	// Second pass: idempotent re-run reports no further removals.
	secondReport, err := store.PruneDebugFiles(ctx, now)
	require.NoError(t, err)
	assert.Empty(t, secondReport.ExpiredPruned)
	assert.Equal(t, []string{keptReleaseID}, secondReport.KeptForRetainedEvents)
	assert.Empty(t, secondReport.OrphanRowsRemoved)
	assert.Empty(t, secondReport.OrphanFilesRemoved)
}
