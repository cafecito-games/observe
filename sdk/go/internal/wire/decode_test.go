// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wire

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEnvelopePath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		path   string
		wantID string
		wantOK bool
	}{
		{name: "simple", path: "/api/1/envelope/", wantID: "1", wantOK: true},
		{name: "escaped", path: "/api/a%20b/envelope/", wantID: "a b", wantOK: true},
		{name: "prefixed", path: "/telemetry/api/42/envelope/", wantID: "42", wantOK: true},
		{name: "empty id", path: "/api//envelope/", wantOK: false},
		{name: "extra segment", path: "/api/1/2/envelope/", wantOK: false},
		{name: "wrong suffix", path: "/api/1/store/", wantOK: false},
		{name: "missing api", path: "/1/envelope/", wantOK: false},
		{name: "invalid escape", path: "/api/%ZZ/envelope/", wantOK: false},
		{name: "escaped slash", path: "/api/a%2Fb/envelope/", wantOK: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			gotID, gotOK := ParseEnvelopePath(testCase.path)
			assert.Equal(t, testCase.wantOK, gotOK)
			assert.Equal(t, testCase.wantID, gotID)
		})
	}
}

func TestParseAuthKey(t *testing.T) {
	t.Parallel()

	header := AuthHeader("secret-key", "0.1.0")
	key, ok := ParseAuthKey(header)
	assert.True(t, ok)
	assert.Equal(t, "secret-key", key)

	_, ok = ParseAuthKey("")
	assert.False(t, ok)

	_, ok = ParseAuthKey("Bearer token")
	assert.False(t, ok)

	_, ok = ParseAuthKey("Sentry sentry_version=7")
	assert.False(t, ok)

	_, ok = ParseAuthKey("Sentry sentry_key=")
	assert.False(t, ok)
}

func TestDecodeEnvelopeRoundTrip(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 2, 3, 4, 5, 6, 125000000, time.UTC)
	end := start.Add(250 * time.Millisecond)
	common := Common{
		Service:     "checkout",
		ServerID:    "node-1",
		Environment: "prod",
		Release:     "v1.2.3",
	}

	records := []Record{
		{
			Kind: KindMetric,
			Metric: &Metric{
				Name:      "orders.created",
				Type:      "counter",
				Unit:      "item",
				Value:     3,
				Integral:  true,
				Timestamp: start,
				TraceID:   "0123456789abcdef0123456789abcdef",
				SpanID:    "0123456789abcdef",
				Attributes: map[string]any{
					"region":  "us-east",
					"retries": int64(2),
					"ratio":   0.75,
					"cached":  true,
				},
			},
		},
		{
			Kind: KindLog,
			Log: &Log{
				Timestamp: start,
				Level:     "warn",
				Body:      "line one\nline two",
				TraceID:   "0123456789abcdef0123456789abcdef",
				SpanID:    "0123456789abcdef",
				Attributes: map[string]any{
					"attempt": int64(4),
					"ok":      false,
				},
			},
		},
		{
			Kind: KindEvent,
			Event: &Event{
				EventID:        "fedcba9876543210fedcba9876543210",
				Timestamp:      start,
				Level:          "error",
				ExceptionType:  "*errors.errorString",
				ExceptionValue: "boom",
				Frames: []Frame{
					{
						Module:   "example.com/app",
						Function: "Handle",
						File:     "handler.go",
						Line:     42,
						InApp:    true,
					},
				},
				Tags:    map[string]string{"route": "/checkout"},
				UserID:  "user-7",
				TraceID: "0123456789abcdef0123456789abcdef",
				SpanID:  "0123456789abcdef",
			},
		},
		{
			Kind: KindTransaction,
			Transaction: &Transaction{
				EventID:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Name:         "POST /checkout",
				Operation:    "http.server",
				Status:       "ok",
				TraceID:      "0123456789abcdef0123456789abcdef",
				SpanID:       "1111111111111111",
				ParentSpanID: "2222222222222222",
				Start:        start,
				End:          end,
				Tags:         map[string]string{"tier": "web"},
				Attributes: map[string]any{
					"http.status_code": int64(200),
					"http.duration":    12.5,
					"http.cached":      true,
				},
				Spans: []Span{
					{
						SpanID:       "3333333333333333",
						ParentSpanID: "1111111111111111",
						Name:         "SELECT orders",
						Operation:    "db.query",
						Status:       "ok",
						Start:        start.Add(10 * time.Millisecond),
						End:          start.Add(40 * time.Millisecond),
						Attributes: map[string]any{
							"db.rows": int64(5),
						},
					},
				},
			},
		},
	}

	body, err := EncodeEnvelope(testSentAt, common, records)
	require.NoError(t, err)

	decoded, err := DecodeEnvelope(body)
	require.NoError(t, err)
	assert.Equal(t, testSentAt, decoded.SentAt)

	require.Len(t, decoded.Metrics, 1)
	metric := decoded.Metrics[0]
	assert.Equal(t, "orders.created", metric.Name)
	assert.Equal(t, "counter", metric.Type)
	assert.Equal(t, "item", metric.Unit)
	assert.Equal(t, float64(3), metric.Value)
	assert.True(t, metric.Integral)
	assert.Equal(t, start, metric.Timestamp)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", metric.TraceID)
	assert.Equal(t, "0123456789abcdef", metric.SpanID)
	assert.Equal(t, "us-east", metric.Attributes["region"])
	assert.Equal(t, int64(2), metric.Attributes["retries"])
	assert.Equal(t, 0.75, metric.Attributes["ratio"])
	assert.Equal(t, true, metric.Attributes["cached"])
	assert.Equal(t, "checkout", metric.Attributes["service"])
	assert.Equal(t, "node-1", metric.Attributes["server_id"])
	assert.Equal(t, "prod", metric.Attributes["sentry.environment"])
	assert.Equal(t, "v1.2.3", metric.Attributes["sentry.release"])

	require.Len(t, decoded.Logs, 1)
	logRecord := decoded.Logs[0]
	assert.Equal(t, start, logRecord.Timestamp)
	assert.Equal(t, "warn", logRecord.Level)
	assert.Equal(t, "line one\nline two", logRecord.Body)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", logRecord.TraceID)
	assert.Equal(t, "0123456789abcdef", logRecord.SpanID)
	assert.Equal(t, int64(4), logRecord.Attributes["attempt"])
	assert.Equal(t, false, logRecord.Attributes["ok"])
	assert.Equal(t, "checkout", logRecord.Attributes["service"])

	require.Len(t, decoded.Events, 1)
	event := decoded.Events[0]
	assert.Equal(t, "fedcba9876543210fedcba9876543210", event.EventID)
	assert.Equal(t, start, event.Timestamp)
	assert.Equal(t, "error", event.Level)
	assert.Equal(t, "*errors.errorString", event.ExceptionType)
	assert.Equal(t, "boom", event.ExceptionValue)
	assert.Equal(t, "user-7", event.UserID)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", event.TraceID)
	assert.Equal(t, "0123456789abcdef", event.SpanID)
	assert.Equal(t, "/checkout", event.Tags["route"])
	assert.Equal(t, "checkout", event.Tags["service"])
	require.Len(t, event.Frames, 1)
	assert.Equal(t, Frame{
		Module:   "example.com/app",
		Function: "Handle",
		File:     "handler.go",
		Line:     42,
		InApp:    true,
	}, event.Frames[0])

	require.Len(t, decoded.Transactions, 1)
	transaction := decoded.Transactions[0]
	assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", transaction.EventID)
	assert.Equal(t, "POST /checkout", transaction.Name)
	assert.Equal(t, "http.server", transaction.Operation)
	assert.Equal(t, "ok", transaction.Status)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", transaction.TraceID)
	assert.Equal(t, "1111111111111111", transaction.SpanID)
	assert.Equal(t, "2222222222222222", transaction.ParentSpanID)
	assert.WithinDuration(t, start, transaction.Start, time.Millisecond)
	assert.WithinDuration(t, end, transaction.End, time.Millisecond)
	assert.Equal(t, "web", transaction.Tags["tier"])
	assert.Equal(t, "checkout", transaction.Tags["service"])
	assert.Equal(t, int64(200), transaction.Attributes["http.status_code"])
	assert.Equal(t, 12.5, transaction.Attributes["http.duration"])
	assert.Equal(t, true, transaction.Attributes["http.cached"])

	require.Len(t, transaction.Spans, 1)
	child := transaction.Spans[0]
	assert.Equal(t, "3333333333333333", child.SpanID)
	assert.Equal(t, "1111111111111111", child.ParentSpanID)
	assert.Equal(t, "SELECT orders", child.Name)
	assert.Equal(t, "db.query", child.Operation)
	assert.Equal(t, "ok", child.Status)
	assert.WithinDuration(t, start.Add(10*time.Millisecond), child.Start, time.Millisecond)
	assert.WithinDuration(t, start.Add(40*time.Millisecond), child.End, time.Millisecond)
	assert.Equal(t, int64(5), child.Attributes["db.rows"])
}

func TestDecodeEnvelopeRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{name: "empty", body: ""},
		{name: "no newline", body: `{"sent_at":"2026-02-03T04:05:06Z"}`},
		{name: "bad header json", body: "{bad\n"},
		{name: "unterminated item header", body: "{}\n{\"type\":\"log\"}"},
		{name: "length exceeds body", body: "{}\n{\"type\":\"log\",\"length\":99}\n{}\n"},
		{name: "invalid item json", body: "{}\n{\"type\":\"log\",\"length\":4}\n{bad\n"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeEnvelope([]byte(testCase.body))
			assert.Error(t, err)
		})
	}
}
