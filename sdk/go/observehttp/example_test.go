// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

// effectivePort returns the explicit port on target, or the default port for
// http (80) and https (443).
func effectivePort(target *url.URL) string {
	if port := target.Port(); port != "" {
		return port
	}
	switch strings.ToLower(target.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

// ExampleNewTransport_trustedInternalServices shows how to allow downstream
// traceparent propagation only to trusted internal services by matching exact
// scheme, hostname, and effective port.
func ExampleNewTransport_trustedInternalServices() {
	client := observe.NewNoop()

	// Allowlist trusted internal origins by exact scheme, hostname, and port
	// so redirects or typos cannot leak traceparent headers to other hosts.
	allowInternal := func(request *http.Request) bool {
		if request.URL == nil {
			return false
		}
		return strings.EqualFold(request.URL.Scheme, "https") &&
			strings.EqualFold(request.URL.Hostname(), "api.internal.example") &&
			effectivePort(request.URL) == "443"
	}

	httpClient := &http.Client{
		Transport: observehttp.NewTransport(client, &observehttp.TransportOptions{
			Propagate: allowInternal,
			OnError:   func(err error) { log.Println("observehttp:", err) },
		}),
	}
	_ = httpClient
}

// ExampleNewTransport_thirdPartyAPI shows how to time calls to a third-party
// API as local http.client child spans while keeping Propagate nil so no
// traceparent header is ever sent to external hosts.
func ExampleNewTransport_thirdPartyAPI() {
	client := observe.NewNoop()

	httpClient := &http.Client{
		Transport: observehttp.NewTransport(client, &observehttp.TransportOptions{
			// Propagate is nil: local http.client spans are recorded, and any
			// traceparent header on an instrumented request is stripped from
			// the outbound clone.
			OnError: func(err error) { log.Println("observehttp:", err) },
		}),
	}
	_ = httpClient
}

// ExampleNewTransport_twoService demonstrates an admin service calling an API
// service instrumented with observehttp.Middleware, linking the API's server
// span to the admin's outbound http.client child span.
func ExampleNewTransport_twoService() {
	recorder := observetest.NewRecorder()
	defer recorder.Close()

	client, err := observe.New(recorder.Config("", ""))
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = client.Shutdown(context.Background()) }()

	// Receiving API service instrumented with observehttp.Middleware.
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /accounts/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	})
	apiServer := httptest.NewServer(observehttp.Middleware(client, nil)(apiMux))
	defer apiServer.Close()

	apiURL, err := url.Parse(apiServer.URL)
	if err != nil {
		log.Fatal(err)
	}

	// Admin service HTTP client propagating traces only to apiServer's exact
	// scheme, hostname, and port.
	adminHTTP := &http.Client{
		Transport: observehttp.NewTransport(client, &observehttp.TransportOptions{
			Base: apiServer.Client().Transport,
			Propagate: func(request *http.Request) bool {
				return request.URL != nil &&
					strings.EqualFold(request.URL.Scheme, apiURL.Scheme) &&
					strings.EqualFold(request.URL.Hostname(), apiURL.Hostname()) &&
					effectivePort(request.URL) == effectivePort(apiURL)
			},
		}),
	}

	ctx, adminSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "admin.sync_account",
		Operation: "http.server",
	})
	if err != nil {
		log.Fatal(err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, apiServer.URL+"/accounts/42", nil)
	if err != nil {
		log.Fatal(err)
	}
	response, err := adminHTTP.Do(request)
	if err != nil {
		log.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()

	if err := adminSpan.End(observe.SpanStatusOK); err != nil {
		log.Fatal(err)
	}
	if err := client.Flush(context.Background()); err != nil {
		log.Fatal(err)
	}

	var adminTx, apiTx observetest.RecordedTransaction
	for _, transaction := range recorder.Transactions() {
		switch transaction.Name {
		case "admin.sync_account":
			adminTx = transaction
		case "GET /accounts/{id}":
			apiTx = transaction
		}
	}

	fmt.Println("same trace:", adminTx.TraceID == apiTx.TraceID)
	fmt.Println("child linked:", len(adminTx.Spans) == 1 && apiTx.ParentSpanID == adminTx.Spans[0].SpanID)
	// Output:
	// same trace: true
	// child linked: true
}
