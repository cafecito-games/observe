// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
)

type ingest struct {
	server *httptest.Server

	mu           sync.Mutex
	transactions []map[string]any
}

func newIngest(t *testing.T) *ingest {
	t.Helper()
	fake := &ingest{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)

		fake.mu.Lock()
		fake.transactions = append(fake.transactions, decodeTransactions(t, body)...)
		fake.mu.Unlock()

		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}\n"))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (i *ingest) items() []map[string]any {
	i.mu.Lock()
	defer i.mu.Unlock()
	copied := make([]map[string]any, len(i.transactions))
	copy(copied, i.transactions)
	return copied
}

func decodeTransactions(t *testing.T, body []byte) []map[string]any {
	t.Helper()

	cut := strings.IndexByte(string(body), '\n')
	if cut < 0 {
		return nil
	}
	rest := body[cut+1:]

	var transactions []map[string]any
	for len(rest) > 0 {
		headerEnd := strings.IndexByte(string(rest), '\n')
		if headerEnd < 0 {
			break
		}
		var itemHeader struct {
			Type   string `json:"type"`
			Length int    `json:"length"`
		}
		require.NoError(t, json.Unmarshal(rest[:headerEnd], &itemHeader), "item header")
		rest = rest[headerEnd+1:]
		require.LessOrEqual(t, itemHeader.Length, len(rest), "item length exceeds body")
		payload := rest[:itemHeader.Length]
		rest = rest[itemHeader.Length:]
		if len(rest) > 0 && rest[0] == '\n' {
			rest = rest[1:]
		}

		if itemHeader.Type != "transaction" {
			continue
		}
		var item map[string]any
		require.NoError(t, json.Unmarshal(payload, &item), "transaction payload")
		transactions = append(transactions, item)
	}
	return transactions
}

func newClient(t *testing.T, fake *ingest) *observe.Client {
	t.Helper()
	client, err := observe.New(observe.Config{
		Endpoint:      fake.server.URL,
		ProjectID:     "1",
		ProjectKey:    "0123456789abcdef0123456789abcdef",
		Service:       "api",
		FlushInterval: 5 * time.Millisecond,
	})
	require.NoError(t, err, "observe.New")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})
	return client
}

func flushClient(t *testing.T, client *observe.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Flush(ctx), "Flush")
}

func traceContext(t *testing.T, transaction map[string]any) map[string]any {
	t.Helper()
	contexts, ok := transaction["contexts"].(map[string]any)
	require.True(t, ok, "transaction contexts")
	trace, ok := contexts["trace"].(map[string]any)
	require.True(t, ok, "transaction trace context")
	return trace
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestWrapTransportInjectsWithoutMutatingCallerRequest(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "caller"})
	require.NoError(t, err, "StartSpan")
	defer func() { _ = span.End(observe.SpanStatusOK) }()

	var seenTraceparent string
	var seenRequest *http.Request
	wrapped := observehttp.WrapTransport(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		seenRequest = request
		seenTraceparent = request.Header.Get("traceparent")
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	}))

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/orders", nil)
	require.NoError(t, err)
	request.Header.Set("X-Custom", "keep")
	request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

	response, err := wrapped.RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())

	expected := "00-" + span.TraceID() + "-" + span.SpanID() + "-01"
	assert.Equal(t, expected, seenTraceparent, "outbound request must carry active span traceparent")
	assert.NotSame(t, request, seenRequest, "outbound request must be cloned")
	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", request.Header.Get("traceparent"),
		"caller's request headers must not be mutated")
	assert.Equal(t, "keep", seenRequest.Header.Get("X-Custom"))
}

func TestWrapTransportHandlesNilHeaderAndNoSpan(t *testing.T) {
	t.Parallel()

	var seenTraceparent string
	wrapped := observehttp.WrapTransport(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		seenTraceparent = request.Header.Get("traceparent")
		return &http.Response{
			StatusCode: http.StatusNoContent,
			Body:       http.NoBody,
		}, nil
	}))

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/ping", nil)
	require.NoError(t, err)
	request.Header = nil

	response, err := wrapped.RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())

	assert.Empty(t, seenTraceparent)
	assert.Nil(t, request.Header, "caller's nil Header must stay nil")
}

func TestWrapTransportNilBaseUsesDefaultTransport(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	var receivedTraceparent string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		receivedTraceparent = request.Header.Get("traceparent")
		writer.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "default-transport"})
	require.NoError(t, err)
	defer func() { _ = span.End(observe.SpanStatusOK) }()

	httpClient := &http.Client{Transport: observehttp.WrapTransport(nil)}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)

	response, err := httpClient.Do(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())

	assert.Equal(t, "00-"+span.TraceID()+"-"+span.SpanID()+"-01", receivedTraceparent)
}

func TestMiddlewareNilClientPassesThrough(t *testing.T) {
	t.Parallel()

	called := false
	handler := observehttp.Middleware(nil, nil)(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		called = true
		writer.WriteHeader(http.StatusAccepted)
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/jobs", nil))

	assert.True(t, called)
	assert.Equal(t, http.StatusAccepted, recorder.Code)
}

func TestMiddlewareUsesServeMuxPatternAndRecordsAttributes(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(writer http.ResponseWriter, request *http.Request) {
		span, ok := observe.SpanFromContext(request.Context())
		assert.True(t, ok, "handler context must carry active span")
		assert.NotNil(t, span)

		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte("hello "))
		_, _ = writer.Write([]byte("world"))
	})
	mux.HandleFunc("/items/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("item"))
	})

	handler := observehttp.Middleware(client, nil)(mux)

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/users/42", nil))
	assert.Equal(t, http.StatusCreated, first.Code)

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodDelete, "/items/99", nil))
	assert.Equal(t, http.StatusOK, second.Code)

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 2)

	byName := make(map[string]map[string]any, len(items))
	for _, item := range items {
		name, _ := item["transaction"].(string)
		byName[name] = item
	}

	userTx := byName["GET /users/{id}"]
	require.NotNil(t, userTx, "method-prefixed ServeMux pattern must not duplicate method")
	userTrace := traceContext(t, userTx)
	assert.Equal(t, "http.server", userTrace["op"])
	assert.Equal(t, "ok", userTrace["status"])
	userData, _ := userTrace["data"].(map[string]any)
	assert.Equal(t, "GET", userData["http.request.method"])
	assert.EqualValues(t, http.StatusCreated, userData["http.response.status_code"])
	assert.EqualValues(t, 11, userData["http.response.body.size"])
	assert.Equal(t, "GET /users/{id}", userData["http.route"])

	itemTx := byName["DELETE /items/{id}"]
	require.NotNil(t, itemTx, "path-only ServeMux pattern must be prefixed with method")
	itemTrace := traceContext(t, itemTx)
	assert.Equal(t, "ok", itemTrace["status"])
	itemData, _ := itemTrace["data"].(map[string]any)
	assert.Equal(t, "DELETE", itemData["http.request.method"])
	assert.EqualValues(t, http.StatusOK, itemData["http.response.status_code"])
	assert.EqualValues(t, 4, itemData["http.response.body.size"])
	assert.Equal(t, "/items/{id}", itemData["http.route"])
}

func TestMiddlewareFallbackNameAvoidsRawPath(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	// Bare handler without http.ServeMux leaves request.Pattern empty.
	handler := observehttp.Middleware(client, nil)(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		// Neither WriteHeader nor Write called -> defaults to 200 OK.
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/secret/user-12345/profile", nil))

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 1)
	assert.Equal(t, "GET", items[0]["transaction"], "unmatched route must fall back to method, not raw path")

	trace := traceContext(t, items[0])
	data, _ := trace["data"].(map[string]any)
	assert.EqualValues(t, http.StatusOK, data["http.response.status_code"])
	assert.EqualValues(t, 0, data["http.response.body.size"])
	_, hasRoute := data["http.route"]
	assert.False(t, hasRoute, "http.route must not be set when no route matched")
}

func TestMiddlewareCustomOptions(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	handler := observehttp.Middleware(client, &observehttp.MiddlewareOptions{
		Operation: "custom.http",
		RouteNamer: func(request *http.Request) string {
			if strings.HasPrefix(request.URL.Path, "/v1/orders/") {
				return "POST /v1/orders/:id"
			}
			return ""
		},
		Skip: func(request *http.Request) bool {
			return request.URL.Path == "/healthz"
		},
	})(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))

	// Skipped request creates no transaction.
	skipped := httptest.NewRecorder()
	handler.ServeHTTP(skipped, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assert.Equal(t, http.StatusOK, skipped.Code)

	// Named request uses RouteNamer and custom operation.
	named := httptest.NewRecorder()
	handler.ServeHTTP(named, httptest.NewRequest(http.MethodPost, "/v1/orders/9876", nil))
	assert.Equal(t, http.StatusOK, named.Code)

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 1)
	assert.Equal(t, "POST /v1/orders/:id", items[0]["transaction"])
	trace := traceContext(t, items[0])
	assert.Equal(t, "custom.http", trace["op"])
	data, _ := trace["data"].(map[string]any)
	assert.Equal(t, "POST /v1/orders/:id", data["http.route"])
}

func TestMiddlewareStatusMappingAndInformationalHeader(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /not-found", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /boom", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusEarlyHints)
		writer.WriteHeader(http.StatusServiceUnavailable)
		writer.WriteHeader(http.StatusOK) // duplicate WriteHeader must be ignored
	})

	handler := observehttp.Middleware(client, nil)(mux)

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/not-found", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/boom", nil))

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 2)

	byName := make(map[string]map[string]any, len(items))
	for _, item := range items {
		name, _ := item["transaction"].(string)
		byName[name] = item
	}

	notFoundTrace := traceContext(t, byName["GET /not-found"])
	assert.Equal(t, "ok", notFoundTrace["status"])
	notFoundData, _ := notFoundTrace["data"].(map[string]any)
	assert.EqualValues(t, http.StatusNotFound, notFoundData["http.response.status_code"])

	boomTrace := traceContext(t, byName["GET /boom"])
	assert.Equal(t, "internal_error", boomTrace["status"])
	boomData, _ := boomTrace["data"].(map[string]any)
	assert.EqualValues(t, http.StatusServiceUnavailable, boomData["http.response.status_code"])
}

func TestMiddlewareResponseControllerUnwrap(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	var flushErr error
	handler := observehttp.Middleware(client, nil)(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("streamed"))
		controller := http.NewResponseController(writer)
		flushErr = controller.Flush()
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/stream", nil))

	assert.NoError(t, flushErr, "ResponseController.Flush must work through wrapped ResponseWriter")
	assert.True(t, recorder.Flushed, "underlying ResponseWriter must have been flushed")
}

func TestMiddlewareRecordsPanicAndRepanics(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	handler := observehttp.Middleware(client, nil)(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		panic("handler exploded")
	}))

	assert.PanicsWithValue(t, "handler exploded", func() {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/crash", nil))
	})

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 1)
	trace := traceContext(t, items[0])
	assert.Equal(t, "internal_error", trace["status"])
	data, _ := trace["data"].(map[string]any)
	assert.EqualValues(t, http.StatusInternalServerError, data["http.response.status_code"])
}

func TestEndToEndTracePropagation(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /accounts/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	})

	server := httptest.NewServer(observehttp.Middleware(client, nil)(mux))
	defer server.Close()

	ctx, clientSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "client.fetch",
		Operation: "http.client",
	})
	require.NoError(t, err)

	httpClient := &http.Client{Transport: observehttp.WrapTransport(server.Client().Transport)}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/accounts/77", nil)
	require.NoError(t, err)

	response, err := httpClient.Do(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.NoError(t, clientSpan.End(observe.SpanStatusOK))

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 2)

	byName := make(map[string]map[string]any, len(items))
	for _, item := range items {
		name, _ := item["transaction"].(string)
		byName[name] = item
	}

	serverTx := byName["GET /accounts/{id}"]
	require.NotNil(t, serverTx, "server transaction must be recorded")
	serverTrace := traceContext(t, serverTx)
	assert.Equal(t, clientSpan.TraceID(), serverTrace["trace_id"], "server span must join client trace")
	assert.Equal(t, clientSpan.SpanID(), serverTrace["parent_span_id"], "server span parent must be client span")
}

func TestMiddlewareMalformedTraceparentStartsFreshTrace(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	handler := observehttp.Middleware(client, nil)(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))

	request := httptest.NewRequest(http.MethodGet, "/public", nil)
	request.Header.Set("traceparent", "not-a-valid-traceparent")
	handler.ServeHTTP(httptest.NewRecorder(), request)

	flushClient(t, client)

	items := fake.items()
	require.Len(t, items, 1)
	trace := traceContext(t, items[0])
	assert.Len(t, trace["trace_id"], 32)
	assert.Empty(t, trace["parent_span_id"])
}
