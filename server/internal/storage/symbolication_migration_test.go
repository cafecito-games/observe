// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestLegacyPartitionEventsMigrationAndIndexCreation(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	partitionsDir := filepath.Join(dataDir, "partitions")
	require.NoError(t, os.MkdirAll(partitionsDir, 0o700))

	eventTime := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	day := eventTime.Format(dayLayout)
	partPath := filepath.Join(partitionsDir, day+".db")

	// Create a pre-upgrade daily partition whose events table lacks
	// symbolication_status and resolved_frames_json.
	legacyDB, err := openWriterDB(partPath)
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
		CREATE TABLE events (
			event_id        TEXT PRIMARY KEY,
			group_id        TEXT NOT NULL,
			ts_ns           INTEGER NOT NULL,
			project_id      TEXT NOT NULL,
			level           TEXT NOT NULL,
			service         TEXT NOT NULL DEFAULT '',
			server_id       TEXT NOT NULL DEFAULT '',
			environment     TEXT NOT NULL DEFAULT '',
			release         TEXT NOT NULL DEFAULT '',
			title           TEXT NOT NULL,
			exception_type  TEXT NOT NULL DEFAULT '',
			exception_value TEXT NOT NULL DEFAULT '',
			trace_id        TEXT NOT NULL DEFAULT '',
			tags_json       TEXT NOT NULL DEFAULT '{}',
			payload_zstd    BLOB NOT NULL
		);
		CREATE INDEX idx_events_group ON events(group_id, ts_ns DESC);
		CREATE INDEX idx_events_proj ON events(project_id, ts_ns DESC);
		CREATE TABLE attachments (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			event_id        TEXT NOT NULL,
			project_id      TEXT NOT NULL,
			ts_ns           INTEGER NOT NULL,
			filename        TEXT NOT NULL,
			content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
			attachment_type TEXT NOT NULL DEFAULT 'event.attachment',
			size_bytes      INTEGER NOT NULL,
			sha256          TEXT NOT NULL,
			rel_path        TEXT NOT NULL
		);
	`)
	require.NoError(t, err)

	legacyPayload, err := compressPayload(json.RawMessage(`{"event_id":"legacy-1"}`))
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
		INSERT INTO events (
			event_id, group_id, ts_ns, project_id, level, title, payload_zstd
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`, "legacy-1", "group-legacy", eventTime.UnixNano(), "1", "error", "Legacy Crash", legacyPayload)
	require.NoError(t, err)
	require.NoError(t, legacyDB.Close())

	store, err := Open(
		config.StorageConfig{DataDir: dataDir},
		[]config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"key1"}}},
		fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Reading the pre-upgrade partition must succeed before any write migration.
	legacyEvent, err := store.GetEvent(context.Background(), "legacy-1")
	require.NoError(t, err)
	assert.Equal(t, model.SymbolicationStatusNotApplicable, legacyEvent.SymbolicationStatus)
	assert.Empty(t, legacyEvent.ResolvedExceptions)

	// Ingesting a new event into the same day's partition must migrate the table,
	// create idx_events_sym_status, and persist the new event cleanly.
	err = store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{{
			EventID:             "migrated-2",
			GroupID:             "group-new",
			Timestamp:           eventTime.Add(time.Minute),
			ProjectID:           "1",
			Level:               "fatal",
			Title:               "Native Crash",
			RawPayload:          json.RawMessage(`{"event_id":"migrated-2"}`),
			SymbolicationStatus: model.SymbolicationStatusSymbolicated,
			ResolvedExceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{{
					Function:   "Player::tick()",
					Filename:   "player.cpp",
					LineNumber: 42,
					Resolved:   true,
				}},
			}},
		}},
	})
	require.NoError(t, err)
	require.NoError(t, store.Flush(context.Background()))

	// Verify the index was created on the migrated partition.
	writeDB, err := store.getOrOpenWritePartition(day)
	require.NoError(t, err)
	var indexName string
	err = writeDB.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_events_sym_status'`).Scan(&indexName)
	require.NoError(t, err)
	assert.Equal(t, "idx_events_sym_status", indexName)

	// Read back through the store without manually closing read handles;
	// migration must refresh any cached pre-migration read partition handle.
	newEvent, err := store.GetEvent(context.Background(), "migrated-2")
	require.NoError(t, err)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, newEvent.SymbolicationStatus)
	require.Len(t, newEvent.ResolvedExceptions, 1)
	require.Len(t, newEvent.ResolvedExceptions[0].Frames, 1)
	assert.Equal(t, "Player::tick()", newEvent.ResolvedExceptions[0].Frames[0].Function)
}

func TestNewPartitionInitializationRefreshesPrematureReader(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	eventTime := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	day := eventTime.Format(dayLayout)

	// Reproduce the creation window where a query notices the SQLite file after
	// openWriterDB creates it but before getOrOpenWritePartition installs the
	// schema. The reader is refused rather than caching a handle that probed
	// its schema capabilities against an empty database and would keep the
	// wrong answer for the handle's lifetime.
	emptyDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	require.NoError(t, emptyDB.Close())

	_, err = store.getOrOpenReadPartition(day)
	require.ErrorIs(t, err, errPartitionNotReady)

	store.partReadMu.Lock()
	_, cached := store.readDBs[day]
	store.partReadMu.Unlock()
	require.False(t, cached, "a partition without its schema must not be cached as a reader")

	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{{
			EventID:             "new-partition-event",
			GroupID:             "new-partition-group",
			Timestamp:           eventTime,
			ProjectID:           "1",
			Level:               "fatal",
			Title:               "Native Crash",
			RawPayload:          json.RawMessage(`{"event_id":"new-partition-event"}`),
			SymbolicationStatus: model.SymbolicationStatusSymbolicated,
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))

	event, err := store.GetEvent(context.Background(), "new-partition-event")
	require.NoError(t, err)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, event.SymbolicationStatus)
}
