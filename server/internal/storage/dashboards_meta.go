// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// MetaReadDB returns the read-only meta.db handle for callers that own
// configuration tables stored in meta.db (such as dashboards). Returns nil
// when running in offline archive mode or when meta.db is unavailable.
func (s *Store) MetaReadDB() *sql.DB {
	if s == nil || s.archiveMode || s.metaReadDB == nil {
		return nil
	}
	return s.metaReadDB
}

// WithMetaWriteTx executes fn inside a single serialized write transaction on
// meta.db, rolling back automatically on error or panic.
func (s *Store) WithMetaWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	if s == nil || s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	if fn == nil {
		return nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin meta.db write tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit meta.db write tx: %w", err)
	}
	return nil
}
