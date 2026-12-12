// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension MetricQueryStore {
    /// Change only the project, retaining the current grouping and predicates.
    public func selectProject(_ project: String?) async {
        guard query.project != project else { return }
        query.project = project
        query = query.reconciled(for: selectedMetricInfo?.type)
        await executeCurrentQuery()
    }

    /// Selects a discovered metric, reconciling aggregations against its ``MetricType`` and
    /// pruning group-by / where attributes not reported for the new metric.
    public func selectMetric(_ metric: MetricNameInfo) async {
        var updated = query
        updated.metricName = metric.name
        updated.project = metric.projectID
        updated.aggregations = MetricAggregationPolicy.reconciledAggregations(
            updated.aggregations,
            for: metric.type
        )

        if !metric.attributes.isEmpty {
            updated.groupBy = updated.groupBy.filter { metric.attributes[$0] != nil }
            var retainedWhere: [String: String] = [:]
            for (key, value) in updated.whereFilters {
                if let allowedValues = metric.attributes[key], allowedValues.contains(value) {
                    retainedWhere[key] = value
                }
            }
            updated.whereFilters = retainedWhere
        } else {
            updated.groupBy = []
            updated.whereFilters = [:]
        }

        query = updated
        await executeCurrentQuery()
    }

    /// Toggles `aggregation` on or off if it is valid for the selected metric's ``MetricType``.
    ///
    /// At least one aggregation always remains selected.
    public func toggleAggregation(_ aggregation: MetricAggregation) async {
        guard MetricAggregationPolicy.isSupported(aggregation, for: selectedMetricInfo?.type) else {
            return
        }

        var updated = query.aggregations
        if let existingIndex = updated.firstIndex(of: aggregation) {
            guard updated.count > 1 else {
                return
            }
            updated.remove(at: existingIndex)
        } else {
            updated.append(aggregation)
        }

        let ordered = MetricAggregationPolicy.reconciledAggregations(
            updated,
            for: selectedMetricInfo?.type
        )
        guard ordered != query.aggregations else {
            return
        }
        query.aggregations = ordered
        await executeCurrentQuery()
    }

    /// Replaces the selected aggregations with `aggregations`, gated on the selected metric's type.
    public func setAggregations(_ aggregations: [MetricAggregation]) async {
        let reconciled = MetricAggregationPolicy.reconciledAggregations(
            aggregations,
            for: selectedMetricInfo?.type
        )
        guard reconciled != query.aggregations else {
            return
        }
        query.aggregations = reconciled
        await executeCurrentQuery()
    }

    /// Adds a reported attribute key to `groupBy` and re-runs the query.
    public func addGroupBy(_ key: String) async {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !query.groupBy.contains(trimmed) else {
            return
        }
        if !availableAttributes.isEmpty, availableAttributes[trimmed] == nil {
            return
        }
        query.groupBy.append(trimmed)
        await executeCurrentQuery()
    }

    /// Removes an attribute key from `groupBy` and re-runs the query.
    public func removeGroupBy(_ key: String) async {
        guard let index = query.groupBy.firstIndex(of: key) else {
            return
        }
        query.groupBy.remove(at: index)
        await executeCurrentQuery()
    }

    /// Sets a `where` attribute filter chosen from the metric's reported attribute values.
    public func setWhereFilter(key: String, value: String) async {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedValue = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty, !trimmedValue.isEmpty else {
            return
        }
        if !availableAttributes.isEmpty {
            guard let allowedValues = availableAttributes[trimmedKey],
                allowedValues.contains(trimmedValue)
            else {
                return
            }
        }
        guard query.whereFilters[trimmedKey] != trimmedValue else {
            return
        }
        query.whereFilters[trimmedKey] = trimmedValue
        await executeCurrentQuery()
    }

    /// Removes a `where` filter by attribute key and re-runs the query.
    public func removeWhereFilter(forKey key: String) async {
        guard query.whereFilters.removeValue(forKey: key) != nil else {
            return
        }
        await executeCurrentQuery()
    }

    /// Updates the top-k series limit (`nil` or `<= 0` clears the limit) and re-runs the query.
    public func setTopK(_ topK: Int?) async {
        let normalized: Int? = topK.flatMap { $0 > 0 ? $0 : nil }
        guard query.topK != normalized else {
            return
        }
        query.topK = normalized
        await executeCurrentQuery()
    }

    /// Updates the query time window and re-runs the query.
    public func setTimeRange(_ timeRange: TimeRange) async {
        guard query.timeRange != timeRange else {
            return
        }
        query.timeRange = timeRange
        await executeCurrentQuery()
    }

    /// Sets or clears an explicit bucket step override (clamped to ``TimeRange/minimumStep``).
    /// Passing `nil` restores automatic default step selection from ``TimeRange``.
    public func setStepOverride(_ step: TimeInterval?) async {
        let normalized: TimeInterval?
        if let step, step.isFinite, step > 0 {
            normalized = max(step, TimeRange.minimumStep)
        } else {
            normalized = nil
        }
        guard query.stepOverride != normalized else {
            return
        }
        query.stepOverride = normalized
        await executeCurrentQuery()
    }

    /// Returns the sorted reported values for `attributeKey` from the selected metric's metadata.
    public func reportedValues(forAttributeKey key: String) -> [String] {
        (availableAttributes[key] ?? []).sorted()
    }
}
