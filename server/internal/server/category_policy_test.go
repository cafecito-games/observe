// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type testEnvelopeItem struct {
	header  map[string]any
	payload []byte
}

func buildTestEnvelope(eventID string, items ...testEnvelopeItem) []byte {
	var buf bytes.Buffer
	headerJSON, _ := json.Marshal(map[string]any{"event_id": eventID})
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	for _, item := range items {
		itemHeaderJSON, _ := json.Marshal(item.header)
		buf.Write(itemHeaderJSON)
		buf.WriteByte('\n')
		buf.Write(item.payload)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func postCategoryTestEnvelope(handler http.Handler, projectRef, key string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/"+projectRef+"/envelope/?sentry_key="+key, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertForbiddenCategoryResponse(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "envelope category not allowed", body["error"])
}

func countAttachmentFiles(t *testing.T, dataDir string) int {
	t.Helper()
	attachmentsRoot := filepath.Join(dataDir, "attachments")
	if _, err := os.Stat(attachmentsRoot); os.IsNotExist(err) {
		return 0
	}
	count := 0
	err := filepath.WalkDir(attachmentsRoot, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			count++
		}
		return nil
	})
	require.NoError(t, err)
	return count
}

func flushServerAndStore(t *testing.T, srv *Server, store *storage.Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))
}

func TestServerNewFailsClosedOnInvalidAllowedCategories(t *testing.T) {
	t.Parallel()

	invalidCases := [][]string{
		{"metric"},
		{"user_report"},
		{"trace_metric", "trace_metric"},
		{""},
	}

	for _, invalidList := range invalidCases {
		categories := append([]string(nil), invalidList...)
		cfg := newTestConfig(t, config.ProjectConfig{
			ID:                "1",
			Slug:              "bad-policy",
			PublicKeys:        []string{"key-1"},
			AllowedCategories: &categories,
		})
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.Error(t, err)
		assert.Nil(t, srv)
	}
}

func TestIngestCategoryPolicyMetricsOnlyAndMixedBatches(t *testing.T) {
	t.Parallel()

	metricsOnly := []string{config.CategoryTraceMetric}
	cfg := newTestConfig(t, config.ProjectConfig{
		ID:                "1",
		Slug:              "public-client",
		PublicKeys:        []string{"key-client"},
		AllowedCategories: &metricsOnly,
		RateLimits: config.RateLimitConfig{
			MetricsPerSec: 1,
		},
	})
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	metricItem := testEnvelopeItem{
		header:  map[string]any{"type": "trace_metric"},
		payload: []byte(`{"items":[{"name":"client.fps","type":"gauge","value":60}]}`),
	}
	logItem := testEnvelopeItem{
		header:  map[string]any{"type": "log"},
		payload: []byte(`{"items":[{"level":"info","body":"should not persist"}]}`),
	}
	attachmentPayload := []byte("secret-binary-attachment")
	attachmentItem := testEnvelopeItem{
		header:  map[string]any{"type": "attachment", "filename": "crash.dmp", "length": len(attachmentPayload)},
		payload: attachmentPayload,
	}

	// Mixed metric + log batch is rejected atomically; neither metric nor log is stored.
	rec := postCategoryTestEnvelope(handler, "1", "key-client", buildTestEnvelope("mix-1", metricItem, logItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Mixed metric + attachment batch is rejected atomically; zero attachment files created.
	rec = postCategoryTestEnvelope(handler, "1", "key-client", buildTestEnvelope("mix-2", metricItem, attachmentItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Unknown item type is rejected with 403 under active policy.
	rec = postCategoryTestEnvelope(handler, "1", "key-client", buildTestEnvelope("unk-1", testEnvelopeItem{
		header:  map[string]any{"type": "replay_recording"},
		payload: []byte(`{}`),
	}))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Retry of the same disallowed request is re-evaluated statelessly with single accounting.
	rec = postCategoryTestEnvelope(handler, "1", "key-client", buildTestEnvelope("mix-1", metricItem, logItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	flushServerAndStore(t, srv, store)
	counts := store.IngestItemCounts()
	assert.Zero(t, counts.Metrics)
	assert.Zero(t, counts.Logs)
	assert.Zero(t, counts.Attachments)
	assert.Zero(t, countAttachmentFiles(t, cfg.Storage.DataDir))
	assert.Equal(t, int64(4), srv.budget.rejectionCounts()[rejectReasonCategoryDisallowed])
	assert.Equal(t, int64(4), store.EnvelopesRejected())

	// Allowed metrics-only envelope succeeds by both project ID and project slug.
	rec = postCategoryTestEnvelope(handler, "1", "key-client", buildTestEnvelope("ok-1", metricItem))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = postCategoryTestEnvelope(handler, "public-client", "key-client", buildTestEnvelope("ok-2", metricItem))
	assert.Equal(t, http.StatusOK, rec.Code)

	flushServerAndStore(t, srv, store)
	counts = store.IngestItemCounts()
	assert.Equal(t, int64(2), counts.Metrics)
	assert.Zero(t, counts.Logs)
	assert.Zero(t, counts.Attachments)
	assert.Zero(t, srv.budget.inflightBytes())

	// Verify Prometheus self-metrics expose category_disallowed directly (not folded to "other").
	metricsReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	metricsReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	metricsRec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(metricsRec, metricsReq)
	require.Equal(t, http.StatusOK, metricsRec.Code)
	assert.Contains(t, metricsRec.Body.String(), `observe_ingest_rejections{reason="category_disallowed"} 4`)
}

func TestIngestCategoryPolicyExplicitEmptyDeniesAll(t *testing.T) {
	t.Parallel()

	denyAll := []string{}
	cfg := newTestConfig(t, config.ProjectConfig{
		ID:                "1",
		Slug:              "disabled-ingest",
		PublicKeys:        []string{"key-empty"},
		AllowedCategories: &denyAll,
	})
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Empty (0-item) envelope is rejected with 403 under explicit [].
	zeroItemEnv := []byte(`{"event_id":"00000000000000000000000000000001"}` + "\n")
	rec := postCategoryTestEnvelope(handler, "1", "key-empty", zeroItemEnv)
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Non-empty valid metric envelope is also rejected with 403.
	metricEnv := buildTestEnvelope("00000000000000000000000000000002", testEnvelopeItem{
		header:  map[string]any{"type": "trace_metric"},
		payload: []byte(`{"items":[{"name":"client.fps","type":"gauge","value":60}]}`),
	})
	rec = postCategoryTestEnvelope(handler, "1", "key-empty", metricEnv)
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	flushServerAndStore(t, srv, store)
	assert.Zero(t, store.EnvelopesAccepted())
	assert.Equal(t, int64(2), store.EnvelopesRejected())
	assert.Equal(t, int64(2), srv.budget.rejectionCounts()[rejectReasonCategoryDisallowed])
}

func TestIngestCategoryPolicyDependentAttachmentsAndCleanup(t *testing.T) {
	t.Parallel()

	eventOnly := []string{config.CategoryEvent}
	attachmentOnly := []string{config.CategoryAttachment}
	eventAndAttachment := []string{config.CategoryEvent, config.CategoryAttachment}

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:                "1",
			Slug:              "event-only",
			PublicKeys:        []string{"key-1"},
			AllowedCategories: &eventOnly,
		},
		config.ProjectConfig{
			ID:                "2",
			Slug:              "attachment-only",
			PublicKeys:        []string{"key-2"},
			AllowedCategories: &attachmentOnly,
		},
		config.ProjectConfig{
			ID:                "3",
			Slug:              "event-and-attachment",
			PublicKeys:        []string{"key-3"},
			AllowedCategories: &eventAndAttachment,
		},
	)
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	eventItem := testEnvelopeItem{
		header:  map[string]any{"type": "event"},
		payload: []byte(`{"event_id":"11111111111111111111111111111111","level":"error","message":"crash"}`),
	}
	attachmentBytes := []byte("MDMP-binary-crash-dump")
	attachmentItem := testEnvelopeItem{
		header:  map[string]any{"type": "attachment", "filename": "crash.dmp", "length": len(attachmentBytes)},
		payload: attachmentBytes,
	}

	// Project 1 allows event but NOT attachment -> whole envelope refused, zero files on disk.
	rec := postCategoryTestEnvelope(handler, "1", "key-1", buildTestEnvelope("11111111111111111111111111111111", eventItem, attachmentItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Project 2 allows attachment but NOT event -> attachment-first mixed batch refused, zero files on disk.
	rec = postCategoryTestEnvelope(handler, "2", "key-2", buildTestEnvelope("22222222222222222222222222222222", attachmentItem, eventItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	flushServerAndStore(t, srv, store)
	assert.Zero(t, store.IngestItemCounts().Events)
	assert.Zero(t, store.IngestItemCounts().Attachments)
	assert.Zero(t, countAttachmentFiles(t, cfg.Storage.DataDir))

	// Project 3 explicitly allows both event and attachment -> persisted cleanly.
	rec = postCategoryTestEnvelope(handler, "3", "key-3", buildTestEnvelope("33333333333333333333333333333333", eventItem, attachmentItem))
	assert.Equal(t, http.StatusOK, rec.Code)

	flushServerAndStore(t, srv, store)
	assert.Equal(t, int64(1), store.IngestItemCounts().Events)
	assert.Equal(t, int64(1), store.IngestItemCounts().Attachments)
	assert.Equal(t, 1, countAttachmentFiles(t, cfg.Storage.DataDir))
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngestCategoryPolicyAliasesAndLegacyUnconfigured(t *testing.T) {
	t.Parallel()

	feedbackOnly := []string{config.CategoryFeedback}
	eventOnly := []string{config.CategoryEvent}

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:                "1",
			Slug:              "feedback-only",
			PublicKeys:        []string{"key-fb"},
			AllowedCategories: &feedbackOnly,
		},
		config.ProjectConfig{
			ID:                "2",
			Slug:              "event-only",
			PublicKeys:        []string{"key-ev"},
			AllowedCategories: &eventOnly,
		},
		config.ProjectConfig{
			ID:         "3",
			Slug:       "legacy-unrestricted",
			PublicKeys: []string{"key-legacy"},
		},
	)
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	feedbackItem := testEnvelopeItem{
		header:  map[string]any{"type": "feedback"},
		payload: []byte(`{"event_id":"fb01","type":"feedback","contexts":{"feedback":{"message":"direct feedback"}}}`),
	}
	userReportItem := testEnvelopeItem{
		header:  map[string]any{"type": "user_report"},
		payload: []byte(`{"event_id":"fb02","name":"Player","comments":"legacy user report"}`),
	}
	feedbackInEventItem := testEnvelopeItem{
		header:  map[string]any{"type": "event"},
		payload: []byte(`{"event_id":"fb03","type":"feedback","contexts":{"feedback":{"message":"v2 event feedback"}}}`),
	}
	errorEventItem := testEnvelopeItem{
		header:  map[string]any{"type": "event"},
		payload: []byte(`{"event_id":"ev01","level":"error","message":"real error"}`),
	}

	// Feedback-only accepts all three feedback wire shapes.
	rec := postCategoryTestEnvelope(handler, "1", "key-fb", buildTestEnvelope("fb00", feedbackItem, userReportItem, feedbackInEventItem))
	assert.Equal(t, http.StatusOK, rec.Code)
	flushServerAndStore(t, srv, store)
	assert.Zero(t, srv.budget.inflightBytes())

	// Feedback-only rejects a regular error event with 403.
	rec = postCategoryTestEnvelope(handler, "1", "key-fb", buildTestEnvelope("ev01", errorEventItem))
	assertForbiddenCategoryResponse(t, rec)
	assert.Zero(t, srv.budget.inflightBytes())

	// Feedback-only fails closed with 400 (decode_failed) on malformed/non-object event JSON.
	rec = postCategoryTestEnvelope(handler, "1", "key-fb", buildTestEnvelope("bad-json", testEnvelopeItem{
		header:  map[string]any{"type": "event"},
		payload: []byte(`not-json`),
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonDecodeFailed])
	assert.Zero(t, srv.budget.inflightBytes())

	// Event-only accepts regular error events.
	rec = postCategoryTestEnvelope(handler, "2", "key-ev", buildTestEnvelope("ev01", errorEventItem))
	assert.Equal(t, http.StatusOK, rec.Code)
	flushServerAndStore(t, srv, store)
	assert.Zero(t, srv.budget.inflightBytes())

	// Event-only rejects user_report, feedback, and feedback-typed event (including mixed).
	for _, item := range []testEnvelopeItem{feedbackItem, userReportItem, feedbackInEventItem} {
		rec = postCategoryTestEnvelope(handler, "2", "key-ev", buildTestEnvelope("deny-fb", errorEventItem, item))
		assertForbiddenCategoryResponse(t, rec)
		assert.Zero(t, srv.budget.inflightBytes())
	}

	// Unconfigured legacy project continues to accept all categories and ignore unknown items.
	legacyEnv := buildTestEnvelope("leg01", errorEventItem, userReportItem, testEnvelopeItem{
		header:  map[string]any{"type": "replay_recording"},
		payload: []byte(`{}`),
	})
	rec = postCategoryTestEnvelope(handler, "3", "key-legacy", legacyEnv)
	assert.Equal(t, http.StatusOK, rec.Code)

	flushServerAndStore(t, srv, store)
	counts := store.IngestItemCounts()
	// 3 feedback on project 1 + 1 user_report on project 3 = 4 feedback total.
	assert.Equal(t, int64(4), counts.Feedback)
	// 1 event on project 2 + 1 event on project 3 = 2 events total.
	assert.Equal(t, int64(2), counts.Events)
	assert.Equal(t, int64(1), store.UnknownItems())
	assert.Zero(t, srv.budget.inflightBytes())
}
