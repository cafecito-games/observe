// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	// writeAheadCheckpointPeriod is how often the writer goroutine considers
	// restarting a partition's write-ahead log.
	writeAheadCheckpointPeriod = 15 * time.Second

	// writeAheadRestartBytes is the write-ahead log size above which a restart
	// is attempted. It sits well clear of the 8 MiB that
	// wal_autocheckpoint(2000) targets, so a store whose automatic passive
	// checkpoints are resetting the log never reaches it and never pays for an
	// explicit one.
	writeAheadRestartBytes = 64 << 20

	// writeAheadRestartBusyTimeoutMillis bounds how long a restart waits for a
	// gap between readers before giving up. The checkpoint shares the
	// partition's single writer connection with the batch flushes, so a wait is
	// also a pause in ingest, and the connection's usual 5 s busy_timeout would
	// be far too long to spend on work the next tick can retry.
	writeAheadRestartBusyTimeoutMillis = 750
)

// errWriteAheadBusy reports that a restart found no gap between readers before
// the connection's busy_timeout expired.
var errWriteAheadBusy = errors.New("wal_checkpoint(TRUNCATE) blocked by an open reader")

// checkpointOversizedWriteAheadLogs restarts the write-ahead log of every open
// write partition whose log has grown past writeAheadRestartBytes.
//
// In WAL mode SQLite can only restart a log at frame zero once no reader is
// still reading from it. Observe's query path holds a pool of reader
// connections per partition and keeps them busy, so under sustained mixed load
// there is almost always an open read snapshot. The automatic passive
// checkpoint that wal_autocheckpoint schedules then copies frames into the
// database but can never reset the log, so the log grows for as long as the
// partition is written to and nothing bounds it but the end of the UTC day. A
// 60 s mixed-load benchmark run leaves a 3.4 GiB write-ahead log beside a
// 461 MiB database; the same run with no queriers leaves 76 MiB.
//
// An explicit TRUNCATE checkpoint copies the frames the passive checkpoints
// could not reach and truncates the log file, which turns unbounded growth into
// a bounded sawtooth. RESTART would be enough to stop the log growing, because
// writing resumes at frame zero, but it leaves the file at its high-water mark
// and so reclaims no disk.
//
// Copying those frames is not free, and it is the whole cost of this: a
// checkpoint's duration tracks the size of the log it drains, at roughly
// 2.3 GB/s, so a 1 GiB log costs the writer goroutine about 300 ms. Over a
// 150 s benchmark run that is 3 s of pause and about 3% of write throughput.
// The work is real rather than wasted, because a partition that is never
// truncated defers all of it to the end of the UTC day and grows its log until
// then.
//
// A busy result is the expected outcome when no gap between readers appears in
// time and is not a failure: the log keeps its contents, which are already
// durable and already readable, and the next tick tries again.
func (s *Store) checkpointOversizedWriteAheadLogs(ctx context.Context) {
	for _, day := range s.openWritePartitionDays() {
		info, err := os.Stat(s.partitionPath(day) + "-wal")
		if err != nil || info.Size() < writeAheadRestartBytes {
			continue
		}
		db, ok := s.lookupWritePartition(day)
		if !ok {
			continue
		}
		if err := restartWriteAheadLog(ctx, db); err != nil {
			s.writeAheadRestartsBusy.Add(1)
			continue
		}
		s.writeAheadRestarts.Add(1)
	}
}

// restartWriteAheadLog copies the write-ahead log into the database and
// truncates it, waiting at most writeAheadRestartBusyTimeoutMillis for a gap
// between readers.
//
// The busy timeout is lowered on a pinned connection and restored before it is
// returned to the pool, so the shorter wait applies to the checkpoint and not
// to the batch flushes that share the same connection.
func restartWriteAheadLog(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("pin writer connection: %w", err)
	}
	defer func() {
		// The restore runs on the pinned connection before it is released. A
		// failure to restore would leave the connection with a short busy
		// timeout for every later flush, so the connection is discarded
		// instead of reused.
		if _, restoreErr := conn.ExecContext(ctx, `PRAGMA busy_timeout = 5000`); restoreErr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = conn.Close()
	}()

	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA busy_timeout = %d`, writeAheadRestartBusyTimeoutMillis)); err != nil {
		return fmt.Errorf("lower busy_timeout: %w", err)
	}

	// All three result columns are scanned because PRAGMA wal_checkpoint is a
	// query: leaving its row unread would hold the connection open.
	var busy, logFrames, checkpointedFrames int
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointedFrames); err != nil {
		return fmt.Errorf("wal_checkpoint(TRUNCATE): %w", err)
	}
	if busy != 0 {
		return errWriteAheadBusy
	}
	return nil
}

// openWritePartitionDays snapshots the days holding an open write handle, so
// the checkpoint loop never holds partWriteMu while it stats files and waits on
// SQLite.
func (s *Store) openWritePartitionDays() []string {
	s.partWriteMu.Lock()
	defer s.partWriteMu.Unlock()
	days := make([]string, 0, len(s.writeDBs))
	for day := range s.writeDBs {
		days = append(days, day)
	}
	return days
}

func (s *Store) lookupWritePartition(day string) (*sql.DB, bool) {
	s.partWriteMu.Lock()
	defer s.partWriteMu.Unlock()
	db, ok := s.writeDBs[day]
	return db, ok
}
