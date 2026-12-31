// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package archive

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func TestCompressDecompressFileRoundtrip(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "sample.db")
	zstPath := filepath.Join(dir, "sample.db.zst")
	outPath := filepath.Join(dir, "restored.db")

	original := bytes.Repeat([]byte("observe-sqlite-page-data-0123456789\n"), 2000)
	require.NoError(t, os.WriteFile(srcPath, original, 0o600))

	require.NoError(t, CompressFile(srcPath, zstPath))
	compressedInfo, err := os.Stat(zstPath)
	require.NoError(t, err)
	assert.Less(t, compressedInfo.Size(), int64(len(original)/5))

	require.NoError(t, DecompressFile(zstPath, outPath))
	restored, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, original, restored)
}

func TestCompressDirTarZstd(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "attachments")
	require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "evt-1"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "evt-2"), 0o755))

	bugReport := []byte(`{"player":"hero","summary":"stuck in wall"}`)
	minidump := []byte{0x4d, 0x44, 0x4d, 0x50, 0x00, 0x01, 0x02, 0x03}
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "evt-1", "bug_report.json"), bugReport, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "evt-2", "event.minidump"), minidump, 0o600))

	dstPath := filepath.Join(dir, "2026-12-06.tar.zst")
	require.NoError(t, CompressDirTarZstd(srcDir, dstPath))

	file, err := os.Open(dstPath)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()

	decoder, err := zstd.NewReader(file)
	require.NoError(t, err)
	defer decoder.Close()

	tarReader := tar.NewReader(decoder)
	extracted := make(map[string][]byte)
	for {
		header, nextErr := tarReader.Next()
		if nextErr == io.EOF {
			break
		}
		require.NoError(t, nextErr)
		payload, readErr := io.ReadAll(tarReader)
		require.NoError(t, readErr)
		extracted[header.Name] = payload
	}

	assert.Equal(t, map[string][]byte{
		"evt-1/bug_report.json": bugReport,
		"evt-2/event.minidump":  minidump,
	}, extracted)
}

func TestS3ArchiverUploadDownloadAndSigV4(t *testing.T) {
	const (
		accessKey = "LINODE_TEST_ACCESS"
		secretKey = "LINODE_TEST_SECRET_KEY_123456"
		region    = "us-ord-1"
		bucket    = "observe-archive"
		prefix    = "prod"
	)

	fixedTime := time.Date(2026, 12, 7, 0, 5, 0, 0, time.UTC)

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
		auths   []string
	)

	mockS3 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}

		// Verify SigV4 headers and cryptographic signature independently.
		amzDate := req.Header.Get("X-Amz-Date")
		payloadHash := req.Header.Get("X-Amz-Content-Sha256")
		authHeader := req.Header.Get("Authorization")
		if amzDate == "" || payloadHash == "" || authHeader == "" {
			http.Error(writer, "missing sigv4 headers", http.StatusForbidden)
			return
		}

		sum := sha256.Sum256(body)
		actualHash := hex.EncodeToString(sum[:])
		if payloadHash != actualHash {
			http.Error(writer, "payload hash mismatch", http.StatusBadRequest)
			return
		}

		expectedDate := fixedTime.Format("20060102T150405Z")
		if amzDate != expectedDate {
			http.Error(writer, "unexpected date", http.StatusForbidden)
			return
		}

		canonicalReq := strings.Join([]string{
			req.Method,
			canonicalEncodePath(req.URL.Path),
			canonicalEncodeQuery(req.URL.Query()),
			"host:" + req.Host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + amzDate + "\n",
			"host;x-amz-content-sha256;x-amz-date",
			payloadHash,
		}, "\n")
		scope := "20261207/" + region + "/s3/aws4_request"
		stringToSign := strings.Join([]string{
			awsAlgo,
			amzDate,
			scope,
			sha256Hex([]byte(canonicalReq)),
		}, "\n")
		signingKey := deriveSigningKey(secretKey, "20261207", region, "s3")
		expectedSig := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
		expectedAuth := "AWS4-HMAC-SHA256 Credential=" + accessKey + "/" + scope + ", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=" + expectedSig
		if authHeader != expectedAuth {
			http.Error(writer, "signature mismatch", http.StatusForbidden)
			return
		}

		mu.Lock()
		defer mu.Unlock()
		auths = append(auths, authHeader)

		switch req.Method {
		case http.MethodPut:
			objects[req.URL.Path] = body
			writer.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[req.URL.Path]
			if !ok {
				http.Error(writer, "not found", http.StatusNotFound)
				return
			}
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(data)
		default:
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	archiver, err := NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    region,
		Bucket:    bucket,
		Prefix:    prefix,
		AccessKey: accessKey,
		SecretKey: secretKey,
	}, WithClock(func() time.Time { return fixedTime }))
	require.NoError(t, err)

	dir := t.TempDir()
	srcDB := filepath.Join(dir, "2026-12-06.db")
	rawDBContent := bytes.Repeat([]byte("SQLite format 3\x00observe-partition-block"), 500)
	require.NoError(t, os.WriteFile(srcDB, rawDBContent, 0o600))

	ctx := context.Background()
	require.NoError(t, archiver.UploadPartition(ctx, "2026-12-06", srcDB))

	attachDir := filepath.Join(dir, "attachments", "2026-12-06")
	require.NoError(t, os.MkdirAll(filepath.Join(attachDir, "evt-99"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(attachDir, "evt-99", "telemetry.json"), []byte(`{"fps":60}`), 0o600))
	require.NoError(t, archiver.UploadAttachments(ctx, "2026-12-06", attachDir))

	// Missing attachment directory is a clean no-op.
	require.NoError(t, archiver.UploadAttachments(ctx, "2026-12-05", filepath.Join(dir, "does-not-exist")))

	mu.Lock()
	_, hasPart := objects["/observe-archive/prod/partitions/2026-12-06.db.zst"]
	initialAttachBytes, hasAttach := objects["/observe-archive/prod/attachments/2026-12-06.tar.zst"]
	_, hasMissingAttach := objects["/observe-archive/prod/attachments/2026-12-05.tar.zst"]
	mu.Unlock()
	assert.True(t, hasPart)
	assert.True(t, hasAttach)
	assert.False(t, hasMissingAttach)

	// Removing all files while leaving the day directory empty must overwrite
	// the archived tar.zst with an empty tar archive rather than skipping upload.
	require.NoError(t, os.RemoveAll(filepath.Join(attachDir, "evt-99")))
	require.NoError(t, archiver.UploadAttachments(ctx, "2026-12-06", attachDir))
	mu.Lock()
	emptyAttachBytes := objects["/observe-archive/prod/attachments/2026-12-06.tar.zst"]
	mu.Unlock()
	assert.NotEqual(t, initialAttachBytes, emptyAttachBytes)
	emptyZstPath := filepath.Join(dir, "empty-attach.tar.zst")
	require.NoError(t, os.WriteFile(emptyZstPath, emptyAttachBytes, 0o600))
	emptyTarPath := filepath.Join(dir, "empty-attach.tar")
	require.NoError(t, DecompressFile(emptyZstPath, emptyTarPath))
	emptyTarFile, err := os.Open(emptyTarPath)
	require.NoError(t, err)
	defer func() { _ = emptyTarFile.Close() }()
	_, nextErr := tar.NewReader(emptyTarFile).Next()
	require.ErrorIs(t, nextErr, io.EOF)

	// Download decompressed .db.
	restoredDB := filepath.Join(dir, "downloaded", "2026-12-06.db")
	require.NoError(t, archiver.DownloadPartition(ctx, "2026-12-06", restoredDB))
	gotRaw, err := os.ReadFile(restoredDB)
	require.NoError(t, err)
	assert.Equal(t, rawDBContent, gotRaw)

	// Download compressed .db.zst directly.
	restoredZst := filepath.Join(dir, "downloaded", "2026-12-06.db.zst")
	require.NoError(t, archiver.DownloadPartition(ctx, "2026-12-06", restoredZst))
	decompressedFromZst := filepath.Join(dir, "downloaded", "from-zst.db")
	require.NoError(t, DecompressFile(restoredZst, decompressedFromZst))
	gotFromZst, err := os.ReadFile(decompressedFromZst)
	require.NoError(t, err)
	assert.Equal(t, rawDBContent, gotFromZst)

	// Missing remote day returns an error.
	require.Error(t, archiver.DownloadPartition(ctx, "2020-01-01", filepath.Join(dir, "missing.db")))

	// Upload and download coarse rollup partitions under rollups/<tier>/<period>.db.zst.
	rollup1hDB := filepath.Join(dir, "2026-12.db")
	rollup1hContent := bytes.Repeat([]byte("SQLite format 3\x00observe-rollup-1h"), 400)
	require.NoError(t, os.WriteFile(rollup1hDB, rollup1hContent, 0o600))
	require.NoError(t, archiver.UploadRollup(ctx, "1h", "2026-12", rollup1hDB))

	rollup1dDB := filepath.Join(dir, "2026.db")
	rollup1dContent := bytes.Repeat([]byte("SQLite format 3\x00observe-rollup-1d"), 400)
	require.NoError(t, os.WriteFile(rollup1dDB, rollup1dContent, 0o600))
	require.NoError(t, archiver.UploadRollup(ctx, "1d", "2026", rollup1dDB))

	mu.Lock()
	_, hasRollup1h := objects["/observe-archive/prod/rollups/1h/2026-12.db.zst"]
	_, hasRollup1d := objects["/observe-archive/prod/rollups/1d/2026.db.zst"]
	mu.Unlock()
	assert.True(t, hasRollup1h, "1h coarse rollup must upload under rollups/1h/ prefix")
	assert.True(t, hasRollup1d, "1d coarse rollup must upload under rollups/1d/ prefix")

	restoredRollupDB := filepath.Join(dir, "downloaded", "rollups-1h-2026-12.db")
	require.NoError(t, archiver.DownloadRollup(ctx, "1h", "2026-12", restoredRollupDB))
	gotRollupRaw, err := os.ReadFile(restoredRollupDB)
	require.NoError(t, err)
	assert.Equal(t, rollup1hContent, gotRollupRaw)

	restoredRollupZst := filepath.Join(dir, "downloaded", "rollups-1d-2026.db.zst")
	require.NoError(t, archiver.DownloadRollup(ctx, "1d", "2026", restoredRollupZst))
	decompressedRollup := filepath.Join(dir, "downloaded", "rollups-1d-2026-unpacked.db")
	require.NoError(t, DecompressFile(restoredRollupZst, decompressedRollup))
	gotRollup1d, err := os.ReadFile(decompressedRollup)
	require.NoError(t, err)
	assert.Equal(t, rollup1dContent, gotRollup1d)

	// Invalid rollup key segments are rejected fail-closed.
	require.Error(t, archiver.UploadRollup(ctx, "", "2026-12", rollup1hDB))
	require.Error(t, archiver.UploadRollup(ctx, "../1h", "2026-12", rollup1hDB))
	require.Error(t, archiver.UploadRollup(ctx, "1h", "../2026-12", rollup1hDB))
	require.Error(t, archiver.UploadRollup(ctx, "1h", "2026/12", rollup1hDB))
	require.Error(t, archiver.DownloadRollup(ctx, "1h", "", filepath.Join(dir, "bad.db")))
}

func TestS3ArchiverURLStylesAndValidation(t *testing.T) {
	pathStyle, err := NewS3Archiver(config.ArchiveConfig{
		Endpoint:  "https://us-ord-1.linodeobjects.com",
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		Prefix:    "/prod/",
		AccessKey: "key",
		SecretKey: "secret",
	})
	require.NoError(t, err)
	assert.Equal(t,
		"https://us-ord-1.linodeobjects.com/observe-archive/prod/partitions/2026-12-06.db.zst",
		pathStyle.objectURL(pathStyle.objectKey("partitions", "2026-12-06.db.zst")),
	)

	vhostStyle, err := NewS3Archiver(config.ArchiveConfig{
		Endpoint:  "https://us-ord-1.linodeobjects.com",
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		AccessKey: "key",
		SecretKey: "secret",
	}, WithVirtualHostStyle(true))
	require.NoError(t, err)
	assert.Equal(t,
		"https://observe-archive.us-ord-1.linodeobjects.com/partitions/2026-12-06.db.zst",
		vhostStyle.objectURL(vhostStyle.objectKey("partitions", "2026-12-06.db.zst")),
	)

	_, err = NewS3Archiver(config.ArchiveConfig{})
	require.Error(t, err)
}

func TestS3ArchiverPresignDebugFilePutAndGetSigV4(t *testing.T) {
	const (
		accessKey = "LINODE_TEST_ACCESS"
		secretKey = "LINODE_TEST_SECRET_KEY_123456"
		region    = "us-ord-1"
		bucket    = "observe-archive"
		prefix    = "prod"
		debugID   = "12345678-1234-4321-8765-abcdef012345"
	)

	fixedTime := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)

	mockS3 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		query := req.URL.Query()
		sig := query.Get("X-Amz-Signature")
		if sig == "" {
			http.Error(writer, "missing presign signature", http.StatusForbidden)
			return
		}
		amzDate := query.Get("X-Amz-Date")
		expectedDate := fixedTime.Format("20060102T150405Z")
		if amzDate != expectedDate {
			http.Error(writer, "unexpected date", http.StatusForbidden)
			return
		}
		if query.Get("X-Amz-Algorithm") != awsAlgo {
			http.Error(writer, "unexpected algorithm", http.StatusForbidden)
			return
		}
		if query.Get("X-Amz-SignedHeaders") != "host" {
			http.Error(writer, "unexpected signed headers", http.StatusForbidden)
			return
		}

		// Recompute SigV4 query signature independently without X-Amz-Signature.
		unsignedQuery := req.URL.Query()
		unsignedQuery.Del("X-Amz-Signature")
		canonicalReq := strings.Join([]string{
			req.Method,
			canonicalEncodePath(req.URL.Path),
			canonicalEncodeQuery(unsignedQuery),
			"host:" + req.Host + "\n",
			"host",
			unsignedPayload,
		}, "\n")
		scope := "20261208/" + region + "/s3/aws4_request"
		stringToSign := strings.Join([]string{
			awsAlgo,
			amzDate,
			scope,
			sha256Hex([]byte(canonicalReq)),
		}, "\n")
		signingKey := deriveSigningKey(secretKey, "20261208", region, "s3")
		expectedSig := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
		if sig != expectedSig {
			http.Error(writer, "presign signature mismatch", http.StatusForbidden)
			return
		}

		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case http.MethodPut:
			body, err := io.ReadAll(req.Body)
			if err != nil {
				http.Error(writer, err.Error(), http.StatusInternalServerError)
				return
			}
			objects[req.URL.Path] = body
			writer.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[req.URL.Path]
			if !ok {
				http.Error(writer, "not found", http.StatusNotFound)
				return
			}
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(data)
		default:
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	archiver, err := NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    region,
		Bucket:    bucket,
		Prefix:    prefix,
		AccessKey: accessKey,
		SecretKey: secretKey,
	}, WithClock(func() time.Time { return fixedTime }))
	require.NoError(t, err)

	ctx := context.Background()
	putPresign, err := archiver.PresignPutDebugFile(ctx, debugID, 10*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, http.MethodPut, putPresign.Method)
	assert.Equal(t, "prod/debug-files/"+debugID, putPresign.ObjectKey)
	assert.Equal(t, fixedTime.Add(10*time.Minute), putPresign.ExpiresAt)
	assert.Contains(t, putPresign.URL, "X-Amz-Expires=600")
	assert.Contains(t, putPresign.URL, "X-Amz-Signature=")

	// Transfer an original debug payload directly to mock S3 using the presigned PUT URL.
	originalBytes := bytes.Repeat([]byte("DWARF-ORIGINAL-DEBUG-PAYLOAD"), 256)
	putReq, err := http.NewRequestWithContext(ctx, putPresign.Method, putPresign.URL, bytes.NewReader(originalBytes))
	require.NoError(t, err)
	putResp, err := http.DefaultClient.Do(putReq)
	require.NoError(t, err)
	_ = putResp.Body.Close()
	require.Equal(t, http.StatusOK, putResp.StatusCode)

	// Presign GET using the stored object key and verify download succeeds.
	getPresign, err := archiver.PresignGetDebugFile(ctx, putPresign.ObjectKey, 0)
	require.NoError(t, err)
	assert.Equal(t, http.MethodGet, getPresign.Method)
	assert.Equal(t, putPresign.ObjectKey, getPresign.ObjectKey)
	assert.Equal(t, fixedTime.Add(DefaultPresignExpiry), getPresign.ExpiresAt)

	getReq, err := http.NewRequestWithContext(ctx, getPresign.Method, getPresign.URL, nil)
	require.NoError(t, err)
	getResp, err := http.DefaultClient.Do(getReq)
	require.NoError(t, err)
	downloaded, err := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, getResp.StatusCode)
	assert.Equal(t, originalBytes, downloaded)
}

func TestS3ArchiverPresignValidation(t *testing.T) {
	archiver, err := NewS3Archiver(config.ArchiveConfig{
		Endpoint:  "https://us-ord-1.linodeobjects.com",
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		Prefix:    "prod",
		AccessKey: "key",
		SecretKey: "secret",
	})
	require.NoError(t, err)

	ctx := context.Background()

	_, err = archiver.PresignPutDebugFile(ctx, "", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignPutDebugFile(ctx, "../escape", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignPutDebugFile(ctx, "a/b", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignPutDebugFile(ctx, "12345678-1234-4321-8765-abcdef012345", -time.Second)
	require.Error(t, err)
	_, err = archiver.PresignPutDebugFile(ctx, "12345678-1234-4321-8765-abcdef012345", MaxPresignExpiry+time.Second)
	require.Error(t, err)

	_, err = archiver.PresignGetDebugFile(ctx, "", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignGetDebugFile(ctx, "/leading/slash", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignGetDebugFile(ctx, "prod/../secret", 5*time.Minute)
	require.Error(t, err)
	_, err = archiver.PresignGetDebugFile(ctx, "prod/debug-files/abc", MaxPresignExpiry+time.Second)
	require.Error(t, err)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = archiver.PresignPutDebugFile(canceledCtx, "12345678-1234-4321-8765-abcdef012345", 5*time.Minute)
	require.ErrorIs(t, err, context.Canceled)
	_, err = archiver.PresignGetDebugFile(canceledCtx, "prod/debug-files/abc", 5*time.Minute)
	require.ErrorIs(t, err, context.Canceled)
}
