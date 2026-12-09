// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func TestNativeCrashesAcrossReleasesGroupTogether(t *testing.T) {
	t.Parallel()

	const (
		projectID   = "1"
		projectSlug = "native-game"
		projectKey  = "1234567890abcdef1234567890abcdef"
		queryToken  = "native-integration-token"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       25 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       projectSlug,
			PublicKeys: []string{projectKey},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Build two release symcaches from different build machine paths, line numbers,
	// and code offsets for the same bug (Vec::scale inlined into Node::update),
	// plus a distinct bug (Color::clamp) inlined into the same enclosing function.
	debugIDRel1 := [16]byte{0x11, 0x11, 0x11, 0x11, 0x22, 0x22, 0x33, 0x33, 0x44, 0x44, 0x55, 0x55, 0x66, 0x66, 0x77, 0x01}
	debugIDRel1Str := "11111111-2222-3333-4444-555566667701"
	symRel1 := buildNativeSymcache(t, debugIDRel1, func(writer *symcache.Writer) {
		nodeFile := writer.AddFile("/Users/runner/work/uzir/scene/node.cpp")
		vecFile := writer.AddFile("/Users/runner/work/uzir/core/vec.h")
		colorFile := writer.AddFile("/Users/runner/work/uzir/core/color.h")
		outerFn := writer.AddFunc(symcache.FuncInput{Name: "Node::update()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		vecFn := writer.AddFunc(symcache.FuncInput{Name: "Vec::scale()", Parent: outerFn, CallFile: nodeFile, CallLine: 88})
		colorFn := writer.AddFunc(symcache.FuncInput{Name: "Color::clamp()", Parent: outerFn, CallFile: nodeFile, CallLine: 92})
		writer.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: vecFn, File: vecFile, Line: 14})
		writer.AddRange(symcache.RangeInput{StartAddr: 0x2000, EndAddr: 0x2100, LeafFunc: colorFn, File: colorFile, Line: 27})
	})

	debugIDRel2 := [16]byte{0x22, 0x22, 0x22, 0x22, 0x33, 0x33, 0x44, 0x44, 0x55, 0x55, 0x66, 0x66, 0x77, 0x77, 0x88, 0x02}
	debugIDRel2Str := "22222222-3333-4444-5555-666677778802"
	symRel2 := buildNativeSymcache(t, debugIDRel2, func(writer *symcache.Writer) {
		nodeFile := writer.AddFile("/home/dev/builds/uzir/scene/node.cpp")
		vecFile := writer.AddFile("/home/dev/builds/uzir/core/vec.h")
		outerFn := writer.AddFunc(symcache.FuncInput{Name: "Node::update()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		vecFn := writer.AddFunc(symcache.FuncInput{Name: "Vec::scale()", Parent: outerFn, CallFile: nodeFile, CallLine: 104})
		writer.AddRange(symcache.RangeInput{StartAddr: 0x3400, EndAddr: 0x3500, LeafFunc: vecFn, File: vecFile, Line: 29})
	})

	uploadSymcacheHTTP(t, ctx, "http://"+srv.QueryAddr(), queryToken, projectSlug, debugIDRel1Str, "1.0.0", symRel1)
	uploadSymcacheHTTP(t, ctx, "http://"+srv.QueryAddr(), queryToken, projectSlug, debugIDRel2Str, "1.1.0", symRel2)

	const (
		eventRel1Vec   = "a1111111111111111111111111111111"
		eventRel2Vec   = "a2222222222222222222222222222222"
		eventRel1Color = "a3333333333333333333333333333333"
	)

	// Ingest two crashes of the same bug across different releases/builds (with an
	// unresolved dladdr-named system abort frame on top) plus a distinct bug inlined
	// into the same enclosing function.
	postNativeCrashEnvelope(t, ctx, "http://"+srv.IngestAddr(), projectID, projectKey, eventRel1Vec, "1.0.0", debugIDRel1Str, "0x104000000", "0x104001020")
	postNativeCrashEnvelope(t, ctx, "http://"+srv.IngestAddr(), projectID, projectKey, eventRel2Vec, "1.1.0", debugIDRel2Str, "0x108000000", "0x108003440")
	postNativeCrashEnvelope(t, ctx, "http://"+srv.IngestAddr(), projectID, projectKey, eventRel1Color, "1.0.0", debugIDRel1Str, "0x104000000", "0x104002020")

	apiClient := client.New("http://"+srv.QueryAddr(), queryToken)

	var ev1, ev2, ev3 *client.EventRecord
	requireEventually(t, ctx, "ingested native events", func() error {
		var getErr error
		if ev1, getErr = apiClient.GetEvent(ctx, eventRel1Vec); getErr != nil {
			return getErr
		}
		if ev2, getErr = apiClient.GetEvent(ctx, eventRel2Vec); getErr != nil {
			return getErr
		}
		if ev3, getErr = apiClient.GetEvent(ctx, eventRel1Color); getErr != nil {
			return getErr
		}
		return nil
	})

	require.Equal(t, ev1.GroupID, ev2.GroupID, "same native bug across releases must share one issue group")
	require.NotEqual(t, ev1.GroupID, ev3.GroupID, "distinct inlined bugs sharing abort and Node::update must not collapse into one group")

	var issues []client.IssueGroup
	requireEventually(t, ctx, "native issue groups", func() error {
		listed, listErr := apiClient.ListIssues(ctx, client.IssueQuery{
			Project: projectSlug,
			Limit:   20,
		})
		if listErr != nil {
			return listErr
		}
		if len(listed) < 2 {
			return fmt.Errorf("expected 2 issue groups, got %d", len(listed))
		}
		issues = listed
		return nil
	})
	require.Len(t, issues, 2)

	detail, err := apiClient.GetIssue(ctx, ev1.GroupID, 10)
	require.NoError(t, err)
	require.Equal(t, int64(2), detail.Issue.EventCount)
	require.Len(t, detail.Events, 2)

	seenEvents := map[string]bool{
		detail.Events[0].EventID: true,
		detail.Events[1].EventID: true,
	}
	require.True(t, seenEvents[eventRel1Vec])
	require.True(t, seenEvents[eventRel2Vec])

	otherDetail, err := apiClient.GetIssue(ctx, ev3.GroupID, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), otherDetail.Issue.EventCount)
	require.Len(t, otherDetail.Events, 1)
	require.Equal(t, eventRel1Color, otherDetail.Events[0].EventID)
}

func buildNativeSymcache(t *testing.T, debugID [16]byte, populate func(*symcache.Writer)) []byte {
	t.Helper()
	writer := symcache.NewWriter(debugID, symcache.ArchARM64, symcache.ObjectKindMachO)
	populate(writer)
	data, err := writer.Bytes()
	require.NoError(t, err)
	return data
}

func uploadSymcacheHTTP(
	t *testing.T,
	ctx context.Context,
	queryBaseURL string,
	queryToken string,
	projectSlug string,
	debugID string,
	release string,
	symcacheBytes []byte,
) {
	t.Helper()
	sum := sha256.Sum256(symcacheBytes)
	params := url.Values{
		"project":         {projectSlug},
		"object_name":     {"uzir.dSYM"},
		"original_sha256": {hex.EncodeToString(sum[:])},
		"original_size":   {strconv.Itoa(len(symcacheBytes))},
		"release":         {release},
	}
	uploadURL := queryBaseURL + "/v1/debug-files/" + debugID + "/symcache?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, bytes.NewReader(symcacheBytes))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+queryToken)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode, "upload symcache failed: %s", string(body))
}

func postNativeCrashEnvelope(
	t *testing.T,
	ctx context.Context,
	ingestBaseURL string,
	projectID string,
	projectKey string,
	eventID string,
	release string,
	debugID string,
	imageAddr string,
	instructionAddr string,
) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"event_id": eventID,
		"level":    "fatal",
		"release":  release,
		"exception": map[string]any{
			"values": []any{map[string]any{
				"type":  "EXC_BAD_ACCESS",
				"value": "Invalid read at " + instructionAddr,
				"stacktrace": map[string]any{
					"frames": []any{
						map[string]any{
							"package":          "uzir",
							"instruction_addr": instructionAddr,
							"in_app":           true,
						},
						map[string]any{
							"package":          "/usr/lib/system/libsystem_c.dylib",
							"instruction_addr": "0x180001000",
							"function":         "abort",
							"in_app":           false,
						},
					},
				},
			}},
		},
		"debug_meta": map[string]any{
			"images": []any{
				map[string]any{
					"type":       "macho",
					"debug_id":   debugID,
					"image_addr": imageAddr,
					"image_size": "0x10000",
				},
				map[string]any{
					"type":       "macho",
					"debug_id":   "ffffffff-ffff-ffff-ffff-ffffffffffff",
					"image_addr": "0x180000000",
					"image_size": "0x10000",
				},
			},
		},
	})
	require.NoError(t, err)

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"` + eventID + `"}` + "\n")
	envelope.WriteString(`{"type":"event"}` + "\n")
	envelope.Write(payload)
	envelope.WriteByte('\n')

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestBaseURL+"/api/"+projectID+"/envelope/", &envelope)
	require.NoError(t, err)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+projectKey)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		require.NoError(t, errors.New(string(body)))
	}
}
