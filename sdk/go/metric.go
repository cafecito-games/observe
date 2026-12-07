// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// MetricType is the aggregation shape of a metric series.
type MetricType string

// The metric types Observe stores.
const (
	// MetricCounter is a monotonically meaningful count. Its value must be a
	// finite integral number.
	MetricCounter MetricType = "counter"
	// MetricGauge is a point-in-time reading.
	MetricGauge MetricType = "gauge"
	// MetricDistribution is a sampled value aggregated into quantiles.
	MetricDistribution MetricType = "distribution"
)

// Standard metric unit labels accepted by Observe.
const (
	// UnitMillisecond is a duration measured in milliseconds.
	UnitMillisecond = "millisecond"
	// UnitSecond is a duration measured in seconds.
	UnitSecond = "second"
	// UnitByte is a size measured in bytes.
	UnitByte = "byte"
	// UnitPercent is a ratio expressed as a percentage.
	UnitPercent = "percent"
)

// Metric is one metric sample.
type Metric struct {
	// Name identifies the series. It must be non-empty after trimming.
	Name string
	// Type must be one of MetricCounter, MetricGauge, or MetricDistribution.
	Type MetricType
	// Value is the sample. Counter values must be finite and integral; gauge
	// and distribution values must be finite.
	Value float64
	// Unit is an optional unit label, such as UnitMillisecond or UnitByte.
	Unit string
	// Timestamp is when the sample was taken. The zero value means the SDK's
	// UTC clock at the time of the call.
	Timestamp time.Time
	// Attributes are the sample's dimensions. They override the client's
	// configured common values for the same semantic field.
	Attributes Attributes
}

// RecordMetric validates and enqueues one metric sample. It returns
// immediately: delivery happens on the client's worker.
//
// If ctx carries an active SDK span, the sample inherits its trace and span
// IDs. It returns an ErrInvalidTelemetry-wrapping error for invalid input,
// ErrQueueFull when the queue is at capacity, and ErrClosed after Shutdown.
func (c *Client) RecordMetric(ctx context.Context, metric Metric) error {
	if c.isNoop() {
		return nil
	}
	name := strings.TrimSpace(metric.Name)
	if name == "" {
		return invalidTelemetry("metric name must not be empty")
	}

	switch metric.Type {
	case MetricCounter, MetricGauge, MetricDistribution:
	default:
		return invalidTelemetry("metric %q: unknown type %q", name, string(metric.Type))
	}

	if math.IsNaN(metric.Value) || math.IsInf(metric.Value, 0) {
		return invalidTelemetry("metric %q: value must be finite", name)
	}
	if metric.Type == MetricCounter && metric.Value != math.Trunc(metric.Value) {
		return invalidTelemetry("metric %q: counter value %v must be integral", name, metric.Value)
	}

	attributes, err := normalizeAttributes(metric.Attributes, "metric "+name)
	if err != nil {
		return err
	}

	traceID, spanID := spanIDsFromContext(ctx)
	return c.enqueue(wire.Record{
		Kind: wire.KindMetric,
		Metric: &wire.Metric{
			Name:       name,
			Type:       string(metric.Type),
			Unit:       strings.TrimSpace(metric.Unit),
			Value:      metric.Value,
			Integral:   metric.Type == MetricCounter,
			Timestamp:  c.timestampOrNow(metric.Timestamp),
			TraceID:    traceID,
			SpanID:     spanID,
			Attributes: attributes,
		},
	})
}

// RecordCounter validates and enqueues a MetricCounter sample with an integral
// value. It delegates to RecordMetric.
func (c *Client) RecordCounter(ctx context.Context, name string, value int64, attributes Attributes) error {
	return c.RecordMetric(ctx, Metric{
		Name:       name,
		Type:       MetricCounter,
		Value:      float64(value),
		Attributes: attributes,
	})
}

// RecordGauge validates and enqueues a MetricGauge sample with an optional
// unit label. It delegates to RecordMetric.
func (c *Client) RecordGauge(ctx context.Context, name string, value float64, unit string, attributes Attributes) error {
	return c.RecordMetric(ctx, Metric{
		Name:       name,
		Type:       MetricGauge,
		Value:      value,
		Unit:       unit,
		Attributes: attributes,
	})
}

// RecordDistribution validates and enqueues a MetricDistribution sample with
// an optional unit label. It delegates to RecordMetric.
func (c *Client) RecordDistribution(ctx context.Context, name string, value float64, unit string, attributes Attributes) error {
	return c.RecordMetric(ctx, Metric{
		Name:       name,
		Type:       MetricDistribution,
		Value:      value,
		Unit:       unit,
		Attributes: attributes,
	})
}

// RecordDuration validates and enqueues a MetricDistribution sample for
// duration expressed in milliseconds with UnitMillisecond. It delegates to
// RecordMetric.
func (c *Client) RecordDuration(ctx context.Context, name string, duration time.Duration, attributes Attributes) error {
	return c.RecordMetric(ctx, Metric{
		Name:       name,
		Type:       MetricDistribution,
		Value:      float64(duration) / float64(time.Millisecond),
		Unit:       UnitMillisecond,
		Attributes: attributes,
	})
}

// timestampOrNow resolves a caller-supplied timestamp, substituting the SDK's
// UTC clock for the zero value.
func (c *Client) timestampOrNow(moment time.Time) time.Time {
	if moment.IsZero() {
		return c.now()
	}
	return moment.UTC()
}
