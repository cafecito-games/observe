// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

func appendFile(t *testing.T, path string, data []byte) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, file.Close())
	}()
	_, err = file.Write(data)
	require.NoError(t, err)
}

func TestSuccessRoundTripAndIdempotentSave(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, logPath, makeContent("alpha", 2048))

	id1, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok, "expected ok=true for file >= fingerprintBytes")

	// Repeated calls return equal identities.
	id2, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, id1, id2)

	var warnings []string
	store, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		warnings = append(warnings, msg)
	}))
	require.NoError(t, err)
	assert.Empty(t, warnings)

	store.Record(id1, 1536)
	require.NoError(t, store.Save())
	firstBytes, err := os.ReadFile(checkpointPath)
	require.NoError(t, err)

	// Saving the same state twice is idempotent.
	require.NoError(t, store.Save())
	secondBytes, err := os.ReadFile(checkpointPath)
	require.NoError(t, err)
	assert.Equal(t, firstBytes, secondBytes)

	// Reload in a new store (simulating scout restart).
	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	require.NoError(t, err)

	idAfterRestart, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, id1, idAfterRestart)

	offset, found := reloaded.Offset(idAfterRestart)
	require.True(t, found)
	assert.Equal(t, int64(1536), offset)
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
	require.NoError(t, err)
	require.True(t, okA)

	idB, okB, err := Identify(fileB, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, okB)

	idC, okC, err := Identify(fileC, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, okC)

	assert.Equal(t, idA.Fingerprint, idB.Fingerprint)
	assert.NotEqual(t, idA.Size, idB.Size)
	assert.NotEqual(t, idA, idB)

	// Recording both files must keep independent offsets across Save + reload.
	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.Record(idA, 2000)
	store.Record(idB, 3500)
	require.NoError(t, store.Save())

	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	require.NoError(t, err)

	offA, foundA := reloaded.Offset(idA)
	require.True(t, foundA)
	assert.Equal(t, int64(2000), offA)

	offB, foundB := reloaded.Offset(idB)
	require.True(t, foundB)
	assert.Equal(t, int64(3500), offB)

	// A third same-prefix file with a different size must fail closed and
	// never inherit another file's offset.
	_, foundC := reloaded.Offset(idC)
	assert.False(t, foundC)

	// Pruning with only fileA present removes fileB and retains fileA.
	reloaded.Prune([]Identity{idA})
	offA, foundA = reloaded.Offset(idA)
	require.True(t, foundA)
	assert.Equal(t, int64(2000), offA)
	_, foundB = reloaded.Offset(idB)
	assert.False(t, foundB)
	assert.Equal(t, 1, reloaded.Len())
}

func TestSamePrefixReplacementDoesNotSkipRecords(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")
	prefix := makeContent("fixed-header", testFingerprintBytes)

	path := filepath.Join(dir, "app.log")
	writeFile(t, path, append(bytes.Clone(prefix), makeContent("original-body", 4096-testFingerprintBytes)...))

	idOld, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.RecordForFile(path, idOld, 3000)
	require.NoError(t, store.Save())

	// Replace the file with a new file that has the same opening prefix but
	// different remaining content and larger size (5000 >= 3000).
	require.NoError(t, os.Remove(path))
	writeFile(t, path, append(bytes.Clone(prefix), makeContent("replacement-body", 5000-testFingerprintBytes)...))

	idNew, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, idOld.Fingerprint, idNew.Fingerprint)
	assert.NotEqual(t, idOld, idNew)

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	// Fail closed: replacement must NOT inherit the old file's offset 3000,
	// neither via Offset nor via content-verified OffsetForFile.
	_, found := reloaded.Offset(idNew)
	assert.False(t, found)
	_, foundVerified := reloaded.OffsetForFile(path, idNew)
	assert.False(t, foundVerified)

	// Even a replacement that matches BOTH the opening fingerprint window AND
	// the trailing window ending at the old offset (but differs in the middle)
	// must be rejected so no intermediate records can ever be skipped.
	tailWindow := makeContent("shared-tail-window", testFingerprintBytes)
	origMiddle := makeContent("orig-middle", 7*testFingerprintBytes)
	replMiddle := makeContent("repl-middle", 7*testFingerprintBytes)
	const offsetAt9K = int64(9 * testFingerprintBytes)

	origBytes := bytes.Join([][]byte{prefix, origMiddle, tailWindow, makeContent("orig-end", 512)}, nil)
	replBytes := bytes.Join([][]byte{prefix, replMiddle, tailWindow, makeContent("repl-end", 2048)}, nil)
	writeFile(t, path, origBytes)
	idOrig9K, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store2, err := Open(filepath.Join(dir, "offsets-9k.json"), testFingerprintBytes)
	require.NoError(t, err)
	store2.RecordForFile(path, idOrig9K, offsetAt9K)
	require.NoError(t, store2.Save())

	writeFile(t, path, replBytes)
	idRepl9K, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	reloaded2, err := Open(filepath.Join(dir, "offsets-9k.json"), testFingerprintBytes)
	require.NoError(t, err)
	_, foundMiddleDiff := reloaded2.OffsetForFile(path, idRepl9K)
	assert.False(t, foundMiddleDiff, "replacement differing between prefix and offset must not inherit offset")
}

func TestSamePrefixSameSizeReplacementRejectedWithAnchor(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")
	prefix := makeContent("fixed-header", testFingerprintBytes)

	path := filepath.Join(dir, "app.log")
	gen1Content := append(bytes.Clone(prefix), []byte("gen1-payload\n")...)
	gen2Content := append(bytes.Clone(prefix), []byte("gen2-payload\n")...)
	require.Equal(t, len(gen1Content), len(gen2Content))

	writeFile(t, path, gen1Content)
	idGen1, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.RecordForFile(path, idGen1, int64(len(gen1Content)))
	require.NoError(t, store.Save())

	// Replace with a same-prefix, exact-same-size file whose bytes after the
	// fingerprint window differ.
	require.NoError(t, os.Remove(path))
	writeFile(t, path, gen2Content)
	idGen2, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, idGen1, idGen2)

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	_, found := reloaded.OffsetForFile(path, idGen2)
	assert.False(t, found, "same-prefix same-size replacement must fail anchor verification")

	// Positive control: restoring gen1 bytes matches the stored anchor hash.
	writeFile(t, path, gen1Content)
	offset, foundOriginal := reloaded.OffsetForFile(path, idGen1)
	require.True(t, foundOriginal)
	assert.Equal(t, int64(len(gen1Content)), offset)
}

func TestOffsetForOpenFileVerifiesDescriptorAfterPathRotation(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")
	prefix := makeContent("open-descriptor-header", testFingerprintBytes)

	path := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	gen1Content := append(bytes.Clone(prefix), []byte("gen1-payload\n")...)
	gen2Content := append(bytes.Clone(prefix), []byte("gen2-payload\n")...)
	require.Equal(t, len(gen1Content), len(gen2Content))

	writeFile(t, path, gen1Content)
	idGen1, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.RecordForFile(path, idGen1, int64(len(gen1Content)))
	require.NoError(t, store.Save())

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	// Open generation 1, then rotate path to generation 2 (same prefix and
	// exact same size, different payload) before verifying the checkpoint.
	gen1Handle, err := os.Open(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, gen1Handle.Close())
	}()

	require.NoError(t, os.Rename(path, rotatedPath))
	writeFile(t, path, gen2Content)

	// Path-based lookup sees generation 2 at path and rejects the stale anchor.
	_, foundByPath := reloaded.OffsetForFile(path, idGen1)
	assert.False(t, foundByPath)

	// Descriptor-based lookup verifies generation 1's already-open handle
	// without reopening path and without mutating its seek offset.
	offset, foundByHandle := reloaded.OffsetForOpenFile(gen1Handle, idGen1)
	require.True(t, foundByHandle)
	assert.Equal(t, int64(len(gen1Content)), offset)

	seekPosition, err := gen1Handle.Seek(0, io.SeekCurrent)
	require.NoError(t, err)
	assert.Equal(t, int64(0), seekPosition, "OffsetForOpenFile must not mutate the open file seek cursor")

	// Reverse direction: open generation 2, replace path with a new inode
	// containing generation 1, and verify generation 2's handle still fails closed.
	gen2Handle, err := os.Open(path)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, gen2Handle.Close())
	}()
	require.NoError(t, os.Remove(path))
	writeFile(t, path, gen1Content)

	_, foundGen2 := reloaded.OffsetForOpenFile(gen2Handle, idGen1)
	assert.False(t, foundGen2, "generation 2 open handle must not inherit generation 1 checkpoint even when path reverts")

	// Growing-file resume also verifies against the open handle after path
	// disappears.
	appendFile(t, rotatedPath, []byte("gen1-extra-line\n"))
	grownHandle, err := os.Open(rotatedPath)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, grownHandle.Close())
	}()
	grownID, ok, err := Identify(rotatedPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, os.Remove(rotatedPath))

	grownOffset, foundGrown := reloaded.OffsetForOpenFile(grownHandle, grownID)
	require.True(t, foundGrown)
	assert.Equal(t, int64(len(gen1Content)), grownOffset)
}

func TestGrowingFileResumesWithVerifiedAnchorAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")
	prefix := makeContent("growing-header", testFingerprintBytes)

	path := filepath.Join(dir, "app.log")
	writeFile(t, path, append(bytes.Clone(prefix), makeContent("initial-body", 4096-testFingerprintBytes)...))

	idBefore, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.RecordForFile(path, idBefore, 3000)
	require.NoError(t, store.Save())

	// Append more bytes while scout is stopped so the file grows from 4096 to 5000.
	appendFile(t, path, makeContent("appended-while-stopped", 904))

	idAfter, ok, err := Identify(path, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, idBefore.Fingerprint, idAfter.Fingerprint)
	assert.Greater(t, idAfter.Size, idBefore.Size)

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	// Exact Offset still requires exact (Fingerprint, Size).
	_, foundExact := reloaded.Offset(idAfter)
	assert.False(t, foundExact)

	// Content-verified OffsetForFile confirms the bytes ending at offset 3000
	// are unchanged and resumes from 3000 without replaying.
	offset, foundVerified := reloaded.OffsetForFile(path, idAfter)
	require.True(t, foundVerified)
	assert.Equal(t, int64(3000), offset)
}

func TestAppendKeepsFingerprintWindowStable(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "growing.log")

	writeFile(t, logPath, makeContent("growing", 1500))

	idBefore, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	// Append more lines; the fingerprint window [0, 1024) must not move.
	appendFile(t, logPath, makeContent("appended", 800))

	idAfter, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, idBefore.Fingerprint, idAfter.Fingerprint)
	assert.Greater(t, idAfter.Size, idBefore.Size)
	assert.False(t, idAfter.Truncated(1500))
}

func TestShortFileHasNoIdentityUntilWindowReached(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "short.log")

	writeFile(t, logPath, []byte("short line"))
	id, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, id)

	// Grow past fingerprintBytes.
	appendFile(t, logPath, makeContent("more", testFingerprintBytes))
	idGrown, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEmpty(t, idGrown.Fingerprint)

	// Appending further keeps the same fingerprint.
	appendFile(t, logPath, []byte("extra line\n"))
	idFurther, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, idGrown.Fingerprint, idFurther.Fingerprint)
}

func TestRotationResolvesBothFilesIndependently(t *testing.T) {
	dir := t.TempDir()
	activePath := filepath.Join(dir, "app.log")
	rotatedPath := filepath.Join(dir, "app.log.1")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, activePath, makeContent("generation-1", 2048))

	idGen1, ok, err := Identify(activePath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.Record(idGen1, 1800)
	require.NoError(t, store.Save())

	// Simulate logrotate: rename app.log -> app.log.1 and create new app.log.
	require.NoError(t, os.Rename(activePath, rotatedPath))
	writeFile(t, activePath, makeContent("generation-2", 1600))

	idRotated, ok, err := Identify(rotatedPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	idGen2, ok, err := Identify(activePath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	assert.NotEqual(t, idRotated.Fingerprint, idGen2.Fingerprint)

	// Rotated file still resolves to its stored offset.
	rotatedOffset, found := store.Offset(idRotated)
	require.True(t, found)
	assert.Equal(t, int64(1800), rotatedOffset)

	// New file starts with no stored offset and tracks its own independently.
	_, found = store.Offset(idGen2)
	assert.False(t, found)

	store.Record(idGen2, 512)
	require.NoError(t, store.Save())

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	off, ok := reloaded.Offset(idRotated)
	require.True(t, ok)
	assert.Equal(t, int64(1800), off)

	off, ok = reloaded.Offset(idGen2)
	require.True(t, ok)
	assert.Equal(t, int64(512), off)
}

// TestInodeReuseDoesNotCarryOverOffset_FilebeatDefect is a regression test for
// the classic inode-keying defect (documented by Elastic for Filebeat): when a
// file is deleted and a new file with different content lands on the recycled
// inode, no offset from the deleted file may ever be applied to the new file.
func TestInodeReuseDoesNotCarryOverOffset_FilebeatDefect(t *testing.T) {
	dir := t.TempDir()
	checkpointPath := filepath.Join(dir, "offsets.json")

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	pathA := filepath.Join(dir, "fileA.log")
	writeFile(t, pathA, makeContent("old-file-content", 2048))

	statA, err := os.Stat(pathA)
	require.NoError(t, err)
	inodeA := statA.Sys().(*syscall.Stat_t).Ino

	idA, ok, err := Identify(pathA, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	store.Record(idA, 2000)
	require.NoError(t, store.Save())

	require.NoError(t, os.Remove(pathA))

	// Attempt to land a newly created file on the exact same inode. On tmpfs /
	// ext4 in Linux this typically succeeds on the first or within a few tries;
	// even if the filesystem delays inode reuse, we still verify content
	// identity isolation on every created replacement.
	var pathB string
	reusedInode := false
	for attempt := range 64 {
		candidate := filepath.Join(dir, fmt.Sprintf("fileB-%d.log", attempt))
		writeFile(t, candidate, makeContent(fmt.Sprintf("new-file-content-%d", attempt), 2048))
		statB, statErr := os.Stat(candidate)
		require.NoError(t, statErr)
		if statB.Sys().(*syscall.Stat_t).Ino == inodeA {
			pathB = candidate
			reusedInode = true
			break
		}
		require.NoError(t, os.Remove(candidate))
	}
	if !reusedInode {
		pathB = filepath.Join(dir, "fileB-final.log")
		writeFile(t, pathB, makeContent("new-file-content-final", 2048))
	}

	idB, ok, err := Identify(pathB, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, idA.Fingerprint, idB.Fingerprint, "reusedInode=%v", reusedInode)

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	_, found := reloaded.Offset(idB)
	assert.False(t, found, "fileB must not inherit stale offset from deleted fileA (reusedInode=%v)", reusedInode)
}

func TestTruncationReportedToCaller(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "trunc.log")
	checkpointPath := filepath.Join(dir, "offsets.json")

	writeFile(t, logPath, makeContent("trunc-test", 2048))

	idBefore, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.Record(idBefore, 2048)
	require.NoError(t, store.Save())

	// Stored offset exceeding current file size is reported via Truncated.
	require.NoError(t, os.Truncate(logPath, 1200))
	idAfter, ok, err := Identify(logPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	storedOffset, found := store.Offset(idBefore)
	require.True(t, found)
	assert.Equal(t, int64(2048), storedOffset)
	assert.True(t, idAfter.Truncated(storedOffset))
	assert.False(t, idBefore.Truncated(storedOffset))

	// Lookup with the post-truncation identity also fails closed (no stale offset applied).
	_, foundTruncated := store.Offset(idAfter)
	assert.False(t, foundTruncated)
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
			require.NoError(t, err)
			require.True(t, ok)

			// Persist initial known-good checkpoint.
			store, err := Open(checkpointPath, testFingerprintBytes)
			require.NoError(t, err)
			store.Record(id, 1000)
			require.NoError(t, store.Save())
			beforeBytes, err := os.ReadFile(checkpointPath)
			require.NoError(t, err)

			// Mutate in-memory state and inject failure into Save.
			store.Record(id, 2000)
			store.ops = tc.configureOps(defaultFSOps())

			err = store.Save()
			require.ErrorIs(t, err, injectedErr)

			// Verify no leftover temp files remain in dir.
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			for _, entry := range entries {
				assert.False(t, strings.HasSuffix(entry.Name(), ".tmp"), "leftover temp file %q", entry.Name())
			}

			// Reload checkpoint from disk and verify integrity.
			reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
				t.Errorf("unexpected warning reloading checkpoint: %s", msg)
			}))
			require.NoError(t, err)
			off, found := reloaded.Offset(id)
			require.True(t, found)

			if tc.expectOldState {
				assert.Equal(t, int64(1000), off)
				afterBytes, err := os.ReadFile(checkpointPath)
				require.NoError(t, err)
				assert.Equal(t, beforeBytes, afterBytes)
			} else {
				assert.Equal(t, int64(2000), off)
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
				require.NoError(t, os.Chmod(checkpointPath, 0o000))
				t.Cleanup(func() {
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
			require.NoError(t, err)
			assert.Equal(t, 0, store.Len())
			require.Len(t, warnings, 1)
			assert.Contains(t, warnings[0], tc.wantWarnSubstr)
			assert.Equal(t, warnings, store.Warnings())

			// Original path must be moved aside and preserved for diagnosis.
			_, statErr := os.Stat(checkpointPath)
			assert.ErrorIs(t, statErr, os.ErrNotExist)

			matches, err := filepath.Glob(checkpointPath + ".corrupt.*")
			require.NoError(t, err)
			require.Len(t, matches, 1)
			if !tc.makeUnreadable {
				preserved, err := os.ReadFile(matches[0])
				require.NoError(t, err)
				assert.Equal(t, tc.content, string(preserved))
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
	require.NoError(t, err)
	require.True(t, ok)

	idAbsent, ok, err := Identify(absentPath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	idUnreadable, ok, err := Identify(unreadablePath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)
	store.Record(idPresent, 1100)
	store.Record(idAbsent, 1200)
	store.Record(idUnreadable, 1300)
	require.NoError(t, store.Save())

	// Remove absentPath; scan succeeds completely and prunes only absentPath.
	require.NoError(t, os.Remove(absentPath))
	assert.True(t, store.PruneIfComplete([]Identity{idPresent, idUnreadable}, false))
	require.NoError(t, store.Save())

	reloaded, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

	_, foundAbsent := reloaded.Offset(idAbsent)
	assert.False(t, foundAbsent)

	offPresent, foundPresent := reloaded.Offset(idPresent)
	require.True(t, foundPresent)
	assert.Equal(t, int64(1100), offPresent)

	offUnreadable, foundUnreadable := reloaded.Offset(idUnreadable)
	require.True(t, foundUnreadable)
	assert.Equal(t, int64(1300), offUnreadable)

	// Simulate transient scan error: make unreadablePath unreadable.
	if os.Geteuid() == 0 {
		t.Skip("cannot test chmod 0000 unreadable file as root")
	}
	require.NoError(t, os.Chmod(unreadablePath, 0o000))
	t.Cleanup(func() {
		_ = os.Chmod(unreadablePath, 0o600)
	})

	_, _, scanErr := Identify(unreadablePath, testFingerprintBytes)
	require.Error(t, scanErr)
	hadScanErrors := !errors.Is(scanErr, os.ErrNotExist)
	require.True(t, hadScanErrors)

	// Transient scan error must NOT prune the unreadable-but-present identity.
	assert.False(t, reloaded.PruneIfComplete([]Identity{idPresent}, hadScanErrors))
	offUnreadable, foundUnreadable = reloaded.Offset(idUnreadable)
	require.True(t, foundUnreadable)
	assert.Equal(t, int64(1300), offUnreadable)

	// Restore permissions and confirm identity still resolves.
	require.NoError(t, os.Chmod(unreadablePath, 0o600))
	idRestored, ok, err := Identify(unreadablePath, testFingerprintBytes)
	require.NoError(t, err)
	require.True(t, ok)

	offRestored, foundRestored := reloaded.Offset(idRestored)
	require.True(t, foundRestored)
	assert.Equal(t, int64(1300), offRestored)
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
		require.NoError(t, err)
		require.True(t, ok)
		identities[i] = id
	}

	store, err := Open(checkpointPath, testFingerprintBytes)
	require.NoError(t, err)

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
		require.NoError(t, err)
	}

	// Final save and reload must produce a valid checkpoint with all final offsets.
	require.NoError(t, store.Save())
	reloaded, err := Open(checkpointPath, testFingerprintBytes, WithWarnFunc(func(msg string) {
		t.Errorf("unexpected warning on reload: %s", msg)
	}))
	require.NoError(t, err)
	for i, id := range identities {
		want := int64(100*16 + i)
		got, found := reloaded.Offset(id)
		require.True(t, found, "worker %d missing", i)
		assert.Equal(t, want, got, "worker %d offset", i)
	}
}

func TestValidationAndEdgeCases(t *testing.T) {
	dir := t.TempDir()

	_, _, err := Identify("", testFingerprintBytes)
	assert.Error(t, err)

	_, _, err = Identify(filepath.Join(dir, "a.log"), 0)
	assert.Error(t, err)

	_, _, err = Identify(filepath.Join(dir, "a.log"), -10)
	assert.Error(t, err)

	_, _, err = Identify(filepath.Join(dir, "does-not-exist.log"), testFingerprintBytes)
	assert.ErrorIs(t, err, os.ErrNotExist)

	_, _, err = Identify(dir, testFingerprintBytes)
	assert.Error(t, err)

	_, err = Open("", testFingerprintBytes)
	assert.Error(t, err)

	_, err = Open(filepath.Join(dir, "offsets.json"), 0)
	assert.Error(t, err)

	store, err := Open(filepath.Join(dir, "offsets.json"), testFingerprintBytes)
	require.NoError(t, err)

	// Empty identity and negative sizes/offsets are ignored.
	store.Record(Identity{}, 100)
	store.Record(Identity{Fingerprint: strings.Repeat("a", 64), Size: -1}, 100)
	store.Record(Identity{Fingerprint: strings.Repeat("a", 64), Size: 1024}, -1)
	assert.Equal(t, 0, store.Len())

	_, ok := store.Offset(Identity{})
	assert.False(t, ok)
	_, ok = store.Offset(Identity{Fingerprint: strings.Repeat("a", 64), Size: -1})
	assert.False(t, ok)
}

func TestNoForbiddenImports(t *testing.T) {
	forbidden := []string{
		"github.com/cafecito-games/observe/sdk/go",
		"net/http",
	}

	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, err)
		checked++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			for _, bad := range forbidden {
				assert.False(t, path == bad || strings.HasPrefix(path, bad+"/"),
					"file %q imports forbidden package %q", name, path)
			}
		}
	}
	assert.Greater(t, checked, 0)
}
