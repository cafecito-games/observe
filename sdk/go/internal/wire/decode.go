// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

// DecodedEnvelope holds the telemetry records decoded from one envelope body.
type DecodedEnvelope struct {
	SentAt       time.Time
	Metrics      []Metric
	Logs         []Log
	Events       []Event
	Transactions []Transaction
}

// ParseEnvelopePath extracts the project ID from an ingest request path
// produced by EnvelopePath, allowing an optional reverse-proxy prefix.
func ParseEnvelopePath(escapedPath string) (string, bool) {
	const prefix = "/api/"
	const suffix = "/envelope/"

	if !strings.HasSuffix(escapedPath, suffix) {
		return "", false
	}
	trimmed := strings.TrimSuffix(escapedPath, suffix)
	apiIndex := strings.LastIndex(trimmed, prefix)
	if apiIndex < 0 {
		return "", false
	}
	encodedID := trimmed[apiIndex+len(prefix):]
	if encodedID == "" || strings.Contains(encodedID, "/") {
		return "", false
	}
	projectID, err := url.PathUnescape(encodedID)
	if err != nil || projectID == "" || strings.Contains(projectID, "/") {
		return "", false
	}
	return projectID, true
}

// ParseAuthKey extracts the project ingestion key from an authentication header
// produced by AuthHeader.
func ParseAuthKey(headerValue string) (string, bool) {
	trimmed := strings.TrimSpace(headerValue)
	if !strings.HasPrefix(trimmed, "Sentry ") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "Sentry "))
	for part := range strings.SplitSeq(rest, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) == "sentry_key" {
			cleaned := strings.TrimSpace(value)
			if cleaned != "" {
				return cleaned, true
			}
		}
	}
	return "", false
}

// DecodeEnvelope parses an encoded envelope body back into typed records.
func DecodeEnvelope(body []byte) (DecodedEnvelope, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return DecodedEnvelope{}, fmt.Errorf("wire: empty envelope body")
	}

	headerLine, rest, ok := cutLine(body)
	if !ok {
		return DecodedEnvelope{}, fmt.Errorf("wire: missing envelope header newline")
	}

	var envelopeHeader struct {
		SentAt string `json:"sent_at"`
	}
	if err := json.Unmarshal(headerLine, &envelopeHeader); err != nil {
		return DecodedEnvelope{}, fmt.Errorf("wire: decode envelope header: %w", err)
	}

	var decoded DecodedEnvelope
	if envelopeHeader.SentAt != "" {
		sentAt, err := time.Parse(time.RFC3339Nano, envelopeHeader.SentAt)
		if err != nil {
			return DecodedEnvelope{}, fmt.Errorf("wire: parse envelope sent_at: %w", err)
		}
		decoded.SentAt = sentAt.UTC()
	}

	for len(bytes.TrimSpace(rest)) > 0 {
		itemHeaderLine, afterHeader, hasNewline := cutLine(rest)
		if !hasNewline {
			return DecodedEnvelope{}, fmt.Errorf("wire: unterminated item header")
		}

		var itemHeader struct {
			Type   string `json:"type"`
			Length *int   `json:"length"`
		}
		if err := json.Unmarshal(itemHeaderLine, &itemHeader); err != nil {
			return DecodedEnvelope{}, fmt.Errorf("wire: decode item header: %w", err)
		}

		var payload []byte
		if itemHeader.Length != nil {
			length := *itemHeader.Length
			if length < 0 || length > len(afterHeader) {
				return DecodedEnvelope{}, fmt.Errorf("wire: item %q length %d exceeds remaining %d bytes", itemHeader.Type, length, len(afterHeader))
			}
			payload = afterHeader[:length]
			rest = trimLeadingNewline(afterHeader[length:])
		} else {
			payload, rest, _ = cutLine(afterHeader)
		}

		switch itemHeader.Type {
		case "trace_metric":
			metrics, err := decodeMetricBatch(payload)
			if err != nil {
				return DecodedEnvelope{}, err
			}
			decoded.Metrics = append(decoded.Metrics, metrics...)
		case "log":
			logs, err := decodeLogBatch(payload)
			if err != nil {
				return DecodedEnvelope{}, err
			}
			decoded.Logs = append(decoded.Logs, logs...)
		case "event":
			event, err := decodeEventPayload(payload)
			if err != nil {
				return DecodedEnvelope{}, err
			}
			decoded.Events = append(decoded.Events, event)
		case "transaction":
			transaction, err := decodeTransactionPayload(payload)
			if err != nil {
				return DecodedEnvelope{}, err
			}
			decoded.Transactions = append(decoded.Transactions, transaction)
		}
	}

	return decoded, nil
}

func cutLine(data []byte) (line, rest []byte, found bool) {
	before, after, ok := bytes.Cut(data, []byte{'\n'})
	return bytes.TrimSuffix(before, []byte{'\r'}), after, ok
}

func trimLeadingNewline(data []byte) []byte {
	if len(data) > 0 && data[0] == '\r' {
		data = data[1:]
	}
	if len(data) > 0 && data[0] == '\n' {
		data = data[1:]
	}
	return data
}

type rawTypedAttribute struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

func decodeMetricBatch(payload []byte) ([]Metric, error) {
	var batch struct {
		Items []struct {
			Timestamp  json.RawMessage              `json:"timestamp"`
			Type       string                       `json:"type"`
			Name       string                       `json:"name"`
			Unit       string                       `json:"unit"`
			Value      json.Number                  `json:"value"`
			TraceID    string                       `json:"trace_id"`
			SpanID     string                       `json:"span_id"`
			Attributes map[string]rawTypedAttribute `json:"attributes"`
		} `json:"items"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&batch); err != nil {
		return nil, fmt.Errorf("wire: decode metric batch: %w", err)
	}

	metrics := make([]Metric, 0, len(batch.Items))
	for _, item := range batch.Items {
		timestamp, err := parseTimestamp(item.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("wire: decode metric %q timestamp: %w", item.Name, err)
		}
		value, err := item.Value.Float64()
		if err != nil {
			return nil, fmt.Errorf("wire: decode metric %q value: %w", item.Name, err)
		}
		attributes, err := decodeTypedAttributes(item.Attributes)
		if err != nil {
			return nil, fmt.Errorf("wire: decode metric %q attributes: %w", item.Name, err)
		}
		integral := item.Type == "counter" || (!strings.ContainsAny(string(item.Value), ".eE") && value == math.Trunc(value))
		metrics = append(metrics, Metric{
			Name:       item.Name,
			Type:       item.Type,
			Unit:       item.Unit,
			Value:      value,
			Integral:   integral,
			Timestamp:  timestamp,
			TraceID:    item.TraceID,
			SpanID:     item.SpanID,
			Attributes: attributes,
		})
	}
	return metrics, nil
}

func decodeLogBatch(payload []byte) ([]Log, error) {
	var batch struct {
		Items []struct {
			Timestamp  json.RawMessage              `json:"timestamp"`
			Level      string                       `json:"level"`
			Body       string                       `json:"body"`
			TraceID    string                       `json:"trace_id"`
			SpanID     string                       `json:"span_id"`
			Attributes map[string]rawTypedAttribute `json:"attributes"`
		} `json:"items"`
	}
	if err := json.Unmarshal(payload, &batch); err != nil {
		return nil, fmt.Errorf("wire: decode log batch: %w", err)
	}

	logs := make([]Log, 0, len(batch.Items))
	for _, item := range batch.Items {
		timestamp, err := parseTimestamp(item.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("wire: decode log timestamp: %w", err)
		}
		attributes, err := decodeTypedAttributes(item.Attributes)
		if err != nil {
			return nil, fmt.Errorf("wire: decode log attributes: %w", err)
		}
		logs = append(logs, Log{
			Timestamp:  timestamp,
			Level:      item.Level,
			Body:       item.Body,
			TraceID:    item.TraceID,
			SpanID:     item.SpanID,
			Attributes: attributes,
		})
	}
	return logs, nil
}

func decodeEventPayload(payload []byte) (Event, error) {
	var raw struct {
		EventID   string            `json:"event_id"`
		Timestamp json.RawMessage   `json:"timestamp"`
		Level     string            `json:"level"`
		Tags      map[string]string `json:"tags"`
		User      *struct {
			ID string `json:"id"`
		} `json:"user"`
		Contexts *struct {
			Trace *struct {
				TraceID string `json:"trace_id"`
				SpanID  string `json:"span_id"`
			} `json:"trace"`
		} `json:"contexts"`
		Exception *struct {
			Values []struct {
				Type       string `json:"type"`
				Value      string `json:"value"`
				Stacktrace *struct {
					Frames []struct {
						Module   string `json:"module"`
						Function string `json:"function"`
						Filename string `json:"filename"`
						AbsPath  string `json:"abs_path"`
						LineNo   int    `json:"lineno"`
						InApp    bool   `json:"in_app"`
					} `json:"frames"`
				} `json:"stacktrace"`
			} `json:"values"`
		} `json:"exception"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return Event{}, fmt.Errorf("wire: decode event payload: %w", err)
	}

	timestamp, err := parseTimestamp(raw.Timestamp)
	if err != nil {
		return Event{}, fmt.Errorf("wire: decode event timestamp: %w", err)
	}

	event := Event{
		EventID:   raw.EventID,
		Timestamp: timestamp,
		Level:     raw.Level,
		Tags:      raw.Tags,
	}
	if raw.User != nil {
		event.UserID = raw.User.ID
	}
	if raw.Contexts != nil && raw.Contexts.Trace != nil {
		event.TraceID = raw.Contexts.Trace.TraceID
		event.SpanID = raw.Contexts.Trace.SpanID
	}
	if raw.Exception != nil && len(raw.Exception.Values) > 0 {
		first := raw.Exception.Values[0]
		event.ExceptionType = first.Type
		event.ExceptionValue = first.Value
		if first.Stacktrace != nil && len(first.Stacktrace.Frames) > 0 {
			event.Frames = make([]Frame, 0, len(first.Stacktrace.Frames))
			for _, frame := range first.Stacktrace.Frames {
				file := frame.Filename
				if file == "" {
					file = frame.AbsPath
				}
				event.Frames = append(event.Frames, Frame{
					Module:   frame.Module,
					Function: frame.Function,
					File:     file,
					Line:     frame.LineNo,
					InApp:    frame.InApp,
				})
			}
		}
	}

	return event, nil
}

func decodeTransactionPayload(payload []byte) (Transaction, error) {
	var raw struct {
		EventID        string            `json:"event_id"`
		Transaction    string            `json:"transaction"`
		StartTimestamp json.RawMessage   `json:"start_timestamp"`
		Timestamp      json.RawMessage   `json:"timestamp"`
		Tags           map[string]string `json:"tags"`
		Contexts       *struct {
			Trace *struct {
				TraceID      string          `json:"trace_id"`
				SpanID       string          `json:"span_id"`
				ParentSpanID string          `json:"parent_span_id"`
				Operation    string          `json:"op"`
				Status       string          `json:"status"`
				Data         json.RawMessage `json:"data"`
			} `json:"trace"`
		} `json:"contexts"`
		Spans []struct {
			SpanID         string          `json:"span_id"`
			ParentSpanID   string          `json:"parent_span_id"`
			Operation      string          `json:"op"`
			Description    string          `json:"description"`
			Status         string          `json:"status"`
			StartTimestamp json.RawMessage `json:"start_timestamp"`
			Timestamp      json.RawMessage `json:"timestamp"`
			Data           json.RawMessage `json:"data"`
		} `json:"spans"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return Transaction{}, fmt.Errorf("wire: decode transaction payload: %w", err)
	}

	start, err := parseTimestamp(raw.StartTimestamp)
	if err != nil {
		return Transaction{}, fmt.Errorf("wire: decode transaction start_timestamp: %w", err)
	}
	end, err := parseTimestamp(raw.Timestamp)
	if err != nil {
		return Transaction{}, fmt.Errorf("wire: decode transaction timestamp: %w", err)
	}

	transaction := Transaction{
		EventID: raw.EventID,
		Name:    raw.Transaction,
		Start:   start,
		End:     end,
		Tags:    raw.Tags,
	}
	if raw.Contexts != nil && raw.Contexts.Trace != nil {
		trace := raw.Contexts.Trace
		transaction.TraceID = trace.TraceID
		transaction.SpanID = trace.SpanID
		transaction.ParentSpanID = trace.ParentSpanID
		transaction.Operation = trace.Operation
		transaction.Status = trace.Status
		attributes, attrErr := decodePlainAttributes(trace.Data)
		if attrErr != nil {
			return Transaction{}, fmt.Errorf("wire: decode transaction attributes: %w", attrErr)
		}
		transaction.Attributes = attributes
	}

	if len(raw.Spans) > 0 {
		transaction.Spans = make([]Span, 0, len(raw.Spans))
		for _, item := range raw.Spans {
			spanStart, startErr := parseTimestamp(item.StartTimestamp)
			if startErr != nil {
				return Transaction{}, fmt.Errorf("wire: decode span %q start_timestamp: %w", item.SpanID, startErr)
			}
			spanEnd, endErr := parseTimestamp(item.Timestamp)
			if endErr != nil {
				return Transaction{}, fmt.Errorf("wire: decode span %q timestamp: %w", item.SpanID, endErr)
			}
			attributes, attrErr := decodePlainAttributes(item.Data)
			if attrErr != nil {
				return Transaction{}, fmt.Errorf("wire: decode span %q attributes: %w", item.SpanID, attrErr)
			}
			transaction.Spans = append(transaction.Spans, Span{
				SpanID:       item.SpanID,
				ParentSpanID: item.ParentSpanID,
				Name:         item.Description,
				Operation:    item.Operation,
				Status:       item.Status,
				Start:        spanStart,
				End:          spanEnd,
				Attributes:   attributes,
			})
		}
	}

	return transaction, nil
}

func decodeTypedAttributes(raw map[string]rawTypedAttribute) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	decoded := make(map[string]any, len(raw))
	for key, entry := range raw {
		switch entry.Type {
		case "boolean":
			var value bool
			if err := json.Unmarshal(entry.Value, &value); err != nil {
				return nil, fmt.Errorf("attribute %q boolean: %w", key, err)
			}
			decoded[key] = value
		case "integer":
			var value int64
			if err := json.Unmarshal(entry.Value, &value); err != nil {
				return nil, fmt.Errorf("attribute %q integer: %w", key, err)
			}
			decoded[key] = value
		case "double":
			var value float64
			if err := json.Unmarshal(entry.Value, &value); err != nil {
				return nil, fmt.Errorf("attribute %q double: %w", key, err)
			}
			decoded[key] = value
		case "string":
			var value string
			if err := json.Unmarshal(entry.Value, &value); err != nil {
				return nil, fmt.Errorf("attribute %q string: %w", key, err)
			}
			decoded[key] = value
		default:
			value, err := decodePlainValue(entry.Value)
			if err != nil {
				return nil, fmt.Errorf("attribute %q: %w", key, err)
			}
			decoded[key] = value
		}
	}
	return decoded, nil
}

func decodePlainAttributes(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var parsed map[string]any
	if err := decoder.Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed) == 0 {
		return nil, nil
	}
	decoded := make(map[string]any, len(parsed))
	for key, value := range parsed {
		decoded[key] = normalizeJSONValue(value)
	}
	return decoded, nil
}

func decodePlainValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return normalizeJSONValue(value), nil
}

func normalizeJSONValue(value any) any {
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	if !strings.ContainsAny(string(number), ".eE") {
		if integer, err := number.Int64(); err == nil {
			return integer
		}
	}
	if floatValue, err := number.Float64(); err == nil {
		return floatValue
	}
	return string(number)
}

func parseTimestamp(raw json.RawMessage) (time.Time, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return time.Time{}, nil
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return time.Time{}, err
		}
		if text == "" {
			return time.Time{}, nil
		}
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return time.Time{}, err
		}
		return parsed.UTC(), nil
	}
	var seconds float64
	if err := json.Unmarshal(trimmed, &seconds); err != nil {
		return time.Time{}, err
	}
	whole, fractional := math.Modf(seconds)
	return time.Unix(int64(whole), int64(math.Round(fractional*1e9))).UTC(), nil
}
