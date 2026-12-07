// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp

import (
	"net/http"
	"strings"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const defaultOperation = "http.server"

// MiddlewareOptions configures the HTTP server middleware.
type MiddlewareOptions struct {
	// Operation is the span operation name. When empty or whitespace-only, it
	// defaults to "http.server".
	Operation string

	// RouteNamer derives a low-cardinality route or span name for a request
	// after the downstream handler finishes. When nil, or when it returns an
	// empty string, the middleware falls back to request.Pattern (populated by
	// Go 1.22+ http.ServeMux) and then to the HTTP request method.
	RouteNamer func(*http.Request) string

	// Skip reports whether a request should bypass trace extraction and span
	// creation. Returning true forwards the request directly to the next
	// handler.
	Skip func(*http.Request) bool
}

// Middleware returns net/http middleware that extracts an inbound W3C
// traceparent header, starts an Observe server span, captures the response
// status code and bytes written, updates the span name to a low-cardinality
// route after the handler runs, and ends the span.
//
// If client is nil, the returned middleware passes requests through without
// creating spans.
func Middleware(client *observe.Client, options *MiddlewareOptions) func(http.Handler) http.Handler {
	if client == nil {
		return func(next http.Handler) http.Handler {
			return next
		}
	}

	operation := defaultOperation
	var routeNamer func(*http.Request) string
	var skip func(*http.Request) bool
	if options != nil {
		if trimmed := strings.TrimSpace(options.Operation); trimmed != "" {
			operation = trimmed
		}
		routeNamer = options.RouteNamer
		skip = options.Skip
	}

	return func(next http.Handler) http.Handler {
		if next == nil {
			return nil
		}
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if skip != nil && skip(request) {
				next.ServeHTTP(writer, request)
				return
			}

			ctx, _ := observe.ExtractHTTP(request.Context(), request.Header)
			spanCtx, span, err := client.StartSpan(ctx, observe.SpanOptions{
				Name:      fallbackSpanName(request),
				Operation: operation,
			})
			if err != nil {
				next.ServeHTTP(writer, request.WithContext(ctx))
				return
			}

			wrapped := &responseWriter{ResponseWriter: writer}
			tracedRequest := request.WithContext(spanCtx)

			panicked := true
			defer func() {
				statusCode := wrapped.statusCode
				if !wrapped.wroteHeader {
					if panicked {
						statusCode = http.StatusInternalServerError
					} else {
						statusCode = http.StatusOK
					}
				}

				spanName, route := resolveSpanName(tracedRequest, routeNamer)
				if spanName != "" {
					_ = span.SetName(spanName)
				}
				if tracedRequest.Method != "" {
					_ = span.SetAttribute("http.request.method", tracedRequest.Method)
				}
				_ = span.SetAttribute("http.response.status_code", statusCode)
				_ = span.SetAttribute("http.response.body.size", wrapped.bytesWritten)
				if route != "" {
					_ = span.SetAttribute("http.route", route)
				}

				spanStatus := spanStatusFromHTTP(statusCode)
				if panicked {
					spanStatus = observe.SpanStatusInternalError
				}
				_ = span.End(spanStatus)
			}()

			next.ServeHTTP(wrapped, tracedRequest)
			panicked = false
		})
	}
}

func resolveSpanName(request *http.Request, routeNamer func(*http.Request) string) (spanName, route string) {
	if routeNamer != nil {
		if custom := strings.TrimSpace(routeNamer(request)); custom != "" {
			return custom, custom
		}
	}
	if pattern := strings.TrimSpace(request.Pattern); pattern != "" {
		method := strings.TrimSpace(request.Method)
		if method != "" && !strings.HasPrefix(pattern, method+" ") {
			return method + " " + pattern, pattern
		}
		return pattern, pattern
	}
	return fallbackSpanName(request), ""
}

func fallbackSpanName(request *http.Request) string {
	if method := strings.TrimSpace(request.Method); method != "" {
		return method
	}
	return "HTTP"
}

func spanStatusFromHTTP(statusCode int) observe.SpanStatus {
	if statusCode >= http.StatusInternalServerError {
		return observe.SpanStatusInternalError
	}
	return observe.SpanStatusOK
}

type responseWriter struct {
	http.ResponseWriter
	statusCode   int
	wroteHeader  bool
	bytesWritten int64
}

func (w *responseWriter) WriteHeader(statusCode int) {
	if statusCode >= 100 && statusCode <= 199 && statusCode != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(statusCode)
		return
	}
	if w.wroteHeader {
		return
	}
	w.statusCode = statusCode
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *responseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.statusCode = http.StatusOK
		w.wroteHeader = true
	}
	written, err := w.ResponseWriter.Write(data)
	w.bytesWritten += int64(written)
	return written, err
}

func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
