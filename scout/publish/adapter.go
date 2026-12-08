// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package publish adapts scout metric collectors and log tailers to the
// first-party Observe Go SDK (github.com/cafecito-games/observe/sdk/go).
package publish

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
)

// Metric unit constants mirrored from sdk/go so scout packages never rely on
// raw unit string literals.
const (
	UnitMillisecond = observe.UnitMillisecond
	UnitSecond      = observe.UnitSecond
	UnitByte        = observe.UnitByte
	UnitPercent     = observe.UnitPercent
)

// ErrReservedAttribute indicates a metric sample attempted to set a semantic
// attribute reserved for Observe client configuration (service, server_id,
// environment, or release).
var ErrReservedAttribute = collect.ErrReservedAttribute

// MetricRecorder is the subset of *observe.Client used by Adapter to publish
// gauges and counters. *observe.Client satisfies this interface directly.
type MetricRecorder interface {
	RecordGauge(ctx context.Context, name string, value float64, unit string, attributes observe.Attributes) error
	RecordCounter(ctx context.Context, name string, value int64, attributes observe.Attributes) error
}

// Stats is a point-in-time snapshot of publish.Adapter accounting counters.
type Stats struct {
	QueueFullDrops    int64
	ClosedDrops       int64
	InvalidDrops      int64
	ReservedAttrDrops int64
	OtherErrors       int64
}

// Option configures an Adapter.
type Option func(*Adapter)

// WithErrorHandler registers a callback invoked on non-backpressure publish
// errors (reserved attributes, invalid telemetry, or unexpected SDK errors).
// Queue-full drops are counted via QueueFullDrops rather than treated as errors.
func WithErrorHandler(handler func(error)) Option {
	return func(a *Adapter) {
		a.onError = handler
	}
}

// Adapter implements collect.Sink over an Observe SDK client, owning unit
// constants, attribute conversion, reserved semantic field protection,
// queue-full drop accounting, and error classification.
type Adapter struct {
	client  MetricRecorder
	onError func(error)

	queueFullDrops    atomic.Int64
	closedDrops       atomic.Int64
	invalidDrops      atomic.Int64
	reservedAttrDrops atomic.Int64
	otherErrors       atomic.Int64
}

var _ collect.Sink = (*Adapter)(nil)

// NewAdapter constructs an Adapter backed by client. client must not be nil.
func NewAdapter(client MetricRecorder, opts ...Option) (*Adapter, error) {
	if client == nil {
		return nil, errors.New("publish: metric recorder client must not be nil")
	}
	adapter := &Adapter{
		client: client,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(adapter)
		}
	}
	return adapter, nil
}

// Gauge publishes a gauge reading through the underlying Observe SDK client.
func (a *Adapter) Gauge(name string, value float64, unit string, attributes map[string]string) {
	sdkAttrs, err := convertAttributes(name, attributes)
	if err != nil {
		a.reservedAttrDrops.Add(1)
		a.reportError(err)
		return
	}

	err = a.client.RecordGauge(context.Background(), name, value, normalizeUnit(unit), sdkAttrs)
	a.classifyError(err)
}

// Counter publishes a counter delta through the underlying Observe SDK client.
func (a *Adapter) Counter(name string, delta int64, attributes map[string]string) {
	sdkAttrs, err := convertAttributes(name, attributes)
	if err != nil {
		a.reservedAttrDrops.Add(1)
		a.reportError(err)
		return
	}

	err = a.client.RecordCounter(context.Background(), name, delta, sdkAttrs)
	a.classifyError(err)
}

// Stats returns a point-in-time snapshot of all adapter drop and error counts.
func (a *Adapter) Stats() Stats {
	return Stats{
		QueueFullDrops:    a.queueFullDrops.Load(),
		ClosedDrops:       a.closedDrops.Load(),
		InvalidDrops:      a.invalidDrops.Load(),
		ReservedAttrDrops: a.reservedAttrDrops.Load(),
		OtherErrors:       a.otherErrors.Load(),
	}
}

// QueueFullDrops returns the number of samples dropped due to observe.ErrQueueFull.
func (a *Adapter) QueueFullDrops() int64 {
	return a.queueFullDrops.Load()
}

func (a *Adapter) classifyError(err error) {
	if err == nil {
		return
	}
	switch {
	case errors.Is(err, observe.ErrQueueFull):
		a.queueFullDrops.Add(1)
	case errors.Is(err, observe.ErrClosed):
		a.closedDrops.Add(1)
	case errors.Is(err, observe.ErrInvalidTelemetry):
		a.invalidDrops.Add(1)
		a.reportError(err)
	default:
		a.otherErrors.Add(1)
		a.reportError(err)
	}
}

func (a *Adapter) reportError(err error) {
	if a.onError != nil && err != nil {
		a.onError(err)
	}
}

func convertAttributes(metricName string, source map[string]string) (observe.Attributes, error) {
	if len(source) == 0 {
		return nil, nil
	}
	converted := make(observe.Attributes, len(source))
	for key, value := range source {
		if collect.IsReservedSemanticAttribute(key) {
			return nil, fmt.Errorf("%w: metric %q must not set attribute %q (configured on client)", ErrReservedAttribute, metricName, key)
		}
		converted[key] = value
	}
	return converted, nil
}

func normalizeUnit(unit string) string {
	trimmed := strings.TrimSpace(unit)
	switch trimmed {
	case UnitMillisecond:
		return observe.UnitMillisecond
	case UnitSecond:
		return observe.UnitSecond
	case UnitByte:
		return observe.UnitByte
	case UnitPercent:
		return observe.UnitPercent
	default:
		return trimmed
	}
}
