// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package checkpoint persists log tailer byte offsets keyed by content
// fingerprint and file size using atomic temporary-file replacement.
package checkpoint

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// SchemaVersion is the current on-disk checkpoint JSON schema version.
const SchemaVersion = 1

// Store persists log tailing byte offsets keyed by content-fingerprint identity.
type Store interface {
	Offset(Identity) (int64, bool)
	Record(Identity, int64)
	Save() error
	Prune(seen []Identity)
}

// Option configures a FileStore opened with Open.
type Option func(*storeOptions)

type storeOptions struct {
	warn func(string)
	ops  fsOps
	now  func() time.Time
}

// WithWarnFunc sets a callback invoked for non-fatal warnings emitted during
// Open (such as corrupt checkpoint recovery or fingerprint_bytes mismatch).
// If not provided, warnings are written to os.Stderr.
func WithWarnFunc(fn func(string)) Option {
	return func(opts *storeOptions) {
		opts.warn = fn
	}
}

type tempFile interface {
	Name() string
	Write(p []byte) (int, error)
	Sync() error
	Close() error
}

type fsOps struct {
	createTemp func(dir, pattern string) (tempFile, error)
	rename     func(oldPath, newPath string) error
	remove     func(name string) error
	syncDir    func(dir string) error
}

func defaultFSOps() fsOps {
	return fsOps{
		createTemp: func(dir, pattern string) (tempFile, error) {
			return os.CreateTemp(dir, pattern)
		},
		rename:  os.Rename,
		remove:  os.Remove,
		syncDir: syncDirectory,
	}
}

func syncDirectory(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	syncErr := handle.Sync()
	closeErr := handle.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

type entryKey struct {
	fingerprint string
	size        int64
}

type entryState struct {
	offset     int64
	anchorHash string
}

type persistedState struct {
	Version          int              `json:"version"`
	FingerprintBytes int              `json:"fingerprint_bytes"`
	Entries          []persistedEntry `json:"entries"`
}

type persistedEntry struct {
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
	Offset      int64  `json:"offset"`
	AnchorHash  string `json:"anchor_hash,omitempty"`
}

// FileStore is a concurrency-safe, JSON-backed Store that persists checkpoints
// atomically using a temporary file in the same directory, fsync, rename, and
// directory fsync.
type FileStore struct {
	path             string
	fingerprintBytes int
	ops              fsOps
	now              func() time.Time

	mu       sync.RWMutex
	entries  map[entryKey]entryState
	warnings []string

	// saveMu serializes Save calls so concurrent saves cannot race on rename
	// and overwrite newer state with an older snapshot.
	saveMu sync.Mutex
}

var _ Store = (*FileStore)(nil)

// Open loads an existing checkpoint file from path or initializes an empty
// FileStore if path does not exist.
//
// An absent checkpoint file is treated as a clean first run with no error and
// no warning. An unreadable, malformed, unknown-version, or mismatched
// fingerprint_bytes checkpoint file is renamed aside for diagnosis (best
// effort), a warning is emitted, and an empty store is returned so startup
// proceeds safely.
func Open(path string, fingerprintBytes int, opts ...Option) (*FileStore, error) {
	trimmedPath := strings.TrimSpace(path)
	if trimmedPath == "" {
		return nil, errors.New("checkpoint: path must not be empty")
	}
	if fingerprintBytes <= 0 {
		return nil, fmt.Errorf("checkpoint: fingerprint_bytes must be greater than 0, got %d", fingerprintBytes)
	}

	cfg := storeOptions{
		warn: func(message string) {
			_, _ = fmt.Fprintf(os.Stderr, "warning: checkpoint: %s\n", message)
		},
		ops: defaultFSOps(),
		now: time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	store := &FileStore{
		path:             trimmedPath,
		fingerprintBytes: fingerprintBytes,
		ops:              cfg.ops,
		now:              cfg.now,
		entries:          make(map[entryKey]entryState),
	}

	emitWarning := func(message string) {
		store.warnings = append(store.warnings, message)
		if cfg.warn != nil {
			cfg.warn(message)
		}
	}

	data, err := os.ReadFile(trimmedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		backupPath, renameErr := store.renameAside()
		if renameErr != nil {
			emitWarning(fmt.Sprintf("failed to read %q (%v) and failed to rename aside (%v); starting with empty store", trimmedPath, err, renameErr))
		} else {
			emitWarning(fmt.Sprintf("failed to read %q (%v); preserved aside at %q and starting with empty store", trimmedPath, err, backupPath))
		}
		return store, nil
	}

	entries, parseErr := decodePersistedState(data, fingerprintBytes)
	if parseErr != nil {
		backupPath, renameErr := store.renameAside()
		if renameErr != nil {
			emitWarning(fmt.Sprintf("invalid checkpoint %q (%v) and failed to rename aside (%v); starting with empty store", trimmedPath, parseErr, renameErr))
		} else {
			emitWarning(fmt.Sprintf("invalid checkpoint %q (%v); preserved aside at %q and starting with empty store", trimmedPath, parseErr, backupPath))
		}
		return store, nil
	}

	store.entries = entries
	return store, nil
}

func decodePersistedState(data []byte, expectedFingerprintBytes int) (map[entryKey]entryState, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("checkpoint file is empty")
	}

	var state persistedState
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return nil, fmt.Errorf("malformed JSON: %w", err)
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON data")
		}
		return nil, fmt.Errorf("malformed trailing JSON: %w", err)
	}

	if state.Version != SchemaVersion {
		return nil, fmt.Errorf("unsupported schema version %d (expected %d)", state.Version, SchemaVersion)
	}
	if state.FingerprintBytes <= 0 {
		return nil, fmt.Errorf("invalid fingerprint_bytes %d", state.FingerprintBytes)
	}
	if state.FingerprintBytes != expectedFingerprintBytes {
		return nil, fmt.Errorf("fingerprint_bytes mismatch: persisted %d, configured %d", state.FingerprintBytes, expectedFingerprintBytes)
	}
	if state.Entries == nil {
		return nil, errors.New("missing entries list")
	}

	entries := make(map[entryKey]entryState, len(state.Entries))
	for _, entry := range state.Entries {
		if strings.TrimSpace(entry.Fingerprint) == "" {
			return nil, errors.New("empty fingerprint")
		}
		decoded, err := hex.DecodeString(entry.Fingerprint)
		if err != nil || len(decoded) != sha256.Size {
			return nil, fmt.Errorf("invalid fingerprint %q", entry.Fingerprint)
		}
		if entry.Size < 0 {
			return nil, fmt.Errorf("negative size %d for fingerprint %q", entry.Size, entry.Fingerprint)
		}
		if entry.Offset < 0 {
			return nil, fmt.Errorf("negative offset %d for fingerprint %q", entry.Offset, entry.Fingerprint)
		}
		if entry.AnchorHash != "" {
			decodedAnchor, anchorErr := hex.DecodeString(entry.AnchorHash)
			if anchorErr != nil || len(decodedAnchor) != sha256.Size {
				return nil, fmt.Errorf("invalid anchor_hash %q for fingerprint %q", entry.AnchorHash, entry.Fingerprint)
			}
		}
		key := entryKey{fingerprint: entry.Fingerprint, size: entry.Size}
		if _, duplicate := entries[key]; duplicate {
			return nil, fmt.Errorf("duplicate entry for fingerprint %q and size %d", entry.Fingerprint, entry.Size)
		}
		entries[key] = entryState{
			offset:     entry.Offset,
			anchorHash: entry.AnchorHash,
		}
	}

	return entries, nil
}

func (s *FileStore) renameAside() (string, error) {
	timestamp := s.now().UTC().Format("20060102T150405.000000000Z")
	backupPath := fmt.Sprintf("%s.corrupt.%s", s.path, timestamp)
	if err := s.ops.rename(s.path, backupPath); err != nil {
		return "", err
	}
	return backupPath, nil
}

// Offset returns the stored byte offset for the exact (Fingerprint, Size)
// identity, if present. Non-exact size matches fail closed and return (0, false)
// so a replacement file sharing an opening prefix can never inherit another
// file's offset and silently skip log records.
//
// Callers that have the file path available should use OffsetForFile to also
// support content-verified resume when a tracked file grew while scout was
// stopped.
func (s *FileStore) Offset(id Identity) (int64, bool) {
	if id.Fingerprint == "" || id.Size < 0 {
		return 0, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.entries[entryKey{fingerprint: id.Fingerprint, size: id.Size}]
	if !ok {
		return 0, false
	}
	return entry.offset, true
}

// OffsetForFile returns the stored byte offset for id at path.
//
// An exact (Fingerprint, Size) match is always checked first; when that entry
// carries a full-prefix content anchor hash, OffsetForFile verifies bytes
// [0, offset) before resuming so a same-prefix, same-size replacement file
// never inherits a stale checkpoint. If the file grew while scout was stopped
// (id.Size > stored size), OffsetForFile checks stored entries with the same
// Fingerprint that carry a full-prefix content anchor hash covering
// [0, offset), verifying every byte that would be skipped before resuming. Any
// replacement file that differs anywhere in [0, offset) fails the anchor check
// and returns (0, false) so no records are silently skipped.
func (s *FileStore) OffsetForFile(path string, id Identity) (int64, bool) {
	if id.Fingerprint == "" || id.Size < 0 {
		return 0, false
	}

	if strings.TrimSpace(path) == "" {
		return s.OffsetForOpenFile(nil, id)
	}

	file, err := os.Open(path)
	if err != nil {
		return s.OffsetForOpenFile(nil, id)
	}
	defer func() {
		_ = file.Close()
	}()
	return s.OffsetForOpenFile(file, id)
}

// OffsetForOpenFile returns the stored byte offset for id verified directly
// against an already-open file descriptor without reopening its pathname or
// mutating its seek offset.
//
// An exact (Fingerprint, Size) match is always checked first; when that entry
// carries a full-prefix content anchor hash, OffsetForOpenFile verifies bytes
// [0, offset) on file before resuming so a same-prefix, same-size replacement
// file never inherits a stale checkpoint and a concurrent rotation of the
// pathname cannot cause a false mismatch or replay. If the file grew while
// scout was stopped (id.Size > stored size), OffsetForOpenFile checks stored
// entries with the same Fingerprint that carry a full-prefix content anchor
// hash covering [0, offset).
func (s *FileStore) OffsetForOpenFile(file *os.File, id Identity) (int64, bool) {
	if id.Fingerprint == "" || id.Size < 0 {
		return 0, false
	}

	s.mu.RLock()
	if entry, ok := s.entries[entryKey{fingerprint: id.Fingerprint, size: id.Size}]; ok {
		s.mu.RUnlock()
		if entry.anchorHash == "" {
			return entry.offset, true
		}
		if entry.offset <= 0 || file == nil {
			return 0, false
		}
		hash, ok := computeAnchorHashFromOpenFile(file, id.Fingerprint, entry.offset, s.fingerprintBytes)
		if ok && hash == entry.anchorHash {
			return entry.offset, true
		}
		return 0, false
	}

	var candidates []entryState
	for key, entry := range s.entries {
		if key.fingerprint != id.Fingerprint {
			continue
		}
		if entry.anchorHash == "" || key.size > id.Size || entry.offset <= 0 || entry.offset > id.Size {
			continue
		}
		candidates = append(candidates, entry)
	}
	s.mu.RUnlock()

	if len(candidates) == 0 || file == nil {
		return 0, false
	}

	// Prefer the highest verified offset if multiple historical sizes exist.
	slices.SortFunc(candidates, func(a, b entryState) int {
		return cmp.Compare(b.offset, a.offset)
	})

	for _, candidate := range candidates {
		hash, ok := computeAnchorHashFromOpenFile(file, id.Fingerprint, candidate.offset, s.fingerprintBytes)
		if ok && hash == candidate.anchorHash {
			return candidate.offset, true
		}
	}
	return 0, false
}

// Record stores offset for id in memory. Changes are persisted to disk when
// Save is called. Empty identities and negative sizes or offsets are ignored.
func (s *FileStore) Record(id Identity, offset int64) {
	if id.Fingerprint == "" || id.Size < 0 || offset < 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := entryKey{fingerprint: id.Fingerprint, size: id.Size}
	existing := s.entries[key]
	if existing.offset == offset {
		return
	}
	s.entries[key] = entryState{offset: offset}
}

// RecordWithAnchor stores offset for id along with a caller-supplied full-prefix
// SHA-256 hex digest covering bytes [0, offset) read directly from the open
// file handle. Invalid or empty anchor hashes are ignored (stored without an
// anchor so OffsetForFile will require an exact size match).
func (s *FileStore) RecordWithAnchor(id Identity, offset int64, anchorHash string) {
	if id.Fingerprint == "" || id.Size < 0 || offset < 0 {
		return
	}

	validAnchor := ""
	if offset > 0 && anchorHash != "" {
		if decoded, err := hex.DecodeString(anchorHash); err == nil && len(decoded) == sha256.Size {
			validAnchor = anchorHash
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries[entryKey{fingerprint: id.Fingerprint, size: id.Size}] = entryState{
		offset:     offset,
		anchorHash: validAnchor,
	}
}

// RecordForFile stores offset for id along with a full-prefix content anchor
// hash computed from path over [0, offset) after confirming path still matches
// id.Fingerprint. This enables OffsetForFile to resume safely across restarts
// when a file grows while rejecting any replacement file that differs anywhere
// in [0, offset).
func (s *FileStore) RecordForFile(path string, id Identity, offset int64) {
	if id.Fingerprint == "" || id.Size < 0 || offset < 0 {
		return
	}

	var anchorHash string
	if offset > 0 && strings.TrimSpace(path) != "" {
		if hash, ok := computeAnchorHash(path, id.Fingerprint, offset, s.fingerprintBytes); ok {
			anchorHash = hash
		}
	}

	s.RecordWithAnchor(id, offset, anchorHash)
}

// computeAnchorHash verifies in a single sequential pass that path is a regular
// file whose opening fingerprintBytes hash to expectedFingerprint, and returns
// the SHA-256 hex digest of every byte in [0, offset).
func computeAnchorHash(path, expectedFingerprint string, offset int64, fingerprintBytes int) (string, bool) {
	if offset <= 0 || fingerprintBytes <= 0 || expectedFingerprint == "" {
		return "", false
	}

	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() {
		_ = file.Close()
	}()

	return computeAnchorHashFromOpenFile(file, expectedFingerprint, offset, fingerprintBytes)
}

// computeAnchorHashFromOpenFile verifies in a single sequential pass via
// ReadAt (preserving file's seek offset) that file is a regular file whose
// opening fingerprintBytes hash to expectedFingerprint, and returns the SHA-256
// hex digest of every byte in [0, offset).
func computeAnchorHashFromOpenFile(file *os.File, expectedFingerprint string, offset int64, fingerprintBytes int) (string, bool) {
	if file == nil || offset <= 0 || fingerprintBytes <= 0 || expectedFingerprint == "" {
		return "", false
	}

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	fpLen := int64(fingerprintBytes)
	if info.Size() < fpLen || info.Size() < offset {
		return "", false
	}

	section := io.NewSectionReader(file, 0, max(fpLen, offset))
	prefixHasher := sha256.New()
	anchorHasher := sha256.New()
	both := io.MultiWriter(prefixHasher, anchorHasher)

	sharedLen := min(fpLen, offset)
	if copied, err := io.CopyN(both, section, sharedLen); err != nil || copied != sharedLen {
		return "", false
	}
	if fpLen > offset {
		rem := fpLen - offset
		if copied, err := io.CopyN(prefixHasher, section, rem); err != nil || copied != rem {
			return "", false
		}
	}
	if hex.EncodeToString(prefixHasher.Sum(nil)) != expectedFingerprint {
		return "", false
	}
	if offset > fpLen {
		rem := offset - fpLen
		if copied, err := io.CopyN(anchorHasher, section, rem); err != nil || copied != rem {
			return "", false
		}
	}
	return hex.EncodeToString(anchorHasher.Sum(nil)), true
}

// Prune removes stored identities whose exact (Fingerprint, Size) pair is not
// present in seen.
//
// Callers must only invoke Prune when the scan was complete; if a transient
// error prevented identifying one or more files, use PruneIfComplete or skip
// pruning for that scan so present files are not dropped.
func (s *FileStore) Prune(seen []Identity) {
	seenExact := make(map[entryKey]struct{}, len(seen))
	for _, id := range seen {
		if id.Fingerprint != "" && id.Size >= 0 {
			seenExact[entryKey{fingerprint: id.Fingerprint, size: id.Size}] = struct{}{}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for key := range s.entries {
		if _, exact := seenExact[key]; !exact {
			delete(s.entries, key)
		}
	}
}

// PruneIfComplete prunes stored identities not in seen only when hadScanErrors
// is false. It returns true if pruning ran and false if pruning was skipped
// because of transient scan errors.
func (s *FileStore) PruneIfComplete(seen []Identity, hadScanErrors bool) bool {
	if hadScanErrors {
		return false
	}
	s.Prune(seen)
	return true
}

// Warnings returns a copy of any non-fatal warnings emitted during Open.
func (s *FileStore) Warnings() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return slices.Clone(s.warnings)
}

// Len returns the number of identities currently held in the store.
func (s *FileStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.entries)
}

// Save atomically persists the current store state to disk.
//
// It writes JSON to a temporary file in the same directory as the target,
// fsyncs the temporary file, closes it, renames it over the target path, and
// fsyncs the containing directory. If any step before rename fails, the
// temporary file is removed and the previous checkpoint file remains intact.
func (s *FileStore) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	snapshot := s.snapshot()
	payload, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("checkpoint: marshal state: %w", err)
	}
	payload = append(payload, '\n')

	dir := filepath.Dir(s.path)
	pattern := fmt.Sprintf(".%s.*.tmp", filepath.Base(s.path))

	tmpFile, err := s.ops.createTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("checkpoint: create temp file in %q: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTemp := true
	defer func() {
		if cleanupTemp {
			_ = s.ops.remove(tmpPath)
		}
	}()

	if written, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("checkpoint: write temp file %q: %w", tmpPath, err)
	} else if written != len(payload) {
		_ = tmpFile.Close()
		return fmt.Errorf("checkpoint: short write to temp file %q: %w", tmpPath, io.ErrShortWrite)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("checkpoint: fsync temp file %q: %w", tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("checkpoint: close temp file %q: %w", tmpPath, err)
	}

	if err := s.ops.rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("checkpoint: rename %q to %q: %w", tmpPath, s.path, err)
	}
	cleanupTemp = false

	if err := s.ops.syncDir(dir); err != nil {
		return fmt.Errorf("checkpoint: fsync directory %q: %w", dir, err)
	}
	return nil
}

func (s *FileStore) snapshot() persistedState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]persistedEntry, 0, len(s.entries))
	for key, entry := range s.entries {
		entries = append(entries, persistedEntry{
			Fingerprint: key.fingerprint,
			Size:        key.size,
			Offset:      entry.offset,
			AnchorHash:  entry.anchorHash,
		})
	}
	slices.SortFunc(entries, func(a, b persistedEntry) int {
		if c := cmp.Compare(a.Fingerprint, b.Fingerprint); c != 0 {
			return c
		}
		return cmp.Compare(a.Size, b.Size)
	})
	return persistedState{
		Version:          SchemaVersion,
		FingerprintBytes: s.fingerprintBytes,
		Entries:          entries,
	}
}
