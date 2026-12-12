// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"strings"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const (
	// DefaultPoolName is the static pool metric dimension value used when
	// PoolName is omitted or blank.
	DefaultPoolName = "default"

	// DefaultPoolInterval is the default polling cadence for [PoolCollector].
	DefaultPoolInterval = 15 * time.Second

	// DefaultSlowQueryThreshold is the default duration at or above which
	// [Tracer] increments db.query.slow when Options.RecordMetrics is enabled.
	DefaultSlowQueryThreshold = 250 * time.Millisecond
)

// Metric names emitted by [PoolCollector] and [Tracer] (when
// [Options.RecordMetrics] is enabled).
const (
	MetricDBPoolConnectionsTotal        = "db.pool.connections.total"
	MetricDBPoolConnectionsIdle         = "db.pool.connections.idle"
	MetricDBPoolConnectionsAcquired     = "db.pool.connections.acquired"
	MetricDBPoolConnectionsMax          = "db.pool.connections.max"
	MetricDBPoolConnectionsConstructing = "db.pool.connections.constructing"
	MetricDBPoolAcquire                 = "db.pool.acquire"
	MetricDBPoolAcquireCanceled         = "db.pool.acquire.canceled"
	MetricDBPoolAcquireEmpty            = "db.pool.acquire.empty"
	MetricDBPoolAcquireDuration         = "db.pool.acquire.duration"
	MetricDBQueryDuration               = "db.query.duration"
	MetricDBQueryErrors                 = "db.query.errors"
	MetricDBQuerySlow                   = "db.query.slow"
)

// Metric dimension keys emitted by [PoolCollector] and [Tracer].
const (
	MetricLabelPool      = "pool"
	MetricLabelOperation = "operation"
)

// MetricDescriptor describes one metric series emitted by this package.
type MetricDescriptor struct {
	Name   string
	Type   observe.MetricType
	Unit   string
	Labels []string
}

// MetricInventory returns a defensive copy of the single-source-of-truth
// inventory of all metric series emitted by [PoolCollector] and [Tracer].
func MetricInventory() []MetricDescriptor {
	poolLabels := []string{MetricLabelPool}
	queryLabels := []string{MetricLabelPool, MetricLabelOperation}
	return []MetricDescriptor{
		{Name: MetricDBPoolConnectionsTotal, Type: observe.MetricGauge, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolConnectionsIdle, Type: observe.MetricGauge, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolConnectionsAcquired, Type: observe.MetricGauge, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolConnectionsMax, Type: observe.MetricGauge, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolConnectionsConstructing, Type: observe.MetricGauge, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolAcquire, Type: observe.MetricCounter, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolAcquireCanceled, Type: observe.MetricCounter, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolAcquireEmpty, Type: observe.MetricCounter, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBPoolAcquireDuration, Type: observe.MetricDistribution, Unit: observe.UnitMillisecond, Labels: append([]string(nil), poolLabels...)},
		{Name: MetricDBQueryDuration, Type: observe.MetricDistribution, Unit: observe.UnitMillisecond, Labels: append([]string(nil), queryLabels...)},
		{Name: MetricDBQueryErrors, Type: observe.MetricCounter, Labels: append([]string(nil), queryLabels...)},
		{Name: MetricDBQuerySlow, Type: observe.MetricCounter, Labels: append([]string(nil), queryLabels...)},
	}
}

func normalizePoolName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return DefaultPoolName
	}
	return trimmed
}
