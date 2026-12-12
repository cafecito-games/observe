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

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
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
	row, err := getDebugFile(ctx, s.metaReadDB, debugID)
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

	b := sq.Select(`debug_id, project_id, code_id, object_kind, arch, object_name, release,
		       original_size, original_sha256, symcache_rel_path, symcache_bytes,
		       symcache_version, archive_key, uploaded_at_ns`).From("debug_files")

	if trimmedDebugID := strings.ToLower(strings.TrimSpace(query.DebugID)); trimmedDebugID != "" {
		b = b.Where("debug_id = ?", trimmedDebugID)
	}
	if trimmedProject := strings.TrimSpace(query.Project); trimmedProject != "" {
		projectID := s.resolveProjectID(trimmedProject)
		b = b.Where("project_id = ?", projectID)
	}
	if trimmedRelease := strings.TrimSpace(query.Release); trimmedRelease != "" {
		b = b.Where("release = ?", trimmedRelease)
	}
	if trimmedKind := strings.TrimSpace(query.ObjectKind); trimmedKind != "" {
		b = b.Where("object_kind = ?", trimmedKind)
	}
	if trimmedArch := strings.TrimSpace(query.Arch); trimmedArch != "" {
		b = b.Where("arch = ?", trimmedArch)
	}

	rows, err := queryRows(ctx, s.metaReadDB, b.OrderBy("uploaded_at_ns DESC, debug_id ASC").Suffix("LIMIT ?", limit))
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

// UpsertDebugFile inserts a new debug_files row, rejects a downgrade to an older
// symcache_version with ErrDebugFileVersionConflict, or atomically replaces an
// existing row whose symcache_version is less than or equal to the incoming record.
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

	existing, err := getDebugFile(ctx, tx, record.DebugID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return DebugFileUpsertResult{}, fmt.Errorf("lookup existing debug_file %q: %w", record.DebugID, err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if _, insertErr := metadb.New(tx).InsertDebugFile(ctx, metadb.InsertDebugFileParams{
			DebugID:         record.DebugID,
			ProjectID:       record.ProjectID,
			CodeID:          record.CodeID,
			ObjectKind:      record.ObjectKind,
			Arch:            record.Arch,
			ObjectName:      record.ObjectName,
			Release:         record.Release,
			OriginalSize:    record.OriginalSize,
			OriginalSha256:  record.OriginalSHA256,
			SymcacheRelPath: record.SymcacheRelPath,
			SymcacheBytes:   record.SymcacheBytes,
			SymcacheVersion: int64(record.SymcacheVersion),
			ArchiveKey:      record.ArchiveKey,
			UploadedAtNs:    record.UploadedAt.UnixNano(),
		}); insertErr != nil {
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

	if existing.SymcacheVersion > record.SymcacheVersion {
		return DebugFileUpsertResult{}, fmt.Errorf(
			"%w: debug_id %s has version %d, upload has version %d",
			ErrDebugFileVersionConflict, record.DebugID, existing.SymcacheVersion, record.SymcacheVersion,
		)
	}

	// existing.SymcacheVersion <= record.SymcacheVersion: atomically replace row while
	// preserving project ownership and provenance fields that are not superseded.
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
	updated.OriginalSHA256 = record.OriginalSHA256
	updated.SymcacheRelPath = record.SymcacheRelPath
	updated.SymcacheBytes = record.SymcacheBytes
	updated.SymcacheVersion = record.SymcacheVersion
	updated.ArchiveKey = archiveKey
	updated.UploadedAt = record.UploadedAt

	if _, updateErr := metadb.New(tx).UpdateDebugFile(ctx, metadb.UpdateDebugFileParams{
		CodeID:          updated.CodeID,
		ObjectKind:      updated.ObjectKind,
		Arch:            updated.Arch,
		ObjectName:      updated.ObjectName,
		Release:         updated.Release,
		OriginalSize:    updated.OriginalSize,
		OriginalSha256:  updated.OriginalSHA256,
		SymcacheRelPath: updated.SymcacheRelPath,
		SymcacheBytes:   updated.SymcacheBytes,
		SymcacheVersion: int64(updated.SymcacheVersion),
		ArchiveKey:      updated.ArchiveKey,
		UploadedAtNs:    updated.UploadedAt.UnixNano(),
		DebugID:         updated.DebugID,
	}); updateErr != nil {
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

	result, err := metadb.New(s.metaWriteDB).ConfirmDebugFileArchive(ctx, metadb.ConfirmDebugFileArchiveParams{
		ArchiveKey: archiveKey,
		DebugID:    debugID,
	})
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

	row, err := getDebugFile(ctx, s.metaWriteDB, debugID)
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

	_, err := metadb.New(s.metaWriteDB).DeleteDebugFile(ctx, debugID)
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
			rows, queryErr := partitiondb.New(db).RetainedEventReleases(ctx)
			if queryErr != nil {
				return queryErr
			}
			for _, release := range rows {
				releases[release] = struct{}{}
			}
			return nil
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
	rows, err := metadb.New(s.metaReadDB).ListAllDebugFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list all debug_files: %w", err)
	}
	var results []model.DebugFile
	for _, row := range rows {
		results = append(results, debugFileFromRow(row))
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

func getDebugFile(ctx context.Context, db metadb.DBTX, id string) (model.DebugFile, error) {
	row, err := metadb.New(db).GetDebugFile(ctx, id)
	if err != nil {
		return model.DebugFile{}, err
	}
	return debugFileFromRow(row), nil
}

func debugFileFromRow(row metadb.DebugFile) model.DebugFile {
	return model.DebugFile{
		DebugID: row.DebugID, ProjectID: row.ProjectID, CodeID: row.CodeID, ObjectKind: row.ObjectKind,
		Arch: row.Arch, ObjectName: row.ObjectName, Release: row.Release, OriginalSize: row.OriginalSize,
		OriginalSHA256: row.OriginalSha256, SymcacheRelPath: row.SymcacheRelPath, SymcacheBytes: row.SymcacheBytes,
		SymcacheVersion: int(row.SymcacheVersion), ArchiveKey: row.ArchiveKey, UploadedAt: time.Unix(0, row.UploadedAtNs).UTC(),
	}
}

func scanDebugFileRow(scanner *sql.Rows) (model.DebugFile, error) {
	var row metadb.DebugFile
	if err := scanner.Scan(&row.DebugID, &row.ProjectID, &row.CodeID, &row.ObjectKind,
		&row.Arch, &row.ObjectName, &row.Release, &row.OriginalSize,
		&row.OriginalSha256, &row.SymcacheRelPath, &row.SymcacheBytes,
		&row.SymcacheVersion, &row.ArchiveKey, &row.UploadedAtNs); err != nil {
		return model.DebugFile{}, err
	}
	return debugFileFromRow(row), nil
}
