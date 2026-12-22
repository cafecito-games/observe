// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func symbolicFixturePath(t *testing.T, parts ...string) string {
	t.Helper()
	full := filepath.Join(append([]string{"..", "..", "..", "symbolic", "testdata"}, parts...)...)
	_, err := os.Stat(full)
	require.NoError(t, err, "expected fixture at %s", full)
	return full
}

func execDifsCLI(t *testing.T, stdin string, configure func(*cliApp), args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := newCLIApp(strings.NewReader(stdin), &outBuf, &errBuf)
	if configure != nil {
		configure(app)
	}
	code := app.execute(context.Background(), args)
	return code, outBuf.String(), errBuf.String()
}

type fakeUploadFailSpec struct {
	code      int
	errorCode string
	message   string
}

type fakeDifsServer struct {
	mu                  sync.Mutex
	expectedToken       string
	expectedUploadToken string
	archiveConfigured   bool
	listFailCode        int
	lastListDebugID     string
	lastListLimit       string
	presignPutFailCode  int
	presignGetFailCode  int
	uploadFailByID      map[string]fakeUploadFailSpec
	uploadAttemptsByID  map[string]int
	presignPutCount     int
	presignGetCount     int
	storagePutCount     int
	storageGetCount     int
	confirmCount        int
	files               map[string]client.DebugFile
	symcaches           map[string][]byte
	archivedOriginals   map[string][]byte
	presignedSecret     string
	storageServer       *httptest.Server
	apiServer           *httptest.Server
	storagePutFailCode  int
	storageGetFailCode  int
	closeStorageEarly   bool
	resymCalls          int
	resymRequests       []client.ResymbolicateEventsRequest
	resymHandler        func(req client.ResymbolicateEventsRequest, callIndex int) (int, any)
}

func newFakeDifsServer(t *testing.T, token string) *fakeDifsServer {
	t.Helper()
	fake := &fakeDifsServer{
		expectedToken:       token,
		expectedUploadToken: token,
		archiveConfigured:   true,
		uploadFailByID:      make(map[string]fakeUploadFailSpec),
		uploadAttemptsByID:  make(map[string]int),
		files:               make(map[string]client.DebugFile),
		symcaches:           make(map[string][]byte),
		archivedOriginals:   make(map[string][]byte),
		presignedSecret:     "deadbeefcafebabe0123456789supersecret",
	}

	fake.storageServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Presigned requests must never carry Observe's bearer token.
		assert.Empty(t, r.Header.Get("Authorization"), "presigned request must not include Authorization header")
		assert.Equal(t, fake.presignedSecret, r.URL.Query().Get("X-Amz-Signature"))

		key := strings.TrimPrefix(r.URL.Path, "/bucket/")
		fake.mu.Lock()
		putFailCode := fake.storagePutFailCode
		getFailCode := fake.storageGetFailCode
		fake.mu.Unlock()

		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fake.mu.Lock()
			fake.storagePutCount++
			if putFailCode == 0 {
				fake.archivedOriginals[key] = body
			}
			fake.mu.Unlock()
			if putFailCode != 0 {
				w.WriteHeader(putFailCode)
				_, _ = w.Write([]byte("storage error"))
				return
			}
			w.WriteHeader(http.StatusOK)

		case http.MethodGet:
			fake.mu.Lock()
			fake.storageGetCount++
			payload, ok := fake.archivedOriginals[key]
			fake.mu.Unlock()
			if getFailCode != 0 {
				w.WriteHeader(getFailCode)
				_, _ = w.Write([]byte("storage read error"))
				return
			}
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(fake.storageServer.Close)

	fake.apiServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedToken := fake.expectedToken
		if (r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/symcache")) ||
			(r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/archive/presign-put") || strings.HasSuffix(r.URL.Path, "/archive/confirm"))) {
			expectedToken = fake.expectedUploadToken
		}
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "invalid bearer token"})
			return
		}

		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/debug-files":
			fake.mu.Lock()
			listFailCode := fake.listFailCode
			debugIDFilter := strings.TrimSpace(r.URL.Query().Get("debug_id"))
			fake.lastListDebugID = debugIDFilter
			fake.lastListLimit = strings.TrimSpace(r.URL.Query().Get("limit"))
			projectFilter := r.URL.Query().Get("project")
			releaseFilter := r.URL.Query().Get("release")
			kindFilter := r.URL.Query().Get("object_kind")
			archFilter := r.URL.Query().Get("arch")
			if listFailCode != 0 {
				fake.mu.Unlock()
				w.WriteHeader(listFailCode)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "debug file metadata lookup failed"})
				return
			}
			list := make([]client.DebugFile, 0, len(fake.files))
			for _, item := range fake.files {
				if debugIDFilter != "" && !strings.EqualFold(item.DebugID, debugIDFilter) {
					continue
				}
				if projectFilter != "" && item.ProjectID != projectFilter {
					continue
				}
				if releaseFilter != "" && item.Release != releaseFilter {
					continue
				}
				if kindFilter != "" && item.ObjectKind != kindFilter {
					continue
				}
				if archFilter != "" && item.Arch != archFilter {
					continue
				}
				list = append(list, item)
			}
			fake.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"debug_files": list})

		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/debug-files/") && strings.HasSuffix(r.URL.Path, "/symcache"):
			debugID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/debug-files/"), "/symcache")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			fake.mu.Lock()
			fake.uploadAttemptsByID[debugID]++
			failSpec, hasFail := fake.uploadFailByID[debugID]
			fake.mu.Unlock()

			if hasFail {
				w.WriteHeader(failSpec.code)
				payload := map[string]any{"detail": failSpec.message}
				if failSpec.errorCode != "" {
					payload["code"] = failSpec.errorCode
				}
				_ = json.NewEncoder(w).Encode(payload)
				return
			}

			// Validate the symcache bytes can be opened cleanly.
			reader, openErr := symcache.OpenBytes(body)
			if openErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "invalid symcache: " + openErr.Error()})
				return
			}

			q := r.URL.Query()
			if reader.ObjectKind() == symcache.ObjectKindPE {
				assert.Equal(t, "pe", q.Get("object_kind"))
				assert.Equal(t, "x86_64", q.Get("arch"))
			}
			fake.mu.Lock()
			existing, exists := fake.files[debugID]
			created := !exists
			replaced := false
			record := client.DebugFile{
				DebugID:         debugID,
				ProjectID:       q.Get("project"),
				CodeID:          q.Get("code_id"),
				ObjectKind:      reader.ObjectKind().String(),
				Arch:            reader.Arch().String(),
				ObjectName:      q.Get("object_name"),
				Release:         q.Get("release"),
				OriginalSHA256:  q.Get("original_sha256"),
				SymcacheBytes:   int64(len(body)),
				SymcacheVersion: int(symcache.FormatVersion),
				UploadedAt:      time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC),
			}
			if exists {
				record.ArchiveKey = existing.ArchiveKey
				if existing.OriginalSHA256 != record.OriginalSHA256 {
					fake.mu.Unlock()
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"detail": "debug_id already exists with different original_sha256",
						"code":   "conflict",
					})
					return
				}
				if existing.SymcacheVersion < record.SymcacheVersion {
					replaced = true
				}
			}
			fake.files[debugID] = record
			fake.symcaches[debugID] = body
			fake.mu.Unlock()

			_ = json.NewEncoder(w).Encode(client.UploadDebugFileSymcacheResult{
				DebugFile: record,
				Created:   created,
				Replaced:  replaced,
			})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/debug-files/") && strings.HasSuffix(r.URL.Path, "/archive/presign-put"):
			debugID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/debug-files/"), "/archive/presign-put")
			fake.mu.Lock()
			fake.presignPutCount++
			archiveConfigured := fake.archiveConfigured
			failCode := fake.presignPutFailCode
			closeEarly := fake.closeStorageEarly
			fake.mu.Unlock()

			if !archiveConfigured {
				w.WriteHeader(http.StatusNotImplemented)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "debug file archival is not configured"})
				return
			}
			if failCode != 0 {
				w.WriteHeader(failCode)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "presign put failed"})
				return
			}

			objectKey := "prod/debug-files/" + debugID
			baseURL := fake.storageServer.URL
			if closeEarly {
				dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
				baseURL = dead.URL
				dead.Close()
			}
			presignedURL := baseURL + "/bucket/" + objectKey + "?X-Amz-Credential=AKIASECRETKEY&X-Amz-Signature=" + fake.presignedSecret
			_ = json.NewEncoder(w).Encode(client.PresignedDebugFileURL{
				URL:       presignedURL,
				Method:    http.MethodPut,
				ObjectKey: objectKey,
				ExpiresAt: time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC),
			})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/debug-files/") && strings.HasSuffix(r.URL.Path, "/archive/confirm"):
			debugID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/debug-files/"), "/archive/confirm")
			var req struct {
				ObjectKey string `json:"object_key"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fake.mu.Lock()
			fake.confirmCount++
			record := fake.files[debugID]
			record.ArchiveKey = req.ObjectKey
			fake.files[debugID] = record
			fake.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"debug_file": record})

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/debug-files/") && strings.HasSuffix(r.URL.Path, "/archive/presign-get"):
			debugID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/debug-files/"), "/archive/presign-get")
			fake.mu.Lock()
			fake.presignGetCount++
			archiveConfigured := fake.archiveConfigured
			failCode := fake.presignGetFailCode
			record, exists := fake.files[debugID]
			closeEarly := fake.closeStorageEarly
			fake.mu.Unlock()

			if !archiveConfigured {
				w.WriteHeader(http.StatusNotImplemented)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "debug file archival is not configured"})
				return
			}
			if failCode != 0 {
				w.WriteHeader(failCode)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "presign get failed"})
				return
			}
			if !exists || record.ArchiveKey == "" {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "archived original debug file for " + debugID + " is unavailable"})
				return
			}
			baseURL := fake.storageServer.URL
			if closeEarly {
				dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
				baseURL = dead.URL
				dead.Close()
			}
			presignedURL := baseURL + "/bucket/" + record.ArchiveKey + "?X-Amz-Credential=AKIASECRETKEY&X-Amz-Signature=" + fake.presignedSecret
			_ = json.NewEncoder(w).Encode(client.PresignedDebugFileURL{
				URL:       presignedURL,
				Method:    http.MethodGet,
				ObjectKey: record.ArchiveKey,
				ExpiresAt: time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC),
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/events/resymbolicate":
			var req client.ResymbolicateEventsRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fake.mu.Lock()
			fake.resymCalls++
			callIndex := fake.resymCalls
			fake.resymRequests = append(fake.resymRequests, req)
			handler := fake.resymHandler
			fake.mu.Unlock()
			if handler != nil {
				status, payload := handler(req, callIndex)
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(payload)
				return
			}
			_ = json.NewEncoder(w).Encode(client.ResymbolicateEventsResult{
				AbandonedGroups: []string{},
				DryRun:          req.DryRun,
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fake.apiServer.Close)

	return fake
}

func makeZeroUsableUnitsMachO(t *testing.T) string {
	t.Helper()
	src := symbolicFixturePath(t, "macho", "thin_arm64.macho")
	raw, err := os.ReadFile(src)
	require.NoError(t, err)

	machoFile, err := macho.NewFile(bytes.NewReader(raw))
	require.NoError(t, err)
	defer func() { _ = machoFile.Close() }()

	// Replace __debug_info with a syntactically valid DWARF v4 compile unit header
	// containing only null DIEs so machodwarf.Open succeeds while dwarfbuild.Build
	// yields zero usable compile units.
	sec := machoFile.Section("__debug_info")
	require.NotNil(t, sec)
	require.GreaterOrEqual(t, sec.Size, uint64(12))
	start := uint64(sec.Offset)
	for index := uint64(0); index < sec.Size; index++ {
		raw[start+index] = 0
	}
	binary.LittleEndian.PutUint32(raw[start:start+4], uint32(sec.Size-4))
	binary.LittleEndian.PutUint16(raw[start+4:start+6], 4)
	binary.LittleEndian.PutUint32(raw[start+6:start+10], 0)
	raw[start+10] = 8

	dst := filepath.Join(t.TempDir(), "empty_units.macho")
	require.NoError(t, os.WriteFile(dst, raw, 0o600))
	return dst
}

func TestDifsUploadDirectoryAndIdempotency(t *testing.T) {
	const token = "difs-test-token"
	fake := newFakeDifsServer(t, token)

	// Copy symbolic/testdata/mixed (SampleApp.dSYM + libsample.so/libsample.so.debug + README.txt)
	// into a temp dir so we can verify both Mach-O dSYM and ELF pair upload and local files stay untouched.
	dir := t.TempDir()
	mixedSrc := symbolicFixturePath(t, "mixed")
	require.NoError(t, os.CopyFS(dir, os.DirFS(mixedSrc)))

	origSO, err := os.ReadFile(filepath.Join(dir, "libsample.so"))
	require.NoError(t, err)
	origDebug, err := os.ReadFile(filepath.Join(dir, "libsample.so.debug"))
	require.NoError(t, err)

	// First upload succeeds, builds symcaches for both dSYM and ELF pair, skips README.txt.
	code, stdout, stderr := execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "upload",
		"--project", "uzir-client",
		"--release", "1.2.3",
		"--json",
		dir,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
	assert.Contains(t, stderr, "Processing")
	assert.Contains(t, stderr, "built symcache")

	var summary difsUploadSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
	assert.Equal(t, "uzir-client", summary.Project)
	assert.Equal(t, "1.2.3", summary.Release)
	assert.Equal(t, 2, summary.Total)
	assert.Equal(t, 2, summary.Uploaded)
	assert.Equal(t, 0, summary.Failed)
	require.Len(t, summary.Results, 2)
	for _, item := range summary.Results {
		assert.Equal(t, difUploadStatusUploaded, item.Status)
		assert.True(t, item.SymcacheLanded)
		assert.True(t, item.Archived)
		assert.Equal(t, difArchiveStatusArchived, item.ArchiveStatus)
		assert.NotEmpty(t, item.ArchiveKey)
	}
	assert.Equal(t, 2, fake.storagePutCount)
	assert.Equal(t, 2, fake.confirmCount)

	// Verify local files were not mutated.
	afterSO, err := os.ReadFile(filepath.Join(dir, "libsample.so"))
	require.NoError(t, err)
	assert.Equal(t, origSO, afterSO)
	afterDebug, err := os.ReadFile(filepath.Join(dir, "libsample.so.debug"))
	require.NoError(t, err)
	assert.Equal(t, origDebug, afterDebug)

	// Second upload of the exact same directory is an idempotent no-op: exits 0 and performs no storage PUT.
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "upload",
		"--project", "uzir-client",
		"--release", "1.2.3",
		"--json",
		dir,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)

	var retrySummary difsUploadSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &retrySummary))
	assert.Equal(t, 2, retrySummary.Total)
	assert.Equal(t, 0, retrySummary.Uploaded)
	assert.Equal(t, 2, retrySummary.AlreadyPresent)
	assert.Equal(t, 0, retrySummary.Failed)
	for _, item := range retrySummary.Results {
		assert.Equal(t, difUploadStatusAlreadyPresent, item.Status)
		assert.Equal(t, difArchiveStatusAlreadyArchived, item.ArchiveStatus)
	}
	assert.Equal(t, 2, fake.storagePutCount, "idempotent retry must not re-PUT originals")
	assert.Equal(t, 2, fake.presignPutCount, "idempotent retry must not request presign-put when already archived")

	// List shows both uploaded debug files in both text and JSON modes.
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "list",
		"--project", "uzir-client",
		"--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var listed []client.DebugFile
	require.NoError(t, json.Unmarshal([]byte(stdout), &listed))
	require.Len(t, listed, 2)

	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "list",
		"--project", "uzir-client",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "DEBUG_ID")
	assert.Contains(t, stdout, summary.Results[0].DebugID)
	assert.Contains(t, stdout, summary.Results[1].DebugID)
}

func TestDifsUploadUsesDedicatedTokenWithoutLeakingItToReads(t *testing.T) {
	const (
		queryToken  = "difs-query-token"
		uploadToken = "difs-project-upload-token"
	)
	fake := newFakeDifsServer(t, queryToken)
	fake.expectedUploadToken = uploadToken
	target := symbolicFixturePath(t, "mixed", "SampleApp.dSYM")

	// The command-specific flag takes precedence over a conflicting environment value.
	t.Setenv(envObserveDIFUploadToken, "wrong-environment-upload-token")
	code, stdout, stderr := execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", queryToken,
		"difs", "upload",
		"--upload-token", uploadToken,
		"--project", "uzir-client",
		"--json",
		target,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)

	// Read operations continue to use the query token even after the upload flow.
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", queryToken,
		"difs", "list",
		"--project", "uzir-client",
		"--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
	assert.NotEqual(t, "[]\n", stdout)

	// The dedicated environment variable is used when the flag is omitted.
	const envUploadToken = "difs-environment-upload-token"
	fake.expectedUploadToken = envUploadToken
	t.Setenv(envObserveDIFUploadToken, envUploadToken)
	code, _, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", queryToken,
		"difs", "upload",
		"--project", "uzir-client",
		target,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	// With no explicit upload token, the existing query token remains a documented
	// compatibility credential; with no credential at all the command fails locally.
	t.Setenv(envObserveDIFUploadToken, "")
	fallback := newFakeDifsServer(t, queryToken)
	code, _, stderr = execDifsCLI(t, "", nil,
		"--url", fallback.apiServer.URL,
		"--token", queryToken,
		"difs", "upload",
		"--project", "uzir-client",
		target,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	const adminToken = "difs-admin-compatibility-token"
	adminFallback := newFakeDifsServer(t, "unused-query-token")
	adminFallback.expectedUploadToken = adminToken
	code, _, stderr = execDifsCLI(t, "", nil,
		"--url", adminFallback.apiServer.URL,
		"--admin-token", adminToken,
		"difs", "upload",
		"--project", "uzir-client",
		target,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"difs", "upload",
		"--project", "uzir-client",
		target,
	)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "--upload-token")
	assert.Contains(t, stderr, envObserveDIFUploadToken)
}

func TestDifsListDoesNotFallbackToDefaultProfileOnExplicitURLAndExplainsUploadToken(t *testing.T) {
	t.Setenv(envObserveURL, "")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")
	t.Setenv(envObserveProfile, "")
	t.Setenv(envObserveDIFUploadToken, "")

	const (
		queryToken  = "profile-query-token"
		uploadToken = "project-4-upload-key"
	)

	var requestCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+queryToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"debug_files": []client.DebugFile{
				{DebugID: "6ba96d20-0bc8-3fb3-827e-0d3a0efbb23d", ProjectID: "3", ObjectName: "difprobe2", ObjectKind: "macho", Arch: "arm64"},
				{DebugID: "f48275b0-d672-3ca8-81d9-70c5cb1da8de", ProjectID: "4", ObjectName: "difprobe", ObjectKind: "macho", Arch: "arm64"},
			},
		})
	}))
	defer srv.Close()

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, configPath)
	require.NoError(t, writeConnectionConfig(configPath, connectionConfig{
		DefaultProfile: "default",
		Profiles: map[string]connectionProfile{
			"default": {
				URL:   srv.URL,
				Token: queryToken,
			},
		},
	}))

	// Issue #300 reproducer: OBSERVE_DIF_UPLOAD_TOKEN + explicit --url with a saved default profile.
	// Must fail locally with zero HTTP requests and explain that OBSERVE_DIF_UPLOAD_TOKEN is upload-only.
	t.Setenv(envObserveDIFUploadToken, uploadToken)
	code, stdout, stderr := execDifsCLI(t, "", nil,
		"difs", "list",
		"--url", srv.URL,
	)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, envObserveDIFUploadToken)
	assert.Contains(t, stderr, "upload-only")
	assert.Contains(t, stderr, envObserveToken)
	assert.Zero(t, requestCount.Load(), "must not send any HTTP request when only OBSERVE_DIF_UPLOAD_TOKEN is set with explicit --url")

	// Same guard applies to difs rebuild with explicit --url and OBSERVE_DIF_UPLOAD_TOKEN.
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"difs", "rebuild",
		"f48275b0-d672-3ca8-81d9-70c5cb1da8de",
		"--url", srv.URL,
	)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, envObserveDIFUploadToken)
	assert.Contains(t, stderr, "upload-only")
	assert.Zero(t, requestCount.Load())

	// Explicit --url without OBSERVE_DIF_UPLOAD_TOKEN still refuses without leaking default profile token.
	t.Setenv(envObserveDIFUploadToken, "")
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"difs", "list",
		"--url", srv.URL,
	)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, envObserveToken)
	assert.NotContains(t, stderr, envObserveDIFUploadToken)
	assert.Zero(t, requestCount.Load())

	// Without --url, a saved default profile still works for `observe difs list` even when
	// OBSERVE_DIF_UPLOAD_TOKEN happens to be exported in the operator's shell environment.
	t.Setenv(envObserveDIFUploadToken, uploadToken)
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"difs", "list",
		"--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Equal(t, int32(1), requestCount.Load())
	var listed []client.DebugFile
	require.NoError(t, json.Unmarshal([]byte(stdout), &listed))
	require.Len(t, listed, 2)
}

func TestDifsUploadFailClosedMatrix(t *testing.T) {
	const token = "difs-fail-closed-token"

	t.Run("non-object path exits non-zero naming path", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		badPath := symbolicFixturePath(t, "elf", "not_an_object.so")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			badPath,
		)
		assert.NotEqual(t, exitCodeOK, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, filepath.Base(badPath))
	})

	t.Run("unreadable or missing path exits non-zero naming path", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.dSYM")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			missingPath,
		)
		assert.NotEqual(t, exitCodeOK, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "does-not-exist.dSYM")
	})

	t.Run("empty directory exits non-zero", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		emptyDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(emptyDir, "notes.txt"), []byte("hello"), 0o600))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			emptyDir,
		)
		assert.NotEqual(t, exitCodeOK, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "no usable debug objects")
	})

	t.Run("zero usable units fails without uploading empty symcache", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		zeroUnitMachO := makeZeroUsableUnitsMachO(t)

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			zeroUnitMachO,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "no usable compile units")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 1, summary.Total)
		assert.Equal(t, 1, summary.Failed)
		assert.False(t, summary.Results[0].SymcacheLanded)
		assert.Empty(t, fake.uploadAttemptsByID, "must never upload an empty symcache")
	})

	t.Run("partial batch continues remaining objects and exits non-zero with per-object summary", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		zeroUnitMachO := makeZeroUsableUnitsMachO(t)

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--jobs", "2",
			"--json",
			goodELF,
			zeroUnitMachO,
		)
		assert.Equal(t, exitCodeFailure, code, "partial batch must never exit 0")
		assert.NotEmpty(t, stderr)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 2, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 1, summary.Failed)
		require.Len(t, summary.Results, 2)
		assert.Equal(t, 1, fake.storagePutCount, "good object in batch must still complete")
	})

	t.Run("partial batch continues remaining targets when OpenTarget fails", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		badELF := symbolicFixturePath(t, "elf", "no_build_id.so")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
			badELF,
		)
		assert.Equal(t, exitCodeFailure, code, "partial batch must never exit 0")
		assert.NotEmpty(t, stderr)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 2, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 1, summary.Failed)
		assert.Equal(t, 1, fake.storagePutCount, "good target must still complete when another target fails OpenTarget")
	})

	t.Run("server 400 surfaces reason verbatim with no retry", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		objs, err := symbolic.Discover(goodELF, symbolic.DiscoverOptions{})
		require.NoError(t, err)
		debugID := objs[0].DebugID
		_ = objs[0].Close()

		fake.uploadFailByID[debugID] = fakeUploadFailSpec{
			code:    http.StatusBadRequest,
			message: "symcache header magic mismatch",
		}

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "symcache header magic mismatch")
		assert.Equal(t, 1, fake.uploadAttemptsByID[debugID], "400 must not be retried")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Contains(t, summary.Results[0].Error, "symcache header magic mismatch")
	})

	t.Run("server 409 unsupported_symcache_version surfaces version conflict and instructs CLI upgrade with no retry", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		objs, err := symbolic.Discover(goodELF, symbolic.DiscoverOptions{})
		require.NoError(t, err)
		debugID := objs[0].DebugID
		_ = objs[0].Close()

		fake.uploadFailByID[debugID] = fakeUploadFailSpec{
			code:      http.StatusConflict,
			errorCode: symcacheConflictCodeUnsupportedVersion,
			message:   "unsupported symcache format version 1 (server requires 2)",
		}

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "unsupported symcache format version 1")
		assert.Contains(t, strings.ToLower(stderr), "upgrade")
		assert.Equal(t, 1, fake.uploadAttemptsByID[debugID], "409 must not be retried")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Contains(t, strings.ToLower(summary.Results[0].Error), "upgrade")
	})

	t.Run("server 409 non-version conflict reports conflict without CLI upgrade advice and no retry", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		objs, err := symbolic.Discover(goodELF, symbolic.DiscoverOptions{})
		require.NoError(t, err)
		debugID := objs[0].DebugID
		_ = objs[0].Close()

		fake.uploadFailByID[debugID] = fakeUploadFailSpec{
			code:      http.StatusConflict,
			errorCode: "conflict",
			message:   "debug_id already exists with different metadata",
		}

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "server conflict (409): debug_id already exists with different metadata")
		assert.NotContains(t, strings.ToLower(stderr), "upgrade")
		assert.Equal(t, 1, fake.uploadAttemptsByID[debugID], "409 must not be retried")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Contains(t, summary.Results[0].Error, "server conflict (409)")
		assert.NotContains(t, strings.ToLower(summary.Results[0].Error), "upgrade")
	})

	t.Run("server 409 without error code reports conflict without CLI upgrade advice", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		objs, err := symbolic.Discover(goodELF, symbolic.DiscoverOptions{})
		require.NoError(t, err)
		debugID := objs[0].DebugID
		_ = objs[0].Close()

		fake.uploadFailByID[debugID] = fakeUploadFailSpec{
			code:    http.StatusConflict,
			message: "legacy server conflict",
		}

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "server conflict (409): legacy server conflict")
		assert.NotContains(t, strings.ToLower(stderr), "upgrade")
		assert.Equal(t, 1, fake.uploadAttemptsByID[debugID], "409 must not be retried")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.NotContains(t, strings.ToLower(summary.Results[0].Error), "upgrade")
	})

	t.Run("presigned PUT failure exits non-zero and explicitly notes symcache landed", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.storagePutFailCode = http.StatusServiceUnavailable
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "symcache landed and symbolication already works")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Len(t, summary.Results, 1)
		assert.True(t, summary.Results[0].SymcacheLanded)
		assert.False(t, summary.Results[0].Archived)
		assert.Equal(t, difArchiveStatusFailed, summary.Results[0].ArchiveStatus)
		assert.Contains(t, summary.Results[0].Error, "symcache landed and symbolication already works")
	})

	t.Run("archive not configured 501 uploads symcache and exits zero", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.archiveConfigured = false
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
		assert.Contains(t, stderr, "original not archived")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Len(t, summary.Results, 1)
		assert.True(t, summary.Results[0].SymcacheLanded)
		assert.False(t, summary.Results[0].Archived)
		assert.Equal(t, difArchiveStatusNotConfigured, summary.Results[0].ArchiveStatus)
		assert.Equal(t, 0, fake.storagePutCount)
	})

	t.Run("auth missing exits non-zero without sending unauthenticated request", func(t *testing.T) {
		t.Setenv(envObserveToken, "")
		t.Setenv(envObserveAdminToken, "")
		t.Setenv(envObserveDIFUploadToken, "")
		t.Setenv(envObserveConfigFile, filepath.Join(t.TempDir(), "nonexistent.yaml"))
		var hitCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hitCount.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		goodELF := symbolicFixturePath(t, "elf", "libsample.so")
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", srv.URL,
			"difs", "upload",
			"--project", "uzir",
			goodELF,
		)
		assert.NotEqual(t, exitCodeOK, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "debug-file upload token is required")
		assert.Zero(t, hitCount.Load(), "must never send an unauthenticated request")
	})

	t.Run("auth rejected exits non-zero", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		goodELF := symbolicFixturePath(t, "elf", "libsample.so")

		code, _, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", "wrong-token",
			"difs", "upload",
			"--project", "uzir",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "authentication rejected (401)")
	})
}

func TestDifsRebuildCommand(t *testing.T) {
	const token = "difs-rebuild-token"
	fake := newFakeDifsServer(t, token)
	goodELF := symbolicFixturePath(t, "elf", "libsample.so")

	// First upload so the original is archived.
	code, stdout, stderr := execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "upload",
		"--project", "uzir-client",
		"--release", "2.0.0",
		"--json",
		goodELF,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	var uploadSummary difsUploadSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &uploadSummary))
	debugID := uploadSummary.Results[0].DebugID

	// Simulate an older symcache version stored on the server so rebuild marks replaced=true.
	fake.mu.Lock()
	record := fake.files[debugID]
	record.SymcacheVersion = 0
	fake.files[debugID] = record
	fake.mu.Unlock()

	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "rebuild",
		"--json",
		debugID,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
	assert.Contains(t, stderr, "Downloading archived original")
	assert.Equal(t, debugID, fake.lastListDebugID, "rebuild must query exact debug_id filter")
	assert.Equal(t, "1", fake.lastListLimit, "rebuild must query with limit=1")
	assert.Equal(t, 1, fake.presignGetCount)
	assert.Equal(t, 1, fake.storageGetCount)

	var rebuildRes difsRebuildResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &rebuildRes))
	assert.Equal(t, debugID, rebuildRes.DebugID)
	assert.Equal(t, "uzir-client", rebuildRes.ProjectID)
	assert.True(t, rebuildRes.Replaced)
	assert.Equal(t, int(symcache.FormatVersion), rebuildRes.SymcacheVersion)

	// Rebuild fails fast on metadata lookup error without requesting presign-get or downloading.
	fake.mu.Lock()
	fake.listFailCode = http.StatusInternalServerError
	fake.mu.Unlock()
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "rebuild",
		debugID,
	)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "debug file metadata lookup failed")
	assert.Equal(t, 1, fake.presignGetCount, "must not request presign-get when metadata lookup fails")
	assert.Equal(t, 1, fake.storageGetCount, "must not download archive when metadata lookup fails")
	fake.mu.Lock()
	fake.listFailCode = 0
	fake.mu.Unlock()

	// Rebuild for an unarchived debug ID fails closed naming the debug ID and instructing re-upload.
	const unarchivedID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	code, stdout, stderr = execDifsCLI(t, "", nil,
		"--url", fake.apiServer.URL,
		"--token", token,
		"difs", "rebuild",
		unarchivedID,
	)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, unarchivedID)
	assert.Contains(t, stderr, "observe difs upload")
	assert.Equal(t, 1, fake.presignGetCount, "must fail fast before presign-get when debug_id is missing and --project is unset")
}

func TestEventsResymbolicateCommand(t *testing.T) {
	const token = "resym-token"

	t.Run("non-TTY without --yes exits non-zero without prompting or calling server", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--release", "1.0.0",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--yes")
		assert.NotContains(t, stderr, "[y/N]")
		assert.Equal(t, 0, fake.resymCalls, "must not call server when non-TTY lacks --yes")
	})

	t.Run("non-TTY with --dry-run succeeds without --yes", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.resymHandler = func(req client.ResymbolicateEventsRequest, _ int) (int, any) {
			return http.StatusOK, client.ResymbolicateEventsResult{
				EventsScanned:        3,
				EventsResymbolicated: 2,
				EventsMoved:          2,
				AbandonedGroups:      []string{"grp_old_1"},
				Unchanged:            1,
				DryRun:               req.DryRun,
			}
		}

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--release", "1.0.0",
			"--dry-run",
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var res client.ResymbolicateEventsResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &res))
		assert.True(t, res.DryRun)
		assert.Equal(t, 2, res.EventsMoved)
		assert.Equal(t, []string{"grp_old_1"}, res.AbandonedGroups)
	})

	t.Run("TTY confirmation prompts on stderr and honors yes/no", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.resymHandler = func(req client.ResymbolicateEventsRequest, _ int) (int, any) {
			return http.StatusOK, client.ResymbolicateEventsResult{
				EventsScanned:        2,
				EventsResymbolicated: 2,
				EventsMoved:          1,
				AbandonedGroups:      []string{"grp_abandoned"},
				DryRun:               req.DryRun,
			}
		}

		// Decline confirmation on TTY -> exits non-zero and does not call server.
		code, stdout, stderr := execDifsCLI(t, "n\n", func(app *cliApp) {
			app.isInputTTY = func(io.Reader) bool { return true }
		},
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--release", "1.0.0",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "[y/N]")
		assert.Equal(t, 0, fake.resymCalls)

		// Accept confirmation on TTY with --json -> prompt goes to stderr, stdout is strictly JSON.
		code, stdout, stderr = execDifsCLI(t, "yes\n", func(app *cliApp) {
			app.isInputTTY = func(io.Reader) bool { return true }
		},
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--release", "1.0.0",
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, "[y/N]")
		var res client.ResymbolicateEventsResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &res))
		assert.Equal(t, 1, res.EventsMoved)
		assert.Equal(t, []string{"grp_abandoned"}, res.AbandonedGroups)
	})

	t.Run("repeated resymbolicate with --yes is idempotent no-op on second run", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.resymHandler = func(_ client.ResymbolicateEventsRequest, callIndex int) (int, any) {
			if callIndex == 1 {
				return http.StatusOK, client.ResymbolicateEventsResult{
					EventsScanned:        4,
					EventsResymbolicated: 4,
					EventsMoved:          3,
					AbandonedGroups:      []string{"grp_old_a", "grp_old_b"},
				}
			}
			return http.StatusOK, client.ResymbolicateEventsResult{
				EventsScanned:        0,
				EventsResymbolicated: 0,
				EventsMoved:          0,
				AbandonedGroups:      []string{},
			}
		}

		// Run 1: text output reports moved events and abandoned groups.
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--project", "uzir",
			"--release", "1.0.0",
			"--status", "missing_symbols",
			"--status", "partial",
			"--yes",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "grp_old_a")
		assert.Contains(t, stdout, "grp_old_b")
		assert.Contains(t, stdout, "GitHub")

		// Run 2: zero matching events -> exits 0 reporting 0 moved.
		code, stdout, stderr = execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--project", "uzir",
			"--release", "1.0.0",
			"--yes",
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var second client.ResymbolicateEventsResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &second))
		assert.Equal(t, 0, second.EventsScanned)
		assert.Equal(t, 0, second.EventsMoved)
		assert.Empty(t, second.AbandonedGroups)
	})

	t.Run("invalid --status fails with usage error", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"events", "resymbolicate",
			"--status", "symbolicated",
			"--yes",
		)
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "invalid --status")
		assert.Equal(t, 0, fake.resymCalls)
	})
}

func TestDifsPresignedURLNeverLeaksToOutput(t *testing.T) {
	const token = "leak-check-token"
	goodELF := symbolicFixturePath(t, "elf", "libsample.so")

	assertNoLeak := func(t *testing.T, secret, stdout, stderr string) {
		t.Helper()
		for _, needle := range []string{
			secret,
			"X-Amz-Signature",
			"X-Amz-Credential",
			"AKIASECRETKEY",
		} {
			assert.NotContains(t, stdout, needle, "presigned URL credential leaked to stdout")
			assert.NotContains(t, stderr, needle, "presigned URL credential leaked to stderr")
		}
	}

	t.Run("upload success with debug logging", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"--log-level", "debug",
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assertNoLeak(t, fake.presignedSecret, stdout, stderr)
	})

	t.Run("upload presigned PUT HTTP 500 error", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.storagePutFailCode = http.StatusInternalServerError
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"--log-level", "debug",
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assertNoLeak(t, fake.presignedSecret, stdout, stderr)
	})

	t.Run("upload presigned PUT network error sanitizes url.Error", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		fake.closeStorageEarly = true
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"--log-level", "debug",
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		assert.Equal(t, exitCodeFailure, code)
		assertNoLeak(t, fake.presignedSecret, stdout, stderr)
	})

	t.Run("rebuild success and presigned GET network error", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		// Seed uploaded + archived debug file.
		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir",
			"--json",
			goodELF,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		var uploadSummary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &uploadSummary))
		debugID := uploadSummary.Results[0].DebugID

		// Rebuild success.
		code, stdout, stderr = execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"--log-level", "debug",
			"difs", "rebuild",
			"--json",
			debugID,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assertNoLeak(t, fake.presignedSecret, stdout, stderr)

		// Rebuild network failure on presigned GET.
		fake.closeStorageEarly = true
		code, stdout, stderr = execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"--log-level", "debug",
			"difs", "rebuild",
			"--json",
			debugID,
		)
		assert.Equal(t, exitCodeFailure, code)
		assertNoLeak(t, fake.presignedSecret, stdout, stderr)
	})
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(dst, data, 0o600))
}

func makeCorruptDWARFELF(t *testing.T, dst string) {
	t.Helper()
	src := symbolicFixturePath(t, "elf", "libsample.so")
	raw, err := os.ReadFile(src)
	require.NoError(t, err)

	elfFile, err := elf.NewFile(bytes.NewReader(raw))
	require.NoError(t, err)
	defer func() { _ = elfFile.Close() }()

	// Corrupt .debug_info so hasDWARFSections returns true (file claims to carry
	// debug info) while elfFile.DWARF() fails to parse it.
	sec := elfFile.Section(".debug_info")
	require.NotNil(t, sec)
	require.GreaterOrEqual(t, sec.Size, uint64(8))
	start := sec.Offset
	// Write an unsupported DWARF version (99) inside a plausible unit length.
	binary.LittleEndian.PutUint32(raw[start:start+4], uint32(sec.Size-4))
	binary.LittleEndian.PutUint16(raw[start+4:start+6], 99)

	require.NoError(t, os.WriteFile(dst, raw, 0o600))
}

func TestDifsUploadSkipsNonDebugFilesInDirectory(t *testing.T) {
	const token = "difs-skip-token"

	t.Run("directory with stripped .so, no-build-id .so, and valid .so.debug pair succeeds", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so"), filepath.Join(dir, "libsample.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so.debug"), filepath.Join(dir, "libsample.so.debug"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "stripped_alone.so"), filepath.Join(dir, "libgodot_android.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "no_build_id.so"), filepath.Join(dir, "libgdmarkdown.so"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--release", "1.0.0",
			"--json",
			dir,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
		assert.Contains(t, stderr, "skipped:")
		assert.NotContains(t, stderr, "  error:")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 3, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 0, summary.AlreadyPresent)
		assert.Equal(t, 2, summary.Skipped)
		assert.Equal(t, 0, summary.Failed)
		require.Len(t, summary.Results, 3)

		byName := make(map[string]difsUploadItemResult, len(summary.Results))
		for _, item := range summary.Results {
			byName[item.ObjectName] = item
		}
		assert.Equal(t, difUploadStatusUploaded, byName["libsample.so"].Status)
		assert.Equal(t, difUploadStatusSkipped, byName["libgodot_android.so"].Status)
		assert.NotEmpty(t, byName["libgodot_android.so"].Reason)
		assert.Empty(t, byName["libgodot_android.so"].Error)
		assert.Equal(t, difUploadStatusSkipped, byName["libgdmarkdown.so"].Status)
		assert.NotEmpty(t, byName["libgdmarkdown.so"].Reason)
		assert.Empty(t, byName["libgdmarkdown.so"].Error)

		// Re-running on the same directory exits 0 with already_present + skipped.
		code, stdout, stderr = execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--release", "1.0.0",
			"--json",
			dir,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
		var retrySummary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &retrySummary))
		assert.Equal(t, 3, retrySummary.Total)
		assert.Equal(t, 0, retrySummary.Uploaded)
		assert.Equal(t, 1, retrySummary.AlreadyPresent)
		assert.Equal(t, 2, retrySummary.Skipped)
		assert.Equal(t, 0, retrySummary.Failed)

		// Table output shows DETAILS column and skipped rows cleanly.
		code, stdout, stderr = execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--release", "1.0.0",
			dir,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)
		assert.Contains(t, stdout, "DETAILS")
		assert.Contains(t, stdout, "skipped")
		assert.Contains(t, stdout, "libgodot_android.so")
		assert.Contains(t, stdout, "libgdmarkdown.so")
	})

	t.Run("directory with stripped Mach-O and no-UUID Mach-O alongside dSYM succeeds", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		require.NoError(t, os.CopyFS(filepath.Join(dir, "SampleApp.dSYM"), os.DirFS(symbolicFixturePath(t, "mixed", "SampleApp.dSYM"))))
		copyFileForTest(t, symbolicFixturePath(t, "macho", "no_dwarf.macho"), filepath.Join(dir, "stripped_app"))
		copyFileForTest(t, symbolicFixturePath(t, "macho", "no_uuid.macho"), filepath.Join(dir, "no_uuid_app"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-ios",
			"--json",
			dir,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s stdout=%s", stderr, stdout)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 3, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 2, summary.Skipped)
		assert.Equal(t, 0, summary.Failed)
	})

	t.Run("directory where every discovered binary is skipped exits non-zero", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		copyFileForTest(t, symbolicFixturePath(t, "elf", "stripped_alone.so"), filepath.Join(dir, "libgodot_android.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "no_build_id.so"), filepath.Join(dir, "libgdmarkdown.so"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--json",
			dir,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "no usable debug files uploaded (2 skipped)")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 2, summary.Total)
		assert.Equal(t, 0, summary.Uploaded)
		assert.Equal(t, 0, summary.AlreadyPresent)
		assert.Equal(t, 2, summary.Skipped)
		assert.Equal(t, 0, summary.Failed)
	})

	t.Run("--strict treats non-debug files in a directory as failures", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so"), filepath.Join(dir, "libsample.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so.debug"), filepath.Join(dir, "libsample.so.debug"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "stripped_alone.so"), filepath.Join(dir, "libgodot_android.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "no_build_id.so"), filepath.Join(dir, "libgdmarkdown.so"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--strict",
			"--json",
			dir,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "  error:")
		assert.NotContains(t, stderr, "  skipped:")

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 3, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 2, summary.Failed)
	})

	t.Run("corrupt DWARF file in directory fails instead of skipping", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so"), filepath.Join(dir, "libsample.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "matched", "libsample.so.debug"), filepath.Join(dir, "libsample.so.debug"))
		makeCorruptDWARFELF(t, filepath.Join(dir, "corrupt_debug.so"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--json",
			dir,
		)
		assert.Equal(t, exitCodeFailure, code, "stderr=%s stdout=%s", stderr, stdout)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 2, summary.Total)
		assert.Equal(t, 1, summary.Uploaded)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 1, summary.Failed)
	})

	t.Run("mismatched .so and .so.debug pair in directory fails instead of skipping", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		dir := t.TempDir()
		copyFileForTest(t, symbolicFixturePath(t, "elf", "mismatched", "libsample.so"), filepath.Join(dir, "libsample.so"))
		copyFileForTest(t, symbolicFixturePath(t, "elf", "mismatched", "libsample.so.debug"), filepath.Join(dir, "libsample.so.debug"))

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--json",
			dir,
		)
		assert.Equal(t, exitCodeFailure, code, "stderr=%s stdout=%s", stderr, stdout)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 1, summary.Total)
		assert.Equal(t, 0, summary.Uploaded)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 1, summary.Failed)
	})

	t.Run("explicit non-debug file argument fails instead of skipping", func(t *testing.T) {
		fake := newFakeDifsServer(t, token)
		stripped := symbolicFixturePath(t, "elf", "stripped_alone.so")

		code, stdout, stderr := execDifsCLI(t, "", nil,
			"--url", fake.apiServer.URL,
			"--token", token,
			"difs", "upload",
			"--project", "uzir-android",
			"--json",
			stripped,
		)
		assert.Equal(t, exitCodeFailure, code, "stderr=%s stdout=%s", stderr, stdout)

		var summary difsUploadSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		assert.Equal(t, 1, summary.Total)
		assert.Equal(t, 0, summary.Uploaded)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 1, summary.Failed)
	})
}

func TestIsNotDebugFileError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "elf no DWARF", err: &elfdwarf.NoDWARFError{Path: "lib.so"}, want: true},
		{name: "wrapped elf no DWARF", err: fmt.Errorf("open: %w", &elfdwarf.NoDWARFError{Path: "lib.so"}), want: true},
		{name: "elf corrupt DWARF", err: &elfdwarf.NoDWARFError{Path: "lib.so", Cause: errors.New("corrupt DWARF")}, want: false},
		{name: "elf missing build ID", err: &elfdwarf.MissingBuildIDError{Path: "lib.so"}, want: true},
		{name: "wrapped elf missing build ID", err: fmt.Errorf("open: %w", &elfdwarf.MissingBuildIDError{Path: "lib.so"}), want: true},
		{name: "elf short build ID", err: &elfdwarf.ShortBuildIDError{Path: "lib.so", Length: 4}, want: false},
		{name: "elf build ID mismatch", err: &elfdwarf.BuildIDMismatchError{ObjectPath: "a.so", DebugPath: "a.so.debug"}, want: false},
		{name: "elf arch mismatch", err: &elfdwarf.ArchMismatchError{ObjectPath: "a.so", DebugPath: "a.so.debug"}, want: false},
		{name: "macho no DWARF", err: &machodwarf.NoDWARFError{Path: "app"}, want: true},
		{name: "macho corrupt DWARF", err: &machodwarf.NoDWARFError{Path: "app", Cause: errors.New("corrupt DWARF")}, want: false},
		{name: "macho missing UUID", err: &machodwarf.MissingUUIDError{Path: "app"}, want: true},
		{name: "macho empty bundle", err: &machodwarf.EmptyBundleError{Path: "App.dSYM"}, want: false},
		{name: "unrecognized object", err: &symbolic.UnrecognizedObjectError{Path: "bad.bin"}, want: false},
		{name: "io permission error", err: os.ErrPermission, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isNotDebugFileError(tc.err))
		})
	}
}

func TestHashAndSizeFileDoesNotMutate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.bin")
	payload := []byte("deterministic debug file content")
	require.NoError(t, os.WriteFile(path, payload, 0o600))

	gotHash, gotSize, err := hashAndSizeFile(path)
	require.NoError(t, err)
	wantSum := sha256.Sum256(payload)
	assert.Equal(t, hex.EncodeToString(wantSum[:]), gotHash)
	assert.Equal(t, int64(len(payload)), gotSize)
}

func TestFormatSymcacheUploadError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		err         error
		wantContain []string
		wantExclude []string
	}{
		{
			name: "409 unsupported_symcache_version includes CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "unsupported symcache format version 2 (supported version is 1)",
				Body:       `{"status":409,"title":"Conflict","detail":"unsupported symcache format version 2 (supported version is 1)","code":"unsupported_symcache_version"}`,
			},
			wantContain: []string{
				"server version conflict (409):",
				"unsupported symcache format version 2",
				"upgrade the observe CLI to a compatible version",
			},
		},
		{
			name: "409 conflict code omits CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "debug_id already exists with different metadata",
				Body:       `{"status":409,"title":"Conflict","detail":"debug_id already exists with different metadata","code":"conflict"}`,
			},
			wantContain: []string{
				"server conflict (409):",
				"debug_id already exists with different metadata",
			},
			wantExclude: []string{"upgrade", "version conflict"},
		},
		{
			name: "409 conflict code with version prose still omits CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "conflict for release version 1.2.3",
				Body:       `{"status":409,"title":"Conflict","detail":"conflict for release version 1.2.3","code":"conflict"}`,
			},
			wantContain: []string{
				"server conflict (409):",
				"conflict for release version 1.2.3",
			},
			wantExclude: []string{"upgrade", "version conflict"},
		},
		{
			name: "409 legacy server JSON without code omits CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "already exists",
				Body:       `{"status":409,"title":"Conflict","detail":"already exists"}`,
			},
			wantContain: []string{"server conflict (409):", "already exists"},
			wantExclude: []string{"upgrade", "version conflict"},
		},
		{
			name: "409 non-JSON body omits CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "plain text conflict",
				Body:       "plain text conflict",
			},
			wantContain: []string{"server conflict (409):", "plain text conflict"},
			wantExclude: []string{"upgrade", "version conflict"},
		},
		{
			name: "409 unknown code omits CLI upgrade advice",
			err: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "future conflict",
				Body:       `{"status":409,"detail":"future conflict","code":"some_future_conflict"}`,
			},
			wantContain: []string{"server conflict (409):", "future conflict"},
			wantExclude: []string{"upgrade", "version conflict"},
		},
		{
			name: "400 bad request",
			err: &client.APIError{
				StatusCode: http.StatusBadRequest,
				Message:    "invalid symcache",
			},
			wantContain: []string{"server rejected symcache (400):", "invalid symcache"},
		},
		{
			name: "403 forbidden",
			err: &client.APIError{
				StatusCode: http.StatusForbidden,
				Message:    "not authorized",
			},
			wantContain: []string{"authentication rejected (403):", "not authorized"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := formatSymcacheUploadError(tc.err)
			for _, want := range tc.wantContain {
				assert.Contains(t, got, want)
			}
			for _, exclude := range tc.wantExclude {
				assert.NotContains(t, strings.ToLower(got), strings.ToLower(exclude))
			}
		})
	}
}
