// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// MaxDebugImages bounds the number of debug_meta.images entries decoded from one event.
	// Real iOS crash reports carry ~300-700 loaded images, so 1024 fits legitimate events
	// while bounding memory and CPU on hostile payloads.
	MaxDebugImages = 1024

	// MaxFramePackageLength bounds the byte length of a decoded frame's package path.
	MaxFramePackageLength = 1024

	// MaxAddrModeLength bounds the byte length of a decoded frame's addr_mode string.
	MaxAddrModeLength = 128

	// MaxDebugImageFieldLength bounds the byte length of a debug image's type and code_id strings.
	MaxDebugImageFieldLength = 256
)

// DecodeEnvelope decompresses, frames, scrubs, and decodes a Sentry
// HTTP envelope into a model.DecodedEnvelope using the current UTC clock,
// enforcing project.AllowedCategories when configured. Event fingerprinting
// and symbolication happen downstream in the enrichment stage.
func DecodeEnvelope(
	project config.ProjectConfig,
	rawBody []byte,
	contentEncoding string,
	maxEnvelopeBytes int64,
	maxAttachmentBytes int64,
	limits EnvelopeLimits,
) (*model.DecodedEnvelope, error) {
	return DecodeEnvelopeAt(project, rawBody, contentEncoding, maxEnvelopeBytes, maxAttachmentBytes, limits, time.Now().UTC())
}

// DecodeEnvelopeAt decompresses, frames, scrubs, and decodes a Sentry HTTP
// envelope using now as the fallback timestamp when the envelope omits sent_at,
// enforcing project.AllowedCategories when configured.
func DecodeEnvelopeAt(
	project config.ProjectConfig,
	rawBody []byte,
	contentEncoding string,
	maxEnvelopeBytes int64,
	maxAttachmentBytes int64,
	limits EnvelopeLimits,
	now time.Time,
) (*model.DecodedEnvelope, error) {
	allowed, err := project.AllowedCategorySet()
	if err != nil {
		return nil, err
	}
	return DecodeEnvelopeWithCategoriesAt(
		project,
		rawBody,
		contentEncoding,
		maxEnvelopeBytes,
		maxAttachmentBytes,
		limits,
		allowed,
		now,
	)
}

// DecodeEnvelopeWithCategories decompresses, frames, validates against allowed
// canonical categories (when allowed is non-nil), scrubs, and decodes a Sentry
// HTTP envelope into a model.DecodedEnvelope using the current UTC clock.
//
// Callers pass a nil allowed map for unrestricted legacy decoding, a non-nil
// empty map for an explicit deny-all policy, or a non-nil map of canonical
// category names (such as a project policy intersected with scoped token claims).
func DecodeEnvelopeWithCategories(
	project config.ProjectConfig,
	rawBody []byte,
	contentEncoding string,
	maxEnvelopeBytes int64,
	maxAttachmentBytes int64,
	limits EnvelopeLimits,
	allowed map[string]struct{},
) (*model.DecodedEnvelope, error) {
	return DecodeEnvelopeWithCategoriesAt(
		project,
		rawBody,
		contentEncoding,
		maxEnvelopeBytes,
		maxAttachmentBytes,
		limits,
		allowed,
		time.Now().UTC(),
	)
}

// DecodeEnvelopeWithCategoriesAt decompresses, frames, validates against allowed
// canonical categories (when allowed is non-nil), scrubs, and decodes a Sentry
// HTTP envelope using now as the fallback timestamp when the envelope omits sent_at.
func DecodeEnvelopeWithCategoriesAt(
	project config.ProjectConfig,
	rawBody []byte,
	contentEncoding string,
	maxEnvelopeBytes int64,
	maxAttachmentBytes int64,
	limits EnvelopeLimits,
	allowed map[string]struct{},
	now time.Time,
) (*model.DecodedEnvelope, error) {
	if maxEnvelopeBytes <= 0 {
		maxEnvelopeBytes = config.DefaultMaxEnvelopeBytes
	}
	if maxAttachmentBytes <= 0 {
		maxAttachmentBytes = config.DefaultMaxAttachmentBytes
	}
	limits = limits.withDefaults()

	if allowed != nil {
		if err := validateAllowedCategoryMap(allowed); err != nil {
			return nil, err
		}
	}

	body, err := DecompressBody(rawBody, contentEncoding, maxEnvelopeBytes)
	if err != nil {
		return nil, err
	}

	// The item bound is applied during framing, not after it, so a flood of
	// minimal item frames cannot be materialized before being refused.
	rawEnvelope, err := ParseEnvelope(body, limits.MaxItems)
	if err != nil {
		return nil, err
	}

	if err := ValidateEnvelopeCategories(rawEnvelope, allowed, limits); err != nil {
		return nil, err
	}

	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	sentAt := now
	if parsedSentAt, ok := rawEnvelope.Header.SentAtTime(); ok {
		sentAt = parsedSentAt
	}

	envelopeTraceID := cleanHexID(rawEnvelope.Header.Trace["trace_id"])
	decoded := &model.DecodedEnvelope{
		ProjectID: project.ID,
		EventID:   strings.TrimSpace(rawEnvelope.Header.EventID),
		SentAt:    sentAt,
	}

	stripIP := project.ShouldStripIP()
	attachmentBytes := int64(0)
	jsonNodes := 0

	for _, item := range rawEnvelope.Items {
		// Bounded after every item so a single envelope cannot expand into an
		// unbounded number of decoded records before the limit is noticed.
		if records := decodedRecordCount(decoded); records > limits.MaxRecords {
			return nil, fmt.Errorf("%w: %d records exceeds the limit of %d", ErrTooManyRecords, records, limits.MaxRecords)
		}

		itemType := strings.ToLower(strings.TrimSpace(item.Header.Type))

		// Charged before the item is decoded, and summed across the envelope:
		// every decoder below turns JSON into Go values that cost far more than
		// the bytes they arrived as, and neither the item nor the record bound
		// limits that. Attachments are opaque bytes, so they are exempt.
		if itemType != "attachment" {
			jsonNodes, err = scanJSONShape(item.Payload, limits.jsonShape(), jsonNodes)
			if err != nil {
				return nil, err
			}
		}

		switch itemType {
		case "trace_metric":
			metrics, err := decodeTraceMetrics(project.ID, item.Payload, sentAt, envelopeTraceID, stripIP,
				project.MetricContract.IsStrict(), recordAllowance(decoded, limits))
			if err != nil {
				return nil, err
			}
			decoded.Metrics = append(decoded.Metrics, metrics...)

		case "log":
			logs, err := decodeLogs(project.ID, item.Payload, sentAt, envelopeTraceID, stripIP,
				recordAllowance(decoded, limits))
			if err != nil {
				return nil, err
			}
			decoded.Logs = append(decoded.Logs, logs...)

		case "event":
			if isFeedbackEventPayload(item.Payload) {
				feedback, err := decodeFeedback(project.ID, item.Payload, decoded.EventID, sentAt, stripIP)
				if err != nil {
					return nil, err
				}
				decoded.Feedback = append(decoded.Feedback, feedback)
				continue
			}
			event, err := decodeEvent(project.ID, item.Payload, decoded.EventID, sentAt, envelopeTraceID, stripIP)
			if err != nil {
				return nil, err
			}
			if decoded.EventID == "" {
				decoded.EventID = event.EventID
			}
			decoded.Events = append(decoded.Events, event)

		case "attachment":
			attachment, err := decodeAttachment(project.ID, item, decoded.EventID, sentAt, maxAttachmentBytes)
			if err != nil {
				return nil, err
			}
			attachmentBytes += int64(len(attachment.Data))
			if attachmentBytes > limits.MaxAttachmentsTotalBytes {
				return nil, fmt.Errorf(
					"%w: %d bytes exceeds the limit of %d",
					ErrAttachmentsTooLarge, attachmentBytes, limits.MaxAttachmentsTotalBytes,
				)
			}
			decoded.Attachments = append(decoded.Attachments, attachment)

		case "feedback":
			feedback, err := decodeFeedback(project.ID, item.Payload, decoded.EventID, sentAt, stripIP)
			if err != nil {
				return nil, err
			}
			decoded.Feedback = append(decoded.Feedback, feedback)

		case "user_report":
			feedback, err := decodeUserReport(project.ID, item.Payload, decoded.EventID, sentAt, stripIP)
			if err != nil {
				return nil, err
			}
			decoded.Feedback = append(decoded.Feedback, feedback)

		case "transaction":
			transaction, err := decodeTransaction(project.ID, item.Payload, decoded.EventID, sentAt, envelopeTraceID, stripIP)
			if err != nil {
				return nil, err
			}
			if decoded.EventID == "" {
				decoded.EventID = transaction.EventID
			}
			decoded.Transactions = append(decoded.Transactions, transaction)

		case "session":
			session, err := decodeSession(project.ID, item.Payload, sentAt)
			if err != nil {
				return nil, err
			}
			decoded.Sessions = append(decoded.Sessions, session)

		case "client_report":
			reports, err := decodeClientReport(project.ID, item.Payload, recordAllowance(decoded, limits))
			if err != nil {
				return nil, err
			}
			decoded.ClientReports = append(decoded.ClientReports, reports...)

		default:
			decoded.UnknownItems++
		}
	}

	if records := decodedRecordCount(decoded); records > limits.MaxRecords {
		return nil, fmt.Errorf("%w: %d records exceeds the limit of %d", ErrTooManyRecords, records, limits.MaxRecords)
	}

	// Backfill attachment event IDs if an event item appeared after an attachment
	// and the envelope header did not carry event_id.
	if decoded.EventID != "" {
		for index := range decoded.Attachments {
			if decoded.Attachments[index].EventID == "" {
				decoded.Attachments[index].EventID = decoded.EventID
			}
		}
	}

	return decoded, nil
}

// decodedRecordCount totals the records decoded so far across every item category.
// recordAllowance is how many further records this envelope may still decode.
// Batch decoders use it to stop expanding a payload the moment the budget is
// spent, rather than after the whole item has been materialized.
func recordAllowance(decoded *model.DecodedEnvelope, limits EnvelopeLimits) int {
	return max(limits.MaxRecords-decodedRecordCount(decoded), 0)
}

func decodedRecordCount(decoded *model.DecodedEnvelope) int {
	return len(decoded.Metrics) +
		len(decoded.Logs) +
		len(decoded.Events) +
		len(decoded.Attachments) +
		len(decoded.Feedback) +
		len(decoded.Transactions) +
		len(decoded.Sessions) +
		len(decoded.ClientReports)
}

// SanitizeFilename returns a safe single-component filename stripped of path separators,
// traversal segments, and control characters.
func SanitizeFilename(rawName string, attachmentType string) string {
	replaced := strings.ReplaceAll(rawName, "\\", "/")
	var lastSegment string
	for segment := range strings.SplitSeq(replaced, "/") {
		if segment != "" {
			lastSegment = segment
		}
	}

	var builder strings.Builder
	for _, r := range lastSegment {
		if r < 0x20 || r == 0x7f {
			continue
		}
		builder.WriteRune(r)
	}
	cleaned := strings.TrimSpace(builder.String())
	for strings.Contains(cleaned, "..") {
		cleaned = strings.ReplaceAll(cleaned, "..", "")
	}
	cleaned = strings.TrimLeft(cleaned, ".")
	cleaned = strings.TrimSpace(cleaned)

	if cleaned == "" {
		if strings.EqualFold(strings.TrimSpace(attachmentType), "event.minidump") {
			return "event.minidump"
		}
		return "attachment.bin"
	}

	if len(cleaned) > 255 {
		cleaned = cleaned[:255]
	}
	return cleaned
}

type rawMetricItem struct {
	Timestamp  json.RawMessage            `json:"timestamp"`
	TraceID    string                     `json:"trace_id"`
	SpanID     string                     `json:"span_id"`
	Type       string                     `json:"type"`
	Name       string                     `json:"name"`
	Value      json.Number                `json:"value"`
	Unit       string                     `json:"unit"`
	Attributes map[string]json.RawMessage `json:"attributes"`
}

// streamBatchItems walks the "items" array of a batch payload one element at a
// time, handing each to visit, and refuses the payload as soon as the element
// count passes allowance.
//
// Decoding the array whole would defeat max_envelope_records. A log payload
// holding a million {"body":""} objects is about 12 MiB, comfortably inside
// max_envelope_bytes, yet expands into a million raw items and then a million
// decoded records before any count could be checked, so concurrent requests
// could exhaust memory while every configured limit was still satisfied.
// Streaming bounds that expansion to what remains of the record budget.
func streamBatchItems(payload []byte, what, member string, allowance int, visit func(*json.Decoder) error) error {
	malformed := func(err error) error {
		return fmt.Errorf("%w: %s payload: %v", ErrInvalidEnvelope, what, err)
	}

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	openToken, err := decoder.Token()
	if err != nil {
		return malformed(err)
	}
	if openToken == nil {
		// A null payload decoded to an empty batch before this was streamed;
		// keep accepting it as one.
		return nil
	}
	if delim, ok := openToken.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("%w: %s payload: expected an object", ErrInvalidEnvelope, what)
	}

	// Cumulative across the whole payload, not per member: duplicate keys are
	// legal JSON, so a payload repeating the member would otherwise get a fresh
	// allowance for each copy while the visitor kept appending to one slice.
	count := 0

	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return malformed(err)
		}
		key, _ := keyToken.(string)
		if key != member {
			// Some other member: skip its value, whose size is already bounded
			// by the envelope limit.
			var discard json.RawMessage
			if err := decoder.Decode(&discard); err != nil {
				return malformed(err)
			}
			continue
		}

		itemsToken, err := decoder.Token()
		if err != nil {
			return malformed(err)
		}
		if itemsToken == nil {
			continue
		}
		if delim, ok := itemsToken.(json.Delim); !ok || delim != '[' {
			return fmt.Errorf("%w: %s payload: expected %q to be an array", ErrInvalidEnvelope, what, member)
		}

		for decoder.More() {
			count++
			if allowance >= 0 && count > allowance {
				return fmt.Errorf("%w: %s items exceed the remaining record budget of %d",
					ErrTooManyRecords, what, allowance)
			}
			if err := visit(decoder); err != nil {
				return err
			}
		}
		if _, err := decoder.Token(); err != nil {
			return malformed(err)
		}
	}
	return nil
}

type strictRawMetricItem struct {
	Timestamp  json.RawMessage            `json:"timestamp"`
	TraceID    string                     `json:"trace_id"`
	SpanID     string                     `json:"span_id"`
	Type       string                     `json:"type"`
	Name       string                     `json:"name"`
	Value      json.RawMessage            `json:"value"`
	Unit       string                     `json:"unit"`
	Attributes map[string]json.RawMessage `json:"attributes"`
}

func decodeTraceMetrics(
	projectID string,
	payload []byte,
	fallbackTime time.Time,
	envelopeTraceID string,
	stripIP bool,
	strictContract bool,
	allowance int,
) ([]model.MetricSample, error) {
	var samples []model.MetricSample
	err := streamBatchItems(payload, "trace_metric", "items", allowance, func(decoder *json.Decoder) error {
		if strictContract {
			sample, err := decodeStrictTraceMetricItem(decoder, projectID, fallbackTime, envelopeTraceID, stripIP)
			if err != nil {
				return err
			}
			samples = append(samples, sample)
			return nil
		}

		var item rawMetricItem
		if err := decoder.Decode(&item); err != nil {
			return fmt.Errorf("%w: trace_metric payload: %v", ErrInvalidEnvelope, err)
		}

		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil
		}
		metricType, ok := normalizeMetricType(item.Type)
		if !ok {
			return nil
		}
		value, err := item.Value.Float64()
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil
		}

		ts := fallbackTime
		if parsed, hasTS := parseRawTimestamp(item.Timestamp); hasTS {
			ts = parsed
		}

		attrs := decodeTypedAttributes(item.Attributes)
		if stripIP {
			ScrubAttributes(attrs)
		}

		traceID := cleanHexID(item.TraceID)
		if traceID == "" {
			traceID = envelopeTraceID
		}

		samples = append(samples, model.MetricSample{
			Timestamp:   ts,
			ProjectID:   projectID,
			Name:        name,
			Type:        metricType,
			Value:       value,
			Unit:        strings.TrimSpace(item.Unit),
			Service:     firstStringAttr(attrs, "service", "service.name", "sentry.service"),
			ServerID:    firstStringAttr(attrs, "server_id", "server.id"),
			Environment: firstStringAttr(attrs, "environment", "sentry.environment"),
			Release:     firstStringAttr(attrs, "release", "sentry.release"),
			TraceID:     traceID,
			SpanID:      cleanHexID(item.SpanID),
			Attributes:  attrs,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return samples, nil
}

func decodeStrictTraceMetricItem(
	decoder *json.Decoder,
	projectID string,
	fallbackTime time.Time,
	envelopeTraceID string,
	stripIP bool,
) (model.MetricSample, error) {
	var rawObj json.RawMessage
	if err := decoder.Decode(&rawObj); err != nil {
		return model.MetricSample{}, fmt.Errorf("%w: trace_metric payload: %v", ErrInvalidEnvelope, err)
	}
	trimmed := bytes.TrimSpace(rawObj)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return model.MetricSample{}, fmt.Errorf("%w: trace_metric item must be a JSON object", ErrMetricContractViolation)
	}

	var (
		item         strictRawMetricItem
		hasTimestamp bool
		seenFields   = make(map[string]struct{}, 8)
	)
	itemDecoder := json.NewDecoder(bytes.NewReader(trimmed))
	itemDecoder.UseNumber()

	openDelim, err := itemDecoder.Token()
	if err != nil {
		return model.MetricSample{}, fmt.Errorf("%w: invalid trace_metric item", ErrMetricContractViolation)
	}
	if delim, ok := openDelim.(json.Delim); !ok || delim != '{' {
		return model.MetricSample{}, fmt.Errorf("%w: trace_metric item must be a JSON object", ErrMetricContractViolation)
	}

	for itemDecoder.More() {
		keyToken, err := itemDecoder.Token()
		if err != nil {
			return model.MetricSample{}, fmt.Errorf("%w: invalid field in trace_metric item", ErrMetricContractViolation)
		}
		key, ok := keyToken.(string)
		if !ok {
			return model.MetricSample{}, fmt.Errorf("%w: invalid field in trace_metric item", ErrMetricContractViolation)
		}
		if _, dup := seenFields[key]; dup {
			return model.MetricSample{}, fmt.Errorf("%w: duplicate field in trace_metric item", ErrMetricContractViolation)
		}
		seenFields[key] = struct{}{}

		switch key {
		case "timestamp":
			hasTimestamp = true
			if err := itemDecoder.Decode(&item.Timestamp); err != nil {
				return model.MetricSample{}, fmt.Errorf("%w: invalid metric timestamp", ErrMetricContractViolation)
			}
		case "trace_id":
			if err := decodeStrictJSONString(itemDecoder, &item.TraceID); err != nil {
				return model.MetricSample{}, err
			}
		case "span_id":
			if err := decodeStrictJSONString(itemDecoder, &item.SpanID); err != nil {
				return model.MetricSample{}, err
			}
		case "type":
			if err := decodeStrictJSONString(itemDecoder, &item.Type); err != nil {
				return model.MetricSample{}, err
			}
		case "name":
			if err := decodeStrictJSONString(itemDecoder, &item.Name); err != nil {
				return model.MetricSample{}, err
			}
		case "value":
			if err := itemDecoder.Decode(&item.Value); err != nil {
				return model.MetricSample{}, fmt.Errorf("%w: metric value must be a finite number", ErrMetricContractViolation)
			}
		case "unit":
			if err := decodeStrictJSONString(itemDecoder, &item.Unit); err != nil {
				return model.MetricSample{}, err
			}
		case "attributes":
			if err := itemDecoder.Decode(&item.Attributes); err != nil {
				return model.MetricSample{}, fmt.Errorf("%w: invalid attributes in trace_metric item", ErrMetricContractViolation)
			}
		default:
			return model.MetricSample{}, fmt.Errorf("%w: unknown field in trace_metric item", ErrMetricContractViolation)
		}
	}
	if _, err := itemDecoder.Token(); err != nil {
		return model.MetricSample{}, fmt.Errorf("%w: invalid trace_metric item", ErrMetricContractViolation)
	}

	name := strings.TrimSpace(item.Name)
	if name == "" {
		return model.MetricSample{}, fmt.Errorf("%w: metric name is required", ErrMetricContractViolation)
	}
	metricType, ok := normalizeMetricType(item.Type)
	if !ok {
		return model.MetricSample{}, fmt.Errorf("%w: invalid metric type", ErrMetricContractViolation)
	}

	rawVal := bytes.TrimSpace(item.Value)
	if len(rawVal) == 0 || !isJSONNumberLiteral(rawVal) {
		return model.MetricSample{}, fmt.Errorf("%w: metric value must be a finite number", ErrMetricContractViolation)
	}
	value, err := strconv.ParseFloat(string(rawVal), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return model.MetricSample{}, fmt.Errorf("%w: metric value must be a finite number", ErrMetricContractViolation)
	}

	ts := fallbackTime
	if hasTimestamp {
		parsed, hasTS := parseStrictRawTimestamp(item.Timestamp)
		if !hasTS {
			return model.MetricSample{}, fmt.Errorf("%w: invalid metric timestamp", ErrMetricContractViolation)
		}
		ts = parsed
	}

	attrs := decodeTypedAttributes(item.Attributes)
	if stripIP {
		ScrubAttributes(attrs)
	}

	traceID := cleanHexID(item.TraceID)
	if traceID == "" {
		traceID = envelopeTraceID
	}

	return model.MetricSample{
		Timestamp:   ts,
		ProjectID:   projectID,
		Name:        name,
		Type:        metricType,
		Value:       value,
		Unit:        strings.TrimSpace(item.Unit),
		Service:     firstStringAttr(attrs, "service", "service.name", "sentry.service"),
		ServerID:    firstStringAttr(attrs, "server_id", "server.id"),
		Environment: firstStringAttr(attrs, "environment", "sentry.environment"),
		Release:     firstStringAttr(attrs, "release", "sentry.release"),
		TraceID:     traceID,
		SpanID:      cleanHexID(item.SpanID),
		Attributes:  attrs,
	}, nil
}

func decodeStrictJSONString(decoder *json.Decoder, dst *string) error {
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return fmt.Errorf("%w: invalid field in trace_metric item", ErrMetricContractViolation)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return fmt.Errorf("%w: invalid field in trace_metric item", ErrMetricContractViolation)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("%w: invalid field in trace_metric item", ErrMetricContractViolation)
	}
	return nil
}

// maxStrictUnixSeconds is 9999-12-31T23:59:59Z, the upper bound of RFC 3339
// 4-digit years and Observe's YYYY-MM-DD daily partition naming.
const maxStrictUnixSeconds = 253402300799

func parseStrictRawTimestamp(raw json.RawMessage) (time.Time, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return time.Time{}, false
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return time.Time{}, false
		}
		str = strings.TrimSpace(str)
		if str == "" {
			return time.Time{}, false
		}
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05.999999999",
			"2006-01-02T15:04:05",
		}
		for _, layout := range layouts {
			if parsed, err := time.Parse(layout, str); err == nil {
				utc := parsed.UTC()
				if utc.IsZero() || utc.Year() < 1970 || utc.Year() > 9999 {
					return time.Time{}, false
				}
				return utc, true
			}
		}
		if parsed, ok := parseStrictNumericTimestamp(str); ok {
			return parsed, true
		}
		return time.Time{}, false
	}
	if !isJSONNumberLiteral(trimmed) {
		return time.Time{}, false
	}
	return parseStrictNumericTimestamp(string(trimmed))
}

func parseStrictNumericTimestamp(raw string) (time.Time, bool) {
	if !strings.ContainsAny(raw, ".eE") {
		if intVal, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if intVal <= 0 {
				return time.Time{}, false
			}
			var parsed time.Time
			if intVal > 1e12 {
				if intVal/1000 > maxStrictUnixSeconds {
					return time.Time{}, false
				}
				parsed = time.UnixMilli(intVal).UTC()
			} else {
				if intVal > maxStrictUnixSeconds {
					return time.Time{}, false
				}
				parsed = time.Unix(intVal, 0).UTC()
			}
			if parsed.Year() < 1970 || parsed.Year() > 9999 {
				return time.Time{}, false
			}
			return parsed, true
		}
	}
	floatVal, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return time.Time{}, false
	}
	return parseStrictUnixFloat(floatVal)
}

func parseStrictUnixFloat(seconds float64) (time.Time, bool) {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return time.Time{}, false
	}
	if seconds > 1e12 {
		seconds /= 1000
	}
	if seconds > maxStrictUnixSeconds {
		return time.Time{}, false
	}
	sec, frac := math.Modf(seconds)
	if sec < 0 || sec > maxStrictUnixSeconds {
		return time.Time{}, false
	}
	parsed := time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC()
	if parsed.Year() < 1970 || parsed.Year() > 9999 {
		return time.Time{}, false
	}
	return parsed, true
}

type rawLogItem struct {
	Timestamp      json.RawMessage            `json:"timestamp"`
	TraceID        string                     `json:"trace_id"`
	SpanID         string                     `json:"span_id"`
	Level          string                     `json:"level"`
	SeverityNumber int                        `json:"severity_number"`
	Body           json.RawMessage            `json:"body"`
	Attributes     map[string]json.RawMessage `json:"attributes"`
}

func decodeLogs(
	projectID string,
	payload []byte,
	fallbackTime time.Time,
	envelopeTraceID string,
	stripIP bool,
	allowance int,
) ([]model.LogRecord, error) {
	var records []model.LogRecord
	err := streamBatchItems(payload, "log", "items", allowance, func(decoder *json.Decoder) error {
		var item rawLogItem
		if err := decoder.Decode(&item); err != nil {
			return fmt.Errorf("%w: log payload: %v", ErrInvalidEnvelope, err)
		}

		ts := fallbackTime
		if parsed, hasTS := parseRawTimestamp(item.Timestamp); hasTS {
			ts = parsed
		}

		attrs := decodeTypedAttributes(item.Attributes)
		if stripIP {
			ScrubAttributes(attrs)
		}

		level, severity := normalizeLogLevel(item.Level, item.SeverityNumber)
		body := decodeLogBody(item.Body)

		traceID := cleanHexID(item.TraceID)
		if traceID == "" {
			traceID = envelopeTraceID
		}

		records = append(records, model.LogRecord{
			Timestamp:   ts,
			ProjectID:   projectID,
			Level:       level,
			Severity:    severity,
			Service:     firstStringAttr(attrs, "service", "service.name", "sentry.service"),
			ServerID:    firstStringAttr(attrs, "server_id", "server.id"),
			Environment: firstStringAttr(attrs, "environment", "sentry.environment"),
			Release:     firstStringAttr(attrs, "release", "sentry.release"),
			TraceID:     traceID,
			SpanID:      cleanHexID(item.SpanID),
			Body:        body,
			Attributes:  attrs,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	return records, nil
}

func decodeEvent(
	projectID string,
	payload []byte,
	envelopeEventID string,
	fallbackTime time.Time,
	envelopeTraceID string,
	stripIP bool,
) (model.EventRecord, error) {
	rawMap, err := unmarshalObject(payload)
	if err != nil {
		return model.EventRecord{}, fmt.Errorf("%w: event payload: %v", ErrInvalidEnvelope, err)
	}

	if stripIP {
		ScrubMap(rawMap)
	}

	scrubbedJSON, err := json.Marshal(rawMap)
	if err != nil {
		return model.EventRecord{}, fmt.Errorf("marshal scrubbed event: %w", err)
	}

	eventID := firstNonEmpty(stringField(rawMap, "event_id"), envelopeEventID)
	if eventID == "" {
		eventID = newEventID()
	}

	ts := fallbackTime
	if parsed, ok := parseAnyTimestamp(rawMap["timestamp"]); ok {
		ts = parsed
	}

	level := strings.ToLower(strings.TrimSpace(stringField(rawMap, "level")))
	if level == "" {
		level = "error"
	}

	tags := extractTags(rawMap["tags"])
	if stripIP {
		ScrubStringMap(tags)
	}

	service := tags["service"]
	serverID := tags["server_id"]
	environment := firstNonEmpty(stringField(rawMap, "environment"), tags["environment"])
	release := firstNonEmpty(stringField(rawMap, "release"), tags["release"])

	traceID := extractTraceContextField(rawMap, "trace_id")
	if traceID == "" {
		traceID = envelopeTraceID
	}
	if traceID == "" {
		traceID = cleanHexID(tags["trace_id"])
	}

	exceptions := extractExceptions(rawMap["exception"])
	threads := extractThreads(rawMap["threads"])
	debugImages, debugImagesTruncated := extractDebugImages(rawMap["debug_meta"])
	message := extractEventMessage(rawMap)
	logger := stringField(rawMap, "logger")
	transactionName := stringField(rawMap, "transaction")
	fingerprint := extractStringSlice(rawMap["fingerprint"])

	var excType, excValue string
	if primary, ok := primaryException(exceptions); ok {
		excType = primary.Type
		excValue = primary.Value
	}

	title := deriveEventTitle(excType, excValue, message, transactionName)
	culprit := deriveEventCulprit(stringField(rawMap, "culprit"), transactionName, exceptions, logger)

	return model.EventRecord{
		EventID:              eventID,
		Timestamp:            ts,
		ProjectID:            projectID,
		Level:                level,
		Service:              service,
		ServerID:             serverID,
		Environment:          environment,
		Release:              release,
		Title:                title,
		Culprit:              culprit,
		ExceptionType:        excType,
		ExceptionValue:       excValue,
		TraceID:              traceID,
		Tags:                 tags,
		RawPayload:           scrubbedJSON,
		Exceptions:           exceptions,
		Threads:              threads,
		DebugImages:          debugImages,
		DebugImagesTruncated: debugImagesTruncated,
		Fingerprint:          fingerprint,
		Logger:               logger,
		Message:              message,
	}, nil
}

// PopulateEventEnrichmentInputs extracts stacktraces, debug_meta images, and
// fingerprinting inputs from event.RawPayload when they are not already
// populated (for example on an event loaded back from storage for repair).
func PopulateEventEnrichmentInputs(event *model.EventRecord) error {
	if event == nil || len(event.RawPayload) == 0 {
		return nil
	}
	rawMap, err := unmarshalObject(event.RawPayload)
	if err != nil {
		return fmt.Errorf("parse event payload: %w", err)
	}
	event.Exceptions = extractExceptions(rawMap["exception"])
	event.Threads = extractThreads(rawMap["threads"])
	event.DebugImages, event.DebugImagesTruncated = extractDebugImages(rawMap["debug_meta"])
	event.Fingerprint = extractStringSlice(rawMap["fingerprint"])
	event.Logger = stringField(rawMap, "logger")
	event.Message = extractEventMessage(rawMap)
	return nil
}

func decodeAttachment(
	projectID string,
	item RawItem,
	envelopeEventID string,
	fallbackTime time.Time,
	maxAttachmentBytes int64,
) (model.AttachmentInput, error) {
	if int64(len(item.Payload)) > maxAttachmentBytes {
		return model.AttachmentInput{}, fmt.Errorf("%w: %d > %d", ErrAttachmentTooLarge, len(item.Payload), maxAttachmentBytes)
	}

	attachmentType := strings.TrimSpace(item.Header.AttachmentType)
	if attachmentType == "" {
		attachmentType = "event.attachment"
	}

	contentType := strings.TrimSpace(item.Header.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	dataCopy := make([]byte, len(item.Payload))
	copy(dataCopy, item.Payload)

	return model.AttachmentInput{
		EventID:        envelopeEventID,
		ProjectID:      projectID,
		Timestamp:      fallbackTime,
		Filename:       SanitizeFilename(item.Header.Filename, attachmentType),
		ContentType:    contentType,
		AttachmentType: attachmentType,
		Data:           dataCopy,
	}, nil
}

func isFeedbackEventPayload(payload []byte) bool {
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(probe.Type), "feedback")
}

func decodeFeedback(
	projectID string,
	payload []byte,
	envelopeEventID string,
	fallbackTime time.Time,
	stripIP bool,
) (model.FeedbackRecord, error) {
	rawMap, err := unmarshalObject(payload)
	if err != nil {
		return model.FeedbackRecord{}, fmt.Errorf("%w: feedback payload: %v", ErrInvalidEnvelope, err)
	}

	if stripIP {
		ScrubMap(rawMap)
	}

	scrubbedJSON, err := json.Marshal(rawMap)
	if err != nil {
		return model.FeedbackRecord{}, fmt.Errorf("marshal scrubbed feedback: %w", err)
	}

	tags := extractTags(rawMap["tags"])
	feedbackContext := nestedMap(rawMap, "contexts", "feedback")
	userMap := mapField(rawMap, "user")

	id := firstNonEmpty(stringField(rawMap, "event_id"), envelopeEventID)
	if id == "" {
		id = newEventID()
	}

	associatedEventID := firstNonEmpty(
		stringField(feedbackContext, "associated_event_id"),
		stringField(rawMap, "associated_event_id"),
		tags["associated_event_id"],
	)

	name := firstNonEmpty(
		stringField(feedbackContext, "name"),
		stringField(rawMap, "name"),
		stringField(userMap, "name"),
		stringField(userMap, "username"),
	)

	message := firstNonEmpty(
		stringField(feedbackContext, "message"),
		extractEventMessage(rawMap),
		stringField(rawMap, "comments"),
	)

	release := firstNonEmpty(stringField(rawMap, "release"), tags["release"])
	environment := firstNonEmpty(stringField(rawMap, "environment"), tags["environment"])

	ts := fallbackTime
	if parsed, ok := parseAnyTimestamp(rawMap["timestamp"]); ok {
		ts = parsed
	}

	return model.FeedbackRecord{
		ID:                id,
		AssociatedEventID: associatedEventID,
		ProjectID:         projectID,
		Timestamp:         ts,
		Name:              name,
		Message:           message,
		Release:           release,
		Environment:       environment,
		Payload:           scrubbedJSON,
	}, nil
}

func decodeUserReport(
	projectID string,
	payload []byte,
	envelopeEventID string,
	fallbackTime time.Time,
	stripIP bool,
) (model.FeedbackRecord, error) {
	rawMap, err := unmarshalObject(payload)
	if err != nil {
		return model.FeedbackRecord{}, fmt.Errorf("%w: user_report payload: %v", ErrInvalidEnvelope, err)
	}

	if stripIP {
		ScrubMap(rawMap)
	}

	scrubbedJSON, err := json.Marshal(rawMap)
	if err != nil {
		return model.FeedbackRecord{}, fmt.Errorf("marshal scrubbed user_report: %w", err)
	}

	associatedEventID := firstNonEmpty(stringField(rawMap, "event_id"), envelopeEventID)
	name := stringField(rawMap, "name")
	message := firstNonEmpty(stringField(rawMap, "comments"), stringField(rawMap, "message"))
	release := stringField(rawMap, "release")
	environment := stringField(rawMap, "environment")

	ts := fallbackTime
	if parsed, ok := parseAnyTimestamp(rawMap["timestamp"]); ok {
		ts = parsed
	}

	return model.FeedbackRecord{
		ID:                newEventID(),
		AssociatedEventID: associatedEventID,
		ProjectID:         projectID,
		Timestamp:         ts,
		Name:              name,
		Message:           message,
		Release:           release,
		Environment:       environment,
		Payload:           scrubbedJSON,
	}, nil
}

func decodeTransaction(
	projectID string,
	payload []byte,
	envelopeEventID string,
	fallbackTime time.Time,
	envelopeTraceID string,
	stripIP bool,
) (model.TransactionRecord, error) {
	rawMap, err := unmarshalObject(payload)
	if err != nil {
		return model.TransactionRecord{}, fmt.Errorf("%w: transaction payload: %v", ErrInvalidEnvelope, err)
	}

	if stripIP {
		ScrubMap(rawMap)
	}

	scrubbedJSON, err := json.Marshal(rawMap)
	if err != nil {
		return model.TransactionRecord{}, fmt.Errorf("marshal scrubbed transaction: %w", err)
	}

	eventID := firstNonEmpty(stringField(rawMap, "event_id"), envelopeEventID)
	if eventID == "" {
		eventID = newEventID()
	}

	traceMap := nestedMap(rawMap, "contexts", "trace")
	traceID := firstNonEmpty(extractTraceContextFieldFromMap(traceMap, "trace_id"), envelopeTraceID)
	spanID := extractTraceContextFieldFromMap(traceMap, "span_id")
	op := extractTraceContextFieldFromMap(traceMap, "op")
	status := extractTraceContextFieldFromMap(traceMap, "status")

	name := firstNonEmpty(stringField(rawMap, "transaction"), stringField(rawMap, "name"))

	endTime, hasEnd := parseAnyTimestamp(rawMap["timestamp"])
	startTime, hasStart := parseAnyTimestamp(rawMap["start_timestamp"])

	ts := fallbackTime
	if hasEnd {
		ts = endTime
	} else if hasStart {
		ts = startTime
	}

	var durationMs float64
	if hasStart && hasEnd && !endTime.Before(startTime) {
		durationMs = endTime.Sub(startTime).Seconds() * 1000
	}

	var spanCount int
	if spans, ok := rawMap["spans"].([]any); ok {
		spanCount = len(spans)
	}

	tags := extractTags(rawMap["tags"])
	if stripIP {
		ScrubStringMap(tags)
	}

	service := tags["service"]
	serverID := tags["server_id"]
	environment := firstNonEmpty(stringField(rawMap, "environment"), tags["environment"])
	release := firstNonEmpty(stringField(rawMap, "release"), tags["release"])
	route := extractTransactionRoute(traceMap, tags, name)

	return model.TransactionRecord{
		EventID:     eventID,
		TraceID:     traceID,
		SpanID:      spanID,
		Timestamp:   ts,
		ProjectID:   projectID,
		Name:        name,
		Route:       route,
		Op:          op,
		Status:      status,
		DurationMs:  durationMs,
		Service:     service,
		ServerID:    serverID,
		Environment: environment,
		Release:     release,
		SpanCount:   spanCount,
		Tags:        tags,
		RawPayload:  scrubbedJSON,
	}, nil
}

// IsSafeSpanRoute reports whether candidate is a bounded, control-free,
// low-cardinality route template suitable for the span.route attribute.
// Recognizable raw URLs (containing a scheme separator, query string, or
// fragment) are rejected outright. Dynamic token detection delegates directly
// to NormalizeMessage so there is a single definition of dynamic tokens across
// the codebase; candidates altered by NormalizeMessage are rejected rather than
// rewritten.
func IsSafeSpanRoute(candidate string) bool {
	if candidate == "" || len(candidate) > config.SpanRouteMaxLength {
		return false
	}
	if !utf8.ValidString(candidate) || strings.ContainsFunc(candidate, unicode.IsControl) {
		return false
	}
	if strings.TrimSpace(candidate) == "" {
		return false
	}
	if strings.Contains(candidate, "://") || strings.ContainsAny(candidate, "?#") {
		return false
	}
	return NormalizeMessage(candidate) == candidate
}

func extractTransactionRoute(traceMap map[string]any, tags map[string]string, transactionName string) string {
	candidates := [...]string{
		extractTraceDataString(traceMap, "http.route"),
		tags["route"],
		transactionName,
	}
	for _, candidate := range candidates {
		if IsSafeSpanRoute(candidate) {
			return strings.Clone(candidate)
		}
	}
	return ""
}

func extractTraceDataString(traceMap map[string]any, key string) string {
	if traceMap == nil {
		return ""
	}
	dataMap, ok := traceMap["data"].(map[string]any)
	if !ok || dataMap == nil {
		return ""
	}
	value, ok := dataMap[key].(string)
	if !ok {
		return ""
	}
	return value
}

type rawSession struct {
	Timestamp   json.RawMessage `json:"timestamp"`
	Started     json.RawMessage `json:"started"`
	Status      string          `json:"status"`
	Release     string          `json:"release"`
	Environment string          `json:"environment"`
	Attrs       struct {
		Release     string `json:"release"`
		Environment string `json:"environment"`
	} `json:"attrs"`
}

func decodeSession(projectID string, payload []byte, fallbackTime time.Time) (model.SessionUpdate, error) {
	var raw rawSession
	if err := json.Unmarshal(payload, &raw); err != nil {
		return model.SessionUpdate{}, fmt.Errorf("%w: session payload: %v", ErrInvalidEnvelope, err)
	}

	ts := fallbackTime
	if parsed, ok := parseRawTimestamp(raw.Timestamp); ok {
		ts = parsed
	} else if parsed, ok := parseRawTimestamp(raw.Started); ok {
		ts = parsed
	}

	status := strings.ToLower(strings.TrimSpace(raw.Status))
	if status == "" {
		status = "ok"
	}

	return model.SessionUpdate{
		ProjectID:   projectID,
		Timestamp:   ts,
		Release:     firstNonEmpty(raw.Attrs.Release, raw.Release),
		Environment: firstNonEmpty(raw.Attrs.Environment, raw.Environment),
		Status:      status,
	}, nil
}

type rawClientReportDiscard struct {
	Reason   string `json:"reason"`
	Category string `json:"category"`
	Quantity int64  `json:"quantity"`
}

func decodeClientReport(projectID string, payload []byte, allowance int) ([]model.ClientReportDiscard, error) {
	var discards []model.ClientReportDiscard
	err := streamBatchItems(payload, "client_report", "discarded_events", allowance,
		func(decoder *json.Decoder) error {
			var entry rawClientReportDiscard
			if err := decoder.Decode(&entry); err != nil {
				return fmt.Errorf("%w: client_report payload: %v", ErrInvalidEnvelope, err)
			}
			if entry.Quantity <= 0 {
				return nil
			}
			discards = append(discards, model.ClientReportDiscard{
				ProjectID: projectID,
				Reason:    normalizeDiscardReason(entry.Reason),
				Category:  normalizeDiscardCategory(entry.Category),
				Quantity:  entry.Quantity,
			})
			return nil
		})
	if err != nil {
		return nil, err
	}
	return discards, nil
}

// typedAttributeEnvelope is the {type, value} wrapper the Sentry item wire
// format uses for a typed attribute.
type typedAttributeEnvelope struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

func decodeTypedAttributes(rawAttrs map[string]json.RawMessage) map[string]any {
	if len(rawAttrs) == 0 {
		return nil
	}
	result := make(map[string]any, len(rawAttrs))

	// One scratch envelope unwraps every attribute of this record.
	// json.RawMessage unmarshals by appending into its existing capacity, so a
	// record's attribute values are copied into the same buffer instead of a
	// fresh one each. No value returned below keeps a reference into that
	// buffer: every path turns the bytes into a string, a number, a bool, or a
	// separately decoded value.
	var scratch typedAttributeEnvelope

	for key, rawVal := range rawAttrs {
		result[key] = decodeTypedAttributeValue(rawVal, &scratch)
	}
	return result
}

func decodeTypedAttributeValue(raw json.RawMessage, scratch *typedAttributeEnvelope) any {
	// A member the payload omits leaves its struct field untouched, so the
	// scratch is cleared before each decode rather than trusting the payload to
	// overwrite everything a previous attribute left behind.
	scratch.Type = ""
	scratch.Value = scratch.Value[:0]
	if err := json.Unmarshal(raw, scratch); err == nil && scratch.Type != "" && len(scratch.Value) > 0 {
		return coerceTypedValue(scratch.Type, scratch.Value)
	}

	var plain any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&plain); err != nil {
		return string(raw)
	}
	return normalizeJSONValue(plain)
}

func coerceTypedValue(attrType string, rawValue json.RawMessage) any {
	switch strings.ToLower(strings.TrimSpace(attrType)) {
	case "string":
		// A plain ASCII string literal is read straight out of the payload.
		// Anything else, including a malformed literal, goes to encoding/json
		// so it is unescaped, UTF-8 corrected, or rejected exactly as before.
		if str, ok := unquoteASCIIJSONString(rawValue); ok {
			return str
		}
		var str string
		if err := json.Unmarshal(rawValue, &str); err == nil {
			return str
		}
	case "integer", "int":
		num, ok := jsonNumberLiteral(rawValue)
		if !ok {
			// Whatever the literal scan declines goes through encoding/json,
			// which accepts more than the bare grammar: a quoted number, a
			// literal with trailing bytes, a JSON null. Keeping that path for
			// those inputs is what makes the fast path above a pure speed-up.
			decoder := json.NewDecoder(bytes.NewReader(rawValue))
			decoder.UseNumber()
			if err := decoder.Decode(&num); err != nil {
				break
			}
		}
		if parsed, err := num.Int64(); err == nil {
			return parsed
		}
		if parsed, err := num.Float64(); err == nil {
			return int64(parsed)
		}
	case "double", "float":
		num, ok := jsonNumberLiteral(rawValue)
		if !ok {
			decoder := json.NewDecoder(bytes.NewReader(rawValue))
			decoder.UseNumber()
			if err := decoder.Decode(&num); err != nil {
				break
			}
		}
		if parsed, err := num.Float64(); err == nil {
			return parsed
		}
	case "boolean", "bool":
		switch trimmed := bytes.TrimSpace(rawValue); {
		case bytes.Equal(trimmed, jsonTrueLiteral):
			return true
		case bytes.Equal(trimmed, jsonFalseLiteral):
			return false
		}
		var flag bool
		if err := json.Unmarshal(rawValue, &flag); err == nil {
			return flag
		}
	case "array":
		var items []any
		decoder := json.NewDecoder(bytes.NewReader(rawValue))
		decoder.UseNumber()
		if err := decoder.Decode(&items); err == nil {
			for index, element := range items {
				items[index] = normalizeJSONValue(element)
			}
			return items
		}
	}

	var fallback any
	decoder := json.NewDecoder(bytes.NewReader(rawValue))
	decoder.UseNumber()
	if err := decoder.Decode(&fallback); err != nil {
		return string(rawValue)
	}
	return normalizeJSONValue(fallback)
}

var (
	jsonTrueLiteral  = []byte("true")
	jsonFalseLiteral = []byte("false")
)

// unquoteASCIIJSONString returns the contents of a JSON string literal that
// needs no unescaping and holds only printable ASCII, which is the one case
// encoding/json itself resolves by returning the payload bytes unchanged. It
// declines a literal carrying a backslash, an interior quote, a control
// character or any byte outside ASCII, so unescaping, UTF-8 replacement and
// rejection of a malformed literal all stay with encoding/json.
func unquoteASCIIJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return "", false
	}
	inner := trimmed[1 : len(trimmed)-1]
	for _, char := range inner {
		if char < 0x20 || char >= utf8.RuneSelf || char == '"' || char == '\\' {
			return "", false
		}
	}
	return string(inner), true
}

// jsonNumberLiteral reports the bytes as a json.Number when the whole payload,
// ignoring surrounding whitespace, is one JSON number literal. It is a sound
// shortcut rather than a complete one: encoding/json accepts strictly more than
// this, so a declined payload is handed to it rather than rejected here. When
// this does accept, encoding/json would have returned exactly these bytes.
//
// The grammar is checked here rather than left to strconv, whose wider syntax
// would otherwise admit NaN, Inf, a hex float or a leading plus as a number.
func jsonNumberLiteral(raw json.RawMessage) (json.Number, bool) {
	trimmed := bytes.TrimSpace(raw)
	if !isJSONNumberLiteral(trimmed) {
		return "", false
	}
	return json.Number(trimmed), true
}

// isJSONNumberLiteral reports whether data is exactly one JSON number, per the
// grammar: an optional minus, an integer part with no redundant leading zero,
// an optional fraction, and an optional exponent.
func isJSONNumberLiteral(data []byte) bool {
	index := 0
	if index < len(data) && data[index] == '-' {
		index++
	}

	// Integer part: a lone zero, or a non-zero digit followed by digits.
	switch {
	case index < len(data) && data[index] == '0':
		index++
	case index < len(data) && data[index] >= '1' && data[index] <= '9':
		for index < len(data) && isASCIIDigit(data[index]) {
			index++
		}
	default:
		return false
	}

	if index < len(data) && data[index] == '.' {
		index++
		digits := 0
		for index < len(data) && isASCIIDigit(data[index]) {
			index++
			digits++
		}
		if digits == 0 {
			return false
		}
	}

	if index < len(data) && (data[index] == 'e' || data[index] == 'E') {
		index++
		if index < len(data) && (data[index] == '+' || data[index] == '-') {
			index++
		}
		digits := 0
		for index < len(data) && isASCIIDigit(data[index]) {
			index++
			digits++
		}
		if digits == 0 {
			return false
		}
	}

	return index == len(data)
}

func isASCIIDigit(char byte) bool {
	return char >= '0' && char <= '9'
}

func normalizeJSONValue(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if intVal, err := typed.Int64(); err == nil {
			return intVal
		}
		if floatVal, err := typed.Float64(); err == nil {
			return floatVal
		}
		return typed.String()
	case []any:
		for index, element := range typed {
			typed[index] = normalizeJSONValue(element)
		}
		return typed
	case map[string]any:
		for key, element := range typed {
			typed[key] = normalizeJSONValue(element)
		}
		return typed
	default:
		return value
	}
}

func normalizeMetricType(rawType string) (model.MetricType, bool) {
	switch strings.ToLower(strings.TrimSpace(rawType)) {
	case "counter", "count":
		return model.MetricTypeCounter, true
	case "gauge":
		return model.MetricTypeGauge, true
	case "distribution":
		return model.MetricTypeDistribution, true
	default:
		return "", false
	}
}

func normalizeLogLevel(rawLevel string, severity int) (string, int) {
	level := strings.ToLower(strings.TrimSpace(rawLevel))
	if level == "warning" {
		level = "warn"
	}

	if level == "" && severity > 0 {
		switch {
		case severity >= 21:
			level = "fatal"
		case severity >= 17:
			level = "error"
		case severity >= 13:
			level = "warn"
		case severity >= 9:
			level = "info"
		case severity >= 5:
			level = "debug"
		default:
			level = "trace"
		}
	}

	if level == "" {
		level = "info"
	}

	if severity == 0 {
		switch level {
		case "trace":
			severity = 1
		case "debug":
			severity = 5
		case "info":
			severity = 9
		case "warn":
			severity = 13
		case "error":
			severity = 17
		case "fatal":
			severity = 21
		default:
			severity = 9
		}
	}

	return level, severity
}

func decodeLogBody(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var str string
	if err := json.Unmarshal(trimmed, &str); err == nil {
		return str
	}
	return string(trimmed)
}

func firstStringAttr(attrs map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := attrs[key]; ok {
			if str := stringifyValue(value); str != "" {
				return str
			}
		}
	}
	return ""
}

func stringifyValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return ""
	}
}

func unmarshalObject(payload []byte) (map[string]any, error) {
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, fmt.Errorf("expected JSON object")
	}
	return object, nil
}

func extractTags(raw any) map[string]string {
	if raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case map[string]any:
		if len(typed) == 0 {
			return nil
		}
		tags := make(map[string]string, len(typed))
		for key, value := range typed {
			if str := stringifyValue(value); str != "" {
				tags[key] = str
			}
		}
		if len(tags) == 0 {
			return nil
		}
		return tags
	case []any:
		if len(typed) == 0 {
			return nil
		}
		tags := make(map[string]string, len(typed))
		for _, entry := range typed {
			pair, ok := entry.([]any)
			if !ok || len(pair) < 2 {
				continue
			}
			key := stringifyValue(pair[0])
			val := stringifyValue(pair[1])
			if key != "" && val != "" {
				tags[key] = val
			}
		}
		if len(tags) == 0 {
			return nil
		}
		return tags
	default:
		return nil
	}
}

func extractExceptions(raw any) []ExceptionInfo {
	if raw == nil {
		return nil
	}
	var rawList []any
	switch typed := raw.(type) {
	case []any:
		rawList = typed
	case map[string]any:
		if values, ok := typed["values"].([]any); ok {
			rawList = values
		}
	default:
		return nil
	}

	result := make([]ExceptionInfo, 0, len(rawList))
	for _, entry := range rawList {
		excMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		info := ExceptionInfo{
			Type:  stringField(excMap, "type"),
			Value: stringField(excMap, "value"),
		}
		if stackMap := mapField(excMap, "stacktrace"); stackMap != nil {
			info.Frames = extractFrames(stackMap["frames"])
		}
		result = append(result, info)
	}
	return result
}

func extractFrames(raw any) []StackFrame {
	rawList, ok := raw.([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	frames := make([]StackFrame, 0, len(rawList))
	for _, entry := range rawList {
		frameMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		frames = append(frames, ExtractFrame(frameMap))
	}
	return frames
}

// ExtractFrame parses a single Sentry stacktrace frame map into a StackFrame.
func ExtractFrame(frameMap map[string]any) StackFrame {
	if frameMap == nil {
		return StackFrame{}
	}
	inApp, _ := frameMap["in_app"].(bool)
	instructionAddr, _ := ParseAddress(frameMap["instruction_addr"])
	symbolAddr, _ := ParseAddress(frameMap["symbol_addr"])

	var addrMode string
	if rawAddrMode, ok := frameMap["addr_mode"].(string); ok {
		addrMode = truncateUTF8(rawAddrMode, MaxAddrModeLength)
	}

	return StackFrame{
		Module:          stringField(frameMap, "module"),
		Filename:        stringField(frameMap, "filename"),
		AbsPath:         stringField(frameMap, "abs_path"),
		Function:        stringField(frameMap, "function"),
		RawFunction:     stringField(frameMap, "raw_function"),
		Package:         truncateUTF8(stringField(frameMap, "package"), MaxFramePackageLength),
		InstructionAddr: instructionAddr,
		AddrMode:        addrMode,
		SymbolAddr:      symbolAddr,
		LineNumber:      parseNonNegativeInt(frameMap["lineno"]),
		ColumnNumber:    parseNonNegativeInt(frameMap["colno"]),
		InApp:           inApp,
	}
}

func extractThreads(raw any) []ThreadInfo {
	if raw == nil {
		return nil
	}
	var rawList []any
	switch typed := raw.(type) {
	case []any:
		rawList = typed
	case map[string]any:
		if values, ok := typed["values"].([]any); ok {
			rawList = values
		}
	default:
		return nil
	}
	if len(rawList) == 0 {
		return nil
	}

	threads := make([]ThreadInfo, 0, len(rawList))
	for _, entry := range rawList {
		threadMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		crashed, _ := threadMap["crashed"].(bool)
		current, _ := threadMap["current"].(bool)
		info := ThreadInfo{
			ID:      stringField(threadMap, "id"),
			Name:    stringField(threadMap, "name"),
			Crashed: crashed,
			Current: current,
		}
		if stackMap := mapField(threadMap, "stacktrace"); stackMap != nil {
			info.Frames = extractFrames(stackMap["frames"])
		}
		threads = append(threads, info)
	}
	if len(threads) == 0 {
		return nil
	}
	return threads
}

func extractDebugImages(raw any) ([]DebugImage, bool) {
	debugMeta, ok := raw.(map[string]any)
	if !ok || debugMeta == nil {
		return nil, false
	}
	rawImages, ok := debugMeta["images"].([]any)
	if !ok || len(rawImages) == 0 {
		return nil, false
	}

	truncated := false
	if len(rawImages) > MaxDebugImages {
		rawImages = rawImages[:MaxDebugImages]
		truncated = true
	}

	images := make([]DebugImage, 0, len(rawImages))
	for _, entry := range rawImages {
		imageMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		imageAddr, ok := ParseAddress(imageMap["image_addr"])
		if !ok {
			continue
		}
		imageSize, ok := ParseAddress(imageMap["image_size"])
		if !ok {
			continue
		}
		if _, carry := bits.Add64(imageAddr, imageSize, 0); carry != 0 {
			continue
		}

		var debugID string
		if rawDebugID, exists := imageMap["debug_id"]; exists {
			rawStr, isString := rawDebugID.(string)
			if !isString {
				continue
			}
			debugID = strings.TrimSpace(rawStr)
			if !isValidUUID(debugID) {
				continue
			}
		}

		images = append(images, DebugImage{
			Type:      truncateUTF8(stringField(imageMap, "type"), MaxDebugImageFieldLength),
			DebugID:   debugID,
			CodeID:    truncateUTF8(stringField(imageMap, "code_id"), MaxDebugImageFieldLength),
			ImageAddr: imageAddr,
			ImageSize: imageSize,
		})
	}
	if len(images) == 0 {
		return nil, truncated
	}
	return images, truncated
}

// ParseAddress parses a Sentry wire address or unsigned size encoded as a 0x-prefixed hex string,
// a decimal string, or a non-negative JSON number into a uint64.
func ParseAddress(raw any) (uint64, bool) {
	switch typed := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false
		}
		if strings.HasPrefix(trimmed, "0x") || strings.HasPrefix(trimmed, "0X") {
			parsed, err := strconv.ParseUint(trimmed[2:], 16, 64)
			if err != nil {
				return 0, false
			}
			return parsed, true
		}
		parsed, err := strconv.ParseUint(trimmed, 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	case json.Number:
		parsed, err := strconv.ParseUint(strings.TrimSpace(typed.String()), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	case uint64:
		return typed, true
	case uint:
		return uint64(typed), true
	case int64:
		if typed < 0 {
			return 0, false
		}
		return uint64(typed), true
	case int:
		if typed < 0 {
			return 0, false
		}
		return uint64(typed), true
	case float64:
		const twoTo64 = float64(1<<63) * 2
		if math.IsNaN(typed) || math.IsInf(typed, 0) || typed < 0 || typed >= twoTo64 || math.Trunc(typed) != typed {
			return 0, false
		}
		return uint64(typed), true
	default:
		return 0, false
	}
}

func parseNonNegativeInt(raw any) int {
	switch typed := raw.(type) {
	case json.Number:
		if parsed, err := typed.Int64(); err == nil {
			if parsed >= 0 && parsed <= math.MaxInt {
				return int(parsed)
			}
			return 0
		}
		if parsed, err := typed.Float64(); err == nil {
			if !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed >= 0 && parsed <= float64(math.MaxInt) && math.Trunc(parsed) == parsed {
				return int(parsed)
			}
		}
	case float64:
		if !math.IsNaN(typed) && !math.IsInf(typed, 0) && typed >= 0 && typed <= float64(math.MaxInt) && math.Trunc(typed) == typed {
			return int(typed)
		}
	case int:
		if typed >= 0 {
			return typed
		}
	case int64:
		if typed >= 0 && typed <= math.MaxInt {
			return int(typed)
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil && parsed >= 0 {
			return parsed
		}
	}
	return 0
}

func isValidUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index := range len(value) {
		ch := value[index]
		switch index {
		case 8, 13, 18, 23:
			if ch != '-' {
				return false
			}
		default:
			isHex := (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
			if !isHex {
				return false
			}
		}
	}
	return true
}

func truncateUTF8(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	limit := maxBytes
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func extractEventMessage(rawMap map[string]any) string {
	if msg := extractMessageValue(rawMap["message"]); msg != "" {
		return msg
	}
	return extractMessageValue(rawMap["logentry"])
}

func extractMessageValue(raw any) string {
	switch typed := raw.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		return firstNonEmpty(stringField(typed, "formatted"), stringField(typed, "message"))
	default:
		return ""
	}
}

func extractStringSlice(raw any) []string {
	slice, ok := raw.([]any)
	if !ok || len(slice) == 0 {
		return nil
	}
	result := make([]string, 0, len(slice))
	for _, entry := range slice {
		if str := stringifyValue(entry); str != "" {
			result = append(result, str)
		}
	}
	return result
}

func extractTraceContextField(rawMap map[string]any, field string) string {
	return extractTraceContextFieldFromMap(nestedMap(rawMap, "contexts", "trace"), field)
}

func extractTraceContextFieldFromMap(traceMap map[string]any, field string) string {
	if traceMap == nil {
		return ""
	}
	val := stringField(traceMap, field)
	if field == "trace_id" || field == "span_id" {
		return cleanHexID(val)
	}
	return val
}

func deriveEventTitle(excType, excValue, message, transactionName string) string {
	switch {
	case excType != "" && excValue != "":
		return excType + ": " + firstLine(excValue)
	case excType != "":
		return excType
	case excValue != "":
		return firstLine(excValue)
	case message != "":
		return firstLine(message)
	case transactionName != "":
		return transactionName
	default:
		return "<unlabeled event>"
	}
}

func deriveEventCulprit(explicitCulprit, transactionName string, exceptions []ExceptionInfo, logger string) string {
	if explicitCulprit != "" {
		return explicitCulprit
	}
	if transactionName != "" {
		return transactionName
	}
	if exc, ok := primaryException(exceptions); ok {
		if frame, hasFrame := topInAppFrame(exc.Frames); hasFrame {
			location := firstNonEmpty(frame.Module, frame.Filename, frame.AbsPath)
			switch {
			case location != "" && frame.Function != "":
				return location + "." + frame.Function
			case frame.Function != "":
				return frame.Function
			case location != "":
				return location
			}
		}
	}
	return logger
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

func nestedMap(root map[string]any, keys ...string) map[string]any {
	current := root
	for _, key := range keys {
		if current == nil {
			return nil
		}
		next, ok := current[key].(map[string]any)
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

func mapField(root map[string]any, key string) map[string]any {
	if root == nil {
		return nil
	}
	nested, _ := root[key].(map[string]any)
	return nested
}

func stringField(root map[string]any, key string) string {
	if root == nil {
		return ""
	}
	return stringifyValue(root[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cleanHexID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for index := range len(trimmed) {
		if trimmed[index] != '0' {
			return trimmed
		}
	}
	return ""
}

func newEventID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	// Set UUID v4 version and variant bits.
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return hex.EncodeToString(buf[:])
}

func parseRawTimestamp(raw json.RawMessage) (time.Time, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return time.Time{}, false
	}

	var value any
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return time.Time{}, false
	}
	return parseAnyTimestamp(value)
}

func parseAnyTimestamp(raw any) (time.Time, bool) {
	switch typed := raw.(type) {
	case string:
		return parseTimeString(typed)
	case json.Number:
		floatVal, err := typed.Float64()
		if err != nil {
			return time.Time{}, false
		}
		return parseUnixFloat(floatVal)
	case float64:
		return parseUnixFloat(typed)
	case int64:
		return parseUnixFloat(float64(typed))
	default:
		return time.Time{}, false
	}
}

func parseTimeString(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}

	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			if parsed.IsZero() {
				return time.Time{}, false
			}
			return parsed.UTC(), true
		}
	}

	if floatVal, err := strconv.ParseFloat(trimmed, 64); err == nil {
		return parseUnixFloat(floatVal)
	}
	return time.Time{}, false
}

func parseUnixFloat(seconds float64) (time.Time, bool) {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return time.Time{}, false
	}
	// Handle millisecond timestamps if an SDK ever transmits epoch ms.
	if seconds > 1e12 {
		seconds /= 1000
	}
	sec, frac := math.Modf(seconds)
	return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC(), true
}
