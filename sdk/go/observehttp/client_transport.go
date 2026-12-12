// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const (
	clientOperation   = "http.client"
	traceparentHeader = "traceparent"
)

// TransportOptions configures the outbound HTTP client transport returned by
// NewTransport.
type TransportOptions struct {
	// Base is the underlying http.RoundTripper used to execute requests.
	// When nil, http.DefaultTransport is used.
	//
	// Ordering: NewTransport clones and sanitizes each instrumented request
	// before calling Base.RoundTrip with the child span context. Place
	// NewTransport outside a retrying transport to time the logical call as
	// one span, or inside a retrying transport to time each attempt
	// separately. Do not pass WrapTransport as Base: WrapTransport
	// unconditionally injects traceparent from the child context and would
	// bypass Propagate on denied destinations.
	Base http.RoundTripper

	// Propagate reports whether the child span's W3C traceparent header should
	// be injected onto the outbound request. It is evaluated once per round
	// trip, including every redirect hop initiated by http.Client.
	//
	// When nil, downstream propagation is disabled. Whenever Propagate is nil
	// or returns false on an instrumented request, any traceparent header
	// (including one inherited across a redirect) is removed from the outbound
	// clone without mutating the caller's request.
	//
	// Match trusted internal destinations by exact scheme, hostname, and
	// effective port rather than substring or suffix checks.
	Propagate func(*http.Request) bool

	// OnError receives non-fatal SDK instrumentation errors such as child span
	// start, traceparent injection, attribute, or span end failures. SDK
	// failures are diagnostic only and never alter the HTTP response or error
	// returned by Base.
	OnError func(error)
}

// NewTransport returns an http.RoundTripper that records one http.client child
// span for each outbound round trip when the request context carries an active
// local Observe span.
//
// Timings: the child span starts before Base.RoundTrip and ends as soon as
// Base.RoundTrip returns response headers or an error, before the caller
// consumes the response body. NewTransport never wraps, reads, or closes
// Response.Body, and preserves Base's response and error values unchanged.
//
// Fail-closed behavior:
//   - If client is nil or a no-op client, or if request.Context() carries no
//     local Observe span, the request is delegated to Base unchanged without
//     creating a root span or modifying headers.
//   - On an instrumented request, the request is cloned before any header
//     changes so the caller's request and headers are never mutated.
//   - If Propagate is nil or returns false, any traceparent header is removed
//     from the outbound clone.
//   - If Propagate returns true, the outbound clone's traceparent header is
//     replaced once with the child span's identity via observe.InjectHTTP.
//   - If starting the child span or injecting traceparent fails, the SDK error
//     is reported to OnError and the outbound clone is forwarded without
//     traceparent.
//
// HTTP 4xx/5xx responses and transport errors map to SpanStatusInternalError;
// context cancellation and timeouts map to SpanStatusCanceled and
// SpanStatusDeadlineExceeded. Panics end the child span with
// SpanStatusInternalError and are rethrown unchanged.
func NewTransport(client *observe.Client, options *TransportOptions) http.RoundTripper {
	var base http.RoundTripper
	var propagate func(*http.Request) bool
	var onError func(error)
	if options != nil {
		base = options.Base
		propagate = options.Propagate
		onError = options.OnError
	}
	if base == nil {
		base = http.DefaultTransport
	}
	if client == nil {
		return base
	}
	return &clientTransport{
		client:    client,
		base:      base,
		propagate: propagate,
		onError:   onError,
		inject:    observe.InjectHTTP,
	}
}

type clientTransport struct {
	client    *observe.Client
	base      http.RoundTripper
	propagate func(*http.Request) bool
	onError   func(error)
	inject    func(context.Context, http.Header) error
}

func (t *clientTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil {
		return t.base.RoundTrip(request)
	}
	ctx := request.Context()
	if _, hasLocalParent := observe.SpanFromContext(ctx); !hasLocalParent {
		return t.base.RoundTrip(request)
	}

	spanName, methodAttr, hasMethod := allowlistedHTTPMethod(request.Method)
	var attributes observe.Attributes
	if hasMethod {
		attributes = observe.Attributes{
			"http.request.method": methodAttr,
		}
	}

	childCtx, childSpan, startErr := t.client.StartSpan(ctx, observe.SpanOptions{
		Name:       spanName,
		Operation:  clientOperation,
		Attributes: attributes,
	})
	if startErr != nil {
		t.reportError(startErr)
		cloned := cloneRequestWithoutTraceparent(request, ctx)
		return t.base.RoundTrip(cloned)
	}
	if childSpan == nil {
		// No-op client: delegate unchanged without modifying headers.
		return t.base.RoundTrip(request)
	}

	panicked := true
	var response *http.Response
	var roundTripErr error
	defer func() {
		var status observe.SpanStatus
		switch {
		case panicked:
			status = observe.SpanStatusInternalError
		case roundTripErr != nil:
			if response != nil && response.StatusCode > 0 {
				if attrErr := childSpan.SetAttribute("http.response.status_code", response.StatusCode); attrErr != nil {
					t.reportError(attrErr)
				}
			}
			status = spanStatusForError(childCtx, roundTripErr)
		default:
			if response != nil && response.StatusCode > 0 {
				if attrErr := childSpan.SetAttribute("http.response.status_code", response.StatusCode); attrErr != nil {
					t.reportError(attrErr)
				}
			}
			if response != nil && response.StatusCode >= http.StatusBadRequest {
				status = observe.SpanStatusInternalError
			} else {
				status = observe.SpanStatusOK
			}
		}
		if endErr := childSpan.End(status); endErr != nil {
			t.reportError(endErr)
		}
	}()

	cloned := cloneRequestWithoutTraceparent(request, childCtx)

	if t.propagate != nil && t.propagate(cloned) {
		deleteTraceparent(cloned.Header)
		if injectErr := t.inject(childCtx, cloned.Header); injectErr != nil {
			deleteTraceparent(cloned.Header)
			t.reportError(injectErr)
		}
	} else {
		deleteTraceparent(cloned.Header)
	}

	response, roundTripErr = t.base.RoundTrip(cloned)
	panicked = false
	return response, roundTripErr
}

func (t *clientTransport) reportError(err error) {
	if err != nil && t.onError != nil {
		t.onError(err)
	}
}

func allowlistedHTTPMethod(method string) (spanName, attr string, ok bool) {
	if method == "" {
		return http.MethodGet, http.MethodGet, true
	}
	switch method {
	case http.MethodGet,
		http.MethodHead,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodConnect,
		http.MethodOptions,
		http.MethodTrace:
		return method, method, true
	default:
		return "HTTP", "", false
	}
}

func cloneRequestWithoutTraceparent(request *http.Request, ctx context.Context) *http.Request {
	cloned := request.Clone(ctx)
	if cloned.Header == nil {
		cloned.Header = make(http.Header)
	}
	deleteTraceparent(cloned.Header)
	return cloned
}

func deleteTraceparent(header http.Header) {
	for key := range header {
		if strings.EqualFold(key, traceparentHeader) {
			delete(header, key)
		}
	}
}

func spanStatusForError(ctx context.Context, err error) observe.SpanStatus {
	if errors.Is(err, context.DeadlineExceeded) {
		return observe.SpanStatusDeadlineExceeded
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return observe.SpanStatusDeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return observe.SpanStatusCanceled
	}
	if ctx != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return observe.SpanStatusDeadlineExceeded
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return observe.SpanStatusCanceled
		}
	}
	return observe.SpanStatusInternalError
}
