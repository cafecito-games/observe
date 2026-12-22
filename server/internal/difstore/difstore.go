// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package difstore

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

var (
	// ErrNotFound is returned when no debug file exists for a debug_id or its symcache file is missing.
	ErrNotFound = errors.New("debug file not found")

	// ErrInvalidRequest indicates missing or malformed upload metadata.
	ErrInvalidRequest = errors.New("invalid debug file upload metadata")

	// ErrInvalidSymcache indicates that uploaded symcache bytes failed symbolic/symcache validation.
	ErrInvalidSymcache = errors.New("invalid symcache payload")

	// ErrDebugIDMismatch indicates that the request debug_id disagrees with the symcache header.
	ErrDebugIDMismatch = errors.New("debug_id mismatch between request and symcache header")

	// ErrUnsupportedVersion indicates that the symcache format version is not supported by this server.
	ErrUnsupportedVersion = errors.New("unsupported symcache format version")

	// ErrPayloadTooLarge indicates that the symcache upload exceeded the configured maximum byte size.
	ErrPayloadTooLarge = errors.New("symcache upload exceeds configured maximum size")

	// ErrConflict indicates that the debug_id already exists with a different original_sha256.
	ErrConflict = errors.New("debug_id already exists with different original_sha256")

	// ErrExistingProjectScope indicates that a scoped upload is not authorized
	// for the project that owns an existing debug_id.
	ErrExistingProjectScope = errors.New("debug_id belongs to a project outside the upload credential scope")
)

// MetadataStore is the subset of storage.Store required by difstore.
type MetadataStore interface {
	DataDir() string
	WithDebugFileLock(fn func() error) error
	GetDebugFile(ctx context.Context, debugID string) (*model.DebugFile, error)
	ListDebugFiles(ctx context.Context, query model.DebugFileQuery) ([]model.DebugFile, error)
	UpsertDebugFile(ctx context.Context, record model.DebugFile) (storage.DebugFileUpsertResult, error)
	ConfirmDebugFileArchive(ctx context.Context, debugID, archiveKey string) (*model.DebugFile, error)
}

var _ MetadataStore = (*storage.Store)(nil)

// Option customizes a Store instance.
type Option func(*Store)

// WithMaxSymcacheBytes overrides the maximum accepted symcache upload size.
func WithMaxSymcacheBytes(limit int64) Option {
	return func(s *Store) {
		if limit > 0 {
			s.maxSymcacheBytes = limit
		}
	}
}

// WithClock overrides the UTC clock used for uploaded_at timestamps.
func WithClock(clock func() time.Time) Option {
	return func(s *Store) {
		if clock != nil {
			s.nowFunc = clock
		}
	}
}

// PutRequest carries client-supplied metadata for a symcache upload.
type PutRequest struct {
	ProjectID      string
	DebugID        string
	CodeID         string
	ObjectKind     string
	Arch           string
	ObjectName     string
	Release        string
	OriginalSize   int64
	OriginalSHA256 string

	// AllowedExistingProjectIDs restricts reuse or replacement of an existing
	// debug_id to these project IDs. Nil means the caller is unscoped.
	AllowedExistingProjectIDs []string
}

// PutResult reports the stored debug file metadata and whether it was newly created or replaced.
type PutResult struct {
	DebugFile model.DebugFile
	Created   bool
	Replaced  bool
}

// OpenedSymcache bundles a debug file's metadata, validated symcache.Reader, and backing file handle.
type OpenedSymcache struct {
	Meta   model.DebugFile
	Reader *symcache.Reader
	file   *os.File
}

// Close releases the underlying symcache file handle.
func (o *OpenedSymcache) Close() error {
	if o == nil || o.file == nil {
		return nil
	}
	return o.file.Close()
}

// Store manages validated symcache files on disk indexed by meta.db's debug_files table.
type Store struct {
	meta             MetadataStore
	maxSymcacheBytes int64
	nowFunc          func() time.Time
}

// New constructs a Store backed by meta.
func New(meta MetadataStore, opts ...Option) *Store {
	store := &Store{
		meta:             meta,
		maxSymcacheBytes: config.DefaultMaxSymcacheBytes,
		nowFunc:          func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(store)
		}
	}
	return store
}

// MaxSymcacheBytes returns the configured maximum upload size in bytes.
func (s *Store) MaxSymcacheBytes() int64 {
	return s.maxSymcacheBytes
}

// Put streams, validates, and atomically commits a symcache and its debug_files row.
func (s *Store) Put(ctx context.Context, req PutRequest, body io.Reader) (*PutResult, error) {
	if err := validatePutRequest(req); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, fmt.Errorf("%w: empty symcache body", ErrInvalidSymcache)
	}

	tmpDir := filepath.Join(s.meta.DataDir(), "symcaches-tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("create symcache staging dir: %w", err)
	}

	tmpFile, err := os.CreateTemp(tmpDir, "upload-*.symc")
	if err != nil {
		return nil, fmt.Errorf("create symcache staging file: %w", err)
	}
	tmpPath := tmpFile.Name()
	keepTemp := false
	defer func() {
		_ = tmpFile.Close()
		if !keepTemp {
			_ = os.Remove(tmpPath)
		}
	}()

	if chmodErr := tmpFile.Chmod(0o600); chmodErr != nil {
		return nil, fmt.Errorf("restrict staging file permissions: %w", chmodErr)
	}

	// Copy at most maxSymcacheBytes+1 bytes so oversized uploads fail 413 without buffering the whole body.
	written, copyErr := io.Copy(tmpFile, io.LimitReader(body, s.maxSymcacheBytes+1))
	if copyErr != nil {
		return nil, fmt.Errorf("read symcache upload: %w", copyErr)
	}
	if written > s.maxSymcacheBytes {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrPayloadTooLarge, s.maxSymcacheBytes)
	}

	reader, openErr := symcache.Open(tmpFile, written)
	if openErr != nil {
		var versionErr *symcache.UnsupportedVersionError
		if errors.As(openErr, &versionErr) {
			return nil, fmt.Errorf(
				"%w: uploaded symcache version %d is not supported by this server (supported version is %d); rebuild the symcache and re-upload",
				ErrUnsupportedVersion, versionErr.Found, versionErr.Supported,
			)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidSymcache, openErr)
	}

	if err := validateCacheIdentity(reader, req.DebugID, req.ObjectKind, req.Arch); err != nil {
		return nil, err
	}
	headerDebugID := req.DebugID

	if syncErr := tmpFile.Sync(); syncErr != nil {
		return nil, fmt.Errorf("sync staging symcache: %w", syncErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		return nil, fmt.Errorf("close staging symcache: %w", closeErr)
	}

	symcacheVersion := int(reader.FormatVersion())
	relPath := symcacheRelPath(headerDebugID, symcacheVersion)
	destPath, pathErr := s.resolveSymcachePath(relPath)
	if pathErr != nil {
		return nil, pathErr
	}

	var result *PutResult
	lockErr := s.meta.WithDebugFileLock(func() error {
		existing, getErr := s.meta.GetDebugFile(ctx, headerDebugID)
		if getErr != nil && !errors.Is(getErr, storage.ErrNotFound) {
			return fmt.Errorf("check existing debug_file %q: %w", headerDebugID, getErr)
		}

		if existing != nil {
			if req.AllowedExistingProjectIDs != nil && !slices.Contains(req.AllowedExistingProjectIDs, existing.ProjectID) {
				return ErrExistingProjectScope
			}
			if existing.SymcacheVersion > symcacheVersion {
				return fmt.Errorf(
					"%w: stored symcache version %d is newer than uploaded version %d; rebuild the symcache",
					ErrUnsupportedVersion, existing.SymcacheVersion, symcacheVersion,
				)
			}
			if existing.SymcacheVersion == symcacheVersion {
				existingPath, existingPathErr := s.resolveSymcachePath(existing.SymcacheRelPath)
				if existingPathErr == nil {
					identical, eqErr := symcacheFilesEqual(existingPath, tmpPath, written)
					if eqErr != nil {
						return fmt.Errorf("compare existing symcache %q: %w", existing.SymcacheRelPath, eqErr)
					}
					if identical {
						result = &PutResult{
							DebugFile: *existing,
							Created:   false,
							Replaced:  false,
						}
						return nil
					}
				}
			}
		}

		if mkdirErr := os.MkdirAll(filepath.Dir(destPath), 0o700); mkdirErr != nil {
			return fmt.Errorf("create symcache shard dir: %w", mkdirErr)
		}

		// When overwriting an existing file at destPath (same-version content
		// replacement), retain a hardlink backup in tmpDir so a failed DB upsert
		// restores the prior symcache atomically.
		var backupPath string
		if info, statErr := os.Stat(destPath); statErr == nil && info.Mode().IsRegular() {
			candidate := tmpPath + ".bak"
			if linkErr := os.Link(destPath, candidate); linkErr == nil {
				backupPath = candidate
				defer func() {
					if backupPath != "" {
						_ = os.Remove(backupPath)
					}
				}()
			} else if !errors.Is(linkErr, os.ErrNotExist) {
				return fmt.Errorf("backup existing symcache file: %w", linkErr)
			}
		}

		if renameErr := os.Rename(tmpPath, destPath); renameErr != nil {
			return fmt.Errorf("commit symcache file: %w", renameErr)
		}
		keepTemp = true

		record := model.DebugFile{
			DebugID:         headerDebugID,
			ProjectID:       req.ProjectID,
			CodeID:          req.CodeID,
			ObjectKind:      reader.ObjectKind().String(),
			Arch:            cacheArch(reader),
			ObjectName:      req.ObjectName,
			Release:         req.Release,
			OriginalSize:    req.OriginalSize,
			OriginalSHA256:  req.OriginalSHA256,
			SymcacheRelPath: relPath,
			SymcacheBytes:   written,
			SymcacheVersion: symcacheVersion,
			UploadedAt:      s.nowFunc().UTC(),
		}

		upsertRes, upsertErr := s.meta.UpsertDebugFile(ctx, record)
		if upsertErr != nil {
			if backupPath != "" {
				if restoreErr := os.Rename(backupPath, destPath); restoreErr == nil {
					backupPath = ""
				}
			} else {
				// Roll back the committed file so failure leaves neither file nor row.
				_ = os.Remove(destPath)
			}
			if errors.Is(upsertErr, storage.ErrDebugFileConflict) {
				return fmt.Errorf("%w: %v", ErrConflict, upsertErr)
			}
			if errors.Is(upsertErr, storage.ErrDebugFileVersionConflict) {
				return fmt.Errorf("%w: %v", ErrUnsupportedVersion, upsertErr)
			}
			return fmt.Errorf("commit debug_file row: %w", upsertErr)
		}

		if upsertRes.Outcome == storage.DebugFileReplaced && upsertRes.PreviousRelPath != "" && upsertRes.PreviousRelPath != relPath {
			if oldPath, oldPathErr := s.resolveSymcachePath(upsertRes.PreviousRelPath); oldPathErr == nil {
				_ = os.Remove(oldPath)
			}
		}

		result = &PutResult{
			DebugFile: upsertRes.Record,
			Created:   upsertRes.Outcome == storage.DebugFileCreated,
			Replaced:  upsertRes.Outcome == storage.DebugFileReplaced,
		}
		return nil
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return result, nil
}

// GetMetadata returns the authoritative debug-file row without requiring its
// symcache file to exist on disk.
func (s *Store) GetMetadata(ctx context.Context, debugID string) (*model.DebugFile, error) {
	record, err := s.meta.GetDebugFile(ctx, debugID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNotFound
	}
	return record, err
}

// Get returns debug file metadata if both the meta.db row and symcache file on disk exist.
func (s *Store) Get(ctx context.Context, debugID string) (*model.DebugFile, error) {
	record, err := s.meta.GetDebugFile(ctx, debugID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	fullPath, err := s.resolveSymcachePath(record.SymcacheRelPath)
	if err != nil {
		return nil, ErrNotFound
	}
	info, statErr := os.Stat(fullPath)
	if statErr != nil || !info.Mode().IsRegular() {
		return nil, ErrNotFound
	}
	return record, nil
}

// Open resolves a debug_id to its validated symcache.Reader for frame lookup.
// Never serves a half-present entry: returns ErrNotFound if either the row or disk file is absent.
func (s *Store) Open(ctx context.Context, debugID string) (*OpenedSymcache, error) {
	record, err := s.meta.GetDebugFile(ctx, debugID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	fullPath, err := s.resolveSymcachePath(record.SymcacheRelPath)
	if err != nil {
		return nil, ErrNotFound
	}

	file, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("open symcache %q: %w", record.SymcacheRelPath, err)
	}

	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat symcache %q: %w", record.SymcacheRelPath, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, ErrNotFound
	}

	reader, err := symcache.Open(file, info.Size())
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("validate symcache %q: %w", record.SymcacheRelPath, err)
	}

	// Also check the stored header before exposing it to the writer. Older
	// servers could index an unrecognized numeric kind.
	if err := validateCacheIdentity(reader, debugID, record.ObjectKind, record.Arch); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("validate symcache %q: %w", record.SymcacheRelPath, err)
	}

	return &OpenedSymcache{
		Meta:   *record,
		Reader: reader,
		file:   file,
	}, nil
}

// List returns indexed debug file records matching query.
func (s *Store) List(ctx context.Context, query model.DebugFileQuery) ([]model.DebugFile, error) {
	return s.meta.ListDebugFiles(ctx, query)
}

// ConfirmArchive records archive_key on an existing debug_files row.
func (s *Store) ConfirmArchive(ctx context.Context, debugID, archiveKey string) (*model.DebugFile, error) {
	record, err := s.meta.ConfirmDebugFileArchive(ctx, debugID, archiveKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return record, nil
}

func (s *Store) resolveSymcachePath(relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", errors.New("empty symcache relative path")
	}
	baseDir := filepath.Clean(s.meta.DataDir())
	fullPath := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(relPath)))
	symcachesRoot := filepath.Join(baseDir, "symcaches") + string(filepath.Separator)
	if !strings.HasPrefix(fullPath, symcachesRoot) {
		return "", fmt.Errorf("invalid symcache path %q", relPath)
	}
	return fullPath, nil
}

func symcacheRelPath(debugID string, formatVersion int) string {
	shard := debugID[:2]
	return filepath.ToSlash(filepath.Join("symcaches", shard, fmt.Sprintf("%s.v%d.symc", debugID, formatVersion)))
}

func cacheArch(reader *symcache.Reader) string {
	if reader.ObjectKind() == symcache.ObjectKindPE && reader.Arch() == symcache.ArchAMD64 {
		return "x86_64"
	}
	return reader.Arch().String()
}

func validateCacheIdentity(reader *symcache.Reader, debugID, kind, arch string) error {
	headerID := debugid.Format(reader.DebugID())
	if debugID != headerID {
		return fmt.Errorf("%w: request debug_id %q disagrees with symcache header debug_id %q", ErrDebugIDMismatch, debugID, headerID)
	}

	headerKind := reader.ObjectKind().String()
	if _, ok := symcache.ParseObjectKind(headerKind); !ok {
		return fmt.Errorf("%w: unsupported symcache object_kind %q", ErrInvalidSymcache, headerKind)
	}
	if _, ok := symcache.ParseArch(reader.Arch().String()); !ok {
		return fmt.Errorf("%w: unsupported symcache arch %q", ErrInvalidSymcache, reader.Arch())
	}
	if reader.ObjectKind() == symcache.ObjectKindPE {
		if reader.Arch() != symcache.ArchAMD64 || reader.DebugID() == ([debugid.ByteLen]byte{}) {
			return fmt.Errorf("%w: PE requires x86_64 and a nonzero debug_id", ErrInvalidSymcache)
		}
	}
	if kind != "" && kind != headerKind {
		return fmt.Errorf("%w: request object_kind %q disagrees with symcache header object_kind %q", ErrInvalidRequest, kind, headerKind)
	}
	if arch != "" && arch != cacheArch(reader) && arch != reader.Arch().String() {
		return fmt.Errorf("%w: request arch %q disagrees with symcache header arch %q", ErrInvalidRequest, arch, cacheArch(reader))
	}
	return nil
}

func validatePutRequest(req PutRequest) error {
	if strings.TrimSpace(req.ProjectID) == "" {
		return fmt.Errorf("%w: project is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.DebugID) == "" {
		return fmt.Errorf("%w: debug_id is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.ObjectName) == "" {
		return fmt.Errorf("%w: object_name is required", ErrInvalidRequest)
	}
	if req.OriginalSize < 0 {
		return fmt.Errorf("%w: original_size must be non-negative", ErrInvalidRequest)
	}
	if !isValidLowercaseSHA256(req.OriginalSHA256) {
		return fmt.Errorf("%w: original_sha256 must be a 64-character lowercase hex string", ErrInvalidRequest)
	}
	return nil
}

func symcacheFilesEqual(existingPath, stagedPath string, stagedSize int64) (bool, error) {
	info, err := os.Stat(existingPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != stagedSize {
		return false, nil
	}

	existingFile, err := os.Open(existingPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = existingFile.Close() }()

	stagedFile, err := os.Open(stagedPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = stagedFile.Close() }()

	const bufSize = 32 * 1024
	existingBuf := make([]byte, bufSize)
	stagedBuf := make([]byte, bufSize)
	for {
		n1, err1 := io.ReadFull(existingFile, existingBuf)
		n2, err2 := io.ReadFull(stagedFile, stagedBuf)

		eof1 := errors.Is(err1, io.EOF) || errors.Is(err1, io.ErrUnexpectedEOF)
		eof2 := errors.Is(err2, io.EOF) || errors.Is(err2, io.ErrUnexpectedEOF)
		if err1 != nil && !eof1 {
			return false, err1
		}
		if err2 != nil && !eof2 {
			return false, err2
		}
		if n1 != n2 || !bytes.Equal(existingBuf[:n1], stagedBuf[:n2]) {
			return false, nil
		}
		if eof1 && eof2 {
			return true, nil
		}
		if eof1 != eof2 {
			return false, nil
		}
	}
}

func isValidLowercaseSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	if value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
