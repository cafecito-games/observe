// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

// writeAheadFixture opens a writer database holding one table with enough rows
// to put a few hundred kilobytes into the write-ahead log.
func writeAheadFixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "part.db")
	db, err := openWriterDB(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec(`CREATE TABLE rows_under_test (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`)
	require.NoError(t, err)
	for batch := range 40 {
		tx, txErr := db.Begin()
		require.NoError(t, txErr)
		for row := range 200 {
			_, execErr := tx.Exec(`INSERT INTO rows_under_test (body) VALUES (?)`, filler(batch*200+row))
			require.NoError(t, execErr)
		}
		require.NoError(t, tx.Commit())
	}
	return db, path
}

func filler(seed int) string {
	body := make([]byte, 256)
	for index := range body {
		body[index] = byte('a' + (seed+index)%26)
	}
	return string(body)
}

func writeAheadSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path + "-wal")
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	require.NoError(t, err)
	return info.Size()
}

func countRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM rows_under_test`).Scan(&count))
	return count
}

func TestRestartWriteAheadLogResetsTheLogAndKeepsEveryRow(t *testing.T) {
	db, path := writeAheadFixture(t)
	require.Positive(t, writeAheadSize(t, path), "fixture should leave a write-ahead log to restart")
	before := countRows(t, db)

	require.NoError(t, restartWriteAheadLog(context.Background(), db))

	require.Zero(t, writeAheadSize(t, path), "a successful restart resets the log to frame zero")
	require.Equal(t, before, countRows(t, db), "no row may be lost by the checkpoint")
}

func TestRestartWriteAheadLogReportsBusyWhileAReaderHoldsASnapshot(t *testing.T) {
	db, path := writeAheadFixture(t)
	sizeBefore := writeAheadSize(t, path)
	require.Positive(t, sizeBefore)

	reader, err := openReaderDB(path, false)
	require.NoError(t, err)
	defer func() { _ = reader.Close() }()

	// An open Rows holds the reader's snapshot on the write-ahead log, which is
	// exactly the state the query path keeps a partition in under load.
	rows, err := reader.Query(`SELECT id, body FROM rows_under_test`)
	require.NoError(t, err)
	require.True(t, rows.Next())

	err = restartWriteAheadLog(context.Background(), db)
	require.ErrorIs(t, err, errWriteAheadBusy)
	require.Positive(t, writeAheadSize(t, path), "a busy restart leaves the log in place")

	require.NoError(t, rows.Close())
	require.NoError(t, rows.Err())

	// Once the snapshot is released the next attempt succeeds, which is the
	// retry the writer goroutine's ticker performs.
	require.NoError(t, restartWriteAheadLog(context.Background(), db))
	require.Zero(t, writeAheadSize(t, path))
	require.Equal(t, 8000, countRows(t, db))
}

func TestRestartWriteAheadLogRestoresTheConnectionBusyTimeout(t *testing.T) {
	db, _ := writeAheadFixture(t)
	require.NoError(t, restartWriteAheadLog(context.Background(), db))

	var timeout int
	require.NoError(t, db.QueryRow(`PRAGMA busy_timeout`).Scan(&timeout))
	require.Equal(t, 5000, timeout, "the flush path must keep its own busy timeout")
}

func TestCheckpointOversizedWriteAheadLogsSkipsLogsUnderTheThreshold(t *testing.T) {
	store := openTestStore(t, nil)
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: time.Now().UTC(),
			Level:     "info",
			Body:      "checkpoint threshold probe",
		}},
	}))
	require.NoError(t, store.Flush(context.Background()))

	store.checkpointOversizedWriteAheadLogs(context.Background())

	require.Zero(t, store.writeAheadRestarts.Load(), "a small log must not be restarted")
	require.Zero(t, store.writeAheadRestartsBusy.Load())
}
