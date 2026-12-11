// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import "github.com/cafecito-games/observe/server/internal/model"

// MetricSeriesKey is the canonical identity of a metric series used by both
// storage persistence and pre-admission metric contract series budgeting.
type MetricSeriesKey = seriesKey

// CanonicalMetricSeriesKey computes the canonical series identity for sample
// matching resolveOrCreateSeries. Equivalent attribute orderings produce the
// same key.
func CanonicalMetricSeriesKey(sample model.MetricSample) MetricSeriesKey {
	metricType := sample.Type
	if metricType == "" {
		metricType = model.MetricTypeGauge
	}
	_, _, attrsHash := canonicalizeSeriesAttrs(
		sample.Service, sample.ServerID, sample.Environment, sample.Release, sample.Attributes,
	)
	return MetricSeriesKey{
		projectID:  sample.ProjectID,
		name:       sample.Name,
		metricType: metricType,
		unit:       sample.Unit,
		attrsHash:  attrsHash,
	}
}

// StringifyMetricAttrValue converts a decoded metric attribute value to its
// canonical string representation matching storage series canonicalization.
func StringifyMetricAttrValue(val any) string {
	return stringifyAttrValue(val)
}
