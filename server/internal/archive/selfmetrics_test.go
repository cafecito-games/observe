// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package archive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func TestS3Archiver_RecordsCompressDurationAndUploadedBytes(t *testing.T) {
	ctx := context.Background()
	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(statusCode)
	}))
	t.Cleanup(srv.Close)

	archiver, err := NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  srv.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		AccessKey: "test-key",
		SecretKey: "test-secret",
	})
	require.NoError(t, err)

	dbPath := filepath.Join(t.TempDir(), "2026-12-10.db")
	require.NoError(t, os.WriteFile(dbPath, []byte("sample sqlite partition bytes for compression"), 0o600))

	require.NoError(t, archiver.UploadPartition(ctx, "2026-12-10", dbPath))
	hist := archiver.CompressDurationSnapshot()
	require.NotNil(t, hist)
	assert.Equal(t, uint64(1), hist.Count)
	uploadedAfterOK := archiver.UploadedBytes()
	assert.Positive(t, uploadedAfterOK)

	// Failed upload compresses but must not increment uploaded_bytes.
	statusCode = http.StatusForbidden
	require.Error(t, archiver.UploadPartition(ctx, "2026-12-09", dbPath))
	assert.Equal(t, uint64(2), archiver.CompressDurationSnapshot().Count)
	assert.Equal(t, uploadedAfterOK, archiver.UploadedBytes())
}
