// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricUnitConstants(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "millisecond", UnitMillisecond)
	assert.Equal(t, "second", UnitSecond)
	assert.Equal(t, "byte", UnitByte)
	assert.Equal(t, "percent", UnitPercent)
}

func TestMetricHelpersEncodeWireRecords(t *testing.T) {
	t.Parallel()

	recorder := newRecorder(t)
	client := newTestClient(t, recorder, nil)

	ctx := context.Background()
	require.NoError(t, client.RecordCounter(ctx, "orders.created", 7, Attributes{"region": "us-east"}))
	require.NoError(t, client.RecordCounter(ctx, "orders.zero", 0, nil))
	require.NoError(t, client.RecordGauge(ctx, "memory.heap", 4096.5, UnitByte, Attributes{"pool": "main"}))
	require.NoError(t, client.RecordGauge(ctx, "cpu.utilization", 62.5, UnitPercent, nil))
	require.NoError(t, client.RecordDistribution(ctx, "request.duration", 0.375, UnitSecond, Attributes{"route": "/items"}))
	require.NoError(t, client.RecordDuration(ctx, "tick.elapsed", 1500*time.Microsecond, Attributes{"shard": 4}))
	require.NoError(t, client.RecordDuration(ctx, "tick.zero", 0, nil))
	require.NoError(t, flush(t, client), "Flush")

	envelope := parseEnvelope(t, recorder.envelopes()[0])
	entries := envelope.itemsOfType(t, "trace_metric")
	require.Len(t, entries, 7)

	byName := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		byName[name] = entry
	}

	counter := byName["orders.created"]
	assert.Equal(t, "counter", counter["type"])
	assert.Equal(t, "7", string(mustRemarshal(t, counter["value"])))
	assert.NotContains(t, counter, "unit")
	counterAttributes, _ := counter["attributes"].(map[string]any)
	assertTypedAttribute(t, counterAttributes, "region", "string", "us-east")

	zeroCounter := byName["orders.zero"]
	assert.Equal(t, "counter", zeroCounter["type"])
	assert.Equal(t, "0", string(mustRemarshal(t, zeroCounter["value"])))

	memoryGauge := byName["memory.heap"]
	assert.Equal(t, "gauge", memoryGauge["type"])
	assert.Equal(t, UnitByte, memoryGauge["unit"])
	assert.InDelta(t, 4096.5, memoryGauge["value"], 0.0001)
	memoryAttributes, _ := memoryGauge["attributes"].(map[string]any)
	assertTypedAttribute(t, memoryAttributes, "pool", "string", "main")

	cpuGauge := byName["cpu.utilization"]
	assert.Equal(t, "gauge", cpuGauge["type"])
	assert.Equal(t, UnitPercent, cpuGauge["unit"])
	assert.InDelta(t, 62.5, cpuGauge["value"], 0.0001)

	distribution := byName["request.duration"]
	assert.Equal(t, "distribution", distribution["type"])
	assert.Equal(t, UnitSecond, distribution["unit"])
	assert.InDelta(t, 0.375, distribution["value"], 0.0001)
	distributionAttributes, _ := distribution["attributes"].(map[string]any)
	assertTypedAttribute(t, distributionAttributes, "route", "string", "/items")

	duration := byName["tick.elapsed"]
	assert.Equal(t, "distribution", duration["type"])
	assert.Equal(t, UnitMillisecond, duration["unit"])
	assert.InDelta(t, 1.5, duration["value"], 0.0001)
	durationAttributes, _ := duration["attributes"].(map[string]any)
	assertTypedAttribute(t, durationAttributes, "shard", "integer", float64(4))

	zeroDuration := byName["tick.zero"]
	assert.Equal(t, "distribution", zeroDuration["type"])
	assert.Equal(t, UnitMillisecond, zeroDuration["unit"])
	assert.InDelta(t, 0.0, zeroDuration["value"], 0.0001)
}

func TestMetricHelpersRejectInvalidInput(t *testing.T) {
	t.Parallel()

	recorder := newRecorder(t)
	client := newTestClient(t, recorder, nil)
	ctx := context.Background()

	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "counter empty name",
			call: func() error { return client.RecordCounter(ctx, "   ", 1, nil) },
		},
		{
			name: "counter invalid attribute",
			call: func() error { return client.RecordCounter(ctx, "requests", 1, Attributes{" ": "x"}) },
		},
		{
			name: "gauge empty name",
			call: func() error { return client.RecordGauge(ctx, "", 1.0, UnitByte, nil) },
		},
		{
			name: "gauge NaN value",
			call: func() error { return client.RecordGauge(ctx, "memory", math.NaN(), UnitByte, nil) },
		},
		{
			name: "gauge positive infinity",
			call: func() error { return client.RecordGauge(ctx, "memory", math.Inf(1), UnitByte, nil) },
		},
		{
			name: "gauge negative infinity",
			call: func() error { return client.RecordGauge(ctx, "memory", math.Inf(-1), UnitByte, nil) },
		},
		{
			name: "gauge structured attribute",
			call: func() error {
				return client.RecordGauge(ctx, "memory", 1.0, UnitByte, Attributes{"bad": []int{1}})
			},
		},
		{
			name: "distribution empty name",
			call: func() error { return client.RecordDistribution(ctx, "\t", 2.0, UnitSecond, nil) },
		},
		{
			name: "distribution NaN value",
			call: func() error { return client.RecordDistribution(ctx, "latency", math.NaN(), UnitMillisecond, nil) },
		},
		{
			name: "distribution infinite value",
			call: func() error { return client.RecordDistribution(ctx, "latency", math.Inf(1), UnitMillisecond, nil) },
		},
		{
			name: "distribution NaN attribute",
			call: func() error {
				return client.RecordDistribution(ctx, "latency", 1.0, UnitMillisecond, Attributes{"ratio": math.NaN()})
			},
		},
		{
			name: "duration empty name",
			call: func() error { return client.RecordDuration(ctx, "  ", time.Millisecond, nil) },
		},
		{
			name: "duration invalid attribute",
			call: func() error {
				return client.RecordDuration(ctx, "tick", time.Millisecond, Attributes{"ratio": math.Inf(-1)})
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.ErrorIs(t, testCase.call(), ErrInvalidTelemetry)
		})
	}

	assert.Zero(t, client.Stats().Enqueued, "invalid telemetry must not change queue state")
	assert.Zero(t, recorder.count(), "invalid telemetry must emit no HTTP")
}

func TestMetricHelpersInheritSpanCorrelation(t *testing.T) {
	t.Parallel()

	recorder := newRecorder(t)
	client := newTestClient(t, recorder, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "tick", Operation: "game.tick"})
	require.NoError(t, err, "StartSpan")

	require.NoError(t, client.RecordCounter(ctx, "helper.counter", 2, nil))
	require.NoError(t, client.RecordGauge(ctx, "helper.gauge", 10.5, UnitPercent, nil))
	require.NoError(t, client.RecordDistribution(ctx, "helper.distribution", 3.25, UnitSecond, nil))
	require.NoError(t, client.RecordDuration(ctx, "helper.duration", 25*time.Millisecond, nil))
	require.NoError(t, span.End(SpanStatusOK), "End")
	require.NoError(t, flush(t, client), "Flush")

	envelope := parseEnvelope(t, recorder.envelopes()[0])
	entries := envelope.itemsOfType(t, "trace_metric")
	require.Len(t, entries, 4)

	for _, entry := range entries {
		name, _ := entry["name"].(string)
		assert.Equalf(t, span.TraceID(), entry["trace_id"], "metric %q trace_id", name)
		assert.Equalf(t, span.SpanID(), entry["span_id"], "metric %q span_id", name)
	}
}
