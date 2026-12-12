// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type fakeIngressClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeIngressClock(start time.Time) *fakeIngressClock {
	return &fakeIngressClock{now: start.UTC()}
}

func (c *fakeIngressClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeIngressClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

type countingBodyReader struct {
	payload   []byte
	offset    int
	bytesRead atomic.Int64
	readCalls atomic.Int64
	chunkSize int
}

func (r *countingBodyReader) Read(p []byte) (int, error) {
	r.readCalls.Add(1)
	if r.offset >= len(r.payload) {
		return 0, io.EOF
	}
	limit := len(p)
	if r.chunkSize > 0 && r.chunkSize < limit {
		limit = r.chunkSize
	}
	n := copy(p[:limit], r.payload[r.offset:])
	r.offset += n
	r.bytesRead.Add(int64(n))
	return n, nil
}

func TestIngressLimits_PreReadRefusalDoesNotReadBody(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		RequestsPerSec: 1,
		RequestsBurst:  1,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	// First request consumes the single request burst token.
	firstBody := buildSimpleEventEnvelope("pre-1", "", "first")
	firstReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(firstBody))
	firstReq.RemoteAddr = "198.51.100.10:12345"
	firstRec := httptest.NewRecorder()
	handler.ServeHTTP(firstRec, firstReq)
	require.Equal(t, http.StatusOK, firstRec.Code)
	require.NoError(t, srv.Flush(context.Background()))
	require.Zero(t, srv.budget.inflightBytes())

	// Second request at the same timestamp must be refused with zero body reads.
	reader := &countingBodyReader{payload: buildSimpleEventEnvelope("pre-2", "", "second")}
	secondReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
	secondReq.RemoteAddr = "198.51.100.10:12346"
	secondReq.ContentLength = int64(len(reader.payload))
	secondRec := httptest.NewRecorder()
	handler.ServeHTTP(secondRec, secondReq)

	assert.Equal(t, http.StatusTooManyRequests, secondRec.Code)
	assert.Zero(t, reader.readCalls.Load(), "request refused by pre-decode limiter must never read r.Body")
	assert.Zero(t, reader.bytesRead.Load())
	assert.Equal(t, "1", secondRec.Header().Get("Retry-After"))
	assert.Equal(t, "1::project", secondRec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressInstanceRequests])
	assert.Zero(t, srv.budget.inflightBytes())

	// Advancing the fake clock refills the bucket and allows the retry.
	clock.Advance(time.Second)
	retryBody := buildSimpleEventEnvelope("pre-3", "", "retry")
	retryReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(retryBody))
	retryReq.RemoteAddr = "198.51.100.10:12347"
	retryRec := httptest.NewRecorder()
	handler.ServeHTTP(retryRec, retryReq)
	assert.Equal(t, http.StatusOK, retryRec.Code)
}

func TestIngressLimits_DeclaredWireBytesRefusedWithoutReadingAndNoDoubleAccounting(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	body := buildSimpleEventEnvelope("wire-exact", "", "exact wire payload")
	bodyLen := int64(len(body))

	cfg := newTestConfig(t)
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		BytesPerSec: bodyLen,
		BytesBurst:  bodyLen * 2,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	// Two exact-size requests must fit inside bytes_burst == 2*bodyLen.
	// Double accounting within an attempt would reject the second request.
	for attempt := range 2 {
		reader := &countingBodyReader{payload: body, chunkSize: 16}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.ContentLength = bodyLen
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equalf(t, http.StatusOK, rec.Code, "attempt %d must succeed without double accounting", attempt+1)
		assert.Equal(t, bodyLen, reader.bytesRead.Load())
	}
	require.NoError(t, srv.Flush(context.Background()))
	require.Zero(t, srv.budget.inflightBytes())

	// Third request exceeds the exhausted wire-byte bucket and must read zero bytes.
	reader := &countingBodyReader{payload: body}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
	req.ContentLength = bodyLen
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Zero(t, reader.readCalls.Load(), "declared over-budget body must be refused before any Read")
	assert.Zero(t, reader.bytesRead.Load())
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))
	assert.Equal(t, "1::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressProjectBytes])
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngressLimits_ChunkedStreamingRefusesEarlyAndReleasesReservation(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	smallEnvelope := buildSimpleEventEnvelope("chunked-ok", "", "fits within burst")
	exactBudget := int64(len(smallEnvelope))

	cfg := newTestConfig(t)
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		SourceBytesPerSec: exactBudget,
		SourceBytesBurst:  exactBudget,
		MaxSources:        16,
		SourceIdleTTL:     time.Minute,
	}
	srv, store := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	// Exact-size chunked body (Content-Length == -1) must succeed.
	t.Run("exact fit chunked body succeeds", func(t *testing.T) {
		reader := &countingBodyReader{payload: smallEnvelope, chunkSize: 32}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.RemoteAddr = "198.51.100.20:5000"
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, exactBudget, reader.bytesRead.Load())
		require.NoError(t, srv.Flush(context.Background()))
		require.Zero(t, srv.budget.inflightBytes())
	})

	// Second chunked body from the same now-exhausted source must be refused
	// before reading any bytes.
	t.Run("already exhausted chunked source refuses before read", func(t *testing.T) {
		reader := &countingBodyReader{payload: bytes.Repeat([]byte("A"), 16<<10), chunkSize: 1024}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.RemoteAddr = "198.51.100.20:5001"
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Zero(t, reader.readCalls.Load(), "dry byte bucket must refuse chunked request before reading")
		assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressSourceBytes])
		assert.Zero(t, srv.budget.inflightBytes())
	})

	// Fresh source sending an oversized chunked body must be cut off as soon as
	// the byte budget is exceeded (reading at most budget + 1 bytes).
	t.Run("over-budget chunked stream cuts off early", func(t *testing.T) {
		bigPayload := buildAttachmentEnvelope("chunked-big", 1, 128<<10)
		reader := &countingBodyReader{payload: bigPayload, chunkSize: 4096}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.RemoteAddr = "198.51.100.21:5002"
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.LessOrEqual(t, reader.bytesRead.Load(), exactBudget+1,
			"chunked stream must stop immediately once wire-byte budget is exceeded")
		assert.Less(t, reader.bytesRead.Load(), int64(len(bigPayload))/10)
		assert.NotEmpty(t, rec.Header().Get("Retry-After"))
		assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "::project")
		assert.Zero(t, srv.budget.inflightBytes(), "inflight memory reservation must be released on stream cutoff")
	})

	// Dishonest Content-Length declaring a small body while streaming far more
	// must also cut off early once total wire bytes exceed the budget.
	t.Run("dishonest content length cuts off early", func(t *testing.T) {
		bigPayload := bytes.Repeat([]byte("Z"), 64<<10)
		reader := &countingBodyReader{payload: bigPayload, chunkSize: 4096}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.RemoteAddr = "198.51.100.22:5003"
		req.ContentLength = 32
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.LessOrEqual(t, reader.bytesRead.Load(), exactBudget+1)
		assert.Zero(t, srv.budget.inflightBytes())
	})

	// Verify only the single admitted envelope reached storage.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))
	assert.Equal(t, int64(1), store.EnvelopesAccepted())
}

func TestIngressLimits_IndependentSourcesAndAtomicRejection(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		RequestsPerSec: 10,
		RequestsBurst:  2,
	}
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		RequestsPerSec:       10,
		RequestsBurst:        2,
		SourceRequestsPerSec: 1,
		SourceRequestsBurst:  1,
		MaxSources:           16,
		SourceIdleTTL:        time.Minute,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	postFrom := func(remoteAddr, eventID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope(eventID, "", "msg")))
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Source A uses 1 token (leaving 1 token in project and instance bursts).
	require.Equal(t, http.StatusOK, postFrom("198.51.100.1:1001", "a-1").Code)

	// Source A hammers repeatedly and is rejected by its own source budget.
	// Because admission is atomic, none of these rejections may drain the
	// remaining shared project/instance token!
	for index := range 5 {
		rec := postFrom("198.51.100.1:1002", "a-spam-"+strconv.Itoa(index))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	}
	assert.Equal(t, int64(5), srv.budget.rejectionCounts()[rejectReasonIngressSourceRequests])

	// Independent Source B must still be able to consume the remaining shared token.
	require.Equal(t, http.StatusOK, postFrom("198.51.100.2:2001", "b-1").Code)

	// Now the shared instance/project burst (2) is genuinely exhausted; Source C is refused.
	rec := postFrom("198.51.100.3:3001", "c-1")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressInstanceRequests])
}

func TestIngressLimits_ProjectIsolationAndUnknownProjectInstanceGuard(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "noisy",
			PublicKeys: []string{"key-1"},
			IngressLimits: config.ProjectIngressLimitsConfig{
				RequestsPerSec: 1,
				RequestsBurst:  1,
			},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "trusted",
			PublicKeys: []string{"key-2"},
		},
	)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		RequestsPerSec: 10,
		RequestsBurst:  3,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	// Exhaust project 1's own budget (1 request).
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-1", bytes.NewReader(buildSimpleEventEnvelope("p1-1", "", "ok"))))
	require.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-1", bytes.NewReader(buildSimpleEventEnvelope("p1-2", "", "shed"))))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressProjectRequests])

	// Project 2 has no project ingress_limits and is unaffected by project 1.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/2/envelope/?sentry_key=key-2", bytes.NewReader(buildSimpleEventEnvelope("p2-1", "", "ok"))))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Unknown project gets 404 while instance budget remains (uses 3rd instance token).
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/unknown/envelope/", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Further unknown project floods are shed with 429 once instance budget is empty.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/unknown/envelope/", nil))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressInstanceRequests])
}

func TestIngressLimits_SourceTableFullSheddingAndFakeClockIdleExpiry(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t)
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		SourceRequestsPerSec: 1,
		SourceRequestsBurst:  2,
		MaxSources:           2,
		SourceIdleTTL:        10 * time.Second,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	send := func(ip string) (*httptest.ResponseRecorder, *countingBodyReader) {
		reader := &countingBodyReader{payload: buildSimpleEventEnvelope("tbl-"+ip, "", "hello")}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
		req.RemoteAddr = ip + ":1234"
		req.ContentLength = int64(len(reader.payload))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec, reader
	}

	// Fill the 2-slot source table with source A (t=0) and source B (t=3s).
	rec, _ := send("198.51.100.1")
	require.Equal(t, http.StatusOK, rec.Code)
	clock.Advance(3 * time.Second)
	rec, _ = send("198.51.100.2")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 2, srv.ingressLimiter.sourceTableLen("1"))

	// Source C arrives at t=3s: table is full, neither A nor B is expired -> shed C
	// with 429, Retry-After = 7s (10s - 3s), and zero body reads.
	rec, reader := send("198.51.100.3")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Zero(t, reader.readCalls.Load())
	assert.Equal(t, "7", rec.Header().Get("Retry-After"))
	assert.Equal(t, "7::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressSourceTableFull])

	// Existing source A is still served and gets refreshed to t=5s (moving past B).
	clock.Advance(2 * time.Second) // t=5s
	rec, _ = send("198.51.100.1")
	assert.Equal(t, http.StatusOK, rec.Code)

	// At t=12s (9s since B at t=3s, 7s since A at t=5s), neither is idle for 10s yet.
	clock.Advance(7 * time.Second) // t=12s
	rec, _ = send("198.51.100.3")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))

	// At t=13s (10s since B at t=3s), B expires cleanly and C is admitted!
	clock.Advance(time.Second) // t=13s
	rec, _ = send("198.51.100.3")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 2, srv.ingressLimiter.sourceTableLen("1"))
}

func TestIngressLimits_ActiveStreamIsNotEvictedOnIdleTTL(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t)
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		SourceBytesPerSec: 1024,
		SourceBytesBurst:  4096,
		MaxSources:        1,
		SourceIdleTTL:     5 * time.Second,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	reqA := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", nil)
	reqA.RemoteAddr = "198.51.100.50:1111"
	attemptA, decisionA := srv.ingressLimiter.beginRequest(reqA, "1", -1)
	require.True(t, decisionA.allowed)
	require.NotNil(t, attemptA)

	// Advance past idle TTL while source A's stream is still active.
	clock.Advance(10 * time.Second)

	// Source B must be shed with table full rather than evicting active stream A.
	reqB := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("b", "", "msg")))
	reqB.RemoteAddr = "198.51.100.51:2222"
	recB := httptest.NewRecorder()
	handler.ServeHTTP(recB, reqB)
	assert.Equal(t, http.StatusTooManyRequests, recB.Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonIngressSourceTableFull])

	// Finish stream A, then advance past idle TTL -> B is now admitted.
	attemptA.finish()
	clock.Advance(5 * time.Second)

	reqB2 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("b2", "", "msg")))
	reqB2.RemoteAddr = "198.51.100.51:2223"
	recB2 := httptest.NewRecorder()
	handler.ServeHTTP(recB2, reqB2)
	assert.Equal(t, http.StatusOK, recB2.Code)
}

func TestIngressLimits_ConcurrentRequestsStayWithinBudget(t *testing.T) {
	t.Parallel()

	body := buildSimpleEventEnvelope("conc", "", "concurrent payload")
	bodyLength := int64(len(body))
	const (
		maxAllowed    = 10
		totalRequests = 40
	)

	t.Run("declared content lengths admit exact burst", func(t *testing.T) {
		t.Parallel()

		clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
		cfg := newTestConfig(t)
		cfg.Server.IngestIngress = config.IngestIngressConfig{
			RequestsPerSec: 100,
			RequestsBurst:  maxAllowed,
			BytesPerSec:    bodyLength * 100,
			BytesBurst:     bodyLength * maxAllowed,
		}
		cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
			SourceRequestsPerSec: 100,
			SourceRequestsBurst:  maxAllowed,
			SourceBytesPerSec:    bodyLength * 100,
			SourceBytesBurst:     bodyLength * maxAllowed,
			MaxSources:           64,
			SourceIdleTTL:        time.Minute,
		}
		srv, store := startTestServer(t, cfg, WithIngressClock(clock.Now))
		handler := srv.ingestHandler()

		start := make(chan struct{})
		var (
			wg       sync.WaitGroup
			accepted atomic.Int64
			rejected atomic.Int64
		)
		for range totalRequests {
			wg.Go(func() {
				<-start
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
				req.RemoteAddr = "198.51.100.99:4000"
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				switch rec.Code {
				case http.StatusOK:
					accepted.Add(1)
				case http.StatusTooManyRequests:
					rejected.Add(1)
				default:
					t.Errorf("unexpected status code %d", rec.Code)
				}
			})
		}
		close(start)
		wg.Wait()

		assert.Equal(t, int64(maxAllowed), accepted.Load())
		assert.Equal(t, int64(totalRequests-maxAllowed), rejected.Load())

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, srv.Flush(ctx))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, int64(maxAllowed), store.EnvelopesAccepted())
		assert.Zero(t, srv.budget.inflightBytes())
		assert.Zero(t, srv.ingressLimiter.activeStreamCount("1"))
	})

	t.Run("mixed declared and chunked requests stay within budget", func(t *testing.T) {
		t.Parallel()

		clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
		cfg := newTestConfig(t)
		cfg.Server.IngestIngress = config.IngestIngressConfig{
			RequestsPerSec: 100,
			RequestsBurst:  maxAllowed,
			BytesPerSec:    bodyLength * 100,
			BytesBurst:     bodyLength * maxAllowed,
		}
		cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
			SourceRequestsPerSec: 100,
			SourceRequestsBurst:  maxAllowed,
			SourceBytesPerSec:    bodyLength * 100,
			SourceBytesBurst:     bodyLength * maxAllowed,
			MaxSources:           64,
			SourceIdleTTL:        time.Minute,
		}
		srv, store := startTestServer(t, cfg, WithIngressClock(clock.Now))
		handler := srv.ingestHandler()

		start := make(chan struct{})
		var (
			wg       sync.WaitGroup
			accepted atomic.Int64
			rejected atomic.Int64
		)
		for index := range totalRequests {
			requestIndex := index
			wg.Go(func() {
				<-start
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
				req.RemoteAddr = "198.51.100.99:4000"
				if requestIndex%2 == 0 {
					req.ContentLength = -1
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				switch rec.Code {
				case http.StatusOK:
					accepted.Add(1)
				case http.StatusTooManyRequests:
					rejected.Add(1)
				default:
					t.Errorf("unexpected status code %d", rec.Code)
				}
			})
		}
		close(start)
		wg.Wait()

		// Unknown-length (chunked) requests must reserve speculative wire bytes
		// before calling r.Body.Read so concurrent streaming readers cannot
		// exceed the shared byte budget. Against a zero-slack byte burst
		// (bodyLength * maxAllowed), an in-flight streaming reservation may
		// temporarily shed concurrent requests before unused bytes are
		// refunded, so admissions stay strictly bounded in [1, maxAllowed].
		assert.Positive(t, accepted.Load())
		assert.LessOrEqual(t, accepted.Load(), int64(maxAllowed))
		assert.Equal(t, int64(totalRequests), accepted.Load()+rejected.Load())
		assert.GreaterOrEqual(t, rejected.Load(), int64(totalRequests-maxAllowed))

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, srv.Flush(ctx))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, accepted.Load(), store.EnvelopesAccepted())
		assert.Zero(t, srv.budget.inflightBytes())
		assert.Zero(t, srv.ingressLimiter.activeStreamCount("1"))
	})

	t.Run("concurrent chunked requests fit within modest burst headroom", func(t *testing.T) {
		t.Parallel()

		// Each active chunked request reserves at most
		// ingestInitialStreamReadBytes (4 KiB) per read on small payloads, so
		// 10 concurrent small chunked requests fit comfortably inside a burst
		// smaller than a single 64 KiB ingestReadChunkBytes buffer.
		bytesBurst := int64(maxAllowed) * (int64(ingestInitialStreamReadBytes) + bodyLength)
		require.Less(t, bytesBurst, int64(ingestReadChunkBytes))

		clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
		cfg := newTestConfig(t)
		cfg.Server.IngestIngress = config.IngestIngressConfig{
			RequestsPerSec: 100,
			RequestsBurst:  maxAllowed,
			BytesPerSec:    bytesBurst,
			BytesBurst:     bytesBurst,
		}
		cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
			SourceRequestsPerSec: 100,
			SourceRequestsBurst:  maxAllowed,
			SourceBytesPerSec:    bytesBurst,
			SourceBytesBurst:     bytesBurst,
			MaxSources:           64,
			SourceIdleTTL:        time.Minute,
		}
		srv, store := startTestServer(t, cfg, WithIngressClock(clock.Now))
		handler := srv.ingestHandler()

		start := make(chan struct{})
		var (
			wg       sync.WaitGroup
			accepted atomic.Int64
			rejected atomic.Int64
		)
		for range totalRequests {
			wg.Go(func() {
				<-start
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
				req.RemoteAddr = "198.51.100.99:4000"
				req.ContentLength = -1
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				switch rec.Code {
				case http.StatusOK:
					accepted.Add(1)
				case http.StatusTooManyRequests:
					rejected.Add(1)
				default:
					t.Errorf("unexpected status code %d", rec.Code)
				}
			})
		}
		close(start)
		wg.Wait()

		assert.Equal(t, int64(maxAllowed), accepted.Load())
		assert.Equal(t, int64(totalRequests-maxAllowed), rejected.Load())

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, srv.Flush(ctx))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, int64(maxAllowed), store.EnvelopesAccepted())
		assert.Zero(t, srv.budget.inflightBytes())
		assert.Zero(t, srv.ingressLimiter.activeStreamCount("1"))
	})
}

func TestResolveIngressSource_TrustedAndUntrustedProxyHeaders(t *testing.T) {
	t.Parallel()

	trusted := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("2001:db8:ffff::/48"),
	}

	makeReq := func(remoteAddr string, headers map[string][]string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", nil)
		req.RemoteAddr = remoteAddr
		for key, vals := range headers {
			for _, v := range vals {
				req.Header.Add(key, v)
			}
		}
		return req
	}

	cases := []struct {
		name           string
		trustedProxies []netip.Prefix
		remoteAddr     string
		headers        map[string][]string
		want           string
	}{
		{
			name:           "no trusted proxies ignores X-Forwarded-For and Forwarded",
			trustedProxies: nil,
			remoteAddr:     "203.0.113.5:54321",
			headers: map[string][]string{
				"X-Forwarded-For": {"198.51.100.9"},
				"Forwarded":       {"for=198.51.100.9"},
			},
			want: "203.0.113.5",
		},
		{
			name:           "untrusted peer ignores forwarding headers",
			trustedProxies: trusted,
			remoteAddr:     "203.0.113.8:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"198.51.100.9"},
				"Forwarded":       {"for=198.51.100.9"},
			},
			want: "203.0.113.8",
		},
		{
			name:           "trusted proxy picks rightmost untrusted hop ignoring client spoof",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.2.3.4, 198.51.100.7, 10.0.0.1"},
			},
			want: "198.51.100.7",
		},
		{
			name:           "trusted proxy handles multiple X-Forwarded-For header lines",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"9.9.9.9", "198.51.100.44", "10.0.0.1"},
			},
			want: "198.51.100.44",
		},
		{
			name:           "trusted proxy ignores client garbage left of rightmost untrusted hop",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"not-an-ip, ;;;, 198.51.100.77, 10.0.0.1"},
			},
			want: "198.51.100.77",
		},
		{
			name:           "trusted proxy parses RFC 7239 Forwarded with IPv6 and port",
			trustedProxies: trusted,
			remoteAddr:     "[2001:db8:ffff::1]:44321",
			headers: map[string][]string{
				"Forwarded": {`for="_spoof", for="[2001:db8:1234::5]:4711";proto=https;host="a,b", for=10.0.0.1`},
			},
			want: "2001:db8:1234::5",
		},
		{
			name:           "trusted proxy with agreeing XFF and Forwarded uses client IP",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"198.51.100.12"},
				"Forwarded":       {`for="198.51.100.12:8080";proto=https`},
			},
			want: "198.51.100.12",
		},
		{
			name:           "trusted proxy with conflicting XFF and Forwarded fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"198.51.100.12"},
				"Forwarded":       {"for=198.51.100.99"},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with malformed rightmost hop fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"Forwarded": {"for=unknown"},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with empty X-Forwarded-For fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {""},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with malformed Forwarded empty parameter name fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"Forwarded": {"for=198.51.100.12;=https"},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with malformed Forwarded empty parameter value fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"Forwarded": {"for=198.51.100.12;proto="},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with malformed Forwarded non-token parameter fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.2:44321",
			headers: map[string][]string{
				"Forwarded": {"for=198.51.100.12;proto=ht tp"},
			},
			want: "10.0.0.2",
		},
		{
			name:           "trusted proxy with all-trusted X-Forwarded-For chain fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.5:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"10.0.0.1, 127.0.0.1"},
			},
			want: "10.0.0.5",
		},
		{
			name:           "trusted proxy with all-trusted Forwarded chain fails closed to peer",
			trustedProxies: trusted,
			remoteAddr:     "10.0.0.5:44321",
			headers: map[string][]string{
				"Forwarded": {"for=10.0.0.1, for=127.0.0.1"},
			},
			want: "10.0.0.5",
		},
		{
			name:           "IPv4-mapped IPv6 peer matches IPv4 trusted proxy CIDR",
			trustedProxies: trusted,
			remoteAddr:     "[::ffff:10.1.2.3]:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"::ffff:198.51.100.88"},
			},
			want: "198.51.100.88",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveIngressSource(makeReq(tc.remoteAddr, tc.headers), tc.trustedProxies)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestIngressLimits_TrustedProxyIsolationAndNoIPLogging(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		TrustedProxies: []string{"10.0.0.0/8"},
	}
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		SourceRequestsPerSec: 1,
		SourceRequestsBurst:  1,
		MaxSources:           16,
		SourceIdleTTL:        time.Minute,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now), WithLogger(logger))
	handler := srv.ingestHandler()

	// Client 198.51.100.1 behind trusted proxy 10.0.0.5 uses its single burst token.
	req1 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("p-1", "", "m")))
	req1.RemoteAddr = "10.0.0.5:40000"
	req1.Header.Set("X-Forwarded-For", "198.51.100.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)

	// Same client trying to spoof a leftmost XFF IP is still throttled as 198.51.100.1.
	req2 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("p-2", "", "m")))
	req2.RemoteAddr = "10.0.0.5:40001"
	req2.Header.Set("X-Forwarded-For", "203.0.113.250, 198.51.100.1")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	assert.Equal(t, http.StatusTooManyRequests, rec2.Code)

	// Different client behind the same trusted proxy succeeds independently.
	req3 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("p-3", "", "m")))
	req3.RemoteAddr = "10.0.0.5:40002"
	req3.Header.Set("X-Forwarded-For", "198.51.100.2")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	assert.Equal(t, http.StatusOK, rec3.Code)

	// Direct untrusted peer sending spoofed XFF is charged to its own RemoteAddr,
	// so changing XFF does not bypass its rate limit.
	req4 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("u-1", "", "m")))
	req4.RemoteAddr = "203.0.113.77:50000"
	req4.Header.Set("X-Forwarded-For", "198.51.100.200")
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, req4)
	require.Equal(t, http.StatusOK, rec4.Code)

	req5 := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("u-2", "", "m")))
	req5.RemoteAddr = "203.0.113.77:50001"
	req5.Header.Set("X-Forwarded-For", "198.51.100.201")
	rec5 := httptest.NewRecorder()
	handler.ServeHTTP(rec5, req5)
	assert.Equal(t, http.StatusTooManyRequests, rec5.Code)

	// Never log client IP addresses or leak them in error responses.
	for _, sensitiveIP := range []string{"198.51.100.1", "198.51.100.2", "203.0.113.77", "10.0.0.5"} {
		assert.NotContains(t, logBuf.String(), sensitiveIP)
		assert.NotContains(t, rec2.Body.String(), sensitiveIP)
		assert.NotContains(t, rec5.Body.String(), sensitiveIP)
	}
}

func TestIngressLimits_ServerNewFailsClosedOnInvalidConfig(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.IngestIngress.TrustedProxies = []string{"0.0.0.0/0"}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	assert.Nil(t, srv)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "wildcard /0 prefixes are not allowed")
}

func TestIngressLimits_LegacyBehaviorUnchangedWhenOmitted(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Projects[0].RateLimits.EventsPerMin = 2
	srv, _ := startTestServer(t, cfg)
	assert.Nil(t, srv.ingressLimiter, "omitting ingress_limits and ingest_ingress must not install a pre-decode limiter")

	handler := srv.ingestHandler()
	for index := range 2 {
		rec := postEnvelope(t, handler, buildSimpleEventEnvelope("legacy-"+strconv.Itoa(index), "", "ok"))
		require.Equal(t, http.StatusOK, rec.Code)
	}

	// Post-decode rate_limits still enforces EventsPerMin as before.
	rec := postEnvelope(t, handler, buildSimpleEventEnvelope("legacy-3", "", "rate limited"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), ":error:project")
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonRateLimit])
}

func TestIngressLimits_SourceTableFullRetryAfterClampedAndSelfMetricsReported(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	cfg := newTestConfig(t)
	cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
		SourceRequestsPerSec: 1,
		SourceRequestsBurst:  1,
		MaxSources:           1,
		SourceIdleTTL:        15 * time.Minute,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	// Fill the 1-entry table with source A.
	reqA := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("clamp-a", "", "ok")))
	reqA.RemoteAddr = "198.51.100.1:1000"
	recA := httptest.NewRecorder()
	handler.ServeHTTP(recA, reqA)
	require.Equal(t, http.StatusOK, recA.Code)

	// Source B hits table-full with 15m TTL remaining; Retry-After must clamp to 60s.
	reqB := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("clamp-b", "", "shed")))
	reqB.RemoteAddr = "198.51.100.2:1000"
	recB := httptest.NewRecorder()
	handler.ServeHTTP(recB, reqB)
	assert.Equal(t, http.StatusTooManyRequests, recB.Code)
	assert.Equal(t, "60", recB.Header().Get("Retry-After"))
	assert.Equal(t, "60::project", recB.Header().Get("X-Sentry-Rate-Limits"))

	// Self-telemetry observe.ingest.rejections must report the canonical reason
	// rather than folding it to "other".
	var found bool
	for _, sample := range srv.SelfMetricsRegistry().Collect() {
		if sample.Name != "observe.ingest.rejections" {
			continue
		}
		if sample.Attributes["reason"] == rejectReasonIngressSourceTableFull {
			assert.InDelta(t, 1.0, sample.Value, 1e-9)
			found = true
		}
		assert.NotEqual(t, "other", sample.Attributes["reason"])
	}
	assert.True(t, found, "observe.ingest.rejections must expose ingress_source_table_full")
}

func TestIngressLimits_ConcurrentStreamingReadersDoNotExceedSharedByteBudget(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	const sharedBudget int64 = 1024

	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		BytesPerSec: sharedBudget,
		BytesBurst:  sharedBudget,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	const workers = 4
	readers := make([]*countingBodyReader, workers)
	payload := bytes.Repeat([]byte("X"), 32<<10)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for index := range workers {
		readers[index] = &countingBodyReader{payload: payload, chunkSize: 1024}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", readers[i])
			req.ContentLength = -1
			req.RemoteAddr = "198.51.100." + strconv.Itoa(10+i) + ":4000"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		}(index)
	}
	close(start)
	wg.Wait()

	var totalRead int64
	for _, reader := range readers {
		totalRead += reader.bytesRead.Load()
	}
	assert.LessOrEqual(t, totalRead, sharedBudget+workers,
		"concurrent streaming reads must reserve wire bytes atomically before reading so aggregate reads stay within budget plus one EOF probe per stream")
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestIngressLimits_StreamingReadWindowRampsUpForLargeChunkedBodies(t *testing.T) {
	t.Parallel()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC))
	largePayload := buildAttachmentEnvelope("chunked-large-ramp", 1, 200<<10)
	payloadLength := int64(len(largePayload))

	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		BytesPerSec: payloadLength,
		BytesBurst:  payloadLength,
	}
	srv, store := startTestServer(t, cfg, WithIngressClock(clock.Now))
	handler := srv.ingestHandler()

	reader := &countingBodyReader{payload: largePayload}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", reader)
	req.ContentLength = -1
	req.RemoteAddr = "198.51.100.88:5000"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, payloadLength, reader.bytesRead.Load())
	// Progressive ramp (4 -> 8 -> 16 -> 32 -> 64 KiB) completes a ~200 KiB body
	// in far fewer reads than a fixed 4 KiB window would require.
	assert.Less(t, reader.readCalls.Load(), int64(15))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))
	assert.Equal(t, int64(1), store.EnvelopesAccepted())
	assert.Zero(t, srv.budget.inflightBytes())
}
