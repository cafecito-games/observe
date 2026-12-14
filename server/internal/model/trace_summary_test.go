// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"encoding/base64"
	"strings"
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

func TestTraceCursorV2EncodeDecodeAndTampering(t *testing.T) {
	t.Parallel()

	validHash := strings.Repeat("a", 64)

	t.Run("round trips complete partial epoch-zero and cross-window cursors", func(t *testing.T) {
		cases := []TraceCursor{
			{
				Version:         TraceCursorVersionCoverage,
				LastActivityNS:  1733832241123456789,
				TraceID:         "4f2a91be00112233445566778899aabb",
				RequestedFromNS: 1733828641123456789,
				RequestedToNS:   1733832241123456789,
				EffectiveFromNS: 1733828641123456789,
				FilterHash:      validHash,
			},
			{
				Version:         TraceCursorVersionCoverage,
				LastActivityNS:  1733832241123456789,
				TraceID:         "4f2a91be00112233445566778899aabb",
				RequestedFromNS: 1733828641123456789,
				RequestedToNS:   1733832241123456789,
				EffectiveFromNS: 1733830000000000001,
				FilterHash:      validHash,
			},
			{
				Version:         TraceCursorVersionCoverage,
				LastActivityNS:  500,
				TraceID:         "epoch-zero-trace",
				RequestedFromNS: 0,
				RequestedToNS:   1000,
				EffectiveFromNS: 0,
				FilterHash:      validHash,
			},
			{
				// Cross-window hydrated trace may have last activity strictly after requested_to.
				Version:         TraceCursorVersionCoverage,
				LastActivityNS:  2000,
				TraceID:         "cross-window-trace",
				RequestedFromNS: 100,
				RequestedToNS:   1000,
				EffectiveFromNS: 500,
				FilterHash:      validHash,
			},
		}

		for _, original := range cases {
			token, err := EncodeTraceCursor(original)
			require.NoError(t, err)
			assert.NotEmpty(t, token)
			assert.NotContains(t, token, "=")

			decoded, err := DecodeTraceCursor(token)
			require.NoError(t, err)
			assert.Equal(t, original, decoded)
		}
	})

	t.Run("encode rejects invalid v1 metadata and invalid v2 bounds or filter hash", func(t *testing.T) {
		badCursors := []TraceCursor{
			{Version: TraceCursorVersionCurrent, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 10},
			{Version: TraceCursorVersionCurrent, LastActivityNS: 100, TraceID: "abc", FilterHash: validHash},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: -1, RequestedToNS: 100, EffectiveFromNS: 0, FilterHash: validHash},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 40, FilterHash: validHash},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 80, EffectiveFromNS: 90, FilterHash: validHash},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 60, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 70, FilterHash: validHash},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 50, FilterHash: ""},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 50, FilterHash: strings.Repeat("A", 64)},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 50, FilterHash: strings.Repeat("g", 64)},
			{Version: TraceCursorVersionCoverage, LastActivityNS: 100, TraceID: "abc", RequestedFromNS: 50, RequestedToNS: 100, EffectiveFromNS: 50, FilterHash: "deadbeef"},
		}
		for index, bad := range badCursors {
			_, err := EncodeTraceCursor(bad)
			require.ErrorIs(t, err, ErrInvalidQuery, "case %d", index)
		}
	})

	t.Run("decode rejects tampered v1 and v2 payloads", func(t *testing.T) {
		encodeRaw := func(raw string) string {
			return base64.RawURLEncoding.EncodeToString([]byte(raw))
		}
		tampered := []string{
			encodeRaw(`{"v":1,"t":100,"id":"abc","rf":0,"rt":100,"ef":0,"f":"` + validHash + `"}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc"}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc","rf":10,"rt":100,"f":"` + validHash + `"}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc","rf":10,"rt":100,"ef":10,"f":"` + validHash + `","extra":true}`),
			encodeRaw(`{"f":"` + validHash + `","ef":10,"rt":100,"rf":10,"id":"abc","t":100,"v":2}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc","rf":50,"rt":100,"ef":40,"f":"` + validHash + `"}`),
			encodeRaw(`{"v":2,"t":60,"id":"abc","rf":50,"rt":100,"ef":70,"f":"` + validHash + `"}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc","rf":50,"rt":100,"ef":50,"f":"` + strings.Repeat("A", 64) + `"}`),
			encodeRaw(`{"v":2,"t":100,"id":"abc","rf":50,"rt":100,"ef":50,"f":"` + validHash + `"}{}`),
			encodeRaw(`{"v":3,"t":100,"id":"abc","rf":50,"rt":100,"ef":50,"f":"` + validHash + `"}`),
			base64.URLEncoding.EncodeToString([]byte(`{"v":2,"t":100,"id":"abc","rf":50,"rt":100,"ef":50,"f":"` + validHash + `"}`)),
		}
		for index, token := range tampered {
			_, err := DecodeTraceCursor(token)
			require.ErrorIs(t, err, ErrInvalidQuery, "case %d", index)
		}
	})
}
