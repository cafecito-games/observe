// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogCursorEncodeDecode(t *testing.T) {
	t.Parallel()

	original := LogCursor{
		Version:     LogCursorVersionCurrent,
		TimestampNS: 1796743514202888000,
		ID:          42,
	}

	token, err := EncodeLogCursor(original)
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	assert.NotContains(t, token, "=")

	decoded, err := DecodeLogCursor(token)
	require.NoError(t, err)
	assert.Equal(t, original, decoded)
	assert.False(t, decoded.Legacy)

	t.Run("decode accepts legacy non-negative numeric cursors", func(t *testing.T) {
		legacyZero, err := DecodeLogCursor("0")
		require.NoError(t, err)
		assert.True(t, legacyZero.Legacy)
		assert.Equal(t, int64(0), legacyZero.TimestampNS)
		assert.Equal(t, int64(0), legacyZero.ID)

		legacyTS, err := DecodeLogCursor("1796743514202888000")
		require.NoError(t, err)
		assert.True(t, legacyTS.Legacy)
		assert.Equal(t, int64(1796743514202888000), legacyTS.TimestampNS)
		assert.Equal(t, int64(0), legacyTS.ID)
	})

	t.Run("encode rejects invalid cursors", func(t *testing.T) {
		_, err := EncodeLogCursor(LogCursor{Version: 2, TimestampNS: 100, ID: 1})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeLogCursor(LogCursor{Version: 1, TimestampNS: -1, ID: 1})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeLogCursor(LogCursor{Version: 1, TimestampNS: 100, ID: 0})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeLogCursor(LogCursor{Version: 1, TimestampNS: 100, ID: -5})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = EncodeLogCursor(LogCursor{Version: 1, TimestampNS: 100, ID: 1, Legacy: true})
		require.ErrorIs(t, err, ErrInvalidQuery)
	})

	t.Run("decode rejects malformed non-canonical and invalid tokens", func(t *testing.T) {
		rawJSON := `{"v":1,"t":1796743514202888000,"id":4}`
		paddedBase64 := base64.URLEncoding.EncodeToString([]byte(rawJSON))
		require.Contains(t, paddedBase64, "=")
		nonCanonicalWhitespace := base64.RawURLEncoding.EncodeToString([]byte(`{ "v": 1, "t": 100, "id": 1 }`))
		wrongFieldOrder := base64.RawURLEncoding.EncodeToString([]byte(`{"id":1,"t":100,"v":1}`))
		unknownField := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":1,"extra":true}`))
		wrongVersion := base64.RawURLEncoding.EncodeToString([]byte(`{"v":99,"t":100,"id":1}`))
		negativeTimestamp := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":-1,"id":1}`))
		zeroID := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":0}`))
		negativeID := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":-2}`))
		trailingJSON := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"t":100,"id":1}{}`))

		for _, badToken := range []string{
			"",
			"   ",
			" " + token,
			token + " ",
			"-1",
			"+100",
			"99999999999999999999999999999",
			"not-base64!!!",
			paddedBase64,
			nonCanonicalWhitespace,
			wrongFieldOrder,
			unknownField,
			wrongVersion,
			negativeTimestamp,
			zeroID,
			negativeID,
			trailingJSON,
		} {
			_, decodeErr := DecodeLogCursor(badToken)
			require.ErrorIs(t, decodeErr, ErrInvalidQuery, "token=%q", badToken)
		}
	})
}
