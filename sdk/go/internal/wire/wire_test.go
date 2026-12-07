// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testSentAt = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

func TestEncodeEnvelopeFramesItemsWithExplicitLengths(t *testing.T) {
	t.Parallel()

	body, err := EncodeEnvelope(testSentAt, Common{Service: "svc"}, []Record{
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "info", Body: "line one\nline two"}},
		{Kind: KindMetric, Metric: &Metric{Timestamp: testSentAt, Name: "count", Type: "counter", Value: 2, Integral: true}},
		{Kind: KindEvent, Event: &Event{EventID: "abc", Timestamp: testSentAt, Level: "error", ExceptionType: "T", ExceptionValue: "v"}},
	})
	require.NoError(t, err, "EncodeEnvelope")

	lines := strings.SplitN(string(body), "\n", 2)
	var header map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &header), "envelope header")
	assert.Equal(t, "2026-02-03T04:05:06Z", header["sent_at"], "sent_at")
	assert.NotContains(t, header, "event_id", "the envelope header must not pin an event_id")

	// Every item header must carry an explicit length so a payload containing a
	// newline frames correctly.
	rest := body[len(lines[0])+1:]
	var types []string
	for len(rest) > 0 {
		cut := strings.IndexByte(string(rest), '\n')
		require.GreaterOrEqualf(t, cut, 0, "unterminated item header: %q", rest)
		var itemHeader struct {
			Type      string `json:"type"`
			Length    *int   `json:"length"`
			ItemCount *int   `json:"item_count"`
		}
		require.NoErrorf(t, json.Unmarshal(rest[:cut], &itemHeader), "item header %q", rest[:cut])
		require.NotNilf(t, itemHeader.Length, "item %q has no explicit length", itemHeader.Type)
		types = append(types, itemHeader.Type)

		rest = rest[cut+1:]
		require.LessOrEqualf(t, *itemHeader.Length, len(rest),
			"item length %d exceeds the remaining %d bytes", *itemHeader.Length, len(rest))
		var payload map[string]any
		require.NoErrorf(t, json.Unmarshal(rest[:*itemHeader.Length], &payload),
			"item %q payload", itemHeader.Type)
		rest = rest[*itemHeader.Length:]
		if len(rest) > 0 && rest[0] == '\n' {
			rest = rest[1:]
		}
	}

	assert.Equal(t, []string{"trace_metric", "log", "event"}, types,
		"batched items come first, then one item per event and transaction")
}

func TestEncodeEnvelopeCoalescesBatchedItems(t *testing.T) {
	t.Parallel()

	records := []Record{
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "info", Body: "a"}},
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "warn", Body: "b"}},
		{Kind: KindMetric, Metric: &Metric{Timestamp: testSentAt, Name: "m", Type: "gauge", Value: 1}},
	}
	body, err := EncodeEnvelope(testSentAt, Common{}, records)
	require.NoError(t, err, "EncodeEnvelope")

	text := string(body)
	assert.Equal(t, 1, strings.Count(text, `"type":"log"`),
		"the two log records should be coalesced into one item")
	assert.Contains(t, text, `"item_count":2`, "the coalesced log item must declare item_count 2")
	assert.Contains(t, text, "application/vnd.sentry.items.log+json",
		"the log item is missing its batched content type")
	assert.Contains(t, text, "application/vnd.sentry.items.trace-metric+json",
		"the metric item is missing its batched content type")
}

func TestEncodeEnvelopeRejectsEmptyAndMalformedRecords(t *testing.T) {
	t.Parallel()

	_, emptyErr := EncodeEnvelope(testSentAt, Common{}, nil)
	assert.Error(t, emptyErr, "an envelope with no items must be rejected")
	_, missingPayloadErr := EncodeEnvelope(testSentAt, Common{}, []Record{{Kind: KindLog}})
	assert.Error(t, missingPayloadErr, "a log record without a payload must be rejected")
	_, unknownKindErr := EncodeEnvelope(testSentAt, Common{}, []Record{{Kind: Kind(99)}})
	assert.Error(t, unknownKindErr, "an unknown record kind must be rejected")
}

func TestCommonAttributesUseServerRecognizedKeys(t *testing.T) {
	t.Parallel()

	common := Common{Service: "svc", ServerID: "node", Environment: "prod", Release: "v1"}
	attributes := mergeCommonAttributes(nil, common)

	for key, want := range map[string]string{
		"service":            "svc",
		"server_id":          "node",
		"sentry.environment": "prod",
		"sentry.release":     "v1",
	} {
		typed, ok := attributes[key].(map[string]any)
		require.Truef(t, ok, "attribute %q is missing", key)
		assert.Equalf(t, "string", typed["type"], "attribute %q type", key)
		assert.Equalf(t, want, typed["value"], "attribute %q value", key)
	}
}

func TestCommonAttributeAliasesAreNotDuplicated(t *testing.T) {
	t.Parallel()

	common := Common{Service: "configured", Environment: "configured", Release: "configured", ServerID: "configured"}
	attributes := mergeCommonAttributes(map[string]any{
		"service.name": "record",
		"environment":  "record",
		"release":      "record",
		"server.id":    "record",
	}, common)

	for _, canonical := range []string{"service", "sentry.environment", "sentry.release", "server_id"} {
		assert.NotContainsf(t, attributes, canonical,
			"configured value was emitted as %q alongside the record's own alias", canonical)
	}
	assert.Len(t, attributes, 4, "only the record's own aliases should be emitted")
}

func TestCommonTagsAreOverriddenPerRecord(t *testing.T) {
	t.Parallel()

	common := Common{Service: "configured", ServerID: "node", Environment: "prod", Release: "v1"}
	tags := mergeCommonTags(map[string]string{"service": "override"}, common)

	assert.Equal(t, "override", tags["service"], "the record's own tag must win")
	assert.Equal(t, "node", tags["server_id"], "server_id tag")
	assert.Equal(t, "canary", commonOverride(map[string]string{"environment": "canary"}, "prod", "environment"),
		"a record tag must override the common value")
	assert.Equal(t, "prod", commonOverride(nil, "prod", "environment"),
		"the common value is used when the record sets no tag")
}

func TestSeverityNumber(t *testing.T) {
	t.Parallel()

	want := map[string]int{
		"trace": 1, "debug": 5, "info": 9, "warn": 13, "error": 17, "fatal": 21,
		"unknown": 9, "": 9, " ERROR ": 17,
	}
	for level, severity := range want {
		assert.Equalf(t, severity, SeverityNumber(level), "SeverityNumber(%q)", level)
	}
}

func TestCategories(t *testing.T) {
	t.Parallel()

	records := []Record{
		{Kind: KindEvent, Event: &Event{}},
		{Kind: KindLog, Log: &Log{}},
		{Kind: KindLog, Log: &Log{}},
		{Kind: KindTransaction, Transaction: &Transaction{}},
	}
	assert.Equal(t, []string{CategoryLog, CategoryEvent, CategoryTransaction}, Categories(records),
		"categories are reported once each, in a stable order")
}

func TestAuthHeaderAndEnvelopePath(t *testing.T) {
	t.Parallel()

	header := AuthHeader("secret-key", "0.1.0")
	for _, part := range []string{"sentry_version=7", "sentry_client=observe-go/0.1.0", "sentry_key=secret-key"} {
		assert.Containsf(t, header, part, "auth header %q is missing %q", header, part)
	}
	assert.Equal(t, "/api/42/envelope/", EnvelopePath("42"))
	assert.Equal(t, "/api/a%20b/envelope/", EnvelopePath("a b"), "the project ID must be escaped")
}

func TestEncodeTransactionTimestampsAreUnixSeconds(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	end := start.Add(61400 * time.Microsecond)
	payload := encodeTransaction(Transaction{
		EventID: "e", Name: "n", Operation: "op", Status: "ok",
		TraceID: "t", SpanID: "s", Start: start, End: end,
		Spans: []Span{{SpanID: "c", ParentSpanID: "s", Start: start, End: end, Status: "ok"}},
	}, Common{})

	assert.InDelta(t, float64(start.UnixNano())/1e9, payload["start_timestamp"], 0.0001, "start_timestamp")
	assert.InDelta(t, float64(end.UnixNano())/1e9, payload["timestamp"], 0.0001, "timestamp")
	spans, _ := payload["spans"].([]any)
	require.Len(t, spans, 1)
}
