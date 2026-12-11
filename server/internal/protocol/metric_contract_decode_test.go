// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func buildRawTraceMetricEnvelope(headerJSON, itemsJSON string) []byte {
	var buf bytes.Buffer
	buf.WriteString(headerJSON)
	buf.WriteByte('\n')
	itemHeader, _ := json.Marshal(map[string]any{
		"type":   "trace_metric",
		"length": len(itemsJSON),
	})
	buf.Write(itemHeader)
	buf.WriteByte('\n')
	buf.WriteString(itemsJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func TestDecodeEnvelopeAt_StrictMetricContractRejectsMalformedItems(t *testing.T) {
	t.Parallel()

	strictProject := config.ProjectConfig{
		ID:         "1",
		PublicKeys: []string{"key-1"},
		MetricContract: &config.MetricContractConfig{
			Metrics: []config.MetricRuleConfig{
				{Name: "client.fps", Kind: config.MetricKindDistribution},
			},
		},
	}
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		itemsJSON string
	}{
		{
			name:      "unknown JSON field in item",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"extra_field":1}]}`,
		},
		{
			name:      "case-different unknown JSON field",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":999,"VALUE":42}]}`,
		},
		{
			name:      "duplicate JSON field in item",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":999,"value":42}]}`,
		},
		{
			name:      "explicit null timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":null}]}`,
		},
		{
			name:      "missing name",
			itemsJSON: `{"items":[{"type":"distribution","value":60}]}`,
		},
		{
			name:      "whitespace-only name",
			itemsJSON: `{"items":[{"name":"   ","type":"distribution","value":60}]}`,
		},
		{
			name:      "unknown metric type",
			itemsJSON: `{"items":[{"name":"client.fps","type":"set","value":60}]}`,
		},
		{
			name:      "missing metric type",
			itemsJSON: `{"items":[{"name":"client.fps","value":60}]}`,
		},
		{
			name:      "missing value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution"}]}`,
		},
		{
			name:      "null value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":null}]}`,
		},
		{
			name:      "string NaN value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"NaN"}]}`,
		},
		{
			name:      "string Infinity value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"Infinity"}]}`,
		},
		{
			name:      "string -Infinity value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"-Infinity"}]}`,
		},
		{
			name:      "overflowing float value (+Inf)",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":1e309}]}`,
		},
		{
			name:      "negative overflowing float value (-Inf)",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":-1e309}]}`,
		},
		{
			name:      "quoted numeric string value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"60"}]}`,
		},
		{
			name:      "boolean value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":true}]}`,
		},
		{
			name:      "malformed string timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":"not-a-date"}]}`,
		},
		{
			name:      "negative unix timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":-1}]}`,
		},
		{
			name:      "zero unix timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":0}]}`,
		},
		{
			name:      "unrepresentable huge numeric timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":1e100}]}`,
		},
		{
			name:      "unrepresentable huge numeric string timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":"1e100"}]}`,
		},
		{
			name:      "timezone offset pushing UTC year past 9999",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":"9999-12-31T23:59:59-01:00"}]}`,
		},
		{
			name:      "timezone offset pushing UTC year before 1970",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":"1970-01-01T00:00:00+01:00"}]}`,
		},
		{
			name:      "non-object item in items array",
			itemsJSON: `{"items":[null]}`,
		},
		{
			name:      "mixed valid and malformed items fails atomically",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60},{"name":"client.fps","type":"distribution","value":1e309}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := buildRawTraceMetricEnvelope(`{}`, tc.itemsJSON)
			decoded, err := DecodeEnvelopeAt(
				strictProject,
				env,
				"",
				config.DefaultMaxEnvelopeBytes,
				config.DefaultMaxAttachmentBytes,
				DefaultEnvelopeLimits(),
				fixedNow,
			)
			require.Error(t, err)
			assert.Nil(t, decoded)
			assert.ErrorIs(t, err, ErrMetricContractViolation)
		})
	}
}

func TestDecodeEnvelopeAt_StrictMetricContractAcceptsValidItemsAndCountAlias(t *testing.T) {
	t.Parallel()

	strictProject := config.ProjectConfig{
		ID:         "1",
		PublicKeys: []string{"key-1"},
		MetricContract: &config.MetricContractConfig{
			Metrics: []config.MetricRuleConfig{
				{Name: "client.clicks", Kind: config.MetricKindCounter},
			},
		},
	}
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	env := buildRawTraceMetricEnvelope(
		`{}`,
		`{"items":[{"name":"client.clicks","type":"count","value":3,"unit":"none","attributes":{"platform":{"type":"string","value":"ios"}}}]}`,
	)
	decoded, err := DecodeEnvelopeAt(
		strictProject,
		env,
		"",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
		fixedNow,
	)
	require.NoError(t, err)
	require.Len(t, decoded.Metrics, 1)
	assert.Equal(t, "client.clicks", decoded.Metrics[0].Name)
	assert.Equal(t, model.MetricTypeCounter, decoded.Metrics[0].Type)
	assert.InDelta(t, 3.0, decoded.Metrics[0].Value, 1e-9)
	assert.Equal(t, fixedNow, decoded.Metrics[0].Timestamp)
	assert.Equal(t, "ios", decoded.Metrics[0].Attributes["platform"])
}

func TestDecodeEnvelopeAt_StrictMetricContractExactUnixMilliTimestamp(t *testing.T) {
	t.Parallel()

	strictProject := config.ProjectConfig{
		ID:         "1",
		PublicKeys: []string{"key-1"},
		MetricContract: &config.MetricContractConfig{
			Metrics: []config.MetricRuleConfig{
				{Name: "client.fps", Kind: config.MetricKindGauge},
			},
		},
	}
	wantTS := time.Date(2026, 6, 1, 12, 0, 0, 100_000_000, time.UTC) // 1780315200100 ms

	env := buildRawTraceMetricEnvelope(
		`{}`,
		`{"items":[{"name":"client.fps","type":"gauge","value":60,"timestamp":1780315200100}]}`,
	)
	decoded, err := DecodeEnvelopeAt(
		strictProject,
		env,
		"",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
		wantTS.Add(time.Hour),
	)
	require.NoError(t, err)
	require.Len(t, decoded.Metrics, 1)
	assert.Equal(t, wantTS, decoded.Metrics[0].Timestamp)
}

func TestDecodeEnvelopeAt_LegacyProjectStillSkipsInvalidMetricItems(t *testing.T) {
	t.Parallel()

	legacyProject := config.ProjectConfig{
		ID:         "1",
		PublicKeys: []string{"key-1"},
	}
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	env := buildRawTraceMetricEnvelope(
		`{}`,
		`{"items":[{"name":"valid.metric","type":"gauge","value":12,"extra_field":"ignored"},{"name":"","type":"gauge","value":1},{"name":"bad.val","type":"gauge","value":1e309}]}`,
	)
	decoded, err := DecodeEnvelopeAt(
		legacyProject,
		env,
		"",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
		fixedNow,
	)
	require.NoError(t, err)
	require.Len(t, decoded.Metrics, 1)
	assert.Equal(t, "valid.metric", decoded.Metrics[0].Name)
	assert.InDelta(t, 12.0, decoded.Metrics[0].Value, 1e-9)
}
