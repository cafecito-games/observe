// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) {
	return f(p)
}

type failingPresignArchiver struct {
	putErr error
	getErr error
}

const (
	testDebugFileQueryToken       = "test-query-token-difs"
	testDebugFileAdminToken       = "test-admin-token-difs"
	testDebugFileUploadToken      = "test-upload-token-difs"
	testDebugFileOtherUploadToken = "test-other-upload-token-difs"
)

func (f *failingPresignArchiver) UploadPartition(_ context.Context, _, _ string) error { return nil }
func (f *failingPresignArchiver) UploadAttachments(_ context.Context, _, _ string) error {
	return nil
}
func (f *failingPresignArchiver) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}
func (f *failingPresignArchiver) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}
func (f *failingPresignArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, f.putErr
}
func (f *failingPresignArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, f.getErr
}

func newTestDebugFileServer(t *testing.T, maxSymcacheBytes int64, archiver archive.Archiver) (*Server, http.Handler, string) {
	t.Helper()
	cfg := &config.Config{
		Server: config.ServerConfig{
			QueryToken:       testDebugFileQueryToken,
			AdminToken:       testDebugFileAdminToken,
			MaxSymcacheBytes: maxSymcacheBytes,
		},
		Storage: config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
		},
		Projects: []config.ProjectConfig{
			{ID: "1", Slug: "uzir-client", PublicKeys: []string{"pub-key-1"}, UploadKeys: []string{testDebugFileUploadToken}},
			{ID: "2", Slug: "uzir-server", PublicKeys: []string{"pub-key-2"}, UploadKeys: []string{testDebugFileOtherUploadToken}},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})

	var opts []Option
	if archiver != nil {
		opts = append(opts, WithArchiver(archiver))
	}
	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)

	return srv, srv.queryHandler(), testDebugFileQueryToken
}

func buildTestSymcache(t *testing.T, debugID [16]byte) (string, []byte) {
	t.Helper()
	writer := symcache.NewWriter(debugID, symcache.ArchARM64, symcache.ObjectKindMachO)
	fileIdx := writer.AddFile("scene/main/node.cpp")
	fnIdx := writer.AddFunc(symcache.FuncInput{
		Name:     "Node::_notification(int)",
		Parent:   symcache.NoParent,
		CallFile: symcache.NoFile,
		CallLine: 0,
	})
	writer.AddRange(symcache.RangeInput{
		StartAddr: 0x2000,
		EndAddr:   0x2080,
		LeafFunc:  fnIdx,
		File:      fileIdx,
		Line:      101,
	})
	var buf bytes.Buffer
	_, err := writer.WriteTo(&buf)
	require.NoError(t, err)

	formattedID := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		debugID[0:4], debugID[4:6], debugID[6:8], debugID[8:10], debugID[10:16])
	return formattedID, buf.Bytes()
}

func uploadSymcacheRequest(debugID string, params url.Values, body io.Reader, token string) *http.Request {
	req := httptest.NewRequest(http.MethodPut, "/v1/debug-files/"+debugID+"/symcache?"+params.Encode(), body)
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestDebugFileUploadRoutesAvailableOnIngestListener(t *testing.T) {
	srv, _, queryToken := newTestDebugFileServer(t, 1024*1024, nil)
	handler := srv.ingestHandler()
	queryDevice := enrollDeviceWithGrants(t, srv.store, "query-device", []string{model.DeviceGrantQuery})

	debugIDBytes := [16]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x01}
	debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)
	params := url.Values{
		"project":         {"uzir-client"},
		"object_name":     {"uzir.dSYM"},
		"original_sha256": {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"original_size":   {"1048576"},
	}

	for name, token := range map[string]string{
		"missing bearer":       "",
		"query token":          queryToken,
		"query device":         queryDevice.Token,
		"other project upload": testDebugFileOtherUploadToken,
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), token))
			if token == "" {
				assert.Equal(t, http.StatusUnauthorized, rec.Code)
				return
			}
			assert.Equal(t, http.StatusForbidden, rec.Code)
		})
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), testDebugFileUploadToken))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), testDebugFileAdminToken))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	for _, endpoint := range []struct {
		path string
		body string
	}{
		{"/v1/debug-files/" + debugID + "/archive/presign-put", ""},
		{"/v1/debug-files/" + debugID + "/archive/confirm", `{"object_key":"debug-files/` + debugID + `"}`},
	} {
		for _, auth := range []struct {
			token  string
			status int
		}{
			{token: testDebugFileUploadToken, status: http.StatusNotImplemented},
			{token: testDebugFileAdminToken, status: http.StatusNotImplemented},
			{token: testDebugFileOtherUploadToken, status: http.StatusForbidden},
		} {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, endpoint.path, bytes.NewBufferString(endpoint.body))
			req.Header.Set("Authorization", "Bearer "+auth.token)
			if endpoint.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			handler.ServeHTTP(rec, req)
			assert.Equal(t, auth.status, rec.Code, "%s with token %q", endpoint.path, auth.token)
			if auth.status == http.StatusNotImplemented {
				assert.Contains(t, rec.Body.String(), "storage.archive.enabled", endpoint.path)
			}
			if auth.status == http.StatusForbidden {
				assert.Contains(t, rec.Body.String(), "not authorized for this debug file", endpoint.path)
				assert.NotContains(t, rec.Body.String(), `project "1"`, endpoint.path)
			}
		}
	}

	for _, endpoint := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1/debug-files"},
		{http.MethodPost, "/v1/debug-files/" + debugID + "/archive/presign-get"},
	} {
		rec = httptest.NewRecorder()
		req := httptest.NewRequest(endpoint.method, endpoint.path, nil)
		req.Header.Set("Authorization", "Bearer "+testDebugFileUploadToken)
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code, endpoint.path)
	}
}

func TestDebugFilesAuthAndFailClosedTable(t *testing.T) {
	srv, handler, token := newTestDebugFileServer(t, 512, nil)

	debugIDBytes := [16]byte{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80, 0x90, 0xa0, 0xb0, 0xc0, 0xd0, 0xe0, 0xf0, 0x01}
	debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)
	sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	baseParams := func() url.Values {
		return url.Values{
			"project":         {"uzir-client"},
			"object_name":     {"uzir.dSYM"},
			"original_sha256": {sha1},
			"original_size":   {"1048576"},
			"release":         {"1.5.0"},
		}
	}

	// 1. Unauthenticated requests are rejected 401.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader(symcacheBytes), ""))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/debug-files", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Corrupt symcache fails symbolic/symcache validation -> 400, nothing stored.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader([]byte("corrupt")), token))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 3. Request debug_id disagrees with symcache header -> 400 naming both, nothing stored.
	wrongID := "00000000-0000-0000-0000-000000000000"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(wrongID, baseParams(), bytes.NewReader(symcacheBytes), token))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), wrongID)
	assert.Contains(t, rec.Body.String(), debugID)

	// 4. Unsupported symcache_version -> 409 naming both versions and instructing rebuild.
	badVersion := append([]byte(nil), symcacheBytes...)
	binary.LittleEndian.PutUint32(badVersion[8:12], symcache.FormatVersion+5)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader(badVersion), token))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "6")
	assert.Contains(t, rec.Body.String(), "1")
	assert.Contains(t, rec.Body.String(), "rebuild")
	var versionProblem debugFileConflictProblem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &versionProblem))
	assert.Equal(t, http.StatusConflict, versionProblem.Status)
	assert.Equal(t, debugFileConflictCodeUnsupportedVersion, versionProblem.Code)

	// 5. Upload exceeds configured max -> 413 before buffering whole body (both with Content-Length and chunked).
	oversized := bytes.Repeat([]byte("X"), 4096)
	rec = httptest.NewRecorder()
	req := uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader(oversized), token)
	req.ContentLength = int64(len(oversized))
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

	// Chunked / unknown Content-Length stops reading immediately after limit+1.
	var chunkRead int
	chunkBody := readerFunc(func(p []byte) (int, error) {
		n := copy(p, bytes.Repeat([]byte("Y"), len(p)))
		chunkRead += n
		return n, nil
	})
	rec = httptest.NewRecorder()
	chunkReq := uploadSymcacheRequest(debugID, baseParams(), chunkBody, token)
	chunkReq.ContentLength = -1
	handler.ServeHTTP(rec, chunkReq)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.LessOrEqual(t, chunkRead, 513, "handler must reject 413 without buffering whole body")

	// 6. Valid upload succeeds 200 even with no archive configured.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader(symcacheBytes), token))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var uploadResp uploadDebugFileSymcacheResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &uploadResp))
	assert.True(t, uploadResp.Created)
	assert.False(t, uploadResp.Replaced)
	assert.Equal(t, debugID, uploadResp.DebugFile.DebugID)
	assert.Equal(t, "1", uploadResp.DebugFile.ProjectID)
	assert.Empty(t, uploadResp.DebugFile.ArchiveKey)

	// 7. Identical re-upload is a 200 no-op.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, baseParams(), bytes.NewReader(symcacheBytes), token))
	require.Equal(t, http.StatusOK, rec.Code)
	var noopResp uploadDebugFileSymcacheResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &noopResp))
	assert.False(t, noopResp.Created)
	assert.False(t, noopResp.Replaced)

	// 8. Different original_sha256 for existing debug_id with identical symcache -> 200 already_present.
	diffSHAParams := baseParams()
	diffSHAParams.Set("original_sha256", sha2)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, diffSHAParams, bytes.NewReader(symcacheBytes), token))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var diffSHANoopResp uploadDebugFileSymcacheResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &diffSHANoopResp))
	assert.False(t, diffSHANoopResp.Created)
	assert.False(t, diffSHANoopResp.Replaced)

	// 8b. Different original_sha256 with differing symcache bytes -> 200 replaced.
	writerV2 := symcache.NewWriter(debugIDBytes, symcache.ArchARM64, symcache.ObjectKindMachO)
	fileIdxV2 := writerV2.AddFile("scene/main/node.cpp")
	fnIdxV2 := writerV2.AddFunc(symcache.FuncInput{
		Name:     "Node::_notification(int)",
		Parent:   symcache.NoParent,
		CallFile: symcache.NoFile,
		CallLine: 0,
	})
	writerV2.AddRange(symcache.RangeInput{
		StartAddr: 0x2000,
		EndAddr:   0x2080,
		LeafFunc:  fnIdxV2,
		File:      fileIdxV2,
		Line:      102,
	})
	var bufV2 bytes.Buffer
	_, writeErr := writerV2.WriteTo(&bufV2)
	require.NoError(t, writeErr)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, diffSHAParams, bytes.NewReader(bufV2.Bytes()), token))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var replacedResp uploadDebugFileSymcacheResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &replacedResp))
	assert.False(t, replacedResp.Created)
	assert.True(t, replacedResp.Replaced)
	assert.Equal(t, sha2, replacedResp.DebugFile.OriginalSHA256)

	// 9. Archive unconfigured: presign-put, confirm, and presign-get all fail 501 naming storage.archive.enabled.
	for _, endpoint := range []struct {
		path string
		body string
	}{
		{"/v1/debug-files/" + debugID + "/archive/presign-put", ""},
		{"/v1/debug-files/" + debugID + "/archive/confirm", `{"object_key":"debug-files/` + debugID + `"}`},
		{"/v1/debug-files/" + debugID + "/archive/presign-get", ""},
	} {
		rec = httptest.NewRecorder()
		archiveReq := httptest.NewRequest(http.MethodPost, endpoint.path, bytes.NewBufferString(endpoint.body))
		archiveReq.Header.Set("Authorization", "Bearer "+token)
		if endpoint.body != "" {
			archiveReq.Header.Set("Content-Type", "application/json")
		}
		handler.ServeHTTP(rec, archiveReq)
		assert.Equal(t, http.StatusNotImplemented, rec.Code, endpoint.path)
		assert.Contains(t, rec.Body.String(), "storage.archive.enabled")
	}

	// 10. List returns the uploaded debug file and difstore.Open resolves frames.
	rec = httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodGet, "/v1/debug-files?project=uzir-client", nil)
	listReq.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, listReq)
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp debugFileListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.DebugFiles, 1)
	assert.Equal(t, debugID, listResp.DebugFiles[0].DebugID)

	opened, err := srv.Difstore().Open(context.Background(), debugID)
	require.NoError(t, err)
	frames, ok, err := opened.Reader.Lookup(0x2010)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "Node::_notification(int)", frames[0].Function)
	require.NoError(t, opened.Close())
}

func TestMapDebugFilePutErrorConflictDiscriminators(t *testing.T) {
	t.Parallel()

	versionErr := mapDebugFilePutError(fmt.Errorf("%w: uploaded symcache version 9 is not supported", difstore.ErrUnsupportedVersion))
	var versionProblem *debugFileConflictProblem
	require.ErrorAs(t, versionErr, &versionProblem)
	assert.Equal(t, http.StatusConflict, versionProblem.GetStatus())
	assert.Equal(t, debugFileConflictCodeUnsupportedVersion, versionProblem.Code)
	assert.Contains(t, versionProblem.Detail, "uploaded symcache version 9")

	conflictErr := mapDebugFilePutError(fmt.Errorf("%w: existing debug_id conflict", difstore.ErrConflict))
	var conflictProblem *debugFileConflictProblem
	require.ErrorAs(t, conflictErr, &conflictProblem)
	assert.Equal(t, http.StatusConflict, conflictProblem.GetStatus())
	assert.Equal(t, debugFileConflictCodeConflict, conflictProblem.Code)
	assert.Contains(t, conflictProblem.Detail, "existing debug_id conflict")
}

func TestDebugFileUploadKeysAreWriteOnlyAndProjectScoped(t *testing.T) {
	const (
		queryToken   = "debug-query-token"
		adminToken   = "debug-admin-token"
		clientUpload = "client-upload-key"
		serverUpload = "server-upload-key"
		sharedUpload = "shared-upload-key"
	)
	cfg := &config.Config{
		Server: config.ServerConfig{
			QueryToken:       queryToken,
			AdminToken:       adminToken,
			MaxSymcacheBytes: 1 << 20,
		},
		Storage: config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
		},
		Projects: []config.ProjectConfig{
			{ID: "1", Slug: "game-client", PublicKeys: []string{"client-ingest"}, UploadKeys: []string{clientUpload, sharedUpload}},
			{ID: "2", Slug: "game-server", PublicKeys: []string{"server-ingest"}, UploadKeys: []string{serverUpload, sharedUpload}},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	debugIDBytes := [16]byte{0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xab, 0xac, 0xad, 0xae, 0xaf, 0xb0}
	debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)
	params := url.Values{
		"project":         {"game-client"},
		"object_name":     {"game-client.dSYM"},
		"original_sha256": {"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},
		"original_size":   {"4096"},
	}

	// A key assigned to another project authenticates but cannot write this project.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), serverUpload))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "not authorized for project")

	// The matching upload key can publish the symcache without query or admin authority.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), clientUpload))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// The private Query listener retains the admin-token compatibility authority.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), adminToken))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// The key is accepted for the write-side presign and confirmation endpoints,
	// reaching the archive configuration check, while a key for another project is refused first.
	for _, endpoint := range []struct {
		path string
		body string
	}{
		{path: "/v1/debug-files/" + debugID + "/archive/presign-put"},
		{path: "/v1/debug-files/" + debugID + "/archive/confirm", body: `{"object_key":"prod/debug-files/` + debugID + `"}`},
	} {
		for _, auth := range []struct {
			token  string
			status int
		}{
			{token: serverUpload, status: http.StatusForbidden},
			{token: clientUpload, status: http.StatusNotImplemented},
		} {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, endpoint.path, strings.NewReader(endpoint.body))
			req.Header.Set("Authorization", "Bearer "+auth.token)
			if endpoint.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			handler.ServeHTTP(rec, req)
			assert.Equal(t, auth.status, rec.Code, "%s with scoped credential", endpoint.path)
			if auth.status == http.StatusForbidden {
				assert.Contains(t, rec.Body.String(), "not authorized for this debug file", "%s must use generic ownership refusal", endpoint.path)
				assert.NotContains(t, rec.Body.String(), `project "1"`, "%s must not leak owning project ID", endpoint.path)
				assert.NotContains(t, rec.Body.String(), "game-client", "%s must not leak owning project slug", endpoint.path)
			}
		}
	}

	// Seed a second project's debug file so multi-project inventory exists on the server.
	otherIDBytes := [16]byte{0xc1, 0xc2, 0xc3, 0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xcb, 0xcc, 0xcd, 0xce, 0xcf, 0xd0}
	otherID, otherSymcache := buildTestSymcache(t, otherIDBytes)
	otherParams := url.Values{
		"project":         {"game-server"},
		"object_name":     {"game-server.dSYM"},
		"original_sha256": {"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"},
		"original_size":   {"4096"},
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(otherID, otherParams, bytes.NewReader(otherSymcache), adminToken))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Upload credentials do not grant reads (unfiltered or filtered by any project),
	// rebuild presigns, or administrative writes.
	for _, tc := range []struct {
		request    *http.Request
		wantStatus int
	}{
		{httptest.NewRequest(http.MethodGet, "/v1/debug-files", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/v1/debug-files?project=1", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/v1/debug-files?project=game-client", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/v1/debug-files?project=2", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/v1/debug-files?project=game-server", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-get", nil), http.StatusUnauthorized},
		{httptest.NewRequest(http.MethodGet, "/v1/devices", nil), http.StatusForbidden},
	} {
		tc.request.Header.Set("Authorization", "Bearer "+clientUpload)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, tc.request)
		assert.Equal(t, tc.wantStatus, rec.Code, tc.request.URL.String())
		assert.NotContains(t, rec.Body.String(), otherID, tc.request.URL.String())
		assert.NotContains(t, rec.Body.String(), debugID, tc.request.URL.String())
	}

	// Existing debug IDs are authorized against their authoritative stored project,
	// not only the caller-controlled project query parameter. This check must use
	// metadata even when the symcache file itself is missing.
	sharedIDBytes := [16]byte{0xb1, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xbb, 0xbc, 0xbd, 0xbe, 0xbf, 0xc0}
	sharedID, sharedSymcache := buildTestSymcache(t, sharedIDBytes)
	sharedParams := url.Values{
		"project":         {"game-server"},
		"object_name":     {"shared.dSYM"},
		"original_sha256": {"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"},
		"original_size":   {"8192"},
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(sharedID, sharedParams, bytes.NewReader(sharedSymcache), queryToken))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	claimParams := sharedParams
	claimParams.Set("project", "game-client")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(sharedID, claimParams, bytes.NewReader(sharedSymcache), clientUpload))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.NotContains(t, rec.Body.String(), "game-server")

	stored, err := store.GetDebugFile(context.Background(), sharedID)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(cfg.Storage.DataDir, filepath.FromSlash(stored.SymcacheRelPath))))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(sharedID, claimParams, bytes.NewReader(sharedSymcache), clientUpload))
	assert.Equal(t, http.StatusForbidden, rec.Code, "metadata scope must still apply when the symcache file is missing")

	// A credential deliberately assigned to both projects retains shared-build reuse.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(sharedID, claimParams, bytes.NewReader(sharedSymcache), sharedUpload))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var sharedResponse uploadDebugFileSymcacheResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sharedResponse))
	assert.Equal(t, "2", sharedResponse.DebugFile.ProjectID)
}

func TestDebugFileUploadAuthDoesNotInheritAnonymousQueryMode(t *testing.T) {
	t.Parallel()

	srv := &Server{cfg: &config.Config{
		Server: config.ServerConfig{QueryAuth: config.QueryAuthNone},
		Projects: []config.ProjectConfig{
			{ID: "1", UploadKeys: []string{"project-upload-key"}},
			{ID: "2", UploadKeys: []string{"project-upload-key"}},
		},
	}}

	missing := srv.authorizeDebugFileUpload(context.Background(), "")
	assert.Equal(t, http.StatusUnauthorized, missing.status)
	assert.True(t, missing.bearerChallenge)

	allowed := srv.authorizeDebugFileUpload(context.Background(), "Bearer project-upload-key")
	assert.Zero(t, allowed.status)
	require.NotNil(t, allowed.updatedContext)
	assert.True(t, debugFileUploadProjectAllowed(allowed.updatedContext, "1"))
	assert.True(t, debugFileUploadProjectAllowed(allowed.updatedContext, "2"))
	assert.False(t, debugFileUploadProjectAllowed(allowed.updatedContext, "3"))

	disabled := (&Server{cfg: &config.Config{
		Server: config.ServerConfig{QueryAuth: config.QueryAuthNone},
	}}).authorizeDebugFileUpload(context.Background(), "Bearer anything")
	assert.Equal(t, http.StatusNotImplemented, disabled.status)
	assert.Contains(t, disabled.message, "projects[].upload_keys_env")
}

func TestDebugFilesPresignFailureReturns502AndNeverClaimsArchived(t *testing.T) {
	archiver := &failingPresignArchiver{
		putErr: errors.New("signing backend unavailable"),
		getErr: errors.New("signing backend unavailable"),
	}
	srv, handler, token := newTestDebugFileServer(t, 1024*1024, archiver)

	debugIDBytes := [16]byte{0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x30}
	debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)

	params := url.Values{
		"project":         {"uzir-client"},
		"object_name":     {"uzir.dSYM"},
		"original_sha256": {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"original_size":   {"1024"},
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), token))
	require.Equal(t, http.StatusOK, rec.Code)

	// Presign PUT fails 502; archive_key remains empty.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-put", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	record, err := srv.Difstore().Get(context.Background(), debugID)
	require.NoError(t, err)
	assert.Empty(t, record.ArchiveKey)

	// Confirm an archive key and verify presign GET failure returns 502.
	_, err = srv.Difstore().ConfirmArchive(context.Background(), debugID, "prod/debug-files/"+debugID)
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-get", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
}

func TestDebugFilesPresignedTransferBypassesServerMemory(t *testing.T) {
	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Amz-Signature") == "" {
			http.Error(w, "missing signature", http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		Prefix:    "prod",
		AccessKey: "test-access",
		SecretKey: "test-secret",
	})
	require.NoError(t, err)

	srv, handler, token := newTestDebugFileServer(t, 1024*1024, s3Archiver)

	debugIDBytes := [16]byte{0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x50}
	debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)

	// Upload symcache (small derived index), declaring a 64 MiB original.
	const declaredOriginalSize = 64 << 20
	params := url.Values{
		"project":         {"uzir-client"},
		"object_name":     {"uzir-huge.dSYM"},
		"original_sha256": {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"original_size":   {fmt.Sprintf("%d", declaredOriginalSize)},
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), token))
	require.Equal(t, http.StatusOK, rec.Code)

	// Before confirm: presign-get reports 404 (original unavailable), while symcache lookup still works.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-get", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	opened, err := srv.Difstore().Open(context.Background(), debugID)
	require.NoError(t, err)
	require.NoError(t, opened.Close())

	// Request presigned PUT — measure server handler allocation; it never touches original bytes.
	var beforeMem, afterMem runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&beforeMem)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-put", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	runtime.ReadMemStats(&afterMem)
	// Presign handler allocates only a few KiB, never proportional to declaredOriginalSize (64 MiB).
	assert.Less(t, afterMem.TotalAlloc-beforeMem.TotalAlloc, uint64(4<<20))

	var putPresign presignDebugFileResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &putPresign))
	assert.Equal(t, http.MethodPut, putPresign.Method)
	assert.Equal(t, "prod/debug-files/"+debugID, putPresign.ObjectKey)

	// Client transfers an 8 MiB original directly to mock S3 (bypassing observe-server completely).
	originalPayload := bytes.Repeat([]byte("ORIGINAL-DSYM-BYTES-0123456789AB"), 256*1024)
	putReq, err := http.NewRequestWithContext(context.Background(), putPresign.Method, putPresign.URL, bytes.NewReader(originalPayload))
	require.NoError(t, err)
	putResp, err := http.DefaultClient.Do(putReq)
	require.NoError(t, err)
	_ = putResp.Body.Close()
	require.Equal(t, http.StatusOK, putResp.StatusCode)

	// Confirm archive transfer on observe-server.
	confirmBody, err := json.Marshal(confirmDebugFileArchiveRequest{ObjectKey: putPresign.ObjectKey})
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	confirmReq := httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/confirm", bytes.NewReader(confirmBody))
	confirmReq.Header.Set("Authorization", "Bearer "+token)
	confirmReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, confirmReq)
	require.Equal(t, http.StatusOK, rec.Code)

	var confirmResp confirmDebugFileArchiveResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &confirmResp))
	assert.Equal(t, putPresign.ObjectKey, confirmResp.DebugFile.ArchiveKey)

	// Request presigned GET for rebuild and fetch original directly from mock S3.
	rec = httptest.NewRecorder()
	getPresignReq := httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/presign-get", nil)
	getPresignReq.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, getPresignReq)
	require.Equal(t, http.StatusOK, rec.Code)

	var getPresign presignDebugFileResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &getPresign))
	assert.Equal(t, http.MethodGet, getPresign.Method)

	getReq, err := http.NewRequestWithContext(context.Background(), getPresign.Method, getPresign.URL, nil)
	require.NoError(t, err)
	getResp, err := http.DefaultClient.Do(getReq)
	require.NoError(t, err)
	downloaded, err := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, getResp.StatusCode)
	assert.Equal(t, originalPayload, downloaded)

	// Also verify confirm rejects mismatched object_key.
	badConfirmBody, err := json.Marshal(confirmDebugFileArchiveRequest{ObjectKey: "prod/debug-files/other"})
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	badConfirmReq := httptest.NewRequest(http.MethodPost, "/v1/debug-files/"+debugID+"/archive/confirm", bytes.NewReader(badConfirmBody))
	badConfirmReq.Header.Set("Authorization", "Bearer "+token)
	badConfirmReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, badConfirmReq)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Verify model.DebugFile JSON does not expose internal symcache_rel_path.
	assert.NotContains(t, rec.Body.String(), "symcache_rel_path")
	_ = model.DebugFile{}
}

func TestListDebugFilesFilterByDebugID(t *testing.T) {
	_, handler, token := newTestDebugFileServer(t, 1024*1024, nil)

	targetIDBytes := [16]byte{0xaa, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f}
	targetID, targetSymcache := buildTestSymcache(t, targetIDBytes)

	upload := func(debugID string, symcacheBytes []byte, objectName string) {
		t.Helper()
		params := url.Values{
			"project":         {"uzir-client"},
			"object_name":     {objectName},
			"original_sha256": {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			"original_size":   {"1024"},
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, uploadSymcacheRequest(debugID, params, bytes.NewReader(symcacheBytes), token))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	upload(targetID, targetSymcache, "target-old.dSYM")

	// Upload several newer debug files so a limit=1 unfiltered query returns a newer record.
	for i := byte(1); i <= 5; i++ {
		newerBytes := [16]byte{0xbb, i, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, i}
		newerID, newerSymcache := buildTestSymcache(t, newerBytes)
		upload(newerID, newerSymcache, fmt.Sprintf("newer-%d.dSYM", i))
	}

	// Unfiltered with limit=1 returns one of the newer records, not targetID.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/debug-files?limit=1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var latestResp debugFileListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &latestResp))
	require.Len(t, latestResp.DebugFiles, 1)
	assert.NotEqual(t, targetID, latestResp.DebugFiles[0].DebugID)

	// Filtering by debug_id returns the exact target record even with limit=1.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/debug-files?debug_id="+targetID+"&limit=1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var filteredResp debugFileListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &filteredResp))
	require.Len(t, filteredResp.DebugFiles, 1)
	assert.Equal(t, targetID, filteredResp.DebugFiles[0].DebugID)
	assert.Equal(t, "target-old.dSYM", filteredResp.DebugFiles[0].ObjectName)

	// Non-matching debug_id returns empty debug_files list.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/debug-files?debug_id=ffffffff-ffff-ffff-ffff-ffffffffffff", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var emptyResp debugFileListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &emptyResp))
	assert.Empty(t, emptyResp.DebugFiles)
}
