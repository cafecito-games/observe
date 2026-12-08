// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package promscrape

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseExpositionFeatures(t *testing.T) {
	body := "" +
		"# A free-form comment line\r\n" +
		"\r\n" +
		"# HELP app_requests_total Total HTTP requests\r\n" +
		"# TYPE app_requests_total counter\r\n" +
		"app_requests_total{method=\"GET\",path=\"/a\\\"b\\\\c\\nd\",empty=\"\",} 1.5e+03 1700000000000\r\n" +
		"# TYPE app_temp gauge\r\n" +
		"app_temp 42.5\r\n" +
		"app_empty_braces{} -3.25e-2\r\n" +
		"app_nan NaN\r\n" +
		"app_pos_inf +Inf\r\n" +
		"app_neg_inf -Inf\r\n" +
		"# TYPE app_untyped untyped\r\n" +
		"app_untyped 7\r\n"

	parsed, err := Parse([]byte(body))
	require.NoError(t, err)
	assert.Zero(t, parsed.MalformedLines)

	assert.Equal(t, TypeCounter, parsed.Types["app_requests_total"])
	assert.Equal(t, TypeGauge, parsed.Types["app_temp"])
	assert.Equal(t, TypeUntyped, parsed.Types["app_untyped"])

	require.Len(t, parsed.Samples, 7)

	s0 := parsed.Samples[0]
	assert.Equal(t, "app_requests_total", s0.Name)
	assert.Equal(t, 1500.0, s0.Value)
	assert.True(t, s0.HasTimestamp)
	assert.Equal(t, int64(1700000000000), s0.TimestampMs)
	assert.Equal(t, []Label{
		{Name: "method", Value: "GET"},
		{Name: "path", Value: "/a\"b\\c\nd"},
		{Name: "empty", Value: ""},
	}, s0.Labels)

	assert.Equal(t, "app_temp", parsed.Samples[1].Name)
	assert.Empty(t, parsed.Samples[1].Labels)
	assert.Equal(t, 42.5, parsed.Samples[1].Value)
	assert.False(t, parsed.Samples[1].HasTimestamp)

	assert.Equal(t, "app_empty_braces", parsed.Samples[2].Name)
	assert.Empty(t, parsed.Samples[2].Labels)
	assert.InDelta(t, -0.0325, parsed.Samples[2].Value, 1e-12)

	assert.True(t, math.IsNaN(parsed.Samples[3].Value))
	assert.True(t, math.IsInf(parsed.Samples[4].Value, 1))
	assert.True(t, math.IsInf(parsed.Samples[5].Value, -1))
	assert.Equal(t, 7.0, parsed.Samples[6].Value)
}

func TestParseSingleMalformedLineSkippedValidRemainderKept(t *testing.T) {
	body := "" +
		"# TYPE pg_up gauge\n" +
		"pg_up 1\n" +
		"this line is malformed\n" +
		"bad_escape{k=\"\\t\"} 1\n" +
		"dup_label{a=\"1\",a=\"2\"} 1\n" +
		"bad_ts 1 not_an_int\n" +
		"extra_tokens 1 1700000000000 extra\n" +
		"go_underscores 1_000\n" +
		"# TYPE bad_type bogus\n" +
		"pg_database_size_bytes 1024\n"

	parsed, err := Parse([]byte(body))
	require.NoError(t, err)
	assert.Equal(t, 7, parsed.MalformedLines)
	require.Len(t, parsed.Samples, 2)
	assert.Equal(t, "pg_up", parsed.Samples[0].Name)
	assert.Equal(t, 1.0, parsed.Samples[0].Value)
	assert.Equal(t, "pg_database_size_bytes", parsed.Samples[1].Name)
	assert.Equal(t, 1024.0, parsed.Samples[1].Value)
}

func TestParseFailClosedErrors(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr error
	}{
		{
			name:    "empty body",
			body:    "",
			wantErr: ErrEmptyBody,
		},
		{
			name:    "whitespace only body",
			body:    "   \n\t\r\n  ",
			wantErr: ErrEmptyBody,
		},
		{
			name:    "wholly unparseable HTML body",
			body:    "<html>\n<body>502 Bad Gateway</body>\n</html>\n",
			wantErr: ErrUnparseableBody,
		},
		{
			name:    "truncated mid-number without trailing newline",
			body:    "# TYPE req_total counter\nreq_total 1",
			wantErr: ErrTruncatedBody,
		},
		{
			name:    "truncated mid-line without trailing newline",
			body:    "pg_up 1\npg_stat_database_numbackends",
			wantErr: ErrTruncatedBody,
		},
		{
			name:    "truncated mid-label without trailing newline",
			body:    "pg_up 1\npg_stat_database_numbackends{datname=\"app_",
			wantErr: ErrTruncatedBody,
		},
		{
			name:    "truncated mid-escape in label without trailing newline",
			body:    "pg_up 1\npg_stat_database_numbackends{datname=\"app\\",
			wantErr: ErrTruncatedBody,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.body))
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}
