// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
)

var (
	ErrEnvelopeTooLarge    = errors.New("envelope exceeds maximum allowed size")
	ErrAttachmentTooLarge  = errors.New("attachment exceeds maximum allowed size")
	ErrUnsupportedEncoding = errors.New("unsupported content encoding")
	ErrInvalidEnvelope     = errors.New("invalid sentry envelope")

	// ErrTooManyItems is returned when an envelope declares more items than the
	// configured limit. Framing is cheap per item but decoding is not, so the
	// count is bounded before any item is decoded.
	ErrTooManyItems = errors.New("envelope contains too many items")

	// ErrTooManyRecords is returned when the records decoded from an envelope
	// exceed the configured limit. One small compressed envelope can otherwise
	// expand into millions of decoded Go structs.
	ErrTooManyRecords = errors.New("envelope produced too many records")
	// ErrTooManyJSONNodes reports a payload with more JSON structure than the
	// envelope's node budget allows.
	ErrTooManyJSONNodes = errors.New("envelope payload is too complex")

	// ErrAttachmentsTooLarge is returned when the combined size of an
	// envelope's attachments exceeds the configured total, which the per
	// attachment limit alone does not bound.
	ErrAttachmentsTooLarge = errors.New("envelope attachments exceed maximum allowed total size")

	// ErrMetricContractViolation is returned when a trace_metric item violates
	// a project's strict metric contract during decoding (for example, an
	// unknown JSON field, missing name, invalid kind, non-finite value, or
	// malformed timestamp).
	ErrMetricContractViolation = errors.New("metric contract violation")
)

// EnvelopeLimits bounds the shape of a decoded envelope. A zero field means the
// corresponding limit is not enforced.
type EnvelopeLimits struct {
	// MaxItems bounds the number of items in one envelope.
	MaxItems int

	// MaxRecords bounds the total decoded records across every item category.
	MaxRecords int

	// MaxAttachmentsTotalBytes bounds the combined payload size of all
	// attachments in one envelope.
	MaxAttachmentsTotalBytes int64

	// MaxJSONNodes bounds the JSON structure, summed across every item in one
	// envelope. Decoding attacker-shaped JSON into Go values costs far more
	// memory than the bytes it arrived as — roughly 86 bytes per node, because
	// every value becomes a boxed interface and every object a map — so a
	// payload made of millions of tiny values expands by a factor of about 70.
	// Neither the item count nor the record count bounds that: one item, or one
	// record with a large enough attribute map, is enough.
	MaxJSONNodes int

	// MaxJSONObjectMembers bounds the members of any single JSON object and
	// MaxJSONArrayElements the elements of any single array; MaxJSONDepth
	// bounds nesting. Width is bounded separately from total structure, and
	// objects separately from arrays, because a wide map costs several times
	// more per node than the same structure spread across many narrow ones,
	// while a wide array is how a legitimate record batch arrives.
	MaxJSONObjectMembers int
	MaxJSONArrayElements int
	MaxJSONDepth         int
}

// DefaultEnvelopeLimits returns the limits applied when a caller supplies none.
func DefaultEnvelopeLimits() EnvelopeLimits {
	return EnvelopeLimits{
		MaxItems:                 config.DefaultMaxEnvelopeItems,
		MaxRecords:               config.DefaultMaxEnvelopeRecords,
		MaxAttachmentsTotalBytes: config.DefaultMaxAttachmentsTotalBytes,
		MaxJSONNodes:             config.DefaultMaxEnvelopeJSONNodes,
		MaxJSONObjectMembers:     config.DefaultMaxEnvelopeJSONObjectMembers,
		MaxJSONArrayElements:     config.DefaultMaxEnvelopeJSONArrayElements,
		MaxJSONDepth:             config.DefaultMaxEnvelopeJSONDepth,
	}
}

// withDefaults fills unset fields from DefaultEnvelopeLimits.
func (l EnvelopeLimits) withDefaults() EnvelopeLimits {
	defaults := DefaultEnvelopeLimits()
	if l.MaxItems <= 0 {
		l.MaxItems = defaults.MaxItems
	}
	if l.MaxRecords <= 0 {
		l.MaxRecords = defaults.MaxRecords
	}
	if l.MaxAttachmentsTotalBytes <= 0 {
		l.MaxAttachmentsTotalBytes = defaults.MaxAttachmentsTotalBytes
	}
	if l.MaxJSONNodes <= 0 {
		l.MaxJSONNodes = defaults.MaxJSONNodes
	}
	if l.MaxJSONObjectMembers <= 0 {
		l.MaxJSONObjectMembers = defaults.MaxJSONObjectMembers
	}
	if l.MaxJSONArrayElements <= 0 {
		l.MaxJSONArrayElements = defaults.MaxJSONArrayElements
	}
	if l.MaxJSONDepth <= 0 {
		l.MaxJSONDepth = defaults.MaxJSONDepth
	}
	return l
}

// EnvelopeHeader represents the JSON header on the first line of a Sentry envelope.
type EnvelopeHeader struct {
	EventID string            `json:"event_id,omitempty"`
	SentAt  json.RawMessage   `json:"sent_at,omitempty"`
	DSN     string            `json:"dsn,omitempty"`
	Trace   map[string]string `json:"trace,omitempty"`
}

// SentAtTime parses the header's sent_at field if present.
func (h EnvelopeHeader) SentAtTime() (time.Time, bool) {
	if len(h.SentAt) == 0 {
		return time.Time{}, false
	}
	return parseRawTimestamp(h.SentAt)
}

// ItemHeader represents the JSON header preceding each Sentry envelope item payload.
type ItemHeader struct {
	Type           string `json:"type"`
	Length         *int64 `json:"length,omitempty"`
	Filename       string `json:"filename,omitempty"`
	ContentType    string `json:"content_type,omitempty"`
	AttachmentType string `json:"attachment_type,omitempty"`
	ItemCount      *int   `json:"item_count,omitempty"`
}

// RawItem holds one parsed item header and its raw payload bytes.
type RawItem struct {
	Header  ItemHeader
	Payload []byte
}

// RawEnvelope holds the parsed envelope header and all framed items.
type RawEnvelope struct {
	Header EnvelopeHeader
	Items  []RawItem
}

// DecompressBody decompresses an incoming HTTP request body according to Content-Encoding
// while bounding the decompressed size to maxBytes (zip-bomb protection).
func DecompressBody(rawBody []byte, contentEncoding string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = config.DefaultMaxEnvelopeBytes
	}

	encoding := strings.ToLower(strings.TrimSpace(contentEncoding))
	switch encoding {
	case "", "identity":
		if int64(len(rawBody)) > maxBytes {
			return nil, fmt.Errorf("%w: %d > %d", ErrEnvelopeTooLarge, len(rawBody), maxBytes)
		}
		return rawBody, nil

	case "gzip", "x-gzip":
		reader, err := gzip.NewReader(bytes.NewReader(rawBody))
		if err != nil {
			return nil, fmt.Errorf("%w: gzip header: %v", ErrInvalidEnvelope, err)
		}
		defer func() { _ = reader.Close() }()
		return readBounded(reader, maxBytes)

	case "deflate":
		zlibReader, err := zlib.NewReader(bytes.NewReader(rawBody))
		if err == nil {
			defer func() { _ = zlibReader.Close() }()
			return readBounded(zlibReader, maxBytes)
		}
		flateReader := flate.NewReader(bytes.NewReader(rawBody))
		defer func() { _ = flateReader.Close() }()
		return readBounded(flateReader, maxBytes)

	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedEncoding, contentEncoding)
	}
}

func readBounded(reader io.Reader, maxBytes int64) ([]byte, error) {
	limited := io.LimitReader(reader, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("%w: decompress: %v", ErrInvalidEnvelope, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: exceeds %d bytes", ErrEnvelopeTooLarge, maxBytes)
	}
	return data, nil
}

// PeekEnvelopeDSN extracts the dsn field from line 1 of an uncompressed envelope without
// parsing its items. Returns empty string if absent or malformed.
func PeekEnvelopeDSN(data []byte) string {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	line, _, _ := bytes.Cut(trimmed, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return ""
	}
	var header struct {
		DSN string `json:"dsn"`
	}
	if err := json.Unmarshal(line, &header); err != nil {
		return ""
	}
	return strings.TrimSpace(header.DSN)
}

// ParseEnvelope parses a Sentry envelope supporting both explicit length-prefixed
// items (binary attachments, payloads with embedded newlines) and implicit
// newline-delimited items (length omitted).
//
// maxItems bounds the number of framed items; zero or less means unlimited. The
// bound belongs here rather than in the caller because framing is where the
// allocation happens: an item frame can be as short as "{}\n\n", so an envelope
// inside max_envelope_bytes can carry millions of them and occupy orders of
// magnitude more memory in RawEnvelope.Items than it did on the wire. Checking
// the count after framing would report the right error having already paid for
// it.
func ParseEnvelope(data []byte, maxItems int) (*RawEnvelope, error) {
	remaining := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(remaining)) == 0 {
		return nil, fmt.Errorf("%w: empty envelope", ErrInvalidEnvelope)
	}

	headerLine, rest, found := bytes.Cut(remaining, []byte("\n"))
	headerLine = bytes.TrimSuffix(headerLine, []byte("\r"))
	if len(bytes.TrimSpace(headerLine)) == 0 {
		return nil, fmt.Errorf("%w: missing envelope header", ErrInvalidEnvelope)
	}

	var envHeader EnvelopeHeader
	if err := json.Unmarshal(headerLine, &envHeader); err != nil {
		return nil, fmt.Errorf("%w: envelope header: %v", ErrInvalidEnvelope, err)
	}

	envelope := &RawEnvelope{
		Header: envHeader,
	}

	if !found {
		return envelope, nil
	}

	remaining = rest
	for len(remaining) > 0 {
		// Skip empty lines between items or trailing newlines.
		if remaining[0] == '\n' {
			remaining = remaining[1:]
			continue
		}
		if remaining[0] == '\r' && len(remaining) > 1 && remaining[1] == '\n' {
			remaining = remaining[2:]
			continue
		}

		itemHeaderLine, afterHeader, hasPayloadLine := bytes.Cut(remaining, []byte("\n"))
		itemHeaderLine = bytes.TrimSuffix(itemHeaderLine, []byte("\r"))
		if len(bytes.TrimSpace(itemHeaderLine)) == 0 {
			remaining = afterHeader
			continue
		}

		var itemHeader ItemHeader
		if err := json.Unmarshal(itemHeaderLine, &itemHeader); err != nil {
			return nil, fmt.Errorf("%w: item header: %v", ErrInvalidEnvelope, err)
		}

		var payload []byte
		if itemHeader.Length != nil {
			expectedLength := *itemHeader.Length
			if expectedLength < 0 {
				return nil, fmt.Errorf("%w: negative item length %d", ErrInvalidEnvelope, expectedLength)
			}
			if !hasPayloadLine && expectedLength > 0 {
				return nil, fmt.Errorf("%w: truncated item payload", ErrInvalidEnvelope)
			}
			if int64(len(afterHeader)) < expectedLength {
				return nil, fmt.Errorf("%w: item payload length %d exceeds remaining %d bytes", ErrInvalidEnvelope, expectedLength, len(afterHeader))
			}

			payload = afterHeader[:expectedLength]
			remaining = afterHeader[expectedLength:]

			// Consume a single optional trailing newline after an explicit-length payload.
			if len(remaining) > 0 && remaining[0] == '\n' {
				remaining = remaining[1:]
			} else if len(remaining) > 1 && remaining[0] == '\r' && remaining[1] == '\n' {
				remaining = remaining[2:]
			}
		} else {
			if !hasPayloadLine {
				remaining = nil
			} else {
				payloadLine, afterPayload, _ := bytes.Cut(afterHeader, []byte("\n"))
				payload = bytes.TrimSuffix(payloadLine, []byte("\r"))
				remaining = afterPayload
			}
		}

		if maxItems > 0 && len(envelope.Items) >= maxItems {
			return nil, fmt.Errorf("%w: more than %d items", ErrTooManyItems, maxItems)
		}
		envelope.Items = append(envelope.Items, RawItem{
			Header:  itemHeader,
			Payload: payload,
		})
	}

	return envelope, nil
}

// jsonShapeLimits bounds the shape of a JSON payload.
type jsonShapeLimits struct {
	maxNodes         int
	maxObjectMembers int
	maxArrayElements int
	maxDepth         int
}

// scanJSONShape measures a JSON payload's structure without decoding it and
// refuses it as soon as any bound is passed.
//
// This is deliberately a byte scan: it is the bound that has to precede
// decoding, so it cannot afford to allocate what it is measuring.
// json.Decoder.Token would box every token and cost as much as the decode it
// gates.
//
// Objects and arrays are bounded separately because the semantics differ and so
// does the cost. Records legitimately arrive as a batch array of up to
// max_envelope_records elements, so arrays must stay loose; attributes arrive as
// object members, a handful per record in real telemetry, and that is where the
// expense concentrates. Measured decode is about 250 bytes per node at ten
// attributes per record but over 1000 at a thousand, because a wider map pays
// for repeated rehashing on the way up.
//
// Node count alone does not predict cost.
// Measured decode cost ranges from about 86 bytes per node for an array of
// empty objects to over 1000 for one object with hundreds of thousands of
// members, since a single enormous map pays for oversized buckets and repeated
// rehashing. Bounding width as well as total structure is what separates a
// pathological payload from ordinary telemetry of the same node count: real
// records carry a handful of attributes each, not a map of 300,000.
func scanJSONShape(payload []byte, limits jsonShapeLimits, alreadyCounted int) (int, error) {
	nodes := alreadyCounted
	inString := false
	escaped := false

	// One counter per nesting level, tracking whether it is an object or an
	// array. Depth is bounded below, so this cannot grow without limit.
	type container struct {
		isObject bool
		members  int
	}
	var open []container
	depth := 0

	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrTooManyJSONNodes, fmt.Sprintf(format, args...))
	}

	for _, b := range payload {
		if inString {
			switch {
			case escaped:
				escaped = false
			case b == '\\':
				escaped = true
			case b == '"':
				inString = false
			}
			continue
		}

		switch b {
		case '"':
			inString = true
		case '{', '[':
			nodes++
			depth++
			if limits.maxDepth > 0 && depth > limits.maxDepth {
				return nodes, fail("nested deeper than %d levels", limits.maxDepth)
			}
			open = append(open, container{isObject: b == '{', members: 1})
		case '}', ']':
			if depth > 0 {
				depth--
				open = open[:len(open)-1]
			}
		case ',':
			nodes++
			if len(open) > 0 {
				current := &open[len(open)-1]
				current.members++
				limit, kind := limits.maxArrayElements, "array"
				if current.isObject {
					limit, kind = limits.maxObjectMembers, "object"
				}
				if limit > 0 && current.members > limit {
					return nodes, fail("a single JSON %s holds more than %d members", kind, limit)
				}
			}
		}
		if limits.maxNodes > 0 && nodes > limits.maxNodes {
			return nodes, fail("more than %d JSON nodes; send fewer or larger items", limits.maxNodes)
		}
	}
	return nodes, nil
}

// jsonShape returns the scanner bounds for these limits.
func (l EnvelopeLimits) jsonShape() jsonShapeLimits {
	return jsonShapeLimits{
		maxNodes:         l.MaxJSONNodes,
		maxObjectMembers: l.MaxJSONObjectMembers,
		maxArrayElements: l.MaxJSONArrayElements,
		maxDepth:         l.MaxJSONDepth,
	}
}
