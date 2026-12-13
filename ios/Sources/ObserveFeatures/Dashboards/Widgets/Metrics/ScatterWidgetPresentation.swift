// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure presentation model for a `scatter` dashboard widget.
public struct ScatterWidgetPresentationModel: Sendable, Equatable {
    public let chartModel: ObserveScatterModel
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        chartModel: ObserveScatterModel,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.chartModel = chartModel
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure, deterministic builder pairing two `MetricQueryResult` responses by exact
/// `(bucketTimestampMillis, fullGroupKey)` tuples for `scatter` widgets.
public enum ScatterWidgetPresentationBuilder: Sendable {
    internal struct PairKey: Hashable, Comparable, Sendable {
        let timestampMillis: Int64
        let groupKey: [DashboardCanonicalFilter]

        static func < (lhs: PairKey, rhs: PairKey) -> Bool {
            if lhs.timestampMillis != rhs.timestampMillis {
                return lhs.timestampMillis < rhs.timestampMillis
            }
            return compareGroupKeys(lhs.groupKey, rhs.groupKey)
        }
    }

    internal struct IndexedAxisSample: Sendable {
        let timestamp: Date
        let value: Double
        let labels: [String: String]
    }

    internal struct ResolvedAxesMeta: Sendable {
        let xAgg: MetricAggregation
        let yAgg: MetricAggregation
        let xAxisTitle: String
        let yAxisTitle: String
        let xUnit: ObserveChartUnit
        let yUnit: ObserveChartUnit
        let effectiveMaxPoints: Int
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow _: DashboardAbsoluteWindow? = nil
    ) -> MetricWidgetOutcome<ScatterWidgetPresentationModel> {
        guard let data, case .metricPair(let xResult, let yResult) = data else {
            return .dataError(
                title: "Incompatible data",
                message: "Scatter widget requires paired X and Y metric responses."
            )
        }

        if let integrityError = validateResponseIntegrity(xResult: xResult, yResult: yResult) {
            return integrityError
        }

        let axesMeta: ResolvedAxesMeta
        switch resolveAxesMeta(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            xResult: xResult,
            yResult: yResult
        ) {
        case .success(let resolved):
            axesMeta = resolved
        case .failure(let errorOutcome):
            return errorOutcome
        }

        let indexedX: [PairKey: IndexedAxisSample]
        switch indexAxisSamples(result: xResult, aggregation: axesMeta.xAgg, axisLabel: "X") {
        case .success(let samples):
            indexedX = samples
        case .failure(let errorOutcome):
            return errorOutcome
        }

        let indexedY: [PairKey: IndexedAxisSample]
        switch indexAxisSamples(result: yResult, aggregation: axesMeta.yAgg, axisLabel: "Y") {
        case .success(let samples):
            indexedY = samples
        case .failure(let errorOutcome):
            return errorOutcome
        }

        return assembleScatterOutcome(
            widget: widget,
            indexedX: indexedX,
            indexedY: indexedY,
            axesMeta: axesMeta
        )
    }

    private static func validateResponseIntegrity(
        xResult: MetricQueryResult,
        yResult: MetricQueryResult
    ) -> MetricWidgetOutcome<ScatterWidgetPresentationModel>? {
        guard xResult.step.isFinite, xResult.step > 0, yResult.step.isFinite, yResult.step > 0 else {
            return .dataError(
                title: "Invalid response step",
                message: "Scatter X and Y metric responses must provide finite positive bucket steps."
            )
        }
        if abs(xResult.step - yResult.step) > 1e-6 {
            return .dataError(
                title: "Mismatched response steps",
                message: "X response step (\(xResult.step)s) differs from Y response step (\(yResult.step)s)."
            )
        }

        let xFrom = xResult.from.timeIntervalSince1970
        let xTo = xResult.to.timeIntervalSince1970
        let yFrom = yResult.from.timeIntervalSince1970
        let yTo = yResult.to.timeIntervalSince1970
        guard xFrom.isFinite, xTo.isFinite, yFrom.isFinite, yTo.isFinite else {
            return .dataError(
                title: "Invalid response window",
                message: "Scatter X and Y metric responses must provide finite window timestamps."
            )
        }
        if abs(xFrom - yFrom) > 0.001 || abs(xTo - yTo) > 0.001 {
            return .dataError(
                title: "Mismatched response windows",
                message: "X and Y metric responses cover different time windows and cannot be paired."
            )
        }
        return nil
    }
}

extension ScatterWidgetPresentationBuilder {
    private enum AxesMetaResolution {
        case success(ResolvedAxesMeta)
        case failure(MetricWidgetOutcome<ScatterWidgetPresentationModel>)
    }

    private enum AxisUnitResolution {
        case success(ObserveChartUnit)
        case failure(MetricWidgetOutcome<ScatterWidgetPresentationModel>)
    }

    private static func plannedAggregations(
        from widgetPlan: DashboardWidgetPlan?
    ) -> (x: MetricAggregation?, y: MetricAggregation?) {
        guard case .executable(let execution) = widgetPlan?.state else {
            return (nil, nil)
        }
        let xAgg: MetricAggregation?
        if case .metric(let xRequest) = execution.primaryRequest {
            xAgg = xRequest.aggregations.first
        } else {
            xAgg = nil
        }
        let yAgg: MetricAggregation?
        if case .metric(let yRequest)? = execution.pairedSecondaryRequest {
            yAgg = yRequest.aggregations.first
        } else {
            yAgg = nil
        }
        return (xAgg, yAgg)
    }

    private static func resolveAxesMeta(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan?,
        xResult: MetricQueryResult,
        yResult: MetricQueryResult
    ) -> AxesMetaResolution {
        let xNamedQuery = nonEmptyTrimmed(widget.xQuery).flatMap { document.queries[$0] }
        let yNamedQuery = nonEmptyTrimmed(widget.yQuery).flatMap { document.queries[$0] }
        let planned = plannedAggregations(from: widgetPlan)

        let xAgg = xNamedQuery?.aggregation ?? planned.x ?? .avg
        let yAgg = yNamedQuery?.aggregation ?? planned.y ?? .avg
        let xUnit: ObserveChartUnit
        switch resolveAxisUnit(explicitUnit: widget.xUnit, result: xResult, aggregation: xAgg, axisLabel: "X") {
        case .success(let unit):
            xUnit = unit
        case .failure(let errorOutcome):
            return .failure(errorOutcome)
        }
        let yUnit: ObserveChartUnit
        switch resolveAxisUnit(explicitUnit: widget.yUnit, result: yResult, aggregation: yAgg, axisLabel: "Y") {
        case .success(let unit):
            yUnit = unit
        case .failure(let errorOutcome):
            return .failure(errorOutcome)
        }
        let xAxisTitle =
            nonEmptyTrimmed(widget.xLabel) ?? nonEmptyTrimmed(xNamedQuery?.metric)
            ?? nonEmptyTrimmed(xResult.name) ?? "X"
        let yAxisTitle =
            nonEmptyTrimmed(widget.yLabel) ?? nonEmptyTrimmed(yNamedQuery?.metric)
            ?? nonEmptyTrimmed(yResult.name) ?? "Y"
        let rawCap = widget.maxPoints ?? ObserveScatterModel.defaultMaxPoints
        let effectiveMaxPoints = min(max(rawCap, 1), ObserveScatterModel.maxAllowedPoints)

        return .success(
            ResolvedAxesMeta(
                xAgg: xAgg,
                yAgg: yAgg,
                xAxisTitle: xAxisTitle,
                yAxisTitle: yAxisTitle,
                xUnit: xUnit,
                yUnit: yUnit,
                effectiveMaxPoints: effectiveMaxPoints
            )
        )
    }

    private static func resolveAxisUnit(
        explicitUnit: String?,
        result: MetricQueryResult,
        aggregation: MetricAggregation,
        axisLabel: String
    ) -> AxisUnitResolution {
        if let explicit = nonEmptyTrimmed(explicitUnit) {
            return .success(MetricChartPresentationBuilder.resolveChartUnit(rawUnit: explicit, aggregations: []))
        }
        var distinctUnits: Set<ObserveChartUnit> = []
        var unitLabels: [ObserveChartUnit: String] = [:]
        for series in result.series {
            guard let trimmed = nonEmptyTrimmed(series.unit) else { continue }
            let resolved = MetricChartPresentationBuilder.resolveChartUnit(
                rawUnit: trimmed,
                aggregations: [aggregation]
            )
            distinctUnits.insert(resolved)
            if let existing = unitLabels[resolved] {
                if trimmed < existing { unitLabels[resolved] = trimmed }
            } else {
                unitLabels[resolved] = trimmed
            }
        }
        if distinctUnits.count > 1 {
            let sortedLabels = unitLabels.values.sorted().joined(separator: ", ")
            return .failure(
                .dataError(
                    title: "Conflicting axis units",
                    message:
                        "\(axisLabel) series reported conflicting units (\(sortedLabels)); "
                        + "set an explicit \(axisLabel.lowercased())_unit or align series units."
                )
            )
        }
        if let uniqueUnit = distinctUnits.first {
            return .success(uniqueUnit)
        }
        return .success(MetricChartPresentationBuilder.resolveChartUnit(rawUnit: nil, aggregations: [aggregation]))
    }

    private enum AxisIndexResult {
        case success([PairKey: IndexedAxisSample])
        case failure(MetricWidgetOutcome<ScatterWidgetPresentationModel>)
    }

    private static func indexAxisSamples(
        result: MetricQueryResult,
        aggregation: MetricAggregation,
        axisLabel: String
    ) -> AxisIndexResult {
        var indexed: [PairKey: IndexedAxisSample] = [:]

        for series in result.series {
            let canonicalFilters = series.labels
                .map { DashboardCanonicalFilter(key: $0.key, value: $0.value) }
                .sorted()

            for point in series.points {
                let epochSeconds = point.timestamp.timeIntervalSince1970
                guard epochSeconds.isFinite else {
                    return .failure(
                        .dataError(
                            title: "Invalid timestamp",
                            message: "Non-finite timestamp in \(axisLabel) series cannot be paired."
                        )
                    )
                }
                guard let value = point.value(for: aggregation) else {
                    return .failure(
                        .dataError(
                            title: "Missing aggregation",
                            message:
                                "Requested aggregation '\(aggregation.rawValue)' is missing in \(axisLabel) series."
                        )
                    )
                }
                guard value.isFinite else {
                    return .failure(
                        .dataError(
                            title: "Invalid metric value",
                            message: "Non-finite value in \(axisLabel) series cannot be plotted."
                        )
                    )
                }

                let millis = Int64((epochSeconds * 1_000.0).rounded())
                let key = PairKey(timestampMillis: millis, groupKey: canonicalFilters)
                if indexed[key] != nil {
                    return .failure(
                        .dataError(
                            title: "Ambiguous duplicate point",
                            message: "Ambiguous duplicate (timestamp, group) point in \(axisLabel) series."
                        )
                    )
                }
                indexed[key] = IndexedAxisSample(
                    timestamp: Date(timeIntervalSince1970: Double(millis) / 1_000.0),
                    value: value,
                    labels: series.labels
                )
            }
        }
        return .success(indexed)
    }

    internal static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
