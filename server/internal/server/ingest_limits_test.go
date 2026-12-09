// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

// buildAttachmentEnvelope returns an envelope carrying attachmentCount
// attachments of attachmentBytes each, which is the cheapest way for a client to
// turn a small request into a large resident payload.
func buildAttachmentEnvelope(eventID string, attachmentCount, attachmentBytes int) []byte {
	var buf bytes.Buffer
	headerJSON, _ := json.Marshal(map[string]any{"event_id": eventID})
	buf.Write(headerJSON)
	buf.WriteByte('\n')

	payload := bytes.Repeat([]byte("A"), attachmentBytes)
	for index := range attachmentCount {
		itemHeaderJSON, _ := json.Marshal(map[string]any{
			"type":     "attachment",
			"length":   len(payload),
			"filename": fmt.Sprintf("blob-%d.bin", index),
		})
		buf.Write(itemHeaderJSON)
		buf.WriteByte('\n')
		buf.Write(payload)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func postEnvelope(t *testing.T, handler http.Handler, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestIngestRejectsOversizedContentLengthWithoutReadingBody(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxEnvelopeBytes = 4096
	srv, _ := startTestServer(t, cfg)

	// A body reader that records whether it was ever read. An oversized
	// Content-Length must be refused before any of it is consumed.
	tracking := &readTrackingReader{data: bytes.Repeat([]byte("x"), 8192)}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", tracking)
	req.ContentLength = 8192
	rec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.False(t, tracking.read, "request body must not be read when Content-Length exceeds the limit")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonContentLength])
	assert.Zero(t, srv.budget.inflightBytes(), "a refused request must hold no reservation")
}

type readTrackingReader struct {
	data []byte
	read bool
}

func (r *readTrackingReader) Read(p []byte) (int, error) {
	r.read = true
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestIngestByteBudgetRejectsBeyondInflightLimit(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxInflightBytes = 1 << 20
	cfg.Server.MaxProjectInflightBytes = 1 << 20
	srv, _ := startTestServer(t, cfg)

	// Reserve the whole global budget, then verify that a further envelope is
	// refused rather than queued.
	held, reason := srv.budget.reserve("1", maxInflightBytes(cfg))
	require.Empty(t, reason)

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("budget-1", "", "no room"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("Retry-After"))
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonGlobalBytes])

	held.release()
	assert.Zero(t, srv.budget.inflightBytes())

	// With the budget free again the same envelope is accepted.
	rec = postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("budget-2", "", "room now"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestIngestByteBudgetIsolatesProjects(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t, []config.ProjectConfig{
		{ID: "1", Slug: "first", PublicKeys: []string{"key-primary"}},
		{ID: "2", Slug: "second", PublicKeys: []string{"key-second"}},
	}...)
	cfg.Server.MaxProjectInflightBytes = 64 << 10
	srv, _ := startTestServer(t, cfg)

	held, reason := srv.budget.reserve("1", cfg.Server.MaxProjectInflightBytes)
	require.Empty(t, reason)
	t.Cleanup(held.release)

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("iso-1", "", "project one is full"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonProjectBytes])

	// Project 2 has its own budget and is unaffected.
	req := httptest.NewRequest(http.MethodPost, "/api/2/envelope/?sentry_key=key-second", bytes.NewReader(buildSimpleEventEnvelope("iso-2", "", "project two is fine")))
	rec = httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestIngestReleasesReservationOnEveryRejectionPath(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxEnvelopeItems = 2
	cfg.Server.MaxAttachmentsTotalBytes = 8 << 10
	srv, _ := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	cases := []struct {
		name string
		body []byte
		code int
	}{
		{"malformed envelope", []byte("}not json\n"), http.StatusBadRequest},
		{"too many items", buildAttachmentEnvelope("items", 8, 16), http.StatusRequestEntityTooLarge},
		{"attachments exceed total", buildAttachmentEnvelope("total", 2, 6<<10), http.StatusRequestEntityTooLarge},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			rec := postEnvelope(t, handler, testCase.body)
			assert.Equal(t, testCase.code, rec.Code)
			assert.Zero(t, srv.budget.inflightBytes(), "reservation must be released on the rejection path")
		})
	}

	// An unauthenticated request must also release its reservation.
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=wrong-key", bytes.NewReader(buildSimpleEventEnvelope("auth", "", "bad key")))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngestReleasesReservationAfterPersistence(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, store := startTestServer(t, cfg)

	for index := range 20 {
		rec := postEnvelope(t, srv.ingestHandler(), buildAttachmentEnvelope(fmt.Sprintf("persist-%d", index), 2, 4<<10))
		require.Equal(t, http.StatusOK, rec.Code)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))

	assert.Eventually(t, func() bool {
		return srv.budget.inflightBytes() == 0
	}, 5*time.Second, 20*time.Millisecond, "every reservation must be released once storage has taken the envelope")
}

func TestIngestQueueBackpressureReleasesReservation(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.QueueSize = 1
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	// Fill the queue without starting workers so backpressure is deterministic.
	srv.ingestQueue = make(chan queuedEnvelope, 1)
	srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
	srv.pendingIngest = 1

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("qfull", "", "queue full"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonQueueFull])
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngestAccountsDecompressedSizeNotCompressedSize(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	// A highly compressible 1 MiB envelope compresses to a few KiB. The budget
	// must be charged the decompressed size, otherwise a compression bomb
	// bypasses admission entirely.
	cfg.Server.MaxInflightBytes = 512 << 10
	cfg.Server.MaxProjectInflightBytes = 512 << 10
	cfg.Server.MaxEnvelopeBytes = 4 << 20
	cfg.Server.MaxAttachmentBytes = 4 << 20
	cfg.Server.MaxAttachmentsTotalBytes = 4 << 20
	srv, _ := startTestServer(t, cfg)

	raw := buildAttachmentEnvelope("bomb", 1, 1<<20)
	compressed := gzipBytes(t, raw)
	require.Less(t, len(compressed), 512<<10, "the compressed body must fit the budget that its expansion does not")

	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(compressed))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonGlobalBytes])
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngestStalledRequestBodyIsDisconnected(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxRequestBodyDuration = 150 * time.Millisecond
	srv, _ := startTestServer(t, cfg)

	conn, err := net.Dial("tcp", srv.IngestAddr())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	// Announce a body and then never send it. Without a request-body read
	// deadline the handler would hold this connection until the client gave up.
	_, err = fmt.Fprintf(conn, "POST /api/1/envelope/?sentry_key=key-primary HTTP/1.1\r\nHost: observe.test\r\nContent-Length: 4096\r\n\r\n")
	require.NoError(t, err)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	response, err := io.ReadAll(conn)
	require.NoError(t, err)
	assert.Contains(t, string(response), "408", "a stalled body must be answered with Request Timeout")
	assert.Eventually(t, func() bool {
		return srv.budget.inflightBytes() == 0
	}, 2*time.Second, 20*time.Millisecond)
}

func TestIngestTrickledRequestBodyIsDisconnected(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxRequestBodyDuration = 200 * time.Millisecond
	srv, _ := startTestServer(t, cfg)

	conn, err := net.Dial("tcp", srv.IngestAddr())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = fmt.Fprintf(conn, "POST /api/1/envelope/?sentry_key=key-primary HTTP/1.1\r\nHost: observe.test\r\nContent-Length: 20480\r\n\r\n")
	require.NoError(t, err)

	// Drip-feed bytes that stay well inside the size limit. Delivering all of
	// them would take 20 seconds, two orders of magnitude past the deadline.
	go func() {
		for range 20480 {
			if _, writeErr := conn.Write([]byte("x")); writeErr != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	// The server either answers 408 and closes, or resets the connection while
	// the client is still writing; both end the request. What matters is that
	// it happens near the deadline rather than after the full transmission.
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	response, readErr := io.ReadAll(conn)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 5*time.Second, "the trickled request must be cut off, not carried to completion")
	if readErr == nil {
		assert.Contains(t, string(response), "408")
	}
}

func TestQueryStreamingIsNotAffectedByBodyDeadline(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxRequestBodyDuration = 100 * time.Millisecond
	srv, _ := startTestServer(t, cfg)

	// An SSE stream is a GET with no body, so the body deadline must not apply
	// to it. Hold the stream open for several multiples of the deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/v1/logs/tail", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer secret-query-token")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// Read past the deadline: a keepalive must still arrive.
	buf := make([]byte, 1)
	deadlineMultiples := 5 * cfg.Server.MaxRequestBodyDuration
	done := make(chan error, 1)
	go func() {
		time.Sleep(deadlineMultiples)
		_, readErr := resp.Body.Read(buf)
		done <- readErr
	}()
	select {
	case readErr := <-done:
		require.NoError(t, readErr, "the SSE stream must survive the request-body deadline")
	case <-ctx.Done():
		t.Fatal("timed out waiting for SSE data")
	}
}

// trickleReader yields the payload in small pieces and reports the furthest
// offset it was asked to deliver, so a test can tell how much a handler
// allocated before giving up.
type trickleReader struct {
	payload  []byte
	offset   int
	maxRead  int
	pieceLen int
}

func (r *trickleReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.payload) {
		return 0, io.EOF
	}
	size := min(len(p), r.pieceLen, len(r.payload)-r.offset)
	copy(p[:size], r.payload[r.offset:r.offset+size])
	r.offset += size
	r.maxRead = max(r.maxRead, r.offset)
	return size, nil
}

// TestIngestReservesBeforeAllocatingBody covers the ordering the admission
// budget depends on. Reserving after the body was read would defeat it: the
// allocation the budget exists to bound would already have happened, and
// because a self-authenticated envelope carries its DSN in the payload, these
// are bytes an unauthenticated peer can make the server allocate. The budget
// must therefore refuse the request having read little or none of it.
func TestIngestReservesBeforeAllocatingBody(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxInflightBytes = 1 << 20
	cfg.Server.MaxProjectInflightBytes = 1 << 20
	srv, _ := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Exhaust the budget so the next request cannot be admitted at all.
	held, reason := srv.budget.reserve("1", 1<<20)
	require.Empty(t, reason)
	defer held.release()

	const bodyBytes = 4 << 20
	payload := bytes.Repeat([]byte("x"), bodyBytes)

	t.Run("declared length is refused without reading the body", func(t *testing.T) {
		reader := &trickleReader{payload: payload, pieceLen: 16 << 10}
		request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		request.ContentLength = bodyBytes
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusTooManyRequests, recorder.Code)
		assert.Zero(t, reader.maxRead, "a declared length over the budget must be refused before any read")
	})

	t.Run("undeclared length is refused after at most one chunk", func(t *testing.T) {
		reader := &trickleReader{payload: payload, pieceLen: 16 << 10}
		request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		// -1 is how net/http reports a chunked body with no declared length.
		request.ContentLength = -1
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		assert.Equal(t, http.StatusTooManyRequests, recorder.Code)
		assert.LessOrEqual(t, reader.maxRead, ingestReadChunkBytes,
			"an undeclared body must be cut off within one reservation chunk, not read to completion")
	})

	assert.Positive(t, srv.budget.rejectionCounts()[rejectReasonProjectBytes]+
		srv.budget.rejectionCounts()[rejectReasonGlobalBytes],
		"both refusals must be recorded as budget rejections")
}

// TestIngestDishonestContentLengthStaysBounded covers a client that declares a
// small body and then sends far more: the reservation must grow with the bytes
// actually read rather than trusting the declared length.
func TestIngestDishonestContentLengthStaysBounded(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxInflightBytes = 512 << 10
	cfg.Server.MaxProjectInflightBytes = 512 << 10
	srv, _ := startTestServer(t, cfg)

	const bodyBytes = 4 << 20
	reader := &trickleReader{payload: bytes.Repeat([]byte("x"), bodyBytes), pieceLen: 16 << 10}
	request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
	request.ContentLength = 64
	recorder := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusTooManyRequests, recorder.Code)
	assert.LessOrEqual(t, int64(reader.maxRead), int64(512<<10)+ingestReadChunkBytes,
		"a lying Content-Length must not let the body outrun the budget")
	assert.Zero(t, srv.budget.inflightBytes(), "the reservation must be released on refusal")
}

// buildExactSizeLogEnvelope builds a valid log envelope of exactly size bytes,
// padding the log body to make up the difference. Implicit newline framing is
// used so the item header carries no length whose digit count would shift as
// the padding changes.
func buildExactSizeLogEnvelope(t *testing.T, size int) []byte {
	t.Helper()

	const header = `{"event_id":"a0b1c2d3e4f506172839405162738495"}`
	const itemHeader = `{"type":"log"}`
	const payloadPrefix = `{"items":[{"body":"`
	const payloadSuffix = `"}]}`

	// header \n itemHeader \n payloadPrefix <pad> payloadSuffix \n
	fixed := len(header) + 1 + len(itemHeader) + 1 + len(payloadPrefix) + len(payloadSuffix) + 1
	require.Greater(t, size, fixed, "requested size must leave room for the envelope framing")

	var envelope bytes.Buffer
	envelope.WriteString(header + "\n" + itemHeader + "\n" + payloadPrefix)
	envelope.Write(bytes.Repeat([]byte("p"), size-fixed))
	envelope.WriteString(payloadSuffix + "\n")

	require.Len(t, envelope.Bytes(), size)
	return envelope.Bytes()
}

// TestIngestAcceptsEnvelopeAtExactSizeLimit covers the guarantee config
// validation exists to provide. max_envelope_bytes is allowed to equal the
// inflight budgets precisely so that an envelope at the size limit is
// servable, so rounding the reservation up by even one byte would refuse the
// largest envelope the configuration explicitly permits — and refuse it as
// capacity exhaustion on a completely idle server.
func TestIngestAcceptsEnvelopeAtExactSizeLimit(t *testing.T) {
	t.Parallel()

	const limit = 16 << 20
	cfg := newTestConfig(t)
	cfg.Server.MaxEnvelopeBytes = limit
	cfg.Server.MaxInflightBytes = limit
	cfg.Server.MaxProjectInflightBytes = limit
	cfg.Server.MaxAttachmentsTotalBytes = limit
	cfg.Storage.MaxQueuedBytes = limit
	// The shared test config carries unrelated gaps, such as an unset alert
	// notifier type; what matters here is that equality between the envelope
	// size limit and the inflight budgets draws no objection of its own.
	if validationErr := cfg.Validate(); validationErr != nil {
		for _, forbidden := range []string{
			"max_envelope_bytes", "max_inflight_bytes",
			"max_project_inflight_bytes", "max_queued_bytes",
		} {
			require.NotContainsf(t, validationErr.Error(), forbidden,
				"equal limits must be accepted, but validation objected to %s", forbidden)
		}
	}

	srv, _ := startTestServer(t, cfg)

	body := buildExactSizeLogEnvelope(t, limit)
	request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
	require.Equal(t, int64(limit), request.ContentLength)
	recorder := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code,
		"an envelope at exactly max_envelope_bytes must be served, not refused")
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonGlobalBytes])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectBytes])

	// One byte more is still refused, as too large rather than as capacity.
	oversized := append(buildExactSizeLogEnvelope(t, limit), 'x')
	request = httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(oversized))
	recorder = httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
}

// TestIngestAcceptsChunkedBodyBelowChunkSizedLimit covers a configuration whose
// envelope limit is smaller than one reservation chunk. Reserving a whole chunk
// for a body with no declared length refuses every chunked request on an idle
// server, because the speculative reservation alone exceeds the whole budget.
func TestIngestAcceptsChunkedBodyBelowChunkSizedLimit(t *testing.T) {
	t.Parallel()

	const limit = 32 << 10
	require.Less(t, int64(limit), int64(ingestReadChunkBytes),
		"the limit must be below one chunk for this to exercise the cap")

	cfg := newTestConfig(t)
	cfg.Server.MaxEnvelopeBytes = limit
	cfg.Server.MaxInflightBytes = limit
	cfg.Server.MaxProjectInflightBytes = limit
	cfg.Storage.MaxQueuedBytes = limit
	srv, _ := startTestServer(t, cfg)

	body := buildSimpleEventEnvelope("chunked", "", "a small body sent without a declared length")
	request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
	// -1 is how net/http reports a chunked body with no declared length.
	request.ContentLength = -1
	recorder := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusOK, recorder.Code,
		"a chunked body well inside the limit must be served")
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectBytes])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonGlobalBytes])
}

// TestIngestRateLimitChargesWireBytes covers the byte budget's accounting under
// compression. Go's zlib reader stops at the stream checksum without requiring
// the underlying bytes to be consumed, so a tiny valid stream followed by
// megabytes of trailing data decodes successfully. Charging only the
// decompressed size would bill that request for the tiny part and let a peer
// move unlimited wire traffic through a configured bytes_per_sec.
func TestIngestRateLimitChargesWireBytes(t *testing.T) {
	t.Parallel()

	const bytesPerSec = 1 << 20
	cfg := newTestConfig(t)
	cfg.Projects[0].RateLimits.BytesPerSec = bytesPerSec
	srv, _ := startTestServer(t, cfg)

	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	_, err := writer.Write(buildSimpleEventEnvelope("deflate", "", "tiny"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	const trailingBytes = 4 << 20
	wire := append(compressed.Bytes(), bytes.Repeat([]byte("Z"), trailingBytes)...)
	require.Less(t, compressed.Len(), 1<<10, "the decompressed stream must be tiny next to the wire body")

	post := func() int {
		request := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(wire))
		request.Header.Set("Content-Encoding", "deflate")
		recorder := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(recorder, request)
		return recorder.Code
	}

	// The burst is ten seconds of sustained rate, so a handful of requests this
	// size exhausts it. Billing the compressed size would admit all of them.
	admitted := 0
	for range 40 {
		if post() == http.StatusOK {
			admitted++
		}
	}

	maxAdmissible := (10 * bytesPerSec / len(wire)) + 1
	assert.LessOrEqualf(t, admitted, maxAdmissible,
		"%d requests of %d wire bytes were admitted against bytes_per_sec=%d; "+
			"the limiter is being charged the decompressed size instead of the wire size",
		admitted, len(wire), bytesPerSec)
	assert.Positive(t, admitted, "the first request must still be served")
}
