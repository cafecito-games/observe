// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDecodeClientReportNormalizesDimensionsFailClosed(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{
		ID:         "2",
		Slug:       "game-client",
		PublicKeys: []string{"abcdef0123456789abcdef0123456789"},
	}

	payload := `{"timestamp":"2026-12-11T12:00:00Z","discarded_events":[` +
		`{"reason":"  Sample_Rate  ","category":"\tTransaction\n","quantity":5},` +
		`{"reason":"QUEUE_OVERFLOW","category":"Log_Byte","quantity":4096},` +
		`{"reason":"totally_made_up_reason","category":"error","quantity":2},` +
		`{"reason":"network_error","category":"totally_made_up_category","quantity":3},` +
		`{"reason":"  ","category":"","quantity":1},` +
		`{"reason":"sample_rate","category":"span","quantity":0},` +
		`{"reason":"sample_rate","category":"span","quantity":-4}` +
		`]}`

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"client_report","length":%d}`+"\n", len(payload))
	envelope.WriteString(payload)
	envelope.WriteByte('\n')

	decoded, err := DecodeEnvelope(
		project,
		envelope.Bytes(),
		"identity",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
	)
	require.NoError(t, err)

	assert.Equal(t, []model.ClientReportDiscard{
		{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 5},
		{ProjectID: "2", Reason: "queue_overflow", Category: "log_byte", Quantity: 4096},
		{ProjectID: "2", Reason: "other", Category: "error", Quantity: 2},
		{ProjectID: "2", Reason: "network_error", Category: "other", Quantity: 3},
		{ProjectID: "2", Reason: "other", Category: "other", Quantity: 1},
	}, decoded.ClientReports)
}

func TestIsSafeSpanRoute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		candidate string
		wantSafe  bool
	}{
		{name: "path template with braces", candidate: "/orders/{id}", wantSafe: true},
		{name: "method prefixed template", candidate: "GET /orders/{id}", wantSafe: true},
		{name: "colon parameter template", candidate: "POST /checkout/:cart_id", wantSafe: true},
		{name: "bare HTTP method fallback", candidate: "GET", wantSafe: true},
		{name: "literal overflow sentinel", candidate: config.SpanRouteOverflowValue, wantSafe: true},
		{name: "exact max length boundary", candidate: "/" + strings.Repeat("z", config.SpanRouteMaxLength-1), wantSafe: true},
		{name: "exceeds max length boundary", candidate: "/" + strings.Repeat("z", config.SpanRouteMaxLength), wantSafe: false},
		{name: "empty string", candidate: "", wantSafe: false},
		{name: "whitespace only spaces", candidate: "   ", wantSafe: false},
		{name: "whitespace only tab", candidate: "\t", wantSafe: false},
		{name: "leading whitespace", candidate: " /orders/{id}", wantSafe: false},
		{name: "trailing whitespace", candidate: "/orders/{id} ", wantSafe: false},
		{name: "double internal whitespace", candidate: "GET  /orders/{id}", wantSafe: false},
		{name: "newline control character", candidate: "/orders/{id}\n", wantSafe: false},
		{name: "nul control character", candidate: "/orders/\x00{id}", wantSafe: false},
		{name: "invalid utf-8", candidate: "/orders/\xff", wantSafe: false},
		{name: "raw numeric path segment", candidate: "/orders/8831", wantSafe: false},
		{name: "raw UUID in route", candidate: "/orders/550e8400-e29b-41d4-a716-446655440000", wantSafe: false},
		{name: "raw ULID in route", candidate: "/sessions/01ARZ3NDEKTSV4RRFFQ69G5FAV", wantSafe: false},
		{name: "raw prefixed hex id", candidate: "/mem/0xdeadbeef", wantSafe: false},
		{name: "raw bare hex id", candidate: "/traces/4bf92f3577b34da6a3ce929d0e0e4736", wantSafe: false},
		{name: "raw float number", candidate: "/price/19.99", wantSafe: false},
		{name: "raw https url with text query", candidate: "https://shop.example/search?q=alice", wantSafe: false},
		{name: "raw http url without digits", candidate: "http://shop.example/checkout", wantSafe: false},
		{name: "path with text-only query string", candidate: "/search?q=alice", wantSafe: false},
		{name: "path with url fragment", candidate: "/checkout#summary", wantSafe: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.wantSafe, IsSafeSpanRoute(testCase.candidate))
			// Determinism: repeated calls always yield the same verdict.
			assert.Equal(t, testCase.wantSafe, IsSafeSpanRoute(testCase.candidate))
		})
	}
}

func TestDecodeTransaction_RoutePrecedenceAndFailClosedTable(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{
		ID:         "1",
		Slug:       "api",
		PublicKeys: []string{"abcdef0123456789abcdef0123456789"},
	}

	decodeOneTransaction := func(t *testing.T, txPayload string) model.TransactionRecord {
		t.Helper()
		var envelope bytes.Buffer
		envelope.WriteString(`{"event_id":"11111111111111111111111111111111","sent_at":"2026-12-15T12:00:00Z"}` + "\n")
		fmt.Fprintf(&envelope, `{"type":"transaction","length":%d}`+"\n", len(txPayload))
		envelope.WriteString(txPayload)
		envelope.WriteByte('\n')

		decoded, err := DecodeEnvelope(
			project,
			envelope.Bytes(),
			"identity",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
		)
		require.NoError(t, err)
		require.Len(t, decoded.Transactions, 1)
		return decoded.Transactions[0]
	}

	oversizedRoute := "/" + strings.Repeat("z", config.SpanRouteMaxLength)

	tests := []struct {
		name      string
		payload   string
		wantRoute string
		wantName  string
		wantOp    string
	}{
		{
			name: "http.route wins over tags.route and transaction name",
			payload: `{
				"event_id":"11111111111111111111111111111111",
				"type":"transaction",
				"transaction":"GET /fallback",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/tags/orders","service":"api"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"/orders/{id}"}}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "GET /fallback",
			wantOp:    "http.server",
		},
		{
			name: "tags.route used when http.route absent",
			payload: `{
				"event_id":"11111111111111111111111111111112",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}","service":"api"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "safe transaction name used when http.route and tags.route absent",
			payload: `{
				"event_id":"11111111111111111111111111111113",
				"type":"transaction",
				"transaction":"GET /orders/{id}",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "GET /orders/{id}",
			wantName:  "GET /orders/{id}",
			wantOp:    "http.server",
		},
		{
			name: "raw numeric transaction name rejected and route omitted",
			payload: `{
				"event_id":"11111111111111111111111111111114",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "non-object contexts.trace.data string decodes cleanly and falls through to tags.route",
			payload: `{
				"event_id":"11111111111111111111111111111115",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":"unexpected-string"}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "non-string http.route boolean falls through to tags.route",
			payload: `{
				"event_id":"11111111111111111111111111111116",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":true}}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "UUID in http.route is rejected not normalized and omitted when no safe fallback",
			payload: `{
				"event_id":"11111111111111111111111111111117",
				"type":"transaction",
				"transaction":"/orders/550e8400-e29b-41d4-a716-446655440000",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"/orders/550e8400-e29b-41d4-a716-446655440000"}}}
			}`,
			wantRoute: "",
			wantName:  "/orders/550e8400-e29b-41d4-a716-446655440000",
			wantOp:    "http.server",
		},
		{
			name: "UUID in http.route falls through to safe tags.route",
			payload: `{
				"event_id":"11111111111111111111111111111118",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"/orders/550e8400-e29b-41d4-a716-446655440000"}}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "oversized http.route rejected and falls through to safe tags.route",
			payload: fmt.Sprintf(`{
				"event_id":"11111111111111111111111111111119",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":%q}}}
			}`, oversizedRoute),
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "whitespace-only http.route treated as absent and falls through",
			payload: `{
				"event_id":"11111111111111111111111111111120",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/orders/{id}"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"   "}}}
			}`,
			wantRoute: "/orders/{id}",
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "literal __other__ route accepted verbatim",
			payload: `{
				"event_id":"11111111111111111111111111111121",
				"type":"transaction",
				"transaction":"/orders/8831",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"__other__"}}}
			}`,
			wantRoute: config.SpanRouteOverflowValue,
			wantName:  "/orders/8831",
			wantOp:    "http.server",
		},
		{
			name: "no route found in any source leaves route empty",
			payload: `{
				"event_id":"11111111111111111111111111111122",
				"type":"transaction",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"task.run","status":"ok"}}
			}`,
			wantRoute: "",
			wantName:  "",
			wantOp:    "task.run",
		},
		{
			name: "raw url with text-only query in transaction name rejected and omitted",
			payload: `{
				"event_id":"11111111111111111111111111111123",
				"type":"transaction",
				"transaction":"https://shop.example/search?q=alice",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "",
			wantName:  "https://shop.example/search?q=alice",
			wantOp:    "http.server",
		},
		{
			name: "path with query string in transaction name rejected and omitted",
			payload: `{
				"event_id":"11111111111111111111111111111124",
				"type":"transaction",
				"transaction":"/search?q=alice",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "",
			wantName:  "/search?q=alice",
			wantOp:    "http.server",
		},
		{
			name: "path with url fragment in transaction name rejected and omitted",
			payload: `{
				"event_id":"11111111111111111111111111111125",
				"type":"transaction",
				"transaction":"/checkout#summary",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}}
			}`,
			wantRoute: "",
			wantName:  "/checkout#summary",
			wantOp:    "http.server",
		},
		{
			name: "raw http url in http.route rejected and falls through to safe tags.route",
			payload: `{
				"event_id":"11111111111111111111111111111126",
				"type":"transaction",
				"transaction":"/checkout#summary",
				"start_timestamp":1797336000.0,
				"timestamp":1797336000.120,
				"tags":{"route":"/checkout"},
				"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"http://shop.example/checkout"}}}
			}`,
			wantRoute: "/checkout",
			wantName:  "/checkout#summary",
			wantOp:    "http.server",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			record := decodeOneTransaction(t, testCase.payload)
			assert.Equal(t, testCase.wantRoute, record.Route)
			assert.Equal(t, testCase.wantName, record.Name)
			assert.Equal(t, testCase.wantOp, record.Op)

			// Route must be json:"-" and never appear in serialized API JSON.
			encoded, err := json.Marshal(record)
			require.NoError(t, err)
			var obj map[string]any
			require.NoError(t, json.Unmarshal(encoded, &obj))
			_, hasLowerRoute := obj["route"]
			_, hasUpperRoute := obj["Route"]
			assert.False(t, hasLowerRoute, "TransactionRecord JSON must not expose route")
			assert.False(t, hasUpperRoute, "TransactionRecord JSON must not expose Route")
		})
	}
}

func TestDecodeTransaction_PreservesExistingFieldsAndScrubsBeforeExtraction(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{
		ID:         "1",
		Slug:       "api",
		PublicKeys: []string{"abcdef0123456789abcdef0123456789"},
	}

	txPayload := `{
		"event_id":"22222222222222222222222222222222",
		"type":"transaction",
		"transaction":"GET /orders/{id}",
		"start_timestamp":1797336000.0,
		"timestamp":1797336000.250,
		"environment":"prod",
		"release":"api@1.0.0",
		"tags":{"service":"api","server_id":"node-2","x-forwarded-for":"203.0.113.10","route":"/tags/ignored"},
		"user":{"id":"u-1","ip_address":"203.0.113.10"},
		"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok","data":{"http.route":"/orders/{id}","client_ip":"203.0.113.10"}}},
		"spans":[{"span_id":"cccccccccccccccc","op":"db.query"}]
	}`

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"22222222222222222222222222222222","sent_at":"2026-12-15T12:00:00Z"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"transaction","length":%d}`+"\n", len(txPayload))
	envelope.WriteString(txPayload)
	envelope.WriteByte('\n')

	decoded, err := DecodeEnvelope(
		project,
		envelope.Bytes(),
		"identity",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
	)
	require.NoError(t, err)
	require.Len(t, decoded.Transactions, 1)

	tx := decoded.Transactions[0]
	assert.Equal(t, "22222222222222222222222222222222", tx.EventID)
	assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", tx.TraceID)
	assert.Equal(t, "bbbbbbbbbbbbbbbb", tx.SpanID)
	assert.Equal(t, "1", tx.ProjectID)
	assert.Equal(t, "GET /orders/{id}", tx.Name)
	assert.Equal(t, "/orders/{id}", tx.Route)
	assert.Equal(t, "http.server", tx.Op)
	assert.Equal(t, "ok", tx.Status)
	assert.InDelta(t, 250.0, tx.DurationMs, 0.5)
	assert.Equal(t, "api", tx.Service)
	assert.Equal(t, "node-2", tx.ServerID)
	assert.Equal(t, "prod", tx.Environment)
	assert.Equal(t, "api@1.0.0", tx.Release)
	assert.Equal(t, 1, tx.SpanCount)
	assert.NotContains(t, tx.Tags, "x-forwarded-for")
	assert.NotContains(t, string(tx.RawPayload), "203.0.113.10")
	assert.NotContains(t, string(tx.RawPayload), "client_ip")
}

func TestDecodeTransaction_RealObserveHTTPMiddlewareEnvelope(t *testing.T) {
	t.Parallel()

	const publicKey = "0123456789abcdef0123456789abcdef"
	project := config.ProjectConfig{
		ID:         "1",
		Slug:       "api",
		PublicKeys: []string{publicKey},
	}

	var (
		mu       sync.Mutex
		requests []capturedRequest
	)
	ingestSrv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		requests = append(requests, capturedRequest{
			URL:             request.URL.String(),
			AuthHeader:      request.Header.Get("X-Sentry-Auth"),
			ContentEncoding: request.Header.Get("Content-Encoding"),
			Body:            body,
		})
		mu.Unlock()
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}\n"))
	}))
	defer ingestSrv.Close()

	sdkClient, err := observe.New(observe.Config{
		Endpoint:      ingestSrv.URL,
		ProjectID:     project.ID,
		ProjectKey:    publicKey,
		Service:       "orders-api",
		FlushInterval: 5 * time.Millisecond,
	})
	require.NoError(t, err)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sdkClient.Shutdown(shutdownCtx)
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/orders/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /users/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})

	handler := observehttp.Middleware(sdkClient, nil)(mux)
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/orders/8831", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/users/42", nil))

	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, sdkClient.Flush(flushCtx))

	mu.Lock()
	captured := append([]capturedRequest(nil), requests...)
	mu.Unlock()
	require.NotEmpty(t, captured)

	routesByName := make(map[string]string)
	for _, req := range captured {
		decoded, decodeErr := DecodeEnvelope(
			project,
			req.Body,
			req.ContentEncoding,
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
		)
		require.NoError(t, decodeErr)
		for _, tx := range decoded.Transactions {
			routesByName[tx.Name] = tx.Route
		}
	}

	assert.Equal(t, "/orders/{id}", routesByName["GET /orders/{id}"])
	assert.Equal(t, "GET /users/{id}", routesByName["GET /users/{id}"])
}

func TestDecodeTransaction_ClonesTrimmedRouteBackingBuffer(t *testing.T) {
	t.Parallel()

	// Exercise extractTransactionRoute directly with a trimmed slice backed by
	// a large whitespace-padded string (matching stringifyValue -> TrimSpace).
	padded := strings.Repeat(" ", 64<<10) + "/orders/{id}" + strings.Repeat(" ", 64<<10)
	trimmedTagRoute := strings.TrimSpace(padded)
	require.Equal(t, "/orders/{id}", trimmedTagRoute)
	assert.Same(t, unsafe.StringData(padded[64<<10:]), unsafe.StringData(trimmedTagRoute), "TrimSpace slices the padded backing buffer")

	extractedFromTag := extractTransactionRoute(nil, map[string]string{"route": trimmedTagRoute}, "")
	assert.Equal(t, "/orders/{id}", extractedFromTag)
	assert.NotSame(
		t,
		unsafe.StringData(trimmedTagRoute),
		unsafe.StringData(extractedFromTag),
		"extracted tag route must be cloned off the padded backing buffer",
	)

	extractedFromName := extractTransactionRoute(nil, nil, trimmedTagRoute)
	assert.Equal(t, "/orders/{id}", extractedFromName)
	assert.NotSame(
		t,
		unsafe.StringData(trimmedTagRoute),
		unsafe.StringData(extractedFromName),
		"extracted transaction name route must be cloned off the padded backing buffer",
	)
}
