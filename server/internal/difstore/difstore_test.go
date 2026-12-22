// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package difstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func buildValidSymcacheBytesWithFunc(t *testing.T, debugID [16]byte, arch symcache.Arch, kind symcache.ObjectKind, funcName string, line uint32) []byte {
	t.Helper()
	writer := symcache.NewWriter(debugID, arch, kind)
	fileIdx := writer.AddFile("src/main.cpp")
	fnIdx := writer.AddFunc(symcache.FuncInput{
		Name:     funcName,
		Parent:   symcache.NoParent,
		CallFile: symcache.NoFile,
		CallLine: 0,
	})
	writer.AddRange(symcache.RangeInput{
		StartAddr: 0x1000,
		EndAddr:   0x1040,
		LeafFunc:  fnIdx,
		File:      fileIdx,
		Line:      line,
	})

	var buf bytes.Buffer
	_, err := writer.WriteTo(&buf)
	require.NoError(t, err)
	return buf.Bytes()
}

func buildValidSymcacheBytes(t *testing.T, debugID [16]byte, arch symcache.Arch, kind symcache.ObjectKind) []byte {
	t.Helper()
	return buildValidSymcacheBytesWithFunc(t, debugID, arch, kind, "uzir::RunFrame()", 42)
}

func openBackingStore(t *testing.T) *storage.Store {
	t.Helper()
	store, err := storage.Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: 14,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "uzir-client", PublicKeys: []string{"key-1"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

type failingUpsertStore struct {
	*storage.Store
	failErr error
}

func (f *failingUpsertStore) UpsertDebugFile(_ context.Context, _ model.DebugFile) (storage.DebugFileUpsertResult, error) {
	return storage.DebugFileUpsertResult{}, f.failErr
}

type countingReader struct {
	data []byte
	pos  int
	read int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	r.read += int64(n)
	return n, nil
}

func TestDifstorePutOpenIdempotentAndConflict(t *testing.T) {
	backing := openBackingStore(t)
	fixedTime := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	ds := New(backing, WithClock(func() time.Time { return fixedTime }))

	debugIDBytes := [16]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	debugID := debugid.Format(debugIDBytes)
	payload := buildValidSymcacheBytes(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO)

	req := PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		CodeID:         "123456789abcdef01122334455667788",
		ObjectKind:     "macho",
		Arch:           "arm64",
		ObjectName:     "uzir.dSYM",
		Release:        "1.4.0",
		OriginalSize:   50 * 1024 * 1024,
		OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	ctx := context.Background()
	res, err := ds.Put(ctx, req, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.False(t, res.Replaced)
	assert.Equal(t, debugID, res.DebugFile.DebugID)
	assert.Equal(t, int(symcache.FormatVersion), res.DebugFile.SymcacheVersion)
	assert.Equal(t, int64(len(payload)), res.DebugFile.SymcacheBytes)

	// Record modtime of stored symcache to prove idempotent re-upload does not rewrite it.
	storedPath := filepath.Join(backing.DataDir(), filepath.FromSlash(res.DebugFile.SymcacheRelPath))
	beforeInfo, err := os.Stat(storedPath)
	require.NoError(t, err)

	// Open and verify frame lookup works.
	opened, err := ds.Open(ctx, debugID)
	require.NoError(t, err)
	frames, ok, err := opened.Reader.Lookup(0x1010)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, frames, 1)
	assert.Equal(t, "uzir::RunFrame()", frames[0].Function)
	assert.Equal(t, "src/main.cpp", frames[0].File)
	assert.Equal(t, uint32(42), frames[0].Line)
	require.NoError(t, opened.Close())

	// Idempotent re-upload returns Created=false, Replaced=false, and does not rewrite file.
	res2, err := ds.Put(ctx, req, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.False(t, res2.Created)
	assert.False(t, res2.Replaced)
	afterInfo, err := os.Stat(storedPath)
	require.NoError(t, err)
	assert.Equal(t, beforeInfo.ModTime(), afterInfo.ModTime())

	// Re-upload of byte-identical symcache with different original_sha256 is an
	// idempotent no-op (already_present) and does not rewrite the file on disk.
	diffSHAReq := req
	diffSHAReq.OriginalSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	res3, err := ds.Put(ctx, diffSHAReq, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.False(t, res3.Created)
	assert.False(t, res3.Replaced)
	assert.Equal(t, req.OriginalSHA256, res3.DebugFile.OriginalSHA256)
	afterDiffSHAInfo, err := os.Stat(storedPath)
	require.NoError(t, err)
	assert.Equal(t, beforeInfo.ModTime(), afterDiffSHAInfo.ModTime())

	// Existing-row project scope is enforced inside the same metadata lock as
	// reuse/replacement, closing the race between an HTTP preflight and Put.
	scopedReq := diffSHAReq
	scopedReq.ProjectID = "2"
	scopedReq.AllowedExistingProjectIDs = []string{"2"}
	_, err = ds.Put(ctx, scopedReq, bytes.NewReader(payload))
	require.ErrorIs(t, err, ErrExistingProjectScope)

	scopedReq.AllowedExistingProjectIDs = []string{"1", "2"}
	shared, err := ds.Put(ctx, scopedReq, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.False(t, shared.Created)
	assert.False(t, shared.Replaced)
	assert.Equal(t, "1", shared.DebugFile.ProjectID)

	// Re-upload with differing symcache content (same version) and different
	// original_sha256 replaces the stored symcache and updates metadata.
	updatedPayload := buildValidSymcacheBytesWithFunc(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO, "uzir::RunFrameV2()", 99)
	replaceReq := req
	replaceReq.OriginalSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	replaceReq.OriginalSize = 52 * 1024 * 1024
	replaceReq.Release = "1.4.1"
	resReplaced, err := ds.Put(ctx, replaceReq, bytes.NewReader(updatedPayload))
	require.NoError(t, err)
	assert.False(t, resReplaced.Created)
	assert.True(t, resReplaced.Replaced)
	assert.Equal(t, replaceReq.OriginalSHA256, resReplaced.DebugFile.OriginalSHA256)
	assert.Equal(t, replaceReq.OriginalSize, resReplaced.DebugFile.OriginalSize)
	assert.Equal(t, int64(len(updatedPayload)), resReplaced.DebugFile.SymcacheBytes)
	assert.Equal(t, "1.4.1", resReplaced.DebugFile.Release)
	assert.Equal(t, "1", resReplaced.DebugFile.ProjectID)

	openedAfter, err := ds.Open(ctx, debugID)
	require.NoError(t, err)
	framesAfter, ok, err := openedAfter.Reader.Lookup(0x1010)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, framesAfter, 1)
	assert.Equal(t, "uzir::RunFrameV2()", framesAfter[0].Function)
	assert.Equal(t, uint32(99), framesAfter[0].Line)
	require.NoError(t, openedAfter.Close())

	// Project scope is also enforced when attempting to replace differing symcache bytes.
	scopedReplaceReq := replaceReq
	scopedReplaceReq.ProjectID = "2"
	scopedReplaceReq.AllowedExistingProjectIDs = []string{"2"}
	_, err = ds.Put(ctx, scopedReplaceReq, bytes.NewReader(payload))
	require.ErrorIs(t, err, ErrExistingProjectScope)
}

func TestDifstoreValidationErrorsAndSizeLimit(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing, WithMaxSymcacheBytes(256))
	ctx := context.Background()

	debugIDBytes := [16]byte{0xaa, 0xbb, 0xcc, 0xdd, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c}
	debugID := debugid.Format(debugIDBytes)
	validPayload := buildValidSymcacheBytes(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindELF)

	baseReq := PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		ObjectName:     "libuzir.so.debug",
		OriginalSize:   1024,
		OriginalSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
	}

	// 1. Corrupt symcache -> ErrInvalidSymcache, nothing stored.
	_, err := ds.Put(ctx, baseReq, bytes.NewReader([]byte("not-a-symcache")))
	require.ErrorIs(t, err, ErrInvalidSymcache)
	_, err = backing.GetDebugFile(ctx, debugID)
	require.ErrorIs(t, err, storage.ErrNotFound)

	// 2. Request debug_id disagrees with symcache header -> ErrDebugIDMismatch naming both, nothing stored.
	mismatchReq := baseReq
	mismatchReq.DebugID = "00000000-0000-0000-0000-000000000000"
	_, err = ds.Put(ctx, mismatchReq, bytes.NewReader(validPayload))
	require.ErrorIs(t, err, ErrDebugIDMismatch)
	assert.Contains(t, err.Error(), mismatchReq.DebugID)
	assert.Contains(t, err.Error(), debugID)
	_, err = backing.GetDebugFile(ctx, debugID)
	require.ErrorIs(t, err, storage.ErrNotFound)

	// 3. Unsupported symcache format version -> ErrUnsupportedVersion naming both versions.
	futurePayload := append([]byte(nil), validPayload...)
	binary.LittleEndian.PutUint32(futurePayload[8:12], symcache.FormatVersion+99)
	_, err = ds.Put(ctx, baseReq, bytes.NewReader(futurePayload))
	require.ErrorIs(t, err, ErrUnsupportedVersion)
	assert.Contains(t, err.Error(), "100")
	assert.Contains(t, err.Error(), "1")

	// 4. Oversized upload -> ErrPayloadTooLarge without reading whole body.
	oversized := &countingReader{data: bytes.Repeat([]byte("A"), 10*1024)}
	_, err = ds.Put(ctx, baseReq, oversized)
	require.ErrorIs(t, err, ErrPayloadTooLarge)
	assert.LessOrEqual(t, oversized.read, int64(257), "must stop reading immediately after limit+1 bytes")
}

func TestDifstoreAtomicRollbackOnDBFailure(t *testing.T) {
	backing := openBackingStore(t)
	failingMeta := &failingUpsertStore{
		Store:   backing,
		failErr: errors.New("simulated sqlite failure"),
	}
	ds := New(failingMeta)
	ctx := context.Background()

	debugIDBytes := [16]byte{0xde, 0xad, 0xbe, 0xef, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc}
	debugID := debugid.Format(debugIDBytes)
	payload := buildValidSymcacheBytes(t, debugIDBytes, symcache.ArchAMD64, symcache.ObjectKindELF)

	_, err := ds.Put(ctx, PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		ObjectName:     "libuzir.so.debug",
		OriginalSize:   1024,
		OriginalSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
	}, bytes.NewReader(payload))
	require.Error(t, err)

	// Neither DB row nor disk file may remain.
	_, err = backing.GetDebugFile(ctx, debugID)
	require.ErrorIs(t, err, storage.ErrNotFound)

	expectedFile := filepath.Join(backing.DataDir(), filepath.FromSlash(symcacheRelPath(debugID, int(symcache.FormatVersion))))
	_, err = os.Stat(expectedFile)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestDifstoreAtomicReplaceOlderSymcacheVersion(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing)
	ctx := context.Background()

	debugIDBytes := [16]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10}
	debugID := debugid.Format(debugIDBytes)
	sha := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

	// Seed an older symcache_version (0) row and file directly in storage.
	oldRel := symcacheRelPath(debugID, 0)
	oldFull := filepath.Join(backing.DataDir(), filepath.FromSlash(oldRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(oldFull), 0o700))
	require.NoError(t, os.WriteFile(oldFull, []byte("legacy-v0"), 0o600))
	_, err := backing.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         debugID,
		ProjectID:       "1",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "uzir.dSYM",
		OriginalSize:    2048,
		OriginalSHA256:  sha,
		SymcacheRelPath: oldRel,
		SymcacheBytes:   9,
		SymcacheVersion: 0,
		ArchiveKey:      "prod/debug-files/" + debugID,
		UploadedAt:      time.Now().UTC().Add(-time.Hour),
	})
	require.NoError(t, err)

	// Upload a current FormatVersion symcache for the same debug_id + original_sha256.
	payload := buildValidSymcacheBytes(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO)
	res, err := ds.Put(ctx, PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		ObjectName:     "uzir.dSYM",
		OriginalSize:   2048,
		OriginalSHA256: sha,
	}, bytes.NewReader(payload))
	require.NoError(t, err)
	assert.False(t, res.Created)
	assert.True(t, res.Replaced)
	assert.Equal(t, int(symcache.FormatVersion), res.DebugFile.SymcacheVersion)
	assert.Equal(t, "prod/debug-files/"+debugID, res.DebugFile.ArchiveKey)

	// Old version file is removed and new version is openable.
	_, err = os.Stat(oldFull)
	require.ErrorIs(t, err, os.ErrNotExist)

	opened, err := ds.Open(ctx, debugID)
	require.NoError(t, err)
	require.NoError(t, opened.Close())
}

func TestDifstoreNeverServesHalfPresentEntry(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing)
	ctx := context.Background()

	debugID := "fedcba98-7654-3210-fedc-ba9876543210"
	_, err := backing.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         debugID,
		ProjectID:       "1",
		ObjectKind:      "elf",
		Arch:            "arm64",
		ObjectName:      "missing.so.debug",
		OriginalSize:    100,
		OriginalSHA256:  "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		SymcacheRelPath: symcacheRelPath(debugID, 1),
		SymcacheBytes:   64,
		SymcacheVersion: 1,
		UploadedAt:      time.Now().UTC(),
	})
	require.NoError(t, err)

	_, err = ds.Get(ctx, debugID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = ds.Open(ctx, debugID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestDifstoreConcurrentPutAndPrunePreservesCommittedFiles(t *testing.T) {
	backing := openBackingStore(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	ds := New(backing, WithClock(func() time.Time { return now }))
	ctx := context.Background()

	const totalUploads = 24
	debugIDs := make([]string, totalUploads)

	var wg sync.WaitGroup
	errCh := make(chan error, totalUploads+4)

	// Upload workers commit fresh symcaches concurrently with repeated retention sweeps.
	for index := range totalUploads {
		var rawID [16]byte
		rawID[0] = byte(index + 1)
		rawID[15] = byte(index + 1)
		debugID := debugid.Format(rawID)
		debugIDs[index] = debugID
		payload := buildValidSymcacheBytes(t, rawID, symcache.ArchARM64, symcache.ObjectKindMachO)

		wg.Go(func() {
			_, putErr := ds.Put(ctx, PutRequest{
				ProjectID:      "1",
				DebugID:        debugID,
				ObjectName:     "uzir.dSYM",
				OriginalSize:   1024,
				OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}, bytes.NewReader(payload))
			if putErr != nil {
				errCh <- putErr
			}
		})
	}

	// Concurrent retention sweeps must never delete a newly committed symcache as a false orphan.
	for range 4 {
		wg.Go(func() {
			for range 8 {
				if _, pruneErr := backing.PruneDebugFiles(ctx, now); pruneErr != nil {
					errCh <- pruneErr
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

	// Every committed symcache must still exist in meta.db and open cleanly from disk.
	for _, debugID := range debugIDs {
		opened, err := ds.Open(ctx, debugID)
		require.NoError(t, err, "committed symcache %s was lost during concurrent prune", debugID)
		require.NoError(t, opened.Close())
	}
}

func TestDifstoreVersionDowngradeRejectedRegardlessOfOriginalSHA256(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing)
	ctx := context.Background()

	debugIDBytes := [16]byte{0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x30}
	debugID := debugid.Format(debugIDBytes)
	newerVersion := int(symcache.FormatVersion) + 1
	newerRel := symcacheRelPath(debugID, newerVersion)
	newerFull := filepath.Join(backing.DataDir(), filepath.FromSlash(newerRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(newerFull), 0o700))
	require.NoError(t, os.WriteFile(newerFull, []byte("future-v2"), 0o600))
	_, err := backing.UpsertDebugFile(ctx, model.DebugFile{
		DebugID:         debugID,
		ProjectID:       "1",
		ObjectKind:      "macho",
		Arch:            "arm64",
		ObjectName:      "uzir.dSYM",
		OriginalSize:    2048,
		OriginalSHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		SymcacheRelPath: newerRel,
		SymcacheBytes:   9,
		SymcacheVersion: newerVersion,
		UploadedAt:      time.Now().UTC(),
	})
	require.NoError(t, err)

	payload := buildValidSymcacheBytes(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO)
	_, err = ds.Put(ctx, PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		ObjectName:     "uzir.dSYM",
		OriginalSize:   2048,
		OriginalSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}, bytes.NewReader(payload))
	require.ErrorIs(t, err, ErrUnsupportedVersion)
}

func TestDifstoreAtomicRollbackRestoresPreviousFileOnReplaceDBFailure(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing)
	ctx := context.Background()

	debugIDBytes := [16]byte{0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40}
	debugID := debugid.Format(debugIDBytes)
	initialPayload := buildValidSymcacheBytesWithFunc(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO, "uzir::Initial()", 10)
	updatedPayload := buildValidSymcacheBytesWithFunc(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO, "uzir::Updated()", 20)

	initialReq := PutRequest{
		ProjectID:      "1",
		DebugID:        debugID,
		ObjectName:     "uzir.dSYM",
		OriginalSize:   1024,
		OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	res, err := ds.Put(ctx, initialReq, bytes.NewReader(initialPayload))
	require.NoError(t, err)
	require.True(t, res.Created)

	// Attempt a same-version content replacement when meta.UpsertDebugFile fails.
	failingDS := New(&failingUpsertStore{
		Store:   backing,
		failErr: errors.New("simulated sqlite failure on replace"),
	})
	replaceReq := initialReq
	replaceReq.OriginalSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_, err = failingDS.Put(ctx, replaceReq, bytes.NewReader(updatedPayload))
	require.Error(t, err)

	// Both the DB row and the prior symcache file on disk must remain intact.
	opened, err := ds.Open(ctx, debugID)
	require.NoError(t, err)
	assert.Equal(t, initialReq.OriginalSHA256, opened.Meta.OriginalSHA256)
	frames, ok, err := opened.Reader.Lookup(0x1010)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, frames, 1)
	assert.Equal(t, "uzir::Initial()", frames[0].Function)
	require.NoError(t, opened.Close())
}

func TestDifstoreConcurrentPutSameDebugIDWithDifferentOriginalSHA256(t *testing.T) {
	backing := openBackingStore(t)
	ds := New(backing)
	ctx := context.Background()

	debugIDBytes := [16]byte{0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x50}
	debugID := debugid.Format(debugIDBytes)
	payloadA := buildValidSymcacheBytesWithFunc(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO, "uzir::VariantA()", 11)
	payloadB := buildValidSymcacheBytesWithFunc(t, debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO, "uzir::VariantB()", 22)

	shas := []string{
		"1111111111111111111111111111111111111111111111111111111111111111",
		"2222222222222222222222222222222222222222222222222222222222222222",
		"3333333333333333333333333333333333333333333333333333333333333333",
		"4444444444444444444444444444444444444444444444444444444444444444",
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for idx := range 16 {
		payload := payloadA
		if idx%2 == 1 {
			payload = payloadB
		}
		sha := shas[idx%len(shas)]
		wg.Go(func() {
			_, putErr := ds.Put(ctx, PutRequest{
				ProjectID:      "1",
				DebugID:        debugID,
				ObjectName:     "uzir.dSYM",
				OriginalSize:   2048,
				OriginalSHA256: sha,
			}, bytes.NewReader(payload))
			if putErr != nil {
				errCh <- putErr
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}

	opened, err := ds.Open(ctx, debugID)
	require.NoError(t, err)
	frames, ok, err := opened.Reader.Lookup(0x1010)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, frames, 1)
	assert.Contains(t, []string{"uzir::VariantA()", "uzir::VariantB()"}, frames[0].Function)
	require.NoError(t, opened.Close())
}

func TestDifstoreCacheIdentity(t *testing.T) {
	id := [16]byte{0x93, 0xc1, 0xa1, 0x6f, 0x14, 0xe7, 0xc9, 0x15, 0x0f, 0xe1, 0xa5, 0x7c, 0x06, 0x31, 0x3b, 0x3d}
	for _, tc := range []struct {
		name                     string
		kind                     symcache.ObjectKind
		arch                     symcache.Arch
		requestKind, requestArch string
		want                     error
	}{
		{"macho", symcache.ObjectKindMachO, symcache.ArchARM64, "macho", "arm64", nil},
		{"elf", symcache.ObjectKindELF, symcache.ArchAMD64, "elf", "amd64", nil},
		{"pe", symcache.ObjectKindPE, symcache.ArchAMD64, "pe", "x86_64", nil},
		{"pe inferred", symcache.ObjectKindPE, symcache.ArchAMD64, "", "", nil},
		{"pe alias", symcache.ObjectKindPE, symcache.ArchAMD64, "pe", "amd64", nil},
		{"missing kind", symcache.ObjectKindUnknown, symcache.ArchAMD64, "", "", ErrInvalidSymcache},
		{"unsupported kind", 255, symcache.ArchAMD64, "", "", ErrInvalidSymcache},
		{"missing arch", symcache.ObjectKindPE, symcache.ArchUnknown, "", "", ErrInvalidSymcache},
		{"unsupported arch", symcache.ObjectKindELF, 65535, "", "", ErrInvalidSymcache},
		{"pe arm64", symcache.ObjectKindPE, symcache.ArchARM64, "", "", ErrInvalidSymcache},
		{"pe arm", symcache.ObjectKindPE, symcache.ArchARM, "", "", ErrInvalidSymcache},
		{"pe x86", symcache.ObjectKindPE, symcache.ArchX86, "", "", ErrInvalidSymcache},
		{"wrong kind", symcache.ObjectKindPE, symcache.ArchAMD64, "elf", "", ErrInvalidRequest},
		{"wrong arch", symcache.ObjectKindPE, symcache.ArchAMD64, "pe", "x86", ErrInvalidRequest},
		{"zero GUID", symcache.ObjectKindPE, symcache.ArchAMD64, "", "", ErrInvalidSymcache},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawID := id
			if tc.name == "zero GUID" {
				rawID = [16]byte{}
			}
			backing := openBackingStore(t)
			ds := New(backing)
			req := PutRequest{
				ProjectID: "1", DebugID: debugid.Format(rawID), ObjectName: "game",
				ObjectKind: tc.requestKind, Arch: tc.requestArch,
				OriginalSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}
			payload := buildValidSymcacheBytes(t, rawID, tc.arch, tc.kind)
			result, err := ds.Put(t.Context(), req, bytes.NewReader(payload))
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				_, err = ds.GetMetadata(t.Context(), req.DebugID)
				require.ErrorIs(t, err, ErrNotFound)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.kind.String(), result.DebugFile.ObjectKind)
			if tc.kind == symcache.ObjectKindPE {
				assert.Equal(t, "x86_64", result.DebugFile.Arch)
			} else {
				assert.Equal(t, tc.arch.String(), result.DebugFile.Arch)
			}
			// Never resolve from a valid cache filed under a different identity.
			fullPath := filepath.Join(backing.DataDir(), result.DebugFile.SymcacheRelPath)
			payload[12] ^= 1 // first byte of the header UUID
			require.NoError(t, os.WriteFile(fullPath, payload, 0o600))
			opened, err := ds.Open(t.Context(), req.DebugID)
			if opened != nil {
				require.NoError(t, opened.Close())
			}
			require.ErrorIs(t, err, ErrDebugIDMismatch)
		})
	}
}
