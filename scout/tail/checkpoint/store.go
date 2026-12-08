// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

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

type persistedState struct {
	Version          int              `json:"version"`
	FingerprintBytes int              `json:"fingerprint_bytes"`
	Entries          []persistedEntry `json:"entries"`
}

type persistedEntry struct {
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
	Offset      int64  `json:"offset"`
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
	entries  map[entryKey]int64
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
		entries:          make(map[entryKey]int64),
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

func decodePersistedState(data []byte, expectedFingerprintBytes int) (map[entryKey]int64, error) {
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

	entries := make(map[entryKey]int64, len(state.Entries))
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
		key := entryKey{fingerprint: entry.Fingerprint, size: entry.Size}
		if _, duplicate := entries[key]; duplicate {
			return nil, fmt.Errorf("duplicate entry for fingerprint %q and size %d", entry.Fingerprint, entry.Size)
		}
		entries[key] = entry.Offset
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

// Offset returns the stored byte offset for id, if present.
//
// Lookup matches the exact (Fingerprint, Size) pair first so two files sharing
// an opening prefix with different sizes keep independent offsets. When no
// exact size match exists, Offset falls back to the unique stored entry with
// the same Fingerprint so appended or truncated files resume cleanly without
// risking cross-file offset confusion when multiple files share a prefix.
//
// Callers should check id.Truncated(offset) (or offset > id.Size) to detect
// file truncation and reset to 0 when appropriate.
func (s *FileStore) Offset(id Identity) (int64, bool) {
	if id.Fingerprint == "" || id.Size < 0 {
		return 0, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if offset, ok := s.entries[entryKey{fingerprint: id.Fingerprint, size: id.Size}]; ok {
		return offset, true
	}

	var (
		matchedOffset int64
		matchCount    int
	)
	for key, offset := range s.entries {
		if key.fingerprint == id.Fingerprint {
			matchedOffset = offset
			matchCount++
			if matchCount > 1 {
				return 0, false
			}
		}
	}
	if matchCount == 1 {
		return matchedOffset, true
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

	s.entries[entryKey{fingerprint: id.Fingerprint, size: id.Size}] = offset
}

// Prune removes stored identities that are not present in seen.
//
// Entries matching an exact (Fingerprint, Size) in seen are retained. When a
// seen identity has no exact match yet (for example, a file grew before its
// updated offset was recorded) and exactly one stored entry shares its
// Fingerprint, that unambiguous predecessor entry is retained as well.
//
// Callers must only invoke Prune when the scan was complete; if a transient
// error prevented identifying one or more files, use PruneIfComplete or skip
// pruning for that scan so present files are not dropped.
func (s *FileStore) Prune(seen []Identity) {
	seenExact := make(map[entryKey]struct{}, len(seen))
	seenFingerprints := make(map[string]struct{}, len(seen))
	for _, id := range seen {
		if id.Fingerprint != "" && id.Size >= 0 {
			seenExact[entryKey{fingerprint: id.Fingerprint, size: id.Size}] = struct{}{}
			seenFingerprints[id.Fingerprint] = struct{}{}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fingerprintCounts := make(map[string]int, len(s.entries))
	for key := range s.entries {
		fingerprintCounts[key.fingerprint]++
	}

	for key := range s.entries {
		if _, exact := seenExact[key]; exact {
			continue
		}
		if _, seenFP := seenFingerprints[key.fingerprint]; seenFP && fingerprintCounts[key.fingerprint] == 1 {
			continue
		}
		delete(s.entries, key)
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
	for key, offset := range s.entries {
		entries = append(entries, persistedEntry{
			Fingerprint: key.fingerprint,
			Size:        key.size,
			Offset:      offset,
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
