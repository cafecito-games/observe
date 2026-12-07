// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var testSentAt = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

func TestEncodeEnvelopeFramesItemsWithExplicitLengths(t *testing.T) {
	t.Parallel()

	body, err := EncodeEnvelope(testSentAt, Common{Service: "svc"}, []Record{
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "info", Body: "line one\nline two"}},
		{Kind: KindMetric, Metric: &Metric{Timestamp: testSentAt, Name: "count", Type: "counter", Value: 2, Integral: true}},
		{Kind: KindEvent, Event: &Event{EventID: "abc", Timestamp: testSentAt, Level: "error", ExceptionType: "T", ExceptionValue: "v"}},
	})
	if err != nil {
		t.Fatalf("EncodeEnvelope: %v", err)
	}

	lines := strings.SplitN(string(body), "\n", 2)
	var header map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("envelope header: %v", err)
	}
	if header["sent_at"] != "2026-02-03T04:05:06Z" {
		t.Errorf("sent_at = %v", header["sent_at"])
	}
	if _, present := header["event_id"]; present {
		t.Error("the envelope header must not pin an event_id")
	}

	// Every item header must carry an explicit length so a payload containing a
	// newline frames correctly.
	rest := body[len(lines[0])+1:]
	var types []string
	for len(rest) > 0 {
		cut := strings.IndexByte(string(rest), '\n')
		if cut < 0 {
			t.Fatalf("unterminated item header: %q", rest)
		}
		var itemHeader struct {
			Type      string `json:"type"`
			Length    *int   `json:"length"`
			ItemCount *int   `json:"item_count"`
		}
		if err := json.Unmarshal(rest[:cut], &itemHeader); err != nil {
			t.Fatalf("item header %q: %v", rest[:cut], err)
		}
		if itemHeader.Length == nil {
			t.Fatalf("item %q has no explicit length", itemHeader.Type)
		}
		types = append(types, itemHeader.Type)

		rest = rest[cut+1:]
		if *itemHeader.Length > len(rest) {
			t.Fatalf("item length %d exceeds the remaining %d bytes", *itemHeader.Length, len(rest))
		}
		var payload map[string]any
		if err := json.Unmarshal(rest[:*itemHeader.Length], &payload); err != nil {
			t.Fatalf("item %q payload: %v", itemHeader.Type, err)
		}
		rest = rest[*itemHeader.Length:]
		if len(rest) > 0 && rest[0] == '\n' {
			rest = rest[1:]
		}
	}

	want := []string{"trace_metric", "log", "event"}
	if len(types) != len(want) {
		t.Fatalf("item types = %v, want %v", types, want)
	}
	for index := range want {
		if types[index] != want[index] {
			t.Errorf("item %d type = %q, want %q", index, types[index], want[index])
		}
	}
}

func TestEncodeEnvelopeCoalescesBatchedItems(t *testing.T) {
	t.Parallel()

	records := []Record{
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "info", Body: "a"}},
		{Kind: KindLog, Log: &Log{Timestamp: testSentAt, Level: "warn", Body: "b"}},
		{Kind: KindMetric, Metric: &Metric{Timestamp: testSentAt, Name: "m", Type: "gauge", Value: 1}},
	}
	body, err := EncodeEnvelope(testSentAt, Common{}, records)
	if err != nil {
		t.Fatalf("EncodeEnvelope: %v", err)
	}

	text := string(body)
	if count := strings.Count(text, `"type":"log"`); count != 1 {
		t.Errorf("found %d log items, want the two records coalesced into 1", count)
	}
	if !strings.Contains(text, `"item_count":2`) {
		t.Error("the coalesced log item does not declare item_count 2")
	}
	if !strings.Contains(text, "application/vnd.sentry.items.log+json") {
		t.Error("the log item is missing its batched content type")
	}
	if !strings.Contains(text, "application/vnd.sentry.items.trace-metric+json") {
		t.Error("the metric item is missing its batched content type")
	}
}

func TestEncodeEnvelopeRejectsEmptyAndMalformedRecords(t *testing.T) {
	t.Parallel()

	if _, err := EncodeEnvelope(testSentAt, Common{}, nil); err == nil {
		t.Error("expected an error for an envelope with no items")
	}
	if _, err := EncodeEnvelope(testSentAt, Common{}, []Record{{Kind: KindLog}}); err == nil {
		t.Error("expected an error for a log record without a payload")
	}
	if _, err := EncodeEnvelope(testSentAt, Common{}, []Record{{Kind: Kind(99)}}); err == nil {
		t.Error("expected an error for an unknown record kind")
	}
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
		if !ok {
			t.Fatalf("attribute %q is missing", key)
		}
		if typed["type"] != "string" || typed["value"] != want {
			t.Errorf("attribute %q = %v, want string %q", key, typed, want)
		}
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
		if _, present := attributes[canonical]; present {
			t.Errorf("configured value was emitted as %q alongside the record's own alias", canonical)
		}
	}
	if len(attributes) != 4 {
		t.Errorf("attribute count = %d, want 4", len(attributes))
	}
}

func TestCommonTagsAreOverriddenPerRecord(t *testing.T) {
	t.Parallel()

	common := Common{Service: "configured", ServerID: "node", Environment: "prod", Release: "v1"}
	tags := mergeCommonTags(map[string]string{"service": "override"}, common)

	if tags["service"] != "override" {
		t.Errorf("service tag = %q, want the record's override", tags["service"])
	}
	if tags["server_id"] != "node" {
		t.Errorf("server_id tag = %q", tags["server_id"])
	}
	if got := commonOverride(map[string]string{"environment": "canary"}, "prod", "environment"); got != "canary" {
		t.Errorf("commonOverride = %q, want canary", got)
	}
	if got := commonOverride(nil, "prod", "environment"); got != "prod" {
		t.Errorf("commonOverride = %q, want prod", got)
	}
}

func TestSeverityNumber(t *testing.T) {
	t.Parallel()

	want := map[string]int{
		"trace": 1, "debug": 5, "info": 9, "warn": 13, "error": 17, "fatal": 21,
		"unknown": 9, "": 9, " ERROR ": 17,
	}
	for level, severity := range want {
		if got := SeverityNumber(level); got != severity {
			t.Errorf("SeverityNumber(%q) = %d, want %d", level, got, severity)
		}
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
	got := Categories(records)
	want := []string{CategoryLog, CategoryEvent, CategoryTransaction}
	if len(got) != len(want) {
		t.Fatalf("Categories = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("Categories[%d] = %q, want %q", index, got[index], want[index])
		}
	}
}

func TestAuthHeaderAndEnvelopePath(t *testing.T) {
	t.Parallel()

	header := AuthHeader("secret-key", "0.1.0")
	for _, part := range []string{"sentry_version=7", "sentry_client=observe-go/0.1.0", "sentry_key=secret-key"} {
		if !strings.Contains(header, part) {
			t.Errorf("auth header %q is missing %q", header, part)
		}
	}
	if got := EnvelopePath("42"); got != "/api/42/envelope/" {
		t.Errorf("EnvelopePath = %q", got)
	}
	if got := EnvelopePath("a b"); got != "/api/a%20b/envelope/" {
		t.Errorf("EnvelopePath = %q, want the ID escaped", got)
	}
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

	if got := payload["start_timestamp"]; got != float64(start.UnixNano())/1e9 {
		t.Errorf("start_timestamp = %v", got)
	}
	if got := payload["timestamp"]; got != float64(end.UnixNano())/1e9 {
		t.Errorf("timestamp = %v", got)
	}
	spans, _ := payload["spans"].([]any)
	if len(spans) != 1 {
		t.Fatalf("spans = %v", spans)
	}
}
