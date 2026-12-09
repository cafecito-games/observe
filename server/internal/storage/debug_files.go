// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultDebugFileListLimit = 100
	maxDebugFileListLimit     = 1000
)

var (
	// ErrDebugFileConflict indicates that a debug_id already exists with a different original_sha256.
	ErrDebugFileConflict = errors.New("debug file already exists with different original_sha256")

	// ErrDebugFileVersionConflict indicates that a debug_id already exists with a newer symcache_version.
	ErrDebugFileVersionConflict = errors.New("debug file already exists with newer symcache_version")
)

// DebugFileUpsertOutcome describes the result of UpsertDebugFile.
type DebugFileUpsertOutcome int

const (
	// DebugFileCreated indicates a new debug_files row was inserted.
	DebugFileCreated DebugFileUpsertOutcome = iota + 1
	// DebugFileExisting indicates an identical debug_id + original_sha256 + symcache_version already existed (no-op).
	DebugFileExisting
	// DebugFileReplaced indicates an older symcache_version row was atomically replaced.
	DebugFileReplaced
)

// DebugFileUpsertResult reports the stored record and action taken by UpsertDebugFile.
type DebugFileUpsertResult struct {
	Record          model.DebugFile
	Outcome         DebugFileUpsertOutcome
	PreviousRelPath string
}

// DebugFilePruneReport summarizes one debug-file retention and orphan cleanup pass.
type DebugFilePruneReport struct {
	ExpiredPruned         []string
	KeptForRetainedEvents []string
	OrphanRowsRemoved     []string
	OrphanFilesRemoved    []string
}

// DataDir returns the root data directory backing this Store.
func (s *Store) DataDir() string {
	return s.cfg.DataDir
}

// WithDebugFileLock serializes debug-file commit operations against PruneDebugFiles
// so retention cannot delete a newly renamed symcache as a false orphan.
func (s *Store) WithDebugFileLock(fn func() error) error {
	s.debugFileMu.Lock()
	defer s.debugFileMu.Unlock()
	return fn()
}

// GetDebugFile looks up a debug file row in meta.db by its canonical debug_id.
func (s *Store) GetDebugFile(ctx context.Context, debugID string) (*model.DebugFile, error) {
	if s.metaReadDB == nil {
		return nil, ErrNotFound
	}
	row, err := scanDebugFileRow(s.metaReadDB.QueryRowContext(ctx, `
		SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns
		FROM debug_files
		WHERE debug_id = ?
	`, debugID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get debug_file %q: %w", debugID, err)
	}
	return &row, nil
}

// ListDebugFiles returns debug file metadata rows from meta.db ordered newest first.
func (s *Store) ListDebugFiles(ctx context.Context, query model.DebugFileQuery) ([]model.DebugFile, error) {
	if s.metaReadDB == nil {
		return []model.DebugFile{}, nil
	}

	limit := query.Limit
	if limit <= 0 {
		limit = defaultDebugFileListLimit
	}
	if limit > maxDebugFileListLimit {
		limit = maxDebugFileListLimit
	}

	var conditions []string
	var args []any

	if trimmedDebugID := strings.ToLower(strings.TrimSpace(query.DebugID)); trimmedDebugID != "" {
		conditions = append(conditions, "debug_id = ?")
		args = append(args, trimmedDebugID)
	}
	if trimmedProject := strings.TrimSpace(query.Project); trimmedProject != "" {
		projectID := s.resolveProjectID(trimmedProject)
		conditions = append(conditions, "project_id = ?")
		args = append(args, projectID)
	}
	if trimmedRelease := strings.TrimSpace(query.Release); trimmedRelease != "" {
		conditions = append(conditions, "release = ?")
		args = append(args, trimmedRelease)
	}
	if trimmedKind := strings.TrimSpace(query.ObjectKind); trimmedKind != "" {
		conditions = append(conditions, "object_kind = ?")
		args = append(args, trimmedKind)
	}
	if trimmedArch := strings.TrimSpace(query.Arch); trimmedArch != "" {
		conditions = append(conditions, "arch = ?")
		args = append(args, trimmedArch)
	}

	sqlQuery := `
		SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns
		FROM debug_files
	`
	if len(conditions) > 0 {
		sqlQuery += " WHERE " + strings.Join(conditions, " AND ")
	}
	sqlQuery += " ORDER BY uploaded_at_ns DESC, debug_id ASC LIMIT ?"
	args = append(args, limit)

	rows, err := s.metaReadDB.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("list debug_files: %w", err)
	}
	defer func() { _ = rows.Close() }()

	results := make([]model.DebugFile, 0)
	for rows.Next() {
		record, scanErr := scanDebugFileRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan debug_file: %w", scanErr)
		}
		results = append(results, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate debug_files: %w", err)
	}
	return results, nil
}

// UpsertDebugFile inserts a new debug_files row, returns an idempotent no-op when an
// identical (debug_id, original_sha256, symcache_version) already exists, rejects a
// colliding original_sha256 with ErrDebugFileConflict, or atomically replaces an older
// symcache_version.
func (s *Store) UpsertDebugFile(ctx context.Context, record model.DebugFile) (DebugFileUpsertResult, error) {
	if s.readOnly {
		return DebugFileUpsertResult{}, ErrReadOnly
	}
	if record.UploadedAt.IsZero() {
		record.UploadedAt = s.currentTimeUTC()
	} else {
		record.UploadedAt = record.UploadedAt.UTC()
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return DebugFileUpsertResult{}, fmt.Errorf("begin debug_file upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanDebugFileRow(tx.QueryRowContext(ctx, `
		SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns
		FROM debug_files
		WHERE debug_id = ?
	`, record.DebugID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return DebugFileUpsertResult{}, fmt.Errorf("lookup existing debug_file %q: %w", record.DebugID, err)
	}

	if errors.Is(err, sql.ErrNoRows) {
		if _, insertErr := tx.ExecContext(ctx, `
			INSERT INTO debug_files (
				debug_id, project_id, code_id, object_kind, arch, object_name, release,
				original_size, original_sha256, symcache_rel_path, symcache_bytes,
				symcache_version, archive_key, uploaded_at_ns
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			record.DebugID, record.ProjectID, record.CodeID, record.ObjectKind, record.Arch,
			record.ObjectName, record.Release, record.OriginalSize, record.OriginalSHA256,
			record.SymcacheRelPath, record.SymcacheBytes, record.SymcacheVersion,
			record.ArchiveKey, record.UploadedAt.UnixNano(),
		); insertErr != nil {
			return DebugFileUpsertResult{}, fmt.Errorf("insert debug_file %q: %w", record.DebugID, insertErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return DebugFileUpsertResult{}, fmt.Errorf("commit debug_file insert %q: %w", record.DebugID, commitErr)
		}
		return DebugFileUpsertResult{
			Record:  record,
			Outcome: DebugFileCreated,
		}, nil
	}

	if existing.OriginalSHA256 != record.OriginalSHA256 {
		return DebugFileUpsertResult{}, fmt.Errorf("%w: debug_id %s", ErrDebugFileConflict, record.DebugID)
	}

	if existing.SymcacheVersion > record.SymcacheVersion {
		return DebugFileUpsertResult{}, fmt.Errorf(
			"%w: debug_id %s has version %d, upload has version %d",
			ErrDebugFileVersionConflict, record.DebugID, existing.SymcacheVersion, record.SymcacheVersion,
		)
	}

	if existing.SymcacheVersion == record.SymcacheVersion {
		if commitErr := tx.Commit(); commitErr != nil {
			return DebugFileUpsertResult{}, fmt.Errorf("commit debug_file noop %q: %w", record.DebugID, commitErr)
		}
		return DebugFileUpsertResult{
			Record:  existing,
			Outcome: DebugFileExisting,
		}, nil
	}

	// existing.SymcacheVersion < record.SymcacheVersion: atomically replace row while
	// preserving provenance fields that are not superseded by a rebuild.
	archiveKey := record.ArchiveKey
	if archiveKey == "" {
		archiveKey = existing.ArchiveKey
	}
	release := record.Release
	if release == "" {
		release = existing.Release
	}
	codeID := record.CodeID
	if codeID == "" {
		codeID = existing.CodeID
	}

	updated := existing
	updated.CodeID = codeID
	updated.ObjectKind = record.ObjectKind
	updated.Arch = record.Arch
	updated.ObjectName = record.ObjectName
	updated.Release = release
	updated.OriginalSize = record.OriginalSize
	updated.SymcacheRelPath = record.SymcacheRelPath
	updated.SymcacheBytes = record.SymcacheBytes
	updated.SymcacheVersion = record.SymcacheVersion
	updated.ArchiveKey = archiveKey
	updated.UploadedAt = record.UploadedAt

	if _, updateErr := tx.ExecContext(ctx, `
		UPDATE debug_files
		SET code_id = ?, object_kind = ?, arch = ?, object_name = ?, release = ?,
		    original_size = ?, symcache_rel_path = ?, symcache_bytes = ?,
		    symcache_version = ?, archive_key = ?, uploaded_at_ns = ?
		WHERE debug_id = ?
	`,
		updated.CodeID, updated.ObjectKind, updated.Arch, updated.ObjectName, updated.Release,
		updated.OriginalSize, updated.SymcacheRelPath, updated.SymcacheBytes,
		updated.SymcacheVersion, updated.ArchiveKey, updated.UploadedAt.UnixNano(),
		updated.DebugID,
	); updateErr != nil {
		return DebugFileUpsertResult{}, fmt.Errorf("replace debug_file %q: %w", record.DebugID, updateErr)
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return DebugFileUpsertResult{}, fmt.Errorf("commit debug_file replace %q: %w", record.DebugID, commitErr)
	}
	return DebugFileUpsertResult{
		Record:          updated,
		Outcome:         DebugFileReplaced,
		PreviousRelPath: existing.SymcacheRelPath,
	}, nil
}

// ConfirmDebugFileArchive records archive_key on an existing debug_files row after
// the client confirms its direct upload to object storage.
func (s *Store) ConfirmDebugFileArchive(ctx context.Context, debugID, archiveKey string) (*model.DebugFile, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE debug_files
		SET archive_key = ?
		WHERE debug_id = ?
	`, archiveKey, debugID)
	if err != nil {
		return nil, fmt.Errorf("confirm archive_key for debug_file %q: %w", debugID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("confirm archive_key rows affected for %q: %w", debugID, err)
	}
	if affected == 0 {
		return nil, ErrNotFound
	}

	row, err := scanDebugFileRow(s.metaWriteDB.QueryRowContext(ctx, `
		SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns
		FROM debug_files
		WHERE debug_id = ?
	`, debugID))
	if err != nil {
		return nil, fmt.Errorf("reload confirmed debug_file %q: %w", debugID, err)
	}
	return &row, nil
}

// DeleteDebugFile removes a debug_files row by debug_id.
func (s *Store) DeleteDebugFile(ctx context.Context, debugID string) error {
	if s.readOnly {
		return ErrReadOnly
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := s.metaWriteDB.ExecContext(ctx, `DELETE FROM debug_files WHERE debug_id = ?`, debugID)
	if err != nil {
		return fmt.Errorf("delete debug_file %q: %w", debugID, err)
	}
	return nil
}

// RetainedEventReleases returns the distinct non-empty release strings present
// in events across all currently retained daily partitions.
func (s *Store) RetainedEventReleases(ctx context.Context) (map[string]struct{}, error) {
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}
	releases := make(map[string]struct{})
	for _, day := range days {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			rows, queryErr := db.QueryContext(ctx, `SELECT DISTINCT release FROM events WHERE release != ''`)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var release string
				if scanErr := rows.Scan(&release); scanErr != nil {
					return scanErr
				}
				releases[release] = struct{}{}
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query retained event releases in partition %q: %w", day, partErr)
		}
	}
	return releases, nil
}

// PruneDebugFiles prunes symcaches older than RetentionDays (keeping any whose release
// still has retained events) and removes orphans in both directions (rows without disk
// files and disk files without rows). It is safe to re-run.
func (s *Store) PruneDebugFiles(ctx context.Context, now time.Time) (DebugFilePruneReport, error) {
	if s.readOnly {
		return DebugFilePruneReport{}, ErrReadOnly
	}
	if now.IsZero() {
		now = s.currentTimeUTC()
	} else {
		now = now.UTC()
	}

	cutoff := now.Truncate(24*time.Hour).AddDate(0, 0, -s.cfg.RetentionDays)

	retainedReleases, err := s.RetainedEventReleases(ctx)
	if err != nil {
		return DebugFilePruneReport{}, fmt.Errorf("load retained event releases: %w", err)
	}

	s.debugFileMu.Lock()
	defer s.debugFileMu.Unlock()

	allRows, err := s.listAllDebugFiles(ctx)
	if err != nil {
		return DebugFilePruneReport{}, err
	}

	baseDir := filepath.Clean(s.cfg.DataDir)
	validRelPaths := make(map[string]struct{}, len(allRows))
	var report DebugFilePruneReport
	var errs []error

	for _, row := range allRows {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}

		fullPath, pathErr := s.resolveDebugFilePath(baseDir, row.SymcacheRelPath)
		if pathErr != nil {
			if delErr := s.DeleteDebugFile(ctx, row.DebugID); delErr != nil {
				errs = append(errs, delErr)
			} else {
				report.OrphanRowsRemoved = append(report.OrphanRowsRemoved, row.DebugID)
			}
			continue
		}

		info, statErr := os.Stat(fullPath)
		if statErr != nil || !info.Mode().IsRegular() {
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("stat symcache %q: %w", row.SymcacheRelPath, statErr))
				continue
			}
			if delErr := s.DeleteDebugFile(ctx, row.DebugID); delErr != nil {
				errs = append(errs, delErr)
			} else {
				report.OrphanRowsRemoved = append(report.OrphanRowsRemoved, row.DebugID)
			}
			continue
		}

		if row.UploadedAt.Before(cutoff) {
			if row.Release != "" {
				if _, hasEvents := retainedReleases[row.Release]; hasEvents {
					validRelPaths[filepath.ToSlash(row.SymcacheRelPath)] = struct{}{}
					report.KeptForRetainedEvents = append(report.KeptForRetainedEvents, row.DebugID)
					continue
				}
			}

			if removeErr := os.Remove(fullPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("remove expired symcache %q: %w", row.SymcacheRelPath, removeErr))
				validRelPaths[filepath.ToSlash(row.SymcacheRelPath)] = struct{}{}
				continue
			}
			if delErr := s.DeleteDebugFile(ctx, row.DebugID); delErr != nil {
				errs = append(errs, delErr)
				continue
			}
			report.ExpiredPruned = append(report.ExpiredPruned, row.DebugID)
			continue
		}

		validRelPaths[filepath.ToSlash(row.SymcacheRelPath)] = struct{}{}
	}

	symcachesDir := filepath.Join(baseDir, "symcaches")
	var subdirs []string
	walkErr := filepath.WalkDir(symcachesDir, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			if entryPath != symcachesDir {
				subdirs = append(subdirs, entryPath)
			}
			return nil
		}
		relPath, relErr := filepath.Rel(baseDir, entryPath)
		if relErr != nil {
			return relErr
		}
		normalizedRel := filepath.ToSlash(relPath)
		if _, known := validRelPaths[normalizedRel]; !known {
			if removeErr := os.Remove(entryPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("remove orphan symcache file %q: %w", normalizedRel, removeErr))
				return nil
			}
			report.OrphanFilesRemoved = append(report.OrphanFilesRemoved, normalizedRel)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("walk symcaches dir: %w", walkErr))
	}

	// Best-effort cleanup of empty shard subdirectories, deepest first.
	slices.SortFunc(subdirs, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(b, a)
	})
	for _, dir := range subdirs {
		_ = os.Remove(dir)
	}

	return report, errors.Join(errs...)
}

func (s *Store) listAllDebugFiles(ctx context.Context) ([]model.DebugFile, error) {
	if s.metaReadDB == nil {
		return nil, nil
	}
	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns
		FROM debug_files
		ORDER BY debug_id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list all debug_files: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []model.DebugFile
	for rows.Next() {
		record, scanErr := scanDebugFileRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan debug_file: %w", scanErr)
		}
		results = append(results, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate all debug_files: %w", err)
	}
	return results, nil
}

func (s *Store) resolveDebugFilePath(baseDir, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", errors.New("empty symcache_rel_path")
	}
	fullPath := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(relPath)))
	symcachesRoot := filepath.Join(baseDir, "symcaches") + string(filepath.Separator)
	if !strings.HasPrefix(fullPath, symcachesRoot) {
		return "", fmt.Errorf("invalid symcache_rel_path %q", relPath)
	}
	return fullPath, nil
}

func (s *Store) currentTimeUTC() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc().UTC()
	}
	return time.Now().UTC()
}

func scanDebugFileRow(scanner rowScanner) (model.DebugFile, error) {
	var (
		record       model.DebugFile
		uploadedAtNS int64
	)
	err := scanner.Scan(
		&record.DebugID, &record.ProjectID, &record.CodeID, &record.ObjectKind,
		&record.Arch, &record.ObjectName, &record.Release, &record.OriginalSize,
		&record.OriginalSHA256, &record.SymcacheRelPath, &record.SymcacheBytes,
		&record.SymcacheVersion, &record.ArchiveKey, &uploadedAtNS,
	)
	if err != nil {
		return model.DebugFile{}, err
	}
	record.UploadedAt = time.Unix(0, uploadedAtNS).UTC()
	return record, nil
}
