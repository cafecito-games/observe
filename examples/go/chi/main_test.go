// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func flushOrFail(t *testing.T, client *observe.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Flush(ctx); err != nil {
		t.Fatalf("client.Flush: %v", err)
	}
}

func assertNoSecretMarkers(t *testing.T, transactions []observetest.RecordedTransaction, markers ...string) {
	t.Helper()
	for _, transaction := range transactions {
		serialized := fmt.Sprintf("%+v", transaction)
		for _, marker := range markers {
			if strings.Contains(serialized, marker) {
				t.Errorf("recorded transaction %q leaked sensitive marker %q: %s", transaction.Name, marker, serialized)
			}
		}
	}
}

func assertAttributeEqual(t *testing.T, attributes observe.Attributes, key string, want any) {
	t.Helper()
	got, ok := attributes[key]
	if !ok {
		t.Fatalf("missing attribute %q in %v", key, attributes)
	}
	if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", want) {
		t.Errorf("attribute %q = %v (%T), want %v (%T)", key, got, got, want, want)
	}
}

func TestChiRouteGroupingAndChildSpan(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)
	router := newRouter(client)

	markers := []string{
		"acct-secret-alpha",
		"acct-secret-beta",
		"query-secret-alpha",
		"query-secret-beta",
	}

	firstRecorder := httptest.NewRecorder()
	router.ServeHTTP(firstRecorder, httptest.NewRequest(http.MethodGet, "/accounts/acct-secret-alpha?token=query-secret-alpha", nil))
	if firstRecorder.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want %d", firstRecorder.Code, http.StatusOK)
	}

	secondRecorder := httptest.NewRecorder()
	router.ServeHTTP(secondRecorder, httptest.NewRequest(http.MethodGet, "/accounts/acct-secret-beta?token=query-secret-beta", nil))
	if secondRecorder.Code != http.StatusOK {
		t.Fatalf("second request status = %d, want %d", secondRecorder.Code, http.StatusOK)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 2 {
		t.Fatalf("recorded %d transactions, want 2", len(transactions))
	}

	assertNoSecretMarkers(t, transactions, markers...)

	if transactions[0].Name != "/accounts/{id}" || transactions[1].Name != "/accounts/{id}" {
		t.Fatalf("transaction names = %q and %q, want both %q", transactions[0].Name, transactions[1].Name, "/accounts/{id}")
	}
	if transactions[0].Attributes["http.route"] != "/accounts/{id}" || transactions[1].Attributes["http.route"] != "/accounts/{id}" {
		t.Fatalf("http.route values = %v and %v, want both %q", transactions[0].Attributes["http.route"], transactions[1].Attributes["http.route"], "/accounts/{id}")
	}

	for index, transaction := range transactions {
		if transaction.Operation != "http.server" {
			t.Errorf("tx[%d].Operation = %q, want %q", index, transaction.Operation, "http.server")
		}
		if transaction.Status != observe.SpanStatusOK {
			t.Errorf("tx[%d].Status = %q, want %q", index, transaction.Status, observe.SpanStatusOK)
		}
		if len(transaction.TraceID) != 32 {
			t.Errorf("tx[%d].TraceID = %q, want 32-char trace ID", index, transaction.TraceID)
		}
		if len(transaction.SpanID) != 16 {
			t.Errorf("tx[%d].SpanID = %q, want 16-char span ID", index, transaction.SpanID)
		}
		assertAttributeEqual(t, transaction.Attributes, "http.request.method", http.MethodGet)
		assertAttributeEqual(t, transaction.Attributes, "http.response.status_code", http.StatusOK)
		assertAttributeEqual(t, transaction.Attributes, "http.route", "/accounts/{id}")

		if len(transaction.Spans) != 1 {
			t.Fatalf("tx[%d] has %d child spans, want 1", index, len(transaction.Spans))
		}
		child := transaction.Spans[0]
		if child.Name != "accounts.load" {
			t.Errorf("tx[%d] child name = %q, want %q", index, child.Name, "accounts.load")
		}
		if child.Operation != "db.query" {
			t.Errorf("tx[%d] child op = %q, want %q", index, child.Operation, "db.query")
		}
		if child.Status != observe.SpanStatusOK {
			t.Errorf("tx[%d] child status = %q, want %q", index, child.Status, observe.SpanStatusOK)
		}
		if child.ParentSpanID != transaction.SpanID {
			t.Errorf("tx[%d] child ParentSpanID = %q, want root SpanID %q", index, child.ParentSpanID, transaction.SpanID)
		}
		assertAttributeEqual(t, child.Attributes, "db.system", "sqlite")
	}

	if transactions[0].TraceID == transactions[1].TraceID {
		t.Errorf("independent requests unexpectedly shared trace ID %q", transactions[0].TraceID)
	}
}

func TestChiNestedMountGroupingAndInboundTracePropagation(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)
	router := newRouter(client)

	markers := []string{
		"nested-secret-101",
		"nested-secret-202",
		"nested-query-101",
		"nested-query-202",
	}

	inboundTraceID := "4bf92f3577b34da6a3ce929d0e0e4736"
	inboundParentSpanID := "00f067aa0ba902b7"

	firstRequest := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/nested-secret-101?debug=nested-query-101", nil)
	firstRequest.Header.Set("traceparent", "00-"+inboundTraceID+"-"+inboundParentSpanID+"-01")
	firstRecorder := httptest.NewRecorder()
	router.ServeHTTP(firstRecorder, firstRequest)
	if firstRecorder.Code != http.StatusOK {
		t.Fatalf("first nested request status = %d, want %d", firstRecorder.Code, http.StatusOK)
	}

	secondRequest := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/nested-secret-202?debug=nested-query-202", nil)
	secondRecorder := httptest.NewRecorder()
	router.ServeHTTP(secondRecorder, secondRequest)
	if secondRecorder.Code != http.StatusOK {
		t.Fatalf("second nested request status = %d, want %d", secondRecorder.Code, http.StatusOK)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 2 {
		t.Fatalf("recorded %d transactions, want 2", len(transactions))
	}

	assertNoSecretMarkers(t, transactions, markers...)

	for index, transaction := range transactions {
		if transaction.Name != "/api/v1/accounts/{id}" {
			t.Errorf("tx[%d].Name = %q, want %q", index, transaction.Name, "/api/v1/accounts/{id}")
		}
		assertAttributeEqual(t, transaction.Attributes, "http.route", "/api/v1/accounts/{id}")
		assertAttributeEqual(t, transaction.Attributes, "http.request.method", http.MethodGet)
		assertAttributeEqual(t, transaction.Attributes, "http.response.status_code", http.StatusOK)
		if len(transaction.Spans) != 1 {
			t.Fatalf("tx[%d] has %d child spans, want 1", index, len(transaction.Spans))
		}
		if transaction.Spans[0].ParentSpanID != transaction.SpanID {
			t.Errorf("tx[%d] child ParentSpanID = %q, want %q", index, transaction.Spans[0].ParentSpanID, transaction.SpanID)
		}
	}

	if transactions[0].TraceID != inboundTraceID {
		t.Errorf("first tx TraceID = %q, want inbound %q", transactions[0].TraceID, inboundTraceID)
	}
	if transactions[0].ParentSpanID != inboundParentSpanID {
		t.Errorf("first tx ParentSpanID = %q, want inbound %q", transactions[0].ParentSpanID, inboundParentSpanID)
	}
}

func TestChiUnmatchedRoutes404And405FallbackToMethod(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)
	router := newRouter(client)

	markers := []string{
		"missing-secret-path",
		"missing-secret-query",
		"nested-missing-secret",
		"nested-missing-query",
		"method-not-allowed-secret",
		"method-not-allowed-query",
	}

	notFoundRecorder := httptest.NewRecorder()
	router.ServeHTTP(notFoundRecorder, httptest.NewRequest(http.MethodGet, "/missing/missing-secret-path?api_key=missing-secret-query", nil))
	if notFoundRecorder.Code != http.StatusNotFound {
		t.Fatalf("404 status = %d, want %d", notFoundRecorder.Code, http.StatusNotFound)
	}

	topMethodNotAllowedRecorder := httptest.NewRecorder()
	router.ServeHTTP(topMethodNotAllowedRecorder, httptest.NewRequest(http.MethodDelete, "/accounts/top-405-secret?api_key=top-405-query", nil))
	if topMethodNotAllowedRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("top-level 405 status = %d, want %d", topMethodNotAllowedRecorder.Code, http.StatusMethodNotAllowed)
	}

	nestedNotFoundRecorder := httptest.NewRecorder()
	router.ServeHTTP(nestedNotFoundRecorder, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/nested-missing-secret/unknown?api_key=nested-missing-query", nil))
	if nestedNotFoundRecorder.Code != http.StatusNotFound {
		t.Fatalf("nested 404 status = %d, want %d", nestedNotFoundRecorder.Code, http.StatusNotFound)
	}

	methodNotAllowedRecorder := httptest.NewRecorder()
	router.ServeHTTP(methodNotAllowedRecorder, httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/method-not-allowed-secret?api_key=method-not-allowed-query", nil))
	if methodNotAllowedRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("405 status = %d, want %d", methodNotAllowedRecorder.Code, http.StatusMethodNotAllowed)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 4 {
		t.Fatalf("recorded %d transactions, want 4", len(transactions))
	}

	assertNoSecretMarkers(t, transactions, append(markers, "top-405-secret", "top-405-query")...)

	// Top-level 404: method-only fallback, no http.route.
	if transactions[0].Name != http.MethodGet {
		t.Errorf("404 tx Name = %q, want %q", transactions[0].Name, http.MethodGet)
	}
	assertAttributeEqual(t, transactions[0].Attributes, "http.request.method", http.MethodGet)
	assertAttributeEqual(t, transactions[0].Attributes, "http.response.status_code", http.StatusNotFound)
	if route, hasRoute := transactions[0].Attributes["http.route"]; hasRoute {
		t.Errorf("404 tx unexpectedly set http.route = %v", route)
	}

	// Top-level 405: method-only fallback, no http.route.
	if transactions[1].Name != http.MethodDelete {
		t.Errorf("top-level 405 tx Name = %q, want %q", transactions[1].Name, http.MethodDelete)
	}
	assertAttributeEqual(t, transactions[1].Attributes, "http.request.method", http.MethodDelete)
	assertAttributeEqual(t, transactions[1].Attributes, "http.response.status_code", http.StatusMethodNotAllowed)
	if route, hasRoute := transactions[1].Attributes["http.route"]; hasRoute {
		t.Errorf("top-level 405 tx unexpectedly set http.route = %v", route)
	}

	// Nested mounted 404: Chi resolves the low-cardinality mount wildcard, never the raw path.
	if transactions[2].Name != "/api/v1/accounts/*" {
		t.Errorf("nested 404 tx Name = %q, want %q", transactions[2].Name, "/api/v1/accounts/*")
	}
	assertAttributeEqual(t, transactions[2].Attributes, "http.route", "/api/v1/accounts/*")
	assertAttributeEqual(t, transactions[2].Attributes, "http.request.method", http.MethodGet)
	assertAttributeEqual(t, transactions[2].Attributes, "http.response.status_code", http.StatusNotFound)

	// Nested mounted 405: Chi resolves the low-cardinality mount wildcard, never the raw path.
	if transactions[3].Name != "/api/v1/accounts/*" {
		t.Errorf("nested 405 tx Name = %q, want %q", transactions[3].Name, "/api/v1/accounts/*")
	}
	assertAttributeEqual(t, transactions[3].Attributes, "http.route", "/api/v1/accounts/*")
	assertAttributeEqual(t, transactions[3].Attributes, "http.request.method", http.MethodDelete)
	assertAttributeEqual(t, transactions[3].Attributes, "http.response.status_code", http.StatusMethodNotAllowed)
}

func TestChiSkipHealthCheck(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)
	router := newRouter(client)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want %d", recorder.Code, http.StatusOK)
	}

	flushOrFail(t, client)

	if transactions := ingestServer.Transactions(); len(transactions) != 0 {
		t.Fatalf("recorded %d transactions for skipped /healthz, want 0", len(transactions))
	}
}

func TestChiRecoveredPanicRecords500AndRouteTemplate(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)
	router := newRouter(client)

	markers := []string{
		"panic-secret-id",
		"panic-secret-query",
	}

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/panic-secret-id/panic?token=panic-secret-query", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 1 {
		t.Fatalf("recorded %d transactions, want 1", len(transactions))
	}

	assertNoSecretMarkers(t, transactions, markers...)

	transaction := transactions[0]
	if transaction.Name != "/api/v1/accounts/{id}/panic" {
		t.Errorf("panic tx Name = %q, want %q", transaction.Name, "/api/v1/accounts/{id}/panic")
	}
	if transaction.Status != observe.SpanStatusInternalError {
		t.Errorf("panic tx Status = %q, want %q", transaction.Status, observe.SpanStatusInternalError)
	}
	assertAttributeEqual(t, transaction.Attributes, "http.route", "/api/v1/accounts/{id}/panic")
	assertAttributeEqual(t, transaction.Attributes, "http.request.method", http.MethodGet)
	assertAttributeEqual(t, transaction.Attributes, "http.response.status_code", http.StatusInternalServerError)
}

func TestChiRouteNamerHandlesAbsentRouteContext(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)

	handler := observehttp.Middleware(client, &observehttp.MiddlewareOptions{
		RouteNamer: chiRouteNamer,
	})(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))

	markers := []string{
		"bare-secret-path",
		"bare-secret-query",
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/bare/bare-secret-path?secret=bare-secret-query", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("bare handler status = %d, want %d", recorder.Code, http.StatusOK)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 1 {
		t.Fatalf("recorded %d transactions, want 1", len(transactions))
	}

	assertNoSecretMarkers(t, transactions, markers...)

	if transactions[0].Name != http.MethodPost {
		t.Errorf("bare handler tx Name = %q, want %q", transactions[0].Name, http.MethodPost)
	}
	if route, hasRoute := transactions[0].Attributes["http.route"]; hasRoute {
		t.Errorf("bare handler tx unexpectedly set http.route = %v", route)
	}
}

func TestChiHandlerChildSpanTraceIDAndParentRelationship(t *testing.T) {
	t.Parallel()

	ingestServer := observetest.NewServer(t)
	client := ingestServer.Client(t)

	var (
		capturedServerTraceID string
		capturedServerSpanID  string
		capturedChildTraceID  string
		capturedChildSpanID   string
	)

	router := chi.NewRouter()
	router.Use(observehttp.Middleware(client, &observehttp.MiddlewareOptions{
		RouteNamer: chiRouteNamer,
	}))
	router.Get("/orders/{id}", func(writer http.ResponseWriter, request *http.Request) {
		serverSpan, ok := observe.SpanFromContext(request.Context())
		if !ok || serverSpan == nil {
			t.Error("expected active server span in handler context")
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		capturedServerTraceID = serverSpan.TraceID()
		capturedServerSpanID = serverSpan.SpanID()

		_, childSpan, err := client.StartSpan(request.Context(), observe.SpanOptions{
			Name:      "orders.lookup",
			Operation: "db.query",
		})
		if err != nil {
			t.Errorf("StartSpan: %v", err)
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		capturedChildTraceID = childSpan.TraceID()
		capturedChildSpanID = childSpan.SpanID()
		if err := childSpan.End(observe.SpanStatusOK); err != nil {
			t.Errorf("childSpan.End: %v", err)
		}

		writer.WriteHeader(http.StatusOK)
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/orders/order-secret-42?coupon=secret-coupon", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}

	flushOrFail(t, client)

	transactions := ingestServer.Transactions()
	if len(transactions) != 1 {
		t.Fatalf("recorded %d transactions, want 1", len(transactions))
	}
	assertNoSecretMarkers(t, transactions, "order-secret-42", "secret-coupon")

	transaction := transactions[0]
	if capturedServerTraceID == "" || capturedChildTraceID == "" {
		t.Fatalf("expected non-empty trace IDs, got server=%q child=%q", capturedServerTraceID, capturedChildTraceID)
	}
	if capturedChildTraceID != capturedServerTraceID {
		t.Errorf("child TraceID = %q, want server TraceID %q", capturedChildTraceID, capturedServerTraceID)
	}
	if transaction.TraceID != capturedServerTraceID {
		t.Errorf("recorded tx TraceID = %q, want %q", transaction.TraceID, capturedServerTraceID)
	}
	if transaction.SpanID != capturedServerSpanID {
		t.Errorf("recorded tx SpanID = %q, want %q", transaction.SpanID, capturedServerSpanID)
	}
	if len(transaction.Spans) != 1 {
		t.Fatalf("recorded %d child spans, want 1", len(transaction.Spans))
	}
	child := transaction.Spans[0]
	if child.SpanID != capturedChildSpanID {
		t.Errorf("recorded child SpanID = %q, want %q", child.SpanID, capturedChildSpanID)
	}
	if child.ParentSpanID != transaction.SpanID {
		t.Errorf("recorded child ParentSpanID = %q, want root SpanID %q", child.ParentSpanID, transaction.SpanID)
	}
}
