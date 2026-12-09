// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/symbolicate"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

type spySymbolicateStore struct {
	getCalls  atomic.Int64
	openCalls atomic.Int64
	getErr    error
	openPanic bool
}

func (s *spySymbolicateStore) Get(_ context.Context, debugID string) (*model.DebugFile, error) {
	s.getCalls.Add(1)
	if s.getErr != nil {
		return nil, s.getErr
	}
	return &model.DebugFile{
		DebugID:         debugID,
		SymcacheRelPath: "symcaches/aa/fake.v1.symc",
		SymcacheBytes:   64,
		SymcacheVersion: 1,
	}, nil
}

func (s *spySymbolicateStore) Open(_ context.Context, _ string) (*difstore.OpenedSymcache, error) {
	s.openCalls.Add(1)
	if s.openPanic {
		panic("boom during symcache open")
	}
	return nil, errors.New("simulated symcache open failure")
}

func postEnrichmentEnvelope(t *testing.T, srv *Server, body []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"http://"+srv.IngestAddr()+"/api/1/envelope/",
		bytes.NewReader(body),
	)
	require.NoError(t, err)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=key-primary")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func getQueryEvent(t *testing.T, srv *Server, eventID string) model.EventRecord {
	t.Helper()
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"http://"+srv.QueryAddr()+"/v1/events/"+eventID,
		nil,
	)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer secret-query-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var event model.EventRecord
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&event))
	return event
}

func TestIngestEnrichmentSymbolicatesAndPreservesRawPayload(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)

	debugID := [16]byte{0xaa, 0xbb, 0xcc, 0xdd, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0x00, 0xab, 0xcd}
	debugIDStr := "aabbccdd-1122-3344-5566-77889900abcd"

	writer := symcache.NewWriter(debugID, symcache.ArchARM64, symcache.ObjectKindMachO)
	outerFile := writer.AddFile("scene/node.cpp")
	leafFile := writer.AddFile("core/vec.h")
	outerFn := writer.AddFunc(symcache.FuncInput{Name: "Node::update()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
	leafFn := writer.AddFunc(symcache.FuncInput{Name: "Vec::scale()", Parent: outerFn, CallFile: outerFile, CallLine: 88})
	writer.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: leafFn, File: leafFile, Line: 14})

	symBytes, err := writer.Bytes()
	require.NoError(t, err)
	sum := sha256.Sum256(symBytes)
	_, err = srv.Difstore().Put(context.Background(), difstore.PutRequest{
		ProjectID:      "1",
		DebugID:        debugIDStr,
		ObjectKind:     "macho",
		Arch:           "arm64",
		ObjectName:     "uzir.dSYM",
		Release:        "1.0.0",
		OriginalSize:   int64(len(symBytes)),
		OriginalSHA256: hex.EncodeToString(sum[:]),
	}, bytes.NewReader(symBytes))
	require.NoError(t, err)

	const eventID = "abcdef0123456789abcdef0123456789"
	payloadObj := map[string]any{
		"event_id": eventID,
		"level":    "fatal",
		"release":  "1.0.0",
		"exception": map[string]any{
			"values": []any{map[string]any{
				"type":  "EXC_BAD_ACCESS",
				"value": "Invalid read at 0x18",
				"stacktrace": map[string]any{
					"frames": []any{
						map[string]any{
							"instruction_addr": "0x104001010",
							"function":         "_stripped_sym",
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
	}
	payloadJSON, err := json.Marshal(payloadObj)
	require.NoError(t, err)

	var env bytes.Buffer
	env.WriteString(`{"event_id":"` + eventID + `"}` + "\n")
	env.WriteString(`{"type":"event"}` + "\n")
	env.Write(payloadJSON)
	env.WriteByte('\n')

	postEnrichmentEnvelope(t, srv, env.Bytes())
	require.NoError(t, srv.Flush(context.Background()))

	got := getQueryEvent(t, srv, eventID)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, got.SymbolicationStatus)

	// GroupID must match ComputeFingerprint on the resolved frames (innermost inlined frame).
	expectedGroupID := protocol.ComputeFingerprint(protocol.FingerprintInput{
		ProjectID: "1",
		Exceptions: []model.ExceptionInfo{{
			Type:  "EXC_BAD_ACCESS",
			Value: "Invalid read at 0x18",
			Frames: []model.StackFrame{
				{
					InstructionAddr: 0x104001010,
					RawFunction:     "_stripped_sym",
					Function:        "Node::update()",
					Filename:        "scene/node.cpp",
					AbsPath:         "scene/node.cpp",
					LineNumber:      88,
					InApp:           true,
					Resolved:        true,
				},
				{
					InstructionAddr: 0x104001010,
					RawFunction:     "_stripped_sym",
					Function:        "Vec::scale()",
					Filename:        "core/vec.h",
					AbsPath:         "core/vec.h",
					LineNumber:      14,
					InApp:           true,
					Resolved:        true,
				},
			},
		}},
	})
	assert.Equal(t, expectedGroupID, got.GroupID)

	// Resolved frames are attached with inline expansion and raw_function preserved.
	require.Len(t, got.ResolvedExceptions, 1)
	require.Len(t, got.ResolvedExceptions[0].Frames, 2)
	assert.Equal(t, "Node::update()", got.ResolvedExceptions[0].Frames[0].Function)
	assert.Equal(t, "_stripped_sym", got.ResolvedExceptions[0].Frames[0].RawFunction)
	assert.Equal(t, "scene/node.cpp", got.ResolvedExceptions[0].Frames[0].Filename)
	assert.Equal(t, 88, got.ResolvedExceptions[0].Frames[0].LineNumber)

	assert.Equal(t, "Vec::scale()", got.ResolvedExceptions[0].Frames[1].Function)
	assert.Equal(t, "_stripped_sym", got.ResolvedExceptions[0].Frames[1].RawFunction)
	assert.Equal(t, "core/vec.h", got.ResolvedExceptions[0].Frames[1].Filename)
	assert.Equal(t, 14, got.ResolvedExceptions[0].Frames[1].LineNumber)

	// Raw payload in events.payload_zstd must NOT be overwritten with resolved frames.
	assert.Contains(t, string(got.RawPayload), `"_stripped_sym"`)
	assert.NotContains(t, string(got.RawPayload), `"Vec::scale()"`)
	assert.NotContains(t, string(got.RawPayload), `"Node::update()"`)
}

func TestIngestPersistsAndFingerprintsWhenEnrichmentFails(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		openPanic bool
	}{
		{name: "symcache open error", openPanic: false},
		{name: "symcache open panic", openPanic: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestConfig(t)
			spy := &spySymbolicateStore{openPanic: tc.openPanic}
			sym := symbolicate.New(spy, symbolicate.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
			srv, _ := startTestServer(t, cfg, WithSymbolicator(sym))

			const eventID = "fedcba9876543210fedcba9876543210"
			payloadJSON, err := json.Marshal(map[string]any{
				"event_id": eventID,
				"level":    "error",
				"exception": map[string]any{
					"values": []any{map[string]any{
						"type":  "SIGSEGV",
						"value": "null deref",
						"stacktrace": map[string]any{
							"frames": []any{
								map[string]any{"instruction_addr": "0x104001010", "in_app": true},
							},
						},
					}},
				},
				"debug_meta": map[string]any{
					"images": []any{map[string]any{
						"type":       "macho",
						"debug_id":   "aabbccdd-1122-3344-5566-77889900abcd",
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
			require.NoError(t, srv.Flush(context.Background()))

			got := getQueryEvent(t, srv, eventID)
			assert.Equal(t, eventID, got.EventID)
			assert.Equal(t, model.SymbolicationStatusFailed, got.SymbolicationStatus)
			assert.Len(t, got.GroupID, 16)
			assert.Empty(t, got.ResolvedExceptions)
		})
	}
}

func TestMetricIngestDoesNotTouchSymbolicator(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	spy := &spySymbolicateStore{}
	sym := symbolicate.New(spy)
	srv, _ := startTestServer(t, cfg, WithSymbolicator(sym))

	metricPayload := `{"items":[{"timestamp":1765248000,"name":"tick.duration_ms","type":"gauge","value":4.2}]}`
	var env bytes.Buffer
	env.WriteString(`{}` + "\n")
	env.WriteString(`{"type":"trace_metric"}` + "\n")
	env.WriteString(metricPayload + "\n")

	for range 10 {
		postEnrichmentEnvelope(t, srv, env.Bytes())
	}
	require.NoError(t, srv.Flush(context.Background()))

	assert.Equal(t, int64(0), spy.getCalls.Load())
	assert.Equal(t, int64(0), spy.openCalls.Load())
}
