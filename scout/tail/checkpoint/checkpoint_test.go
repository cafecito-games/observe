// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const testFingerprintBytes = 1024

func makeContent(seed string, length int) []byte {
	var buf bytes.Buffer
	buf.Grow(length)
	for i := 0; buf.Len() < length; i++ {
		_, _ = fmt.Fprintf(&buf, "%s-line-%06d\n", seed, i)
	}
	return buf.Bytes()[:length]
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func appendFile(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open %q for append: %v", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			t.Fatalf("close %q: %v", path, closeErr)
		}
	}()
	if _, err := f.Write(data); err != nil {
		t.Fatalf("append %q: %v", path, err)
	}
}

func TestSuccessRoundTripAndIdempotentSave(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, logPath, makeContent("alpha", 2048))

	id1, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true for file >= fingerprintBytes")
	}

	// Repeated calls return equal identities.
	id2, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Identify second call: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true on second call")
	}
	if id1 != id2 {
		t.Fatalf("expected equal identities, got %+v vs %+v", id1, id2)
	}

	var warnings []string
	store, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		warnings = append(warnings, msg)
	}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings on absent file, got %v", warnings)
	}

	store.Record(id1, 1536)
	if err := store.Save(); err != nil {
		t.Fatalf("Save first: %v", err)
	}
	firstBytes, err := os.ReadFile(checkpointPath)
	if err != nil {
		t.Fatalf("read first checkpoint: %v", err)
	}

	// Saving the same state twice is idempotent.
	if err := store.Save(); err != nil {
		t.Fatalf("Save second: %v", err)
	}
	secondBytes, err := os.ReadFile(checkpointPath)
	if err != nil {
		t.Fatalf("read second checkpoint: %v", err)
	}
	if !bytes.Equal(firstBytes, secondBytes) {
		t.Fatalf("expected idempotent Save bytes to match:\nfirst:\n%s\nsecond:\n%s", firstBytes, secondBytes)
	}

	// Reload in a new store (simulating scout restart).
	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}

	idAfterRestart, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify after restart: ok=%v err=%v", ok, err)
	}
	if idAfterRestart != id1 {
		t.Fatalf("identity changed across restart: %+v vs %+v", idAfterRestart, id1)
	}

	offset, found := reloaded.Offset(idAfterRestart)
	if !found {
		t.Fatal("expected offset to be found after reload")
	}
	if offset != 1536 {
		t.Fatalf("expected offset 1536, got %d", offset)
	}
}

func TestSamePrefixDifferentSizesProduceDifferentIdentities(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")
	prefix := makeContent("shared-banner", testFingerprintBytes)

	fileA := filepath.Join(dir, "a.log")
	fileB := filepath.Join(dir, "b.log")
	fileC := filepath.Join(dir, "c.log")
	writeFile(t, fileA, append(bytes.Clone(prefix), makeContent("tail-a", 5000-testFingerprintBytes)...))
	writeFile(t, fileB, append(bytes.Clone(prefix), makeContent("tail-b", 4000-testFingerprintBytes)...))
	writeFile(t, fileC, append(bytes.Clone(prefix), makeContent("tail-c", 6000-testFingerprintBytes)...))

	idA, okA, err := Identify(fileA, testFingerprintBytes)
	if err != nil || !okA {
		t.Fatalf("Identify fileA: ok=%v err=%v", okA, err)
	}
	idB, okB, err := Identify(fileB, testFingerprintBytes)
	if err != nil || !okB {
		t.Fatalf("Identify fileB: ok=%v err=%v", okB, err)
	}
	idC, okC, err := Identify(fileC, testFingerprintBytes)
	if err != nil || !okC {
		t.Fatalf("Identify fileC: ok=%v err=%v", okC, err)
	}

	if idA.Fingerprint != idB.Fingerprint {
		t.Fatalf("expected identical fingerprint for identical prefix, got %q vs %q", idA.Fingerprint, idB.Fingerprint)
	}
	if idA.Size == idB.Size {
		t.Fatalf("expected different sizes, both %d", idA.Size)
	}
	if idA == idB {
		t.Fatalf("expected distinct identities for different sizes, got %+v", idA)
	}

	// Recording both files must keep independent offsets across Save + reload.
	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.Record(idA, 2000)
	store.Record(idB, 3500)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}

	offA, okA := reloaded.Offset(idA)
	if !okA || offA != 2000 {
		t.Fatalf("expected fileA offset 2000, got %d (ok=%v)", offA, okA)
	}
	offB, okB := reloaded.Offset(idB)
	if !okB || offB != 3500 {
		t.Fatalf("expected fileB offset 3500, got %d (ok=%v)", offB, okB)
	}

	// A third same-prefix file with a different size must not inherit either
	// offset while both A and B exist (ambiguous predecessor -> fail closed).
	if offC, okC := reloaded.Offset(idC); okC {
		t.Fatalf("expected ambiguous same-prefix lookup to return ok=false, got offset=%d", offC)
	}

	// Pruning with only fileA present removes fileB and retains fileA.
	reloaded.Prune([]Identity{idA})
	if offA, okA := reloaded.Offset(idA); !okA || offA != 2000 {
		t.Fatalf("expected fileA offset 2000 after prune, got %d (ok=%v)", offA, okA)
	}
	if reloaded.Len() != 1 {
		t.Fatalf("expected 1 entry after pruning fileB, got %d", reloaded.Len())
	}
}

func TestAppendKeepsIdentityAndOffset(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "growing.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, logPath, makeContent("growing", 1500))

	idBefore, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify before append: ok=%v err=%v", ok, err)
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.Record(idBefore, 1500)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Append more lines; the fingerprint window [0, 1024) must not move.
	appendFile(t, logPath, makeContent("appended", 800))

	idAfter, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify after append: ok=%v err=%v", ok, err)
	}
	if idAfter.Fingerprint != idBefore.Fingerprint {
		t.Fatalf("fingerprint changed on append: %q vs %q", idBefore.Fingerprint, idAfter.Fingerprint)
	}
	if idAfter.Size <= idBefore.Size {
		t.Fatalf("expected size to grow: before=%d after=%d", idBefore.Size, idAfter.Size)
	}

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}
	offset, found := reloaded.Offset(idAfter)
	if !found {
		t.Fatal("expected appended file to resolve its recorded offset")
	}
	if offset != 1500 {
		t.Fatalf("expected offset 1500, got %d", offset)
	}
	if idAfter.Truncated(offset) {
		t.Fatal("appended file must not be reported as truncated")
	}
}

func TestShortFileHasNoIdentityUntilWindowReached(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "short.log")

	writeFile(t, logPath, []byte("short line"))
	id, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Identify short file: %v", err)
	}
	if ok {
		t.Fatalf("expected ok=false for 10-byte file, got id=%+v", id)
	}
	if id != (Identity{}) {
		t.Fatalf("expected zero Identity when ok=false, got %+v", id)
	}

	// Grow past fingerprintBytes.
	appendFile(t, logPath, makeContent("more", testFingerprintBytes))
	idGrown, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Identify grown file: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true after file grew past fingerprintBytes")
	}
	if idGrown.Fingerprint == "" {
		t.Fatal("expected non-empty fingerprint")
	}

	// Appending further keeps the same fingerprint.
	appendFile(t, logPath, []byte("extra line\n"))
	idFurther, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify further grown file: ok=%v err=%v", ok, err)
	}
	if idFurther.Fingerprint != idGrown.Fingerprint {
		t.Fatalf("expected stable fingerprint after growth, got %q vs %q", idGrown.Fingerprint, idFurther.Fingerprint)
	}
}

func TestRotationResolvesBothFilesIndependently(t *testing.T) {
	dir := t.TempDir()
	activePath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, activePath, makeContent("generation-1", 2048))

	idGen1, ok, err := Identify(activePath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify gen1: ok=%v err=%v", ok, err)
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.Record(idGen1, 1800)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Simulate logrotate: rename app.log -> app.log.1 and create new app.log.
	if err := os.Rename(activePath, rotatedPath); err != nil {
		t.Fatalf("rename for rotation: %v", err)
	}
	writeFile(t, activePath, makeContent("generation-2", 1600))

	idRotated, ok, err := Identify(rotatedPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify rotated: ok=%v err=%v", ok, err)
	}
	idGen2, ok, err := Identify(activePath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify gen2: ok=%v err=%v", ok, err)
	}

	if idRotated.Fingerprint == idGen2.Fingerprint {
		t.Fatal("expected distinct fingerprints for rotated and new files")
	}

	// Rotated file still resolves to its stored offset.
	rotatedOffset, found := store.Offset(idRotated)
	if !found || rotatedOffset != 1800 {
		t.Fatalf("expected rotated file offset 1800, got offset=%d found=%v", rotatedOffset, found)
	}

	// New file starts with no stored offset and tracks its own independently.
	if _, found := store.Offset(idGen2); found {
		t.Fatal("expected new app.log to have no prior offset")
	}
	store.Record(idGen2, 512)
	if err := store.Save(); err != nil {
		t.Fatalf("Save after rotation: %v", err)
	}

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}
	if off, ok := reloaded.Offset(idRotated); !ok || off != 1800 {
		t.Fatalf("expected reloaded rotated offset 1800, got %d (ok=%v)", off, ok)
	}
	if off, ok := reloaded.Offset(idGen2); !ok || off != 512 {
		t.Fatalf("expected reloaded new offset 512, got %d (ok=%v)", off, ok)
	}
}

// TestInodeReuseDoesNotCarryOverOffset_FilebeatDefect is a regression test for
// the classic inode-keying defect (documented by Elastic for Filebeat): when a
// file is deleted and a new file with different content lands on the recycled
// inode, no offset from the deleted file may ever be applied to the new file.
func TestInodeReuseDoesNotCarryOverOffset_FilebeatDefect(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	pathA := filepath.Join(dir, "fileA.log")
	writeFile(t, pathA, makeContent("old-file-content", 2048))

	statA, err := os.Stat(pathA)
	if err != nil {
		t.Fatalf("stat fileA: %v", err)
	}
	inodeA := statA.Sys().(*syscall.Stat_t).Ino

	idA, ok, err := Identify(pathA, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify fileA: ok=%v err=%v", ok, err)
	}
	store.Record(idA, 2000)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := os.Remove(pathA); err != nil {
		t.Fatalf("remove fileA: %v", err)
	}

	// Attempt to land a newly created file on the exact same inode. On tmpfs /
	// ext4 in Linux this typically succeeds on the first or within a few tries;
	// even if the filesystem delays inode reuse, we still verify content
	// identity isolation on every created replacement.
	var pathB string
	reusedInode := false
	for attempt := range 64 {
		candidate := filepath.Join(dir, fmt.Sprintf("fileB-%d.log", attempt))
		writeFile(t, candidate, makeContent(fmt.Sprintf("new-file-content-%d", attempt), 2048))
		statB, err := os.Stat(candidate)
		if err != nil {
			t.Fatalf("stat candidate: %v", err)
		}
		if statB.Sys().(*syscall.Stat_t).Ino == inodeA {
			pathB = candidate
			reusedInode = true
			break
		}
		if err := os.Remove(candidate); err != nil {
			t.Fatalf("remove candidate: %v", err)
		}
	}
	if !reusedInode {
		pathB = filepath.Join(dir, "fileB-final.log")
		writeFile(t, pathB, makeContent("new-file-content-final", 2048))
	}

	idB, ok, err := Identify(pathB, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify fileB: ok=%v err=%v", ok, err)
	}
	if idB.Fingerprint == idA.Fingerprint {
		t.Fatalf("expected different fingerprint for different content (reusedInode=%v)", reusedInode)
	}

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}
	if off, found := reloaded.Offset(idB); found {
		t.Fatalf("fileB inherited stale offset %d from deleted fileA (reusedInode=%v)", off, reusedInode)
	}
}

func TestTruncationReportedToCaller(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "trunc.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	content := makeContent("trunc-test", 2048)
	writeFile(t, logPath, content)

	idBefore, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify before truncate: ok=%v err=%v", ok, err)
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.Record(idBefore, 2048)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Truncate file to 1200 bytes (still >= fingerprintBytes, same opening bytes).
	if err := os.Truncate(logPath, 1200); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	idAfter, ok, err := Identify(logPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify after truncate: ok=%v err=%v", ok, err)
	}

	storedOffset, found := store.Offset(idAfter)
	if !found {
		t.Fatal("expected stored offset to be found after partial truncation")
	}
	if storedOffset != 2048 {
		t.Fatalf("expected stored offset 2048, got %d", storedOffset)
	}
	if !idAfter.Truncated(storedOffset) {
		t.Fatalf("expected idAfter.Truncated(%d) to be true for size %d", storedOffset, idAfter.Size)
	}
}

type failingTempFile struct {
	*os.File
	writeErr error
	syncErr  error
	closeErr error
}

func (f *failingTempFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		// Simulate partial write before failure.
		if len(p) > 4 {
			_, _ = f.File.Write(p[:4])
		}
		return 0, f.writeErr
	}
	return f.File.Write(p)
}

func (f *failingTempFile) Sync() error {
	if f.syncErr != nil {
		return f.syncErr
	}
	return f.File.Sync()
}

func (f *failingTempFile) Close() error {
	realErr := f.File.Close()
	if f.closeErr != nil {
		return f.closeErr
	}
	return realErr
}

func TestSaveAtomicityFailureInjection(t *testing.T) {
	injectedErr := errors.New("injected failure")

	cases := []struct {
		name           string
		configureOps   func(base fsOps) fsOps
		expectOldState bool
	}{
		{
			name: "create_temp_fails",
			configureOps: func(base fsOps) fsOps {
				base.createTemp = func(string, string) (tempFile, error) {
					return nil, injectedErr
				}
				return base
			},
			expectOldState: true,
		},
		{
			name: "temp_write_fails",
			configureOps: func(base fsOps) fsOps {
				orig := base.createTemp
				base.createTemp = func(dir, pattern string) (tempFile, error) {
					tf, err := orig(dir, pattern)
					if err != nil {
						return nil, err
					}
					return &failingTempFile{File: tf.(*os.File), writeErr: injectedErr}, nil
				}
				return base
			},
			expectOldState: true,
		},
		{
			name: "temp_fsync_fails",
			configureOps: func(base fsOps) fsOps {
				orig := base.createTemp
				base.createTemp = func(dir, pattern string) (tempFile, error) {
					tf, err := orig(dir, pattern)
					if err != nil {
						return nil, err
					}
					return &failingTempFile{File: tf.(*os.File), syncErr: injectedErr}, nil
				}
				return base
			},
			expectOldState: true,
		},
		{
			name: "temp_close_fails",
			configureOps: func(base fsOps) fsOps {
				orig := base.createTemp
				base.createTemp = func(dir, pattern string) (tempFile, error) {
					tf, err := orig(dir, pattern)
					if err != nil {
						return nil, err
					}
					return &failingTempFile{File: tf.(*os.File), closeErr: injectedErr}, nil
				}
				return base
			},
			expectOldState: true,
		},
		{
			name: "rename_fails_after_temp_write",
			configureOps: func(base fsOps) fsOps {
				base.rename = func(string, string) error {
					return injectedErr
				}
				return base
			},
			expectOldState: true,
		},
		{
			name: "dir_fsync_fails_after_rename",
			configureOps: func(base fsOps) fsOps {
				base.syncDir = func(string) error {
					return injectedErr
				}
				return base
			},
			expectOldState: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "app.log")
			checkpointPath := filepath.Join(dir, "offsets.json")

			writeFile(t, logPath, makeContent("atomic", 2048))
			id, ok, err := Identify(logPath, testFingerprintBytes)
			if err != nil || !ok {
				t.Fatalf("Identify: ok=%v err=%v", ok, err)
			}

			// Persist initial known-good checkpoint.
			store, err := Open(checkpointPath, testFingerprintBytes)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			store.Record(id, 1000)
			if err := store.Save(); err != nil {
				t.Fatalf("initial Save: %v", err)
			}
			beforeBytes, err := os.ReadFile(checkpointPath)
			if err != nil {
				t.Fatalf("read initial checkpoint: %v", err)
			}

			// Mutate in-memory state and inject failure into Save.
			store.Record(id, 2000)
			store.ops = tc.configureOps(defaultFSOps())

			err = store.Save()
			if !errors.Is(err, injectedErr) {
				t.Fatalf("expected injected error, got %v", err)
			}

			// Verify no leftover temp files remain in dir.
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir: %v", err)
			}
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".tmp") {
					t.Fatalf("leftover temp file %q after failed Save", entry.Name())
				}
			}

			// Reload checkpoint from disk and verify integrity.
			reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
				t.Errorf("unexpected warning reloading checkpoint: %s", msg)
			}))
			if err != nil {
				t.Fatalf("Open reload: %v", err)
			}
			off, found := reloaded.Offset(id)
			if !found {
				t.Fatal("expected checkpoint to remain valid and readable")
			}

			if tc.expectOldState {
				if off != 1000 {
					t.Fatalf("expected previous offset 1000 to remain intact, got %d", off)
				}
				afterBytes, err := os.ReadFile(checkpointPath)
				if err != nil {
					t.Fatalf("read checkpoint after failed Save: %v", err)
				}
				if !bytes.Equal(beforeBytes, afterBytes) {
					t.Fatal("expected previous checkpoint file bytes to be untouched")
				}
			} else if off != 2000 {
				t.Fatalf("expected renamed offset 2000 to remain intact, got %d", off)
			}
		})
	}
}

func TestCorruptionAndMismatchRecovery(t *testing.T) {
	cases := []struct {
		name           string
		content        string
		wantWarnSubstr string
		makeUnreadable bool
	}{
		{
			name:           "truncated_json",
			content:        `{"version":1,"fingerprint_bytes":1024,"entries":[{"fingerprint":"abc"`,
			wantWarnSubstr: "malformed JSON",
		},
		{
			name:           "empty_file",
			content:        "",
			wantWarnSubstr: "empty",
		},
		{
			name:           "wrong_shape_array",
			content:        `[1, 2, 3]`,
			wantWarnSubstr: "malformed JSON",
		},
		{
			name:           "wrong_shape_unknown_field",
			content:        `{"unexpected":"field"}`,
			wantWarnSubstr: "malformed JSON",
		},
		{
			name:           "missing_entries_list",
			content:        `{"version":1,"fingerprint_bytes":1024}`,
			wantWarnSubstr: "missing entries",
		},
		{
			name:           "unknown_version",
			content:        `{"version":99,"fingerprint_bytes":1024,"entries":[]}`,
			wantWarnSubstr: "unsupported schema version",
		},
		{
			name:           "different_fingerprint_bytes",
			content:        `{"version":1,"fingerprint_bytes":512,"entries":[]}`,
			wantWarnSubstr: "fingerprint_bytes mismatch",
		},
		{
			name:           "negative_offset",
			content:        `{"version":1,"fingerprint_bytes":1024,"entries":[{"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1024,"offset":-5}]}`,
			wantWarnSubstr: "negative offset",
		},
		{
			name:           "invalid_fingerprint_hex",
			content:        `{"version":1,"fingerprint_bytes":1024,"entries":[{"fingerprint":"not-hex","size":1024,"offset":10}]}`,
			wantWarnSubstr: "invalid fingerprint",
		},
		{
			name:           "duplicate_entry",
			content:        `{"version":1,"fingerprint_bytes":1024,"entries":[{"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1024,"offset":10},{"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1024,"offset":20}]}`,
			wantWarnSubstr: "duplicate entry",
		},
		{
			name:           "unreadable_file",
			content:        `{"version":1,"fingerprint_bytes":1024,"entries":[]}`,
			wantWarnSubstr: "failed to read",
			makeUnreadable: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.makeUnreadable && os.Geteuid() == 0 {
				t.Skip("cannot test chmod 0000 unreadable file as root")
			}

			dir := t.TempDir()
			checkpointPath := filepath.Join(dir, "offsets.json")
			writeFile(t, checkpointPath, []byte(tc.content))
			if tc.makeUnreadable {
				if err := os.Chmod(checkpointPath, 0o000); err != nil {
					t.Fatalf("chmod 0000: %v", err)
				}
				t.Cleanup(func() {
					// Ensure temp dir cleanup can remove any renamed backup.
					entries, _ := os.ReadDir(dir)
					for _, e := range entries {
						_ = os.Chmod(filepath.Join(dir, e.Name()), 0o600)
					}
				})
			}

			var warnings []string
			store, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
				warnings = append(warnings, msg)
			}))
			if err != nil {
				t.Fatalf("Open should recover instead of failing, got error: %v", err)
			}
			if store.Len() != 0 {
				t.Fatalf("expected empty store after recovery, got %d entries", store.Len())
			}
			if len(warnings) != 1 {
				t.Fatalf("expected 1 warning, got %d: %v", len(warnings), warnings)
			}
			if !strings.Contains(warnings[0], tc.wantWarnSubstr) {
				t.Fatalf("expected warning containing %q, got %q", tc.wantWarnSubstr, warnings[0])
			}
			if len(store.Warnings()) != 1 || store.Warnings()[0] != warnings[0] {
				t.Fatalf("store.Warnings() mismatch: %v", store.Warnings())
			}

			// Original path must be moved aside and preserved for diagnosis.
			if _, err := os.Stat(checkpointPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected original %q to be renamed aside, stat err=%v", checkpointPath, err)
			}
			matches, err := filepath.Glob(checkpointPath + ".corrupt.*")
			if err != nil {
				t.Fatalf("glob backups: %v", err)
			}
			if len(matches) != 1 {
				t.Fatalf("expected exactly 1 preserved backup file, got %v", matches)
			}
			if !tc.makeUnreadable {
				preserved, err := os.ReadFile(matches[0])
				if err != nil {
					t.Fatalf("read preserved backup: %v", err)
				}
				if string(preserved) != tc.content {
					t.Fatalf("preserved backup content mismatch: got %q, want %q", string(preserved), tc.content)
				}
			}
		})
	}
}

func TestPruningAbsentPresentAndUnreadableFiles(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")

	presentPath := filepath.Join(dir, "present.log")
	absentPath := filepath.Join(dir, "absent.log")
	unreadablePath := filepath.Join(dir, "unreadable.log")

	writeFile(t, presentPath, makeContent("present", 1500))
	writeFile(t, absentPath, makeContent("absent", 1500))
	writeFile(t, unreadablePath, makeContent("unreadable", 1500))

	idPresent, ok, err := Identify(presentPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify present: ok=%v err=%v", ok, err)
	}
	idAbsent, ok, err := Identify(absentPath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify absent: ok=%v err=%v", ok, err)
	}
	idUnreadable, ok, err := Identify(unreadablePath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify unreadable: ok=%v err=%v", ok, err)
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store.Record(idPresent, 1100)
	store.Record(idAbsent, 1200)
	store.Record(idUnreadable, 1300)
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Remove absentPath; scan succeeds completely and prunes only absentPath.
	if err := os.Remove(absentPath); err != nil {
		t.Fatalf("remove absent: %v", err)
	}
	if !store.PruneIfComplete([]Identity{idPresent, idUnreadable}, false) {
		t.Fatal("expected PruneIfComplete to run when hadScanErrors=false")
	}
	if err := store.Save(); err != nil {
		t.Fatalf("Save after prune: %v", err)
	}

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open after prune: %v", err)
	}
	if _, found := reloaded.Offset(idAbsent); found {
		t.Fatal("expected absent file to be pruned")
	}
	if off, found := reloaded.Offset(idPresent); !found || off != 1100 {
		t.Fatalf("expected present file offset 1100, got %d (found=%v)", off, found)
	}
	if off, found := reloaded.Offset(idUnreadable); !found || off != 1300 {
		t.Fatalf("expected unreadable file offset 1300, got %d (found=%v)", off, found)
	}

	// Simulate transient scan error: make unreadablePath unreadable.
	if os.Geteuid() == 0 {
		t.Skip("cannot test chmod 0000 unreadable file as root")
	}
	if err := os.Chmod(unreadablePath, 0o000); err != nil {
		t.Fatalf("chmod unreadable: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(unreadablePath, 0o600)
	})

	_, _, scanErr := Identify(unreadablePath, testFingerprintBytes)
	if scanErr == nil {
		t.Fatal("expected error identifying unreadable file")
	}
	hadScanErrors := !errors.Is(scanErr, os.ErrNotExist)
	if !hadScanErrors {
		t.Fatalf("expected non-NotExist scan error, got %v", scanErr)
	}

	// Transient scan error must NOT prune the unreadable-but-present identity.
	if reloaded.PruneIfComplete([]Identity{idPresent}, hadScanErrors) {
		t.Fatal("expected PruneIfComplete to skip pruning on transient scan error")
	}
	if off, found := reloaded.Offset(idUnreadable); !found || off != 1300 {
		t.Fatalf("expected unreadable-but-present identity to be kept with offset 1300, got %d (found=%v)", off, found)
	}

	// Restore permissions and confirm identity still resolves.
	if err := os.Chmod(unreadablePath, 0o600); err != nil {
		t.Fatalf("restore chmod: %v", err)
	}
	idRestored, ok, err := Identify(unreadablePath, testFingerprintBytes)
	if err != nil || !ok {
		t.Fatalf("Identify restored: ok=%v err=%v", ok, err)
	}
	if off, found := reloaded.Offset(idRestored); !found || off != 1300 {
		t.Fatalf("expected restored file offset 1300, got %d (found=%v)", off, found)
	}
}

func TestConcurrentRecordAndSave(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")

	const numFiles = 8
	identities := make([]Identity, numFiles)
	for i := range numFiles {
		path := filepath.Join(dir, fmt.Sprintf("worker-%d.log", i))
		writeFile(t, path, makeContent(fmt.Sprintf("worker-%d", i), 2048))
		id, ok, err := Identify(path, testFingerprintBytes)
		if err != nil || !ok {
			t.Fatalf("Identify worker %d: ok=%v err=%v", i, ok, err)
		}
		identities[i] = id
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 32)

	// Concurrent writers calling Record and Offset.
	for i, id := range identities {
		wg.Go(func() {
			for step := int64(1); step <= 100; step++ {
				store.Record(id, step*16+int64(i))
				_, _ = store.Offset(id)
			}
		})
	}

	// Concurrent periodic Savers.
	for range 3 {
		wg.Go(func() {
			for range 25 {
				if err := store.Save(); err != nil {
					errCh <- err
					return
				}
			}
		})
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Save error: %v", err)
	}

	// Final save and reload must produce a valid checkpoint with all final offsets.
	if err := store.Save(); err != nil {
		t.Fatalf("final Save: %v", err)
	}
	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	if err != nil {
		t.Fatalf("Open reload: %v", err)
	}
	for i, id := range identities {
		want := int64(100*16 + i)
		got, found := reloaded.Offset(id)
		if !found || got != want {
			t.Fatalf("worker %d: expected offset %d, got %d (found=%v)", i, want, got, found)
		}
	}
}

func TestValidationAndEdgeCases(t *testing.T) {
	dir := t.TempDir()

	if _, _, err := Identify("", testFingerprintBytes); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, _, err := Identify(filepath.Join(dir, "a.log"), 0); err == nil {
		t.Fatal("expected error for zero fingerprintBytes")
	}
	if _, _, err := Identify(filepath.Join(dir, "a.log"), -10); err == nil {
		t.Fatal("expected error for negative fingerprintBytes")
	}
	if _, _, err := Identify(filepath.Join(dir, "does-not-exist.log"), testFingerprintBytes); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ErrNotExist for missing file, got %v", err)
	}
	if _, _, err := Identify(dir, testFingerprintBytes); err == nil {
		t.Fatal("expected error when path is a directory")
	}

	if _, err := Open("", testFingerprintBytes); err == nil {
		t.Fatal("expected error for empty checkpoint path")
	}
	if _, err := Open(filepath.Join(dir, "offsets.json"), 0); err == nil {
		t.Fatal("expected error for zero fingerprintBytes in Open")
	}

	store, err := Open(filepath.Join(dir, "offsets.json"), testFingerprintBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Empty identity and negative offsets are ignored.
	store.Record(Identity{}, 100)
	store.Record(Identity{Fingerprint: strings.Repeat("a", 64), Size: 1024}, -1)
	if store.Len() != 0 {
		t.Fatalf("expected 0 entries after invalid records, got %d", store.Len())
	}
	if _, ok := store.Offset(Identity{}); ok {
		t.Fatal("expected ok=false for zero Identity")
	}
}

func TestNoForbiddenImports(t *testing.T) {
	forbidden := []string{
		"github.com/cafecito-games/observe/sdk/go",
		"net/http",
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %q: %v", name, err)
		}
		checked++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import %q: %v", imp.Path.Value, err)
			}
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Errorf("file %q imports forbidden package %q", name, path)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("expected to inspect at least one non-test Go file")
	}
}
