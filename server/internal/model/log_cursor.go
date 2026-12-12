// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// LogCursorVersionCurrent is the canonical version tag encoded in opaque
// log pagination cursors.
const LogCursorVersionCurrent = 1

// LogCursor identifies a deterministic position in the log total order
// (ts_ns DESC, id DESC). Legacy numeric cursors from older clients set
// Legacy=true and filter strictly by ts_ns < TimestampNS.
type LogCursor struct {
	Version     int   `json:"v"`
	TimestampNS int64 `json:"t"`
	ID          int64 `json:"id"`
	Legacy      bool  `json:"-"`
}

// EncodeLogCursor encodes cursor into a canonical URL-safe opaque token.
func EncodeLogCursor(cursor LogCursor) (string, error) {
	if cursor.Legacy {
		return "", fmt.Errorf("%w: cannot encode legacy numeric log cursor as opaque token", ErrInvalidQuery)
	}
	if cursor.Version != LogCursorVersionCurrent {
		return "", fmt.Errorf("%w: unsupported log cursor version %d", ErrInvalidQuery, cursor.Version)
	}
	if cursor.TimestampNS < 0 {
		return "", fmt.Errorf("%w: log cursor timestamp must be non-negative", ErrInvalidQuery)
	}
	if cursor.ID <= 0 {
		return "", fmt.Errorf("%w: log cursor id must be positive", ErrInvalidQuery)
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(cursor); err != nil {
		return "", fmt.Errorf("%w: encode log cursor: %v", ErrInvalidQuery, err)
	}
	canonicalJSON := bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
	return base64.RawURLEncoding.EncodeToString(canonicalJSON), nil
}

// DecodeLogCursor decodes and validates either a canonical URL-safe opaque log
// cursor token or a legacy non-negative decimal nanosecond timestamp cursor.
// Malformed, non-canonical, unknown-field, or unsupported-version tokens fail
// closed with ErrInvalidQuery.
func DecodeLogCursor(token string) (LogCursor, error) {
	if token == "" || strings.TrimSpace(token) != token {
		return LogCursor{}, fmt.Errorf("%w: malformed log cursor", ErrInvalidQuery)
	}

	if isASCIIDigits(token) {
		parsed, err := strconv.ParseInt(token, 10, 64)
		if err != nil || parsed < 0 {
			return LogCursor{}, fmt.Errorf("%w: invalid legacy numeric log cursor %q", ErrInvalidQuery, token)
		}
		return LogCursor{
			TimestampNS: parsed,
			Legacy:      true,
		}, nil
	}

	rawJSON, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return LogCursor{}, fmt.Errorf("%w: invalid log cursor encoding", ErrInvalidQuery)
	}

	decoder := json.NewDecoder(bytes.NewReader(rawJSON))
	decoder.DisallowUnknownFields()

	var cursor LogCursor
	if err := decoder.Decode(&cursor); err != nil {
		return LogCursor{}, fmt.Errorf("%w: invalid log cursor payload", ErrInvalidQuery)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return LogCursor{}, fmt.Errorf("%w: invalid log cursor payload", ErrInvalidQuery)
	}

	canonicalToken, err := EncodeLogCursor(cursor)
	if err != nil {
		return LogCursor{}, err
	}
	if canonicalToken != token {
		return LogCursor{}, fmt.Errorf("%w: non-canonical log cursor", ErrInvalidQuery)
	}
	return cursor, nil
}

func isASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for index := range len(value) {
		ch := value[index]
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}
