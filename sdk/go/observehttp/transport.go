// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package observehttp provides lightweight net/http instrumentation helpers
// for the Observe Go SDK.
//
// NewTransport instruments outbound HTTP requests with timed http.client child
// spans and explicit per-destination W3C traceparent propagation control.
// WrapTransport injects W3C traceparent headers onto outbound HTTP requests
// without creating spans or mutating caller-owned requests. Middleware extracts
// inbound traceparent headers, starts an http.server root span, records
// response status and size, and updates the span name with a low-cardinality
// route after the handler runs.
package observehttp

import (
	"net/http"

	observe "github.com/cafecito-games/observe/sdk/go"
)

// WrapTransport returns an http.RoundTripper that injects the active Observe
// span's W3C traceparent header onto each outbound request before forwarding
// it to base.
//
// If base is nil, http.DefaultTransport is used. Each request is cloned before
// headers are written so the caller's request and headers are never mutated.
// Requests whose context carries no active span are forwarded unchanged.
func WrapTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &transport{base: base}
}

type transport struct {
	base http.RoundTripper
}

func (t *transport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil {
		return t.base.RoundTrip(request)
	}
	cloned := request.Clone(request.Context())
	if cloned.Header == nil {
		cloned.Header = make(http.Header)
	}
	_ = observe.InjectHTTP(cloned.Context(), cloned.Header)
	return t.base.RoundTrip(cloned)
}
