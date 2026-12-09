// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func postResymbolicate(t *testing.T, srv *Server, token string, body any) model.ResymbolicateEventsResult {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"http://"+srv.QueryAddr()+"/v1/events/resymbolicate",
		bytes.NewReader(payload),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var result model.ResymbolicateEventsResult
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	return result
}

func getQueryIssue(t *testing.T, srv *Server, token, groupID string) model.IssueDetail {
	t.Helper()
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"http://"+srv.QueryAddr()+"/v1/issues/"+groupID,
		nil,
	)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var detail model.IssueDetail
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&detail))
	return detail
}

func TestResymbolicateEndpointAuthAndValidation(t *testing.T) {
	t.Parallel()

	_, handler, token := newTestDebugFileServer(t, 1024*1024, nil)

	// 1. Missing Authorization header -> 401.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/events/resymbolicate", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Wrong bearer token -> 401.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/events/resymbolicate", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer wrong-token")
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 3. Unknown project -> 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/events/resymbolicate", bytes.NewBufferString(`{"project":"does-not-exist"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 4. Attempting to target already-symbolicated events -> rejected (400 or 422).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/events/resymbolicate", bytes.NewBufferString(`{"statuses":["symbolicated"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	assert.True(t, rec.Code == http.StatusBadRequest || rec.Code == http.StatusUnprocessableEntity, "got status %d", rec.Code)

	// 5. Zero matching events -> 200 with zero counts and empty abandoned_groups.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/events/resymbolicate", bytes.NewBufferString(`{"release":"9.9.9"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var result model.ResymbolicateEventsResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	assert.Equal(t, 0, result.EventsScanned)
	assert.Equal(t, 0, result.EventsResymbolicated)
	assert.Equal(t, 0, result.EventsMoved)
	assert.Equal(t, 0, result.Unchanged)
	assert.Empty(t, result.AbandonedGroups)
}

func TestResymbolicateEndToEnd(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)

	debugID := [16]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	debugIDStr := "12345678-9abc-def0-1122-334455667788"

	// 1. Ingest a native crash BEFORE symbols are uploaded -> stored with missing_symbols.
	const eventID = "11112222333344445555666677778888"
	payloadJSON, err := json.Marshal(map[string]any{
		"event_id": eventID,
		"level":    "fatal",
		"release":  "2.1.0",
		"exception": map[string]any{
			"values": []any{map[string]any{
				"type":  "EXC_BAD_ACCESS",
				"value": "Invalid read at 0x20",
				"stacktrace": map[string]any{
					"frames": []any{
						map[string]any{
							"instruction_addr": "0x104001010",
							"function":         "_stripped",
							"in_app":           true,
						},
					},
				},
			}},
		},
		"debug_meta": map[string]any{
			"images": []any{map[string]any{
				"type":       "macho",
				"debug_id":   debugIDStr,
				"image_addr": "0x104000000",
				"image_size": "0x10000",
			}},
		},
	})
	require.NoError(t, err)

	var env bytes.Buffer
	env.WriteString(`{"event_id":"` + eventID + `"}` + "\n")
	env.WriteString(`{"type":"event"}` + "\n")
	env.Write(payloadJSON)
	env.WriteByte('\n')

	postEnrichmentEnvelope(t, srv, env.Bytes())
	require.NoError(t, srv.Flush(ctx))

	before := getQueryEvent(t, srv, eventID)
	assert.Equal(t, model.SymbolicationStatusMissingSymbols, before.SymbolicationStatus)
	assert.Empty(t, before.ResolvedExceptions)

	// 2. Upload symcache via PUT /v1/debug-files/{debug_id}/symcache.
	writer := symcache.NewWriter(debugID, symcache.ArchARM64, symcache.ObjectKindMachO)
	fileIdx := writer.AddFile("scene/hero.cpp")
	fnIdx := writer.AddFunc(symcache.FuncInput{Name: "Hero::attack()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
	writer.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: fnIdx, File: fileIdx, Line: 55})

	symBytes, err := writer.Bytes()
	require.NoError(t, err)
	sum := sha256.Sum256(symBytes)

	params := url.Values{
		"project":         {"1"},
		"object_name":     {"uzir.dSYM"},
		"original_sha256": {hex.EncodeToString(sum[:])},
		"original_size":   {strconv.Itoa(len(symBytes))},
		"release":         {"2.1.0"},
	}
	uploadReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		"http://"+srv.QueryAddr()+"/v1/debug-files/"+debugIDStr+"/symcache?"+params.Encode(),
		bytes.NewReader(symBytes),
	)
	require.NoError(t, err)
	uploadReq.Header.Set("Content-Type", "application/octet-stream")
	uploadReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)

	uploadResp, err := http.DefaultClient.Do(uploadReq)
	require.NoError(t, err)
	defer func() { _ = uploadResp.Body.Close() }()
	require.Equal(t, http.StatusOK, uploadResp.StatusCode)

	// 3. Run resymbolicate via POST /v1/events/resymbolicate.
	firstRun := postResymbolicate(t, srv, cfg.Server.QueryToken, resymbolicateEventsRequest{
		Project: "1",
		Release: "2.1.0",
	})
	assert.Equal(t, 1, firstRun.EventsScanned)
	assert.Equal(t, 1, firstRun.EventsResymbolicated)
	assert.Equal(t, 0, firstRun.Unchanged)

	// Verify event is now symbolicated with resolved frames and intact raw payload.
	after := getQueryEvent(t, srv, eventID)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, after.SymbolicationStatus)
	require.Len(t, after.ResolvedExceptions, 1)
	require.Len(t, after.ResolvedExceptions[0].Frames, 1)
	assert.Equal(t, "Hero::attack()", after.ResolvedExceptions[0].Frames[0].Function)
	assert.Equal(t, "_stripped", after.ResolvedExceptions[0].Frames[0].RawFunction)
	assert.Equal(t, "scene/hero.cpp", after.ResolvedExceptions[0].Frames[0].Filename)
	assert.Equal(t, 55, after.ResolvedExceptions[0].Frames[0].LineNumber)
	assert.Contains(t, string(after.RawPayload), `"_stripped"`)
	assert.NotContains(t, string(after.RawPayload), `"Hero::attack()"`)

	// 4. Second run over the same release is an idempotent 0-move no-op.
	secondRun := postResymbolicate(t, srv, cfg.Server.QueryToken, resymbolicateEventsRequest{
		Project: "1",
		Release: "2.1.0",
	})
	assert.Equal(t, 0, secondRun.EventsScanned)
	assert.Equal(t, 0, secondRun.EventsResymbolicated)
	assert.Equal(t, 0, secondRun.EventsMoved)
	assert.Equal(t, 0, secondRun.Unchanged)
	assert.Empty(t, secondRun.AbandonedGroups)
}

func TestResymbolicateEndpointReportsMovedAndAbandonedGroups(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t)
	srv, store := startTestServer(t, cfg)

	now := time.Now().UTC().Truncate(time.Second)
	rawPayload, err := json.Marshal(map[string]any{
		"event_id": "aaaabbbbccccddddeeeeffff00001111",
		"level":    "fatal",
		"release":  "3.0.0",
		"exception": map[string]any{
			"values": []any{map[string]any{
				"type":  "SIGABRT",
				"value": "abort called",
				"stacktrace": map[string]any{
					"frames": []any{
						map[string]any{
							"function": "Combat::resolve()",
							"filename": "game/combat.cpp",
							"in_app":   true,
						},
					},
				},
			}},
		},
	})
	require.NoError(t, err)

	// Seed a repairable event with a stale pre-symbolication group ID and an already-symbolicated event.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{
			{
				EventID:             "aaaabbbbccccddddeeeeffff00001111",
				GroupID:             "stale-degenerate-group",
				Timestamp:           now,
				ProjectID:           "1",
				Level:               "fatal",
				Release:             "3.0.0",
				Title:               "SIGABRT",
				RawPayload:          rawPayload,
				SymbolicationStatus: model.SymbolicationStatusMissingSymbols,
			},
			{
				EventID:             "99998888777766665555444433332222",
				GroupID:             "keep-untouched-group",
				Timestamp:           now,
				ProjectID:           "1",
				Level:               "fatal",
				Release:             "3.0.0",
				Title:               "Already Done",
				RawPayload:          rawPayload,
				SymbolicationStatus: model.SymbolicationStatusSymbolicated,
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	res := postResymbolicate(t, srv, cfg.Server.QueryToken, resymbolicateEventsRequest{
		Project: "1",
		Release: "3.0.0",
	})
	assert.Equal(t, 1, res.EventsScanned)
	assert.Equal(t, 1, res.EventsMoved)
	assert.Equal(t, []string{"stale-degenerate-group"}, res.AbandonedGroups)

	movedEvent := getQueryEvent(t, srv, "aaaabbbbccccddddeeeeffff00001111")
	assert.NotEqual(t, "stale-degenerate-group", movedEvent.GroupID)

	untouchedEvent := getQueryEvent(t, srv, "99998888777766665555444433332222")
	assert.Equal(t, "keep-untouched-group", untouchedEvent.GroupID)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, untouchedEvent.SymbolicationStatus)

	oldIssue := getQueryIssue(t, srv, cfg.Server.QueryToken, "stale-degenerate-group")
	assert.Equal(t, int64(0), oldIssue.Issue.EventCount)

	newIssue := getQueryIssue(t, srv, cfg.Server.QueryToken, movedEvent.GroupID)
	assert.Equal(t, int64(1), newIssue.Issue.EventCount)
}
