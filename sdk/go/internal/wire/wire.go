// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package wire is the single place in the SDK that knows the compatibility
// transport's envelope framing, item names, typed attribute shapes,
// authentication header, and content types.
//
// Nothing else in the SDK may encode or name wire-level concepts. The public
// observe package feeds neutral record values into this package and never
// reimplements a mapping that lives here.
package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"strings"
	"time"
)

// EnvelopeContentType is the media type of an encoded envelope body.
const EnvelopeContentType = "application/x-sentry-envelope"

// AuthHeaderName is the HTTP header carrying the project's ingestion key.
const AuthHeaderName = "X-Sentry-Auth"

// ClientIdentifier names this SDK in the authentication header.
const ClientIdentifier = "observe-go"

// Kind identifies which envelope item a record is encoded into.
type Kind int

// The record kinds the compatibility transport accepts.
const (
	KindMetric Kind = iota + 1
	KindLog
	KindEvent
	KindTransaction
)

// Rate-limit categories reported by the ingest server for each kind.
const (
	CategoryMetric      = "metric_bucket"
	CategoryLog         = "log_item"
	CategoryEvent       = "error"
	CategoryTransaction = "transaction"
)

// Common holds the configured values shared by every record the client emits.
type Common struct {
	Service     string
	ServerID    string
	Environment string
	Release     string
}

// Frame is one stack frame, ordered bottom-to-top by the encoder's caller.
type Frame struct {
	Module   string
	Function string
	File     string
	Line     int
	InApp    bool
}

// Metric is one metric sample awaiting delivery.
type Metric struct {
	Name       string
	Type       string
	Unit       string
	Value      float64
	Integral   bool
	Timestamp  time.Time
	TraceID    string
	SpanID     string
	Attributes map[string]any
}

// Log is one structured log record awaiting delivery.
type Log struct {
	Timestamp  time.Time
	Level      string
	Body       string
	TraceID    string
	SpanID     string
	Attributes map[string]any
}

// Event is one captured error awaiting delivery.
type Event struct {
	EventID        string
	Timestamp      time.Time
	Level          string
	ExceptionType  string
	ExceptionValue string
	Frames         []Frame
	Tags           map[string]string
	UserID         string
	TraceID        string
	SpanID         string
}

// Span is a completed child span carried inside a transaction.
type Span struct {
	SpanID       string
	ParentSpanID string
	Name         string
	Operation    string
	Status       string
	Start        time.Time
	End          time.Time
	Attributes   map[string]any
}

// Transaction is one completed root span awaiting delivery.
type Transaction struct {
	EventID      string
	Name         string
	Operation    string
	Status       string
	TraceID      string
	SpanID       string
	ParentSpanID string
	Start        time.Time
	End          time.Time
	Tags         map[string]string
	Attributes   map[string]any
	Spans        []Span
}

// Record is one accepted telemetry record. Exactly one payload pointer is set,
// selected by Kind.
type Record struct {
	Kind        Kind
	Metric      *Metric
	Log         *Log
	Event       *Event
	Transaction *Transaction
}

// Category returns the rate-limit category the record belongs to.
func (r Record) Category() string {
	switch r.Kind {
	case KindMetric:
		return CategoryMetric
	case KindLog:
		return CategoryLog
	case KindEvent:
		return CategoryEvent
	case KindTransaction:
		return CategoryTransaction
	default:
		return ""
	}
}

// Categories returns the distinct rate-limit categories present in records,
// in a stable order.
func Categories(records []Record) []string {
	var categories []string
	for _, candidate := range []string{CategoryMetric, CategoryLog, CategoryEvent, CategoryTransaction} {
		for _, record := range records {
			if record.Category() == candidate {
				categories = append(categories, candidate)
				break
			}
		}
	}
	return categories
}

// AuthHeader returns the value of the authentication header for a project key.
// The caller must never place the result in an error, log, or callback.
func AuthHeader(projectKey, sdkVersion string) string {
	return fmt.Sprintf(
		"Sentry sentry_version=7, sentry_client=%s/%s, sentry_key=%s",
		ClientIdentifier, sdkVersion, projectKey,
	)
}

// EnvelopePath returns the ingest path for a project, escaping the project ID.
func EnvelopePath(projectID string) string {
	return "/api/" + url.PathEscape(projectID) + "/envelope/"
}

// EncodeEnvelope serializes records into one envelope body. Metric and log
// records are coalesced into a single batched item each; every event and
// transaction becomes its own item. The returned bytes are immutable and must
// be reused verbatim across retries of the same delivery attempt.
func EncodeEnvelope(sentAt time.Time, common Common, records []Record) ([]byte, error) {
	var metrics []any
	var logs []any
	var items []envelopeItem

	for _, record := range records {
		switch record.Kind {
		case KindMetric:
			if record.Metric == nil {
				return nil, fmt.Errorf("wire: metric record without payload")
			}
			metrics = append(metrics, encodeMetric(*record.Metric, common))
		case KindLog:
			if record.Log == nil {
				return nil, fmt.Errorf("wire: log record without payload")
			}
			logs = append(logs, encodeLog(*record.Log, common))
		case KindEvent:
			if record.Event == nil {
				return nil, fmt.Errorf("wire: event record without payload")
			}
			payload, err := json.Marshal(encodeEvent(*record.Event, common))
			if err != nil {
				return nil, fmt.Errorf("wire: marshal event: %w", err)
			}
			items = append(items, envelopeItem{
				header:  map[string]any{"type": "event"},
				payload: payload,
			})
		case KindTransaction:
			if record.Transaction == nil {
				return nil, fmt.Errorf("wire: transaction record without payload")
			}
			payload, err := json.Marshal(encodeTransaction(*record.Transaction, common))
			if err != nil {
				return nil, fmt.Errorf("wire: marshal transaction: %w", err)
			}
			items = append(items, envelopeItem{
				header:  map[string]any{"type": "transaction"},
				payload: payload,
			})
		default:
			return nil, fmt.Errorf("wire: unknown record kind %d", record.Kind)
		}
	}

	var batched []envelopeItem
	if len(metrics) > 0 {
		payload, err := json.Marshal(map[string]any{"items": metrics})
		if err != nil {
			return nil, fmt.Errorf("wire: marshal metrics: %w", err)
		}
		batched = append(batched, envelopeItem{
			header: map[string]any{
				"type":         "trace_metric",
				"item_count":   len(metrics),
				"content_type": "application/vnd.sentry.items.trace-metric+json",
			},
			payload: payload,
		})
	}
	if len(logs) > 0 {
		payload, err := json.Marshal(map[string]any{"items": logs})
		if err != nil {
			return nil, fmt.Errorf("wire: marshal logs: %w", err)
		}
		batched = append(batched, envelopeItem{
			header: map[string]any{
				"type":         "log",
				"item_count":   len(logs),
				"content_type": "application/vnd.sentry.items.log+json",
			},
			payload: payload,
		})
	}
	items = append(batched, items...)

	if len(items) == 0 {
		return nil, fmt.Errorf("wire: no items to encode")
	}

	var buffer bytes.Buffer
	header, err := json.Marshal(map[string]any{
		"sent_at": sentAt.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return nil, fmt.Errorf("wire: marshal envelope header: %w", err)
	}
	buffer.Write(header)
	buffer.WriteByte('\n')

	for _, item := range items {
		itemHeader := make(map[string]any, len(item.header)+1)
		maps.Copy(itemHeader, item.header)
		itemHeader["length"] = len(item.payload)
		encodedHeader, marshalErr := json.Marshal(itemHeader)
		if marshalErr != nil {
			return nil, fmt.Errorf("wire: marshal item header: %w", marshalErr)
		}
		buffer.Write(encodedHeader)
		buffer.WriteByte('\n')
		buffer.Write(item.payload)
		buffer.WriteByte('\n')
	}

	return buffer.Bytes(), nil
}

type envelopeItem struct {
	header  map[string]any
	payload []byte
}

func encodeMetric(metric Metric, common Common) map[string]any {
	attributes := mergeCommonAttributes(metric.Attributes, common)
	item := map[string]any{
		"timestamp":  metric.Timestamp.UTC().Format(time.RFC3339Nano),
		"type":       metric.Type,
		"name":       metric.Name,
		"attributes": attributes,
	}
	if metric.Integral {
		item["value"] = int64(math.Round(metric.Value))
	} else {
		item["value"] = metric.Value
	}
	if metric.Unit != "" {
		item["unit"] = metric.Unit
	}
	if metric.TraceID != "" {
		item["trace_id"] = metric.TraceID
	}
	if metric.SpanID != "" {
		item["span_id"] = metric.SpanID
	}
	return item
}

func encodeLog(record Log, common Common) map[string]any {
	attributes := mergeCommonAttributes(record.Attributes, common)
	item := map[string]any{
		"timestamp":       record.Timestamp.UTC().Format(time.RFC3339Nano),
		"level":           record.Level,
		"severity_number": SeverityNumber(record.Level),
		"body":            record.Body,
		"attributes":      attributes,
	}
	if record.TraceID != "" {
		item["trace_id"] = record.TraceID
	}
	if record.SpanID != "" {
		item["span_id"] = record.SpanID
	}
	return item
}

func encodeEvent(event Event, common Common) map[string]any {
	payload := map[string]any{
		"event_id":  event.EventID,
		"timestamp": event.Timestamp.UTC().Format(time.RFC3339Nano),
		"level":     event.Level,
		"platform":  "go",
		"tags":      mergeCommonTags(event.Tags, common),
	}
	if environment := commonOverride(event.Tags, common.Environment, "environment"); environment != "" {
		payload["environment"] = environment
	}
	if release := commonOverride(event.Tags, common.Release, "release"); release != "" {
		payload["release"] = release
	}
	if event.UserID != "" {
		payload["user"] = map[string]any{"id": event.UserID}
	}
	if event.TraceID != "" {
		trace := map[string]any{"trace_id": event.TraceID}
		if event.SpanID != "" {
			trace["span_id"] = event.SpanID
		}
		payload["contexts"] = map[string]any{"trace": trace}
	}

	exception := map[string]any{
		"type":  event.ExceptionType,
		"value": event.ExceptionValue,
	}
	if len(event.Frames) > 0 {
		exception["stacktrace"] = map[string]any{"frames": encodeFrames(event.Frames)}
	}
	payload["exception"] = map[string]any{"values": []any{exception}}

	return payload
}

func encodeFrames(frames []Frame) []any {
	encoded := make([]any, 0, len(frames))
	for _, frame := range frames {
		entry := map[string]any{
			"function": frame.Function,
			"in_app":   frame.InApp,
		}
		if frame.Module != "" {
			entry["module"] = frame.Module
		}
		if frame.File != "" {
			entry["filename"] = frame.File
			entry["abs_path"] = frame.File
		}
		if frame.Line > 0 {
			entry["lineno"] = frame.Line
		}
		encoded = append(encoded, entry)
	}
	return encoded
}

func encodeTransaction(transaction Transaction, common Common) map[string]any {
	trace := map[string]any{
		"trace_id": transaction.TraceID,
		"span_id":  transaction.SpanID,
	}
	if transaction.ParentSpanID != "" {
		trace["parent_span_id"] = transaction.ParentSpanID
	}
	if transaction.Operation != "" {
		trace["op"] = transaction.Operation
	}
	if transaction.Status != "" {
		trace["status"] = transaction.Status
	}
	if len(transaction.Attributes) > 0 {
		trace["data"] = plainAttributes(transaction.Attributes)
	}

	payload := map[string]any{
		"event_id":        transaction.EventID,
		"type":            "transaction",
		"transaction":     transaction.Name,
		"platform":        "go",
		"start_timestamp": unixSeconds(transaction.Start),
		"timestamp":       unixSeconds(transaction.End),
		"tags":            mergeCommonTags(transaction.Tags, common),
		"contexts":        map[string]any{"trace": trace},
		"spans":           encodeSpans(transaction.Spans),
	}
	if environment := commonOverride(transaction.Tags, common.Environment, "environment"); environment != "" {
		payload["environment"] = environment
	}
	if release := commonOverride(transaction.Tags, common.Release, "release"); release != "" {
		payload["release"] = release
	}
	return payload
}

func encodeSpans(spans []Span) []any {
	encoded := make([]any, 0, len(spans))
	for _, span := range spans {
		entry := map[string]any{
			"span_id":         span.SpanID,
			"parent_span_id":  span.ParentSpanID,
			"start_timestamp": unixSeconds(span.Start),
			"timestamp":       unixSeconds(span.End),
		}
		if span.Operation != "" {
			entry["op"] = span.Operation
		}
		if span.Name != "" {
			entry["description"] = span.Name
		}
		if span.Status != "" {
			entry["status"] = span.Status
		}
		if len(span.Attributes) > 0 {
			entry["data"] = plainAttributes(span.Attributes)
		}
		encoded = append(encoded, entry)
	}
	return encoded
}

func unixSeconds(moment time.Time) float64 {
	return float64(moment.UTC().UnixNano()) / 1e9
}

// mergeCommonAttributes renders typed attributes for a metric or log item. The
// configured common value is emitted only when the record itself supplies none
// of the keys the server recognizes for that semantic field.
func mergeCommonAttributes(recordAttributes map[string]any, common Common) map[string]any {
	attributes := make(map[string]any, len(recordAttributes)+4)

	for _, field := range commonAttributeFields(common) {
		if hasAnyKey(recordAttributes, field.aliases) || field.value == "" {
			continue
		}
		attributes[field.canonical] = typedAttribute(field.value)
	}
	for key, value := range recordAttributes {
		attributes[key] = typedAttribute(value)
	}
	return attributes
}

type commonAttributeField struct {
	canonical string
	aliases   []string
	value     string
}

// commonAttributeFields lists the semantic metric/log attributes the server
// promotes to columns, with every key it recognizes for each.
func commonAttributeFields(common Common) []commonAttributeField {
	return []commonAttributeField{
		{canonical: "service", aliases: []string{"service", "service.name", "sentry.service"}, value: common.Service},
		{canonical: "server_id", aliases: []string{"server_id", "server.id"}, value: common.ServerID},
		{canonical: "sentry.environment", aliases: []string{"environment", "sentry.environment"}, value: common.Environment},
		{canonical: "sentry.release", aliases: []string{"release", "sentry.release"}, value: common.Release},
	}
}

func mergeCommonTags(recordTags map[string]string, common Common) map[string]string {
	tags := make(map[string]string, len(recordTags)+4)
	if common.Service != "" {
		tags["service"] = common.Service
	}
	if common.ServerID != "" {
		tags["server_id"] = common.ServerID
	}
	if common.Environment != "" {
		tags["environment"] = common.Environment
	}
	if common.Release != "" {
		tags["release"] = common.Release
	}
	maps.Copy(tags, recordTags)
	return tags
}

// commonOverride returns the value a top-level event field should carry: the
// record's own tag when it sets one, otherwise the configured common value.
func commonOverride(recordTags map[string]string, commonValue, key string) string {
	if tagValue, ok := recordTags[key]; ok {
		return tagValue
	}
	return commonValue
}

func hasAnyKey(attributes map[string]any, keys []string) bool {
	for _, key := range keys {
		if _, ok := attributes[key]; ok {
			return true
		}
	}
	return false
}

// typedAttribute wraps a validated scalar in the server's typed attribute shape.
func typedAttribute(value any) map[string]any {
	switch typed := value.(type) {
	case bool:
		return map[string]any{"type": "boolean", "value": typed}
	case int64:
		return map[string]any{"type": "integer", "value": typed}
	case float64:
		return map[string]any{"type": "double", "value": typed}
	case string:
		return map[string]any{"type": "string", "value": typed}
	default:
		return map[string]any{"type": "string", "value": fmt.Sprint(typed)}
	}
}

// plainAttributes renders span data, which the server stores as raw JSON rather
// than as typed attributes.
func plainAttributes(attributes map[string]any) map[string]any {
	plain := make(map[string]any, len(attributes))
	maps.Copy(plain, attributes)
	return plain
}

// SeverityNumber maps a validated log level to the server's severity scale.
func SeverityNumber(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace":
		return 1
	case "debug":
		return 5
	case "info":
		return 9
	case "warn":
		return 13
	case "error":
		return 17
	case "fatal":
		return 21
	default:
		return 9
	}
}
