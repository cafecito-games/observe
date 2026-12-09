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

	// ErrAttachmentsTooLarge is returned when the combined size of an
	// envelope's attachments exceeds the configured total, which the per
	// attachment limit alone does not bound.
	ErrAttachmentsTooLarge = errors.New("envelope attachments exceed maximum allowed total size")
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
}

// DefaultEnvelopeLimits returns the limits applied when a caller supplies none.
func DefaultEnvelopeLimits() EnvelopeLimits {
	return EnvelopeLimits{
		MaxItems:                 config.DefaultMaxEnvelopeItems,
		MaxRecords:               config.DefaultMaxEnvelopeRecords,
		MaxAttachmentsTotalBytes: config.DefaultMaxAttachmentsTotalBytes,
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
