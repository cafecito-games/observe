// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type recordingArchiver struct {
	uploadedPartitions  []string
	uploadedPaths       []string
	uploadedAttachments []string
}

func (r *recordingArchiver) UploadPartition(_ context.Context, day, dbPath string) error {
	r.uploadedPartitions = append(r.uploadedPartitions, day)
	r.uploadedPaths = append(r.uploadedPaths, dbPath)
	return nil
}

func (r *recordingArchiver) UploadAttachments(_ context.Context, day, _ string) error {
	r.uploadedAttachments = append(r.uploadedAttachments, day)
	return nil
}

func (r *recordingArchiver) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}

func (r *recordingArchiver) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (r *recordingArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (r *recordingArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func TestDashboardsAdditiveMigrationOnExistingMetaDB(t *testing.T) {
	dataDir := t.TempDir()
	require.NoError(t, createDirectoryAndLegacyMetaDB(t, dataDir))

	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)

	ctx := context.Background()

	// Pre-existing meta.db rows must survive additive migration intact.
	issues, err := store.ListIssues(ctx, model.IssueQuery{Project: "1"})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "legacy-group-1", issues[0].GroupID)

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	require.NoError(t, store.WithMetaWriteTx(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx, `
			INSERT INTO dashboards (name, document, revision, created_at, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?)
		`, "checkout-health", `{"version":1,"dashboard":"checkout-health"}`, 1, now, now, "admin")
		return execErr
	}))

	require.NoError(t, store.Close())

	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)
	defer func() { require.NoError(t, reopened.Close()) }()

	var (
		doc       string
		revision  int64
		updatedBy string
	)
	err = reopened.MetaReadDB().QueryRowContext(ctx, `
		SELECT document, revision, updated_by FROM dashboards WHERE name = ?
	`, "checkout-health").Scan(&doc, &revision, &updatedBy)
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":1,"dashboard":"checkout-health"}`, doc)
	assert.Equal(t, int64(1), revision)
	assert.Equal(t, "admin", updatedBy)
}

func TestDashboardsSurviveRetentionPruneAndArchiveRun(t *testing.T) {
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()

	ctx := context.Background()

	// Insert a dashboard with an old created_at/updated_at well past RetentionDays.
	oldTS := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	const storedDoc = `{"version":1,"dashboard":"oncall-wall","title":"On Call","sections":[]}`
	require.NoError(t, store.WithMetaWriteTx(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx, `
			INSERT INTO dashboards (name, document, revision, created_at, updated_at, updated_by)
			VALUES (?, ?, ?, ?, ?, ?)
		`, "oncall-wall", storedDoc, 4, oldTS, oldTS, "device:ipad-1")
		return execErr
	}))

	// Ingest telemetry into an old daily partition beyond RetentionDays so maintenance
	// seals, archives, and prunes it.
	oldDay := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			Timestamp: oldDay,
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Body:      "old partition log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	archiver := &recordingArchiver{}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.RunMaintenance(ctx, now, archiver))

	// Confirm the old daily partition was uploaded and pruned.
	assert.Equal(t, []string{"2026-11-01"}, archiver.uploadedPartitions)
	for _, uploadedPath := range archiver.uploadedPaths {
		assert.NotEqual(t, filepath.Join(dataDir, "meta.db"), uploadedPath, "meta.db must never be archived as a partition")
	}
	_, statErr := os.Stat(store.partitionPath("2026-11-01"))
	assert.True(t, os.IsNotExist(statErr), "old partition should be pruned by retention")

	// Confirm the dashboard in meta.db survived untouched with identical document and revision.
	var (
		gotDoc       string
		gotRevision  int64
		gotCreatedAt string
		gotUpdatedAt string
		gotUpdatedBy string
	)
	err = store.MetaReadDB().QueryRowContext(ctx, `
		SELECT document, revision, created_at, updated_at, updated_by
		FROM dashboards
		WHERE name = ?
	`, "oncall-wall").Scan(&gotDoc, &gotRevision, &gotCreatedAt, &gotUpdatedAt, &gotUpdatedBy)
	require.NoError(t, err)
	assert.JSONEq(t, storedDoc, gotDoc)
	assert.Equal(t, int64(4), gotRevision)
	assert.Equal(t, oldTS, gotCreatedAt)
	assert.Equal(t, oldTS, gotUpdatedAt)
	assert.Equal(t, "device:ipad-1", gotUpdatedBy)
}
