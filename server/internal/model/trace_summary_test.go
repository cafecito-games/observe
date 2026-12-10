// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTraceTagFilter(t *testing.T) {
	t.Parallel()

	tag, err := ParseTraceTagFilter("region=us-east-1")
	require.NoError(t, err)
	assert.Equal(t, TraceTagFilter{Key: "region", Value: "us-east-1"}, tag)

	// Values may contain additional "=" characters.
	tagWithEquals, err := ParseTraceTagFilter("url=https://example.com?a=1&b=2")
	require.NoError(t, err)
	assert.Equal(t, TraceTagFilter{Key: "url", Value: "https://example.com?a=1&b=2"}, tagWithEquals)

	for _, invalid := range []string{
		"",
		"noequals",
		"=value",
		"   =value",
		"key=",
		"key=   ",
		"=",
	} {
		_, parseErr := ParseTraceTagFilter(invalid)
		require.ErrorIs(t, parseErr, ErrInvalidQuery, "input=%q", invalid)
	}
}

func TestParseTraceTagFilters(t *testing.T) {
	t.Parallel()

	normalized, err := ParseTraceTagFilters([]string{
		" tier = pro ",
		"region=us-east-1",
		"region=us-east-1",
		"url=https://example.com?a=1&b=2",
	})
	require.NoError(t, err)
	assert.Equal(t, []TraceTagFilter{
		{Key: "region", Value: "us-east-1"},
		{Key: "tier", Value: "pro"},
		{Key: "url", Value: "https://example.com?a=1&b=2"},
	}, normalized)

	_, err = ParseTraceTagFilters([]string{"region=us-east-1", "region=eu-west-1"})
	require.ErrorIs(t, err, ErrInvalidQuery)

	_, err = ParseTraceTagFilters([]string{"region=us-east-1", "malformed"})
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestTraceCursorEncodeDecode(t *testing.T) {
	t.Parallel()

	original := TraceCursor{
		Version:        TraceCursorVersionCurrent,
		LastActivityNS: 1733832241123456789,
		TraceID:        "4f2a91be00112233445566778899aabb",
	}

	token, err := EncodeTraceCursor(original)
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	assert.NotContains(t, token, "=")

	decoded, err := DecodeTraceCursor(token)
	require.NoError(t, err)
	assert.Equal(t, original, decoded)

	t.Run("encode rejects invalid cursors", func(t *testing.T) {
		_, err := EncodeTraceCursor(TraceCursor{Version: 2, LastActivityNS: 100, TraceID: "abc"})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeTraceCursor(TraceCursor{Version: 1, LastActivityNS: -1, TraceID: "abc"})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeTraceCursor(TraceCursor{Version: 1, LastActivityNS: 100, TraceID: ""})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeTraceCursor(TraceCursor{Version: 1, LastActivityNS: 100, TraceID: " abc "})
		require.ErrorIs(t, err, ErrInvalidQuery)
	})

	t.Run("decode rejects malformed non-canonical and raw timestamp tokens", func(t *testing.T) {
		rawJSON := `{"v":1,"t":1733832241123456789,"id":"4f2a91be"}`
		paddedBase64 := base64.URLEncoding.EncodeToString([]byte(rawJSON))
		nonCanonicalWhitespace := base64.RawURLEncoding.EncodeToString([]byte(`{ "v": 1, "t": 100, "id": "abc" }`))
		wrongFieldOrder := base64.RawURLEncoding.EncodeToString([]byte(`{"id":"abc","t":100,"v":1}`))
		unknownField := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":"abc","extra":1}`))
		wrongVersion := base64.RawURLEncoding.EncodeToString([]byte(`{"v":99,"t":100,"id":"abc"}`))
		trailingJSON := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":"abc"}{}`))

		for _, badToken := range []string{
			"",
			"   ",
			" " + token,
			token + " ",
			"1733832241123456789",
			"not-base64!!!",
			paddedBase64,
			nonCanonicalWhitespace,
			wrongFieldOrder,
			unknownField,
			wrongVersion,
			trailingJSON,
		} {
			_, decodeErr := DecodeTraceCursor(badToken)
			require.ErrorIs(t, decodeErr, ErrInvalidQuery, "token=%q", badToken)
		}
	})
}
