// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

type timeoutError struct {
	message string
}

func (e timeoutError) Error() string   { return e.message }
func (e timeoutError) Timeout() bool   { return true }
func (e timeoutError) Temporary() bool { return true }

type trackingReadCloser struct {
	reader *strings.Reader
	closed bool
	reads  int
}

func (r *trackingReadCloser) Read(buffer []byte) (int, error) {
	r.reads++
	return r.reader.Read(buffer)
}

func (r *trackingReadCloser) Close() error {
	r.closed = true
	return nil
}

func TestNewTransportTwoServicePropagationAndSpanHierarchy(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("order-body"))
	})
	apiServer := httptest.NewServer(observehttp.Middleware(client, nil)(mux))
	defer apiServer.Close()

	apiURL, err := url.Parse(apiServer.URL)
	require.NoError(t, err)

	httpClient := &http.Client{
		Transport: observehttp.NewTransport(client, &observehttp.TransportOptions{
			Base: apiServer.Client().Transport,
			Propagate: func(request *http.Request) bool {
				return request.URL != nil &&
					strings.EqualFold(request.URL.Scheme, apiURL.Scheme) &&
					strings.EqualFold(request.URL.Hostname(), apiURL.Hostname()) &&
					request.URL.Port() == apiURL.Port()
			},
		}),
	}

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "admin.fetch_order",
		Operation: "http.server",
	})
	require.NoError(t, err)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, apiServer.URL+"/orders/42?token=secret", nil)
	require.NoError(t, err)
	request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	request.Header.Set("X-Caller", "admin")

	response, err := httpClient.Do(request)
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, "order-body", string(body))

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	flushClient(t, client)

	// Caller's request headers must remain untouched.
	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", request.Header.Get("traceparent"))
	assert.Equal(t, "admin", request.Header.Get("X-Caller"))

	transactions := recorder.Transactions()
	require.Len(t, transactions, 2)

	byName := make(map[string]observetest.RecordedTransaction, len(transactions))
	for _, transaction := range transactions {
		byName[transaction.Name] = transaction
	}

	adminTx, ok := byName["admin.fetch_order"]
	require.True(t, ok, "admin transaction must be recorded")
	require.Len(t, adminTx.Spans, 1, "admin transaction must have one http.client child span")

	childSpan := adminTx.Spans[0]
	assert.Equal(t, rootSpan.SpanID(), childSpan.ParentSpanID, "child span must belong to caller's span")
	assert.Equal(t, "http.client", childSpan.Operation)
	assert.Equal(t, "GET", childSpan.Name)
	assert.Equal(t, observe.SpanStatusOK, childSpan.Status)
	assert.Equal(t, "GET", childSpan.Attributes["http.request.method"])
	assert.EqualValues(t, http.StatusOK, childSpan.Attributes["http.response.status_code"])

	apiTx, ok := byName["GET /orders/{id}"]
	require.True(t, ok, "receiving service transaction must be recorded")
	assert.Equal(t, rootSpan.TraceID(), apiTx.TraceID, "receiving service must join caller trace")
	assert.Equal(t, childSpan.SpanID, apiTx.ParentSpanID, "receiving service must see http.client child as remote parent")
}

func TestNewTransportDeniedAndNilPropagateStripsTraceparent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		propagate func(*http.Request) bool
	}{
		{
			name:      "nil propagate disables propagation",
			propagate: nil,
		},
		{
			name: "denied propagate strips traceparent",
			propagate: func(_ *http.Request) bool {
				return false
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			recorder := observetest.NewServer(t)
			client := recorder.Client(t)

			var seenHeader http.Header
			var seenSpan *observe.Span
			transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
				Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
					seenHeader = request.Header.Clone()
					seenSpan, _ = observe.SpanFromContext(request.Context())
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       http.NoBody,
					}, nil
				}),
				Propagate: testCase.propagate,
			})

			ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "caller"})
			require.NoError(t, err)

			request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://thirdparty.invalid/v1/items", nil)
			require.NoError(t, err)
			nonCanonicalKey := "traceparent"
			request.Header.Set("traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
			request.Header[nonCanonicalKey] = []string{"00-33333333333333333333333333333333-4444444444444444-01"}
			request.Header.Set("X-Keep", "yes")

			response, err := transport.RoundTrip(request)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			require.NoError(t, rootSpan.End(observe.SpanStatusOK))

			flushClient(t, client)

			// Outbound clone must have no traceparent in any casing.
			for key := range seenHeader {
				assert.False(t, strings.EqualFold(key, "traceparent"), "outbound header must not carry %q", key)
			}
			assert.Equal(t, "yes", seenHeader.Get("X-Keep"))

			// Base transport still receives the child span context.
			require.NotNil(t, seenSpan)
			assert.NotEqual(t, rootSpan.SpanID(), seenSpan.SpanID())

			// Original caller request headers must remain untouched.
			assert.Equal(t, "00-11111111111111111111111111111111-2222222222222222-01", request.Header.Get("traceparent"))
			assert.Equal(t, []string{"00-33333333333333333333333333333333-4444444444444444-01"}, request.Header[nonCanonicalKey])

			transactions := recorder.Transactions()
			require.Len(t, transactions, 1)
			require.Len(t, transactions[0].Spans, 1)
			assert.Equal(t, "POST", transactions[0].Spans[0].Name)
		})
	}
}

func TestNewTransportRedirectsEvaluatePolicyPerHop(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	var externalTraceparent string
	var externalHits int
	externalServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		externalHits++
		externalTraceparent = request.Header.Get("traceparent")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("external"))
	}))
	defer externalServer.Close()

	var internalTraceparent string
	var internalHits int
	internalServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		internalHits++
		internalTraceparent = request.Header.Get("traceparent")
		http.Redirect(writer, request, externalServer.URL+"/landing", http.StatusFound)
	}))
	defer internalServer.Close()

	internalURL, err := url.Parse(internalServer.URL)
	require.NoError(t, err)

	httpClient := &http.Client{
		Transport: observehttp.NewTransport(client, &observehttp.TransportOptions{
			Base: internalServer.Client().Transport,
			Propagate: func(request *http.Request) bool {
				return request.URL != nil &&
					strings.EqualFold(request.URL.Scheme, internalURL.Scheme) &&
					strings.EqualFold(request.URL.Hostname(), internalURL.Hostname()) &&
					request.URL.Port() == internalURL.Port()
			},
		}),
	}

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "redirect-flow"})
	require.NoError(t, err)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, internalServer.URL+"/start", nil)
	require.NoError(t, err)
	// Caller sets a traceparent that net/http copies onto the redirected request.
	request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

	response, err := httpClient.Do(request)
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, "external", string(body))

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	flushClient(t, client)

	assert.Equal(t, 1, internalHits)
	assert.Equal(t, 1, externalHits)
	assert.Empty(t, externalTraceparent, "denied redirect destination must not receive any traceparent")
	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", request.Header.Get("traceparent"),
		"caller request header must not be mutated")

	transactions := recorder.Transactions()
	require.Len(t, transactions, 1)
	require.Len(t, transactions[0].Spans, 2, "each redirect hop must produce its own http.client child span")

	firstHop := transactions[0].Spans[0]
	secondHop := transactions[0].Spans[1]

	assert.Equal(t, "00-"+rootSpan.TraceID()+"-"+firstHop.SpanID+"-01", internalTraceparent,
		"allowed first hop must receive first hop child traceparent")
	assert.Equal(t, rootSpan.SpanID(), firstHop.ParentSpanID)
	assert.Equal(t, rootSpan.SpanID(), secondHop.ParentSpanID)
	assert.NotEqual(t, firstHop.SpanID, secondHop.SpanID)
	assert.EqualValues(t, http.StatusFound, firstHop.Attributes["http.response.status_code"])
	assert.Equal(t, observe.SpanStatusOK, firstHop.Status)
	assert.EqualValues(t, http.StatusOK, secondHop.Attributes["http.response.status_code"])
	assert.Equal(t, observe.SpanStatusOK, secondHop.Status)
}

func TestNewTransportDelegatesUnchangedWhenUninstrumented(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	realClient := recorder.Client(t)
	noopClient := observe.NewNoop()

	t.Run("nil client", func(t *testing.T) {
		t.Parallel()

		var seenRequest *http.Request
		transport := observehttp.NewTransport(nil, &observehttp.TransportOptions{
			Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				seenRequest = request
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
			Propagate: func(_ *http.Request) bool { return true },
		})

		ctx, rootSpan, err := realClient.StartSpan(context.Background(), observe.SpanOptions{Name: "nil-client"})
		require.NoError(t, err)
		defer func() { _ = rootSpan.End(observe.SpanStatusOK) }()

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/a", nil)
		require.NoError(t, err)
		request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

		response, err := transport.RoundTrip(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())

		assert.Same(t, request, seenRequest, "nil client must delegate request unchanged")
		assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", seenRequest.Header.Get("traceparent"))
	})

	t.Run("noop client with active local span", func(t *testing.T) {
		t.Parallel()

		var seenRequest *http.Request
		var reportedErr error
		transport := observehttp.NewTransport(noopClient, &observehttp.TransportOptions{
			Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				seenRequest = request
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
			Propagate: func(_ *http.Request) bool { return true },
			OnError:   func(err error) { reportedErr = err },
		})

		ctx, rootSpan, err := realClient.StartSpan(context.Background(), observe.SpanOptions{Name: "noop-client"})
		require.NoError(t, err)
		defer func() { _ = rootSpan.End(observe.SpanStatusOK) }()

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/b", nil)
		require.NoError(t, err)
		request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

		response, err := transport.RoundTrip(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())

		assert.NoError(t, reportedErr)
		assert.Same(t, request, seenRequest, "noop client must delegate request unchanged")
		assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", seenRequest.Header.Get("traceparent"))
	})

	t.Run("no local parent span", func(t *testing.T) {
		t.Parallel()

		var seenRequest *http.Request
		propagateCalled := false
		transport := observehttp.NewTransport(realClient, &observehttp.TransportOptions{
			Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				seenRequest = request
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
			Propagate: func(_ *http.Request) bool {
				propagateCalled = true
				return true
			},
		})

		// Even with an extracted remote parent (no local span), must not create a new root or inject.
		inboundHeader := http.Header{"Traceparent": []string{"00-11111111111111111111111111111111-2222222222222222-01"}}
		ctx, err := observe.ExtractHTTP(context.Background(), inboundHeader)
		require.NoError(t, err)

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/c", nil)
		require.NoError(t, err)
		request.Header.Set("traceparent", "00-cccccccccccccccccccccccccccccccc-dddddddddddddddd-01")

		response, err := transport.RoundTrip(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())

		assert.False(t, propagateCalled)
		assert.Same(t, request, seenRequest, "request without local parent must delegate unchanged")
		assert.Equal(t, "00-cccccccccccccccccccccccccccccccc-dddddddddddddddd-01", seenRequest.Header.Get("traceparent"))
	})

	t.Run("nil request", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("nil request rejected")
		transport := observehttp.NewTransport(realClient, &observehttp.TransportOptions{
			Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				assert.Nil(t, request)
				return nil, expectedErr
			}),
		})

		response, err := transport.RoundTrip(nil)
		assert.Nil(t, response)
		assert.Same(t, expectedErr, err)
	})
}

func TestNewTransportNilHeaderAndDefaultTransport(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	var receivedTraceparent string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		receivedTraceparent = request.Header.Get("traceparent")
		writer.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	// nil options uses http.DefaultTransport and disables propagation.
	defaultTransport := observehttp.NewTransport(client, nil)

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "default-transport"})
	require.NoError(t, err)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)
	request.Header = nil

	response, err := defaultTransport.RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.Empty(t, receivedTraceparent)
	assert.Nil(t, request.Header, "caller nil Header must remain nil")

	// Allowed propagation with nil Header allocates Header on clone only.
	allowedTransport := observehttp.NewTransport(client, &observehttp.TransportOptions{
		Propagate: func(_ *http.Request) bool { return true },
	})
	response, err = allowedTransport.RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.NotEmpty(t, receivedTraceparent)
	assert.Nil(t, request.Header, "caller nil Header must remain nil even when propagating")

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	flushClient(t, client)

	transactions := recorder.Transactions()
	require.Len(t, transactions, 1)
	require.Len(t, transactions[0].Spans, 2)
	assert.Equal(t, "00-"+rootSpan.TraceID()+"-"+transactions[0].Spans[1].SpanID+"-01", receivedTraceparent)
}

func TestNewTransportStatusMappingErrorsAndExactErrorIdentity(t *testing.T) {
	t.Parallel()

	sentinelErr := errors.New("connection refused: secret-host:5432")
	wrappedDeadline := fmt.Errorf("dial failed: %w", context.DeadlineExceeded)
	wrappedCancel := fmt.Errorf("request aborted: %w", context.Canceled)
	netTimeout := timeoutError{message: "i/o timeout to secret-host"}

	cases := []struct {
		name           string
		statusCode     int
		roundTripErr   error
		cancelCtx      bool
		deadlineCtx    bool
		expectedStatus observe.SpanStatus
		expectCodeAttr bool
	}{
		{
			name:           "200 OK",
			statusCode:     http.StatusOK,
			expectedStatus: observe.SpanStatusOK,
			expectCodeAttr: true,
		},
		{
			name:           "302 Found",
			statusCode:     http.StatusFound,
			expectedStatus: observe.SpanStatusOK,
			expectCodeAttr: true,
		},
		{
			name:           "404 Not Found maps to internal_error",
			statusCode:     http.StatusNotFound,
			expectedStatus: observe.SpanStatusInternalError,
			expectCodeAttr: true,
		},
		{
			name:           "503 Service Unavailable maps to internal_error",
			statusCode:     http.StatusServiceUnavailable,
			expectedStatus: observe.SpanStatusInternalError,
			expectCodeAttr: true,
		},
		{
			name:           "transport failure maps to internal_error",
			roundTripErr:   sentinelErr,
			expectedStatus: observe.SpanStatusInternalError,
		},
		{
			name:           "deadline exceeded error maps to deadline_exceeded",
			roundTripErr:   wrappedDeadline,
			expectedStatus: observe.SpanStatusDeadlineExceeded,
		},
		{
			name:           "net timeout error maps to deadline_exceeded",
			roundTripErr:   netTimeout,
			expectedStatus: observe.SpanStatusDeadlineExceeded,
		},
		{
			name:           "canceled error maps to cancelled",
			roundTripErr:   wrappedCancel,
			expectedStatus: observe.SpanStatusCanceled,
		},
		{
			name:           "canceled context with custom error maps to cancelled",
			roundTripErr:   sentinelErr,
			cancelCtx:      true,
			expectedStatus: observe.SpanStatusCanceled,
		},
		{
			name:           "expired context with custom error maps to deadline_exceeded",
			roundTripErr:   sentinelErr,
			deadlineCtx:    true,
			expectedStatus: observe.SpanStatusDeadlineExceeded,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			recorder := observetest.NewServer(t)
			client := recorder.Client(t)

			var expectedResponse *http.Response
			if testCase.statusCode > 0 {
				expectedResponse = &http.Response{
					StatusCode: testCase.statusCode,
					Body:       http.NoBody,
				}
			}

			transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
				Base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return expectedResponse, testCase.roundTripErr
				}),
			})

			ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "status-test"})
			require.NoError(t, err)

			reqCtx := ctx
			if testCase.cancelCtx {
				var cancel context.CancelFunc
				reqCtx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if testCase.deadlineCtx {
				var cancel context.CancelFunc
				reqCtx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			}

			request, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://user:pass@secret.example/path?key=val", nil)
			require.NoError(t, err)

			response, err := transport.RoundTrip(request)
			assert.Same(t, expectedResponse, response, "response pointer must be preserved exactly")
			if testCase.roundTripErr != nil {
				assert.Equal(t, testCase.roundTripErr, err, "error identity must be preserved exactly")
			} else {
				assert.NoError(t, err)
			}

			require.NoError(t, rootSpan.End(observe.SpanStatusOK), "parent span must end without open children")
			flushClient(t, client)

			transactions := recorder.Transactions()
			require.Len(t, transactions, 1)
			require.Len(t, transactions[0].Spans, 1)

			child := transactions[0].Spans[0]
			assert.Equal(t, testCase.expectedStatus, child.Status)
			if testCase.expectCodeAttr {
				assert.EqualValues(t, testCase.statusCode, child.Attributes["http.response.status_code"])
			} else {
				_, hasStatusCode := child.Attributes["http.response.status_code"]
				assert.False(t, hasStatusCode)
			}

			// Verify no URL, query, userinfo, headers, body, or raw error text leaked.
			for key, value := range child.Attributes {
				text := fmt.Sprintf("%s=%v", key, value)
				assert.NotContains(t, text, "secret")
				assert.NotContains(t, text, "user:pass")
				assert.NotContains(t, text, "key=val")
				assert.NotContains(t, text, "connection refused")
			}
		})
	}
}

func TestNewTransportFinishesBeforeBodyConsumption(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	body := &trackingReadCloser{reader: strings.NewReader("streamed-payload")}
	expectedResponse := &http.Response{
		StatusCode: http.StatusOK,
		Body:       body,
	}

	transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
		Base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return expectedResponse, nil
		}),
	})

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "body-test"})
	require.NoError(t, err)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/stream", nil)
	require.NoError(t, err)

	response, err := transport.RoundTrip(request)
	require.NoError(t, err)

	// Body must not be wrapped, read, or closed by NewTransport.
	assert.Same(t, expectedResponse, response)
	assert.Same(t, body, response.Body)
	assert.Equal(t, 0, body.reads)
	assert.False(t, body.closed)

	// Parent span can end immediately because the child span already finished before body consumption.
	require.NoError(t, rootSpan.End(observe.SpanStatusOK))

	// Body is still open and readable after both child and parent spans ended.
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	assert.Equal(t, "streamed-payload", string(data))
	require.NoError(t, response.Body.Close())
	assert.True(t, body.closed)

	flushClient(t, client)
	transactions := recorder.Transactions()
	require.Len(t, transactions, 1)
	require.Len(t, transactions[0].Spans, 1)
	assert.Equal(t, observe.SpanStatusOK, transactions[0].Spans[0].Status)
}

func TestNewTransportEndsChildOnPanicAndRethrowsUnchanged(t *testing.T) {
	t.Parallel()

	t.Run("base RoundTrip panics", func(t *testing.T) {
		t.Parallel()

		recorder := observetest.NewServer(t)
		client := recorder.Client(t)

		panicValue := errors.New("transport exploded")
		transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
			Base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				panic(panicValue)
			}),
		})

		ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "panic-roundtrip"})
		require.NoError(t, err)

		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/crash", nil)
		require.NoError(t, err)

		assert.PanicsWithValue(t, panicValue, func() {
			_, _ = transport.RoundTrip(request)
		})

		require.NoError(t, rootSpan.End(observe.SpanStatusInternalError), "parent span must not have a stranded child")
		flushClient(t, client)

		transactions := recorder.Transactions()
		require.Len(t, transactions, 1)
		require.Len(t, transactions[0].Spans, 1)
		assert.Equal(t, observe.SpanStatusInternalError, transactions[0].Spans[0].Status)
	})

	t.Run("Propagate panics", func(t *testing.T) {
		t.Parallel()

		recorder := observetest.NewServer(t)
		client := recorder.Client(t)

		transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
			Base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				t.Fatal("base RoundTrip must not be called when Propagate panics")
				return nil, nil
			}),
			Propagate: func(_ *http.Request) bool {
				panic("policy exploded")
			},
		})

		ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "panic-propagate"})
		require.NoError(t, err)

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/crash", nil)
		require.NoError(t, err)

		assert.PanicsWithValue(t, "policy exploded", func() {
			_, _ = transport.RoundTrip(request)
		})

		require.NoError(t, rootSpan.End(observe.SpanStatusInternalError), "parent span must not have a stranded child")
		flushClient(t, client)

		transactions := recorder.Transactions()
		require.Len(t, transactions, 1)
		require.Len(t, transactions[0].Spans, 1)
		assert.Equal(t, observe.SpanStatusInternalError, transactions[0].Spans[0].Status)
	})
}

func TestNewTransportAllowlistedMethodAndFallback(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
		Base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
		}),
	})

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "methods"})
	require.NoError(t, err)

	// Standard allowlisted method.
	deleteReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, "https://example.invalid/items/1", nil)
	require.NoError(t, err)
	resp, err := transport.RoundTrip(deleteReq)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// Untrusted custom method must fall back to "HTTP" and omit http.request.method.
	customReq, err := http.NewRequestWithContext(ctx, "SECRET-METHOD", "https://example.invalid/items/2", nil)
	require.NoError(t, err)
	resp, err = transport.RoundTrip(customReq)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// Empty method on client request means GET in net/http.
	emptyMethodReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/items/3", nil)
	require.NoError(t, err)
	emptyMethodReq.Method = ""
	resp, err = transport.RoundTrip(emptyMethodReq)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	flushClient(t, client)

	transactions := recorder.Transactions()
	require.Len(t, transactions, 1)
	require.Len(t, transactions[0].Spans, 3)

	assert.Equal(t, "DELETE", transactions[0].Spans[0].Name)
	assert.Equal(t, "DELETE", transactions[0].Spans[0].Attributes["http.request.method"])

	assert.Equal(t, "HTTP", transactions[0].Spans[1].Name)
	_, hasMethod := transactions[0].Spans[1].Attributes["http.request.method"]
	assert.False(t, hasMethod, "non-allowlisted method must not appear in telemetry")

	assert.Equal(t, "GET", transactions[0].Spans[2].Name)
	assert.Equal(t, "GET", transactions[0].Spans[2].Attributes["http.request.method"])
}

func TestNewTransportStartSpanFailureForwardsWithoutTraceparentAndReportsError(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	// Start and immediately end a root span so child StartSpan fails with ErrSpanEnded.
	ctx, endedRoot, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "ended-root"})
	require.NoError(t, err)
	require.NoError(t, endedRoot.End(observe.SpanStatusOK))

	var reported []error
	var seenHeader http.Header
	var seenRequest *http.Request
	expectedResponse := &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}

	transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
		Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			seenRequest = request
			seenHeader = request.Header.Clone()
			return expectedResponse, nil
		}),
		Propagate: func(_ *http.Request) bool { return true },
		OnError: func(sdkErr error) {
			reported = append(reported, sdkErr)
		},
	})

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://internal.invalid/orders", nil)
	require.NoError(t, err)
	request.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	request.Header.Set("X-Keep", "true")

	response, err := transport.RoundTrip(request)
	require.NoError(t, err)
	assert.Same(t, expectedResponse, response)

	require.Len(t, reported, 1)
	assert.ErrorIs(t, reported[0], observe.ErrSpanEnded)
	assert.NotSame(t, request, seenRequest, "failed instrumentation must still clone request")
	assert.Empty(t, seenHeader.Get("traceparent"), "failed instrumentation must strip traceparent from clone")
	assert.Equal(t, "true", seenHeader.Get("X-Keep"))
	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", request.Header.Get("traceparent"),
		"caller request header must not be mutated")
}

func TestNewTransportConcurrentRequestsDoNotMutateOriginalRequest(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	transport := observehttp.NewTransport(client, &observehttp.TransportOptions{
		Base: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			// Verify each outbound clone has its own traceparent and intact custom header.
			assert.NotEmpty(t, request.Header.Get("traceparent"))
			assert.Equal(t, "shared", request.Header.Get("X-Shared"))
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}),
		Propagate: func(_ *http.Request) bool { return true },
	})

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "concurrent"})
	require.NoError(t, err)

	sharedRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://internal.invalid/items", nil)
	require.NoError(t, err)
	sharedRequest.Header.Set("X-Shared", "shared")
	sharedRequest.Header.Set("traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

	const workers = 16
	var waitGroup sync.WaitGroup
	waitGroup.Add(workers)
	for range workers {
		go func() {
			defer waitGroup.Done()
			response, roundTripErr := transport.RoundTrip(sharedRequest)
			assert.NoError(t, roundTripErr)
			if response != nil && response.Body != nil {
				assert.NoError(t, response.Body.Close())
			}
		}()
	}
	waitGroup.Wait()

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	flushClient(t, client)

	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", sharedRequest.Header.Get("traceparent"))
	assert.Equal(t, "shared", sharedRequest.Header.Get("X-Shared"))

	transactions := recorder.Transactions()
	require.Len(t, transactions, 1)
	assert.Len(t, transactions[0].Spans, workers)
}
