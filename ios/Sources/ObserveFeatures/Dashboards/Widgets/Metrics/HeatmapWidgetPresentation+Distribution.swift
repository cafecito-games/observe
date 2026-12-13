// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension HeatmapWidgetPresentationBuilder {
    private struct RankedDistributionSeries {
        let series: MetricDistributionSeries
        let displayLabel: String
        let slices: [MetricDistributionSlice]
    }

    private struct DistributionGroupsSummary {
        let groups: [ObserveDistributionHeatmapGroup]
        let maxCellCount: Int64
        let totalObservedSlices: Int
        let totalMissingSlices: Int
    }

    private struct DistributionValidationFailure: Error {
        let message: String
    }

    internal static func buildDistribution(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        widgetPlan: DashboardWidgetPlan?,
        data: DashboardWidgetData?,
        locale: Locale
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        guard let data else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        guard case .metricDistribution(let result) = data else {
            return .dataError(
                title: "Incompatible widget data",
                message: "Distribution heatmap widget expected metric distribution data."
            )
        }
        guard let stepSeconds = result.stepSeconds else {
            return .serverSupportRequired(distributionServerSupportCopy)
        }
        if let stepError = validatePlannedStepMatch(widgetPlan: widgetPlan, actualStepSeconds: stepSeconds) {
            return stepError
        }
        guard !result.series.isEmpty else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        guard let boundaries = result.boundaries, boundaries.count >= 2 else {
            return .dataError(
                title: "Invalid distribution data",
                message: "Distribution heatmap response is missing shared value boundaries."
            )
        }
        do {
            let ranked = try rankDistributionSeries(
                result.series,
                metricName: result.name,
                groupBy: config.groupBy,
                top: config.top,
                expectedBinCount: boundaries.count - 1
            )
            return assembleDistributionPresentation(
                widget: widget,
                config: config,
                result: result,
                stepSeconds: stepSeconds,
                boundaries: boundaries,
                rankedSeries: ranked,
                locale: locale
            )
        } catch let errorMessage {
            return .dataError(title: "Invalid distribution data", message: errorMessage.message)
        }
    }

    private static var distributionServerSupportCopy: DashboardPlaceholderCopy {
        DashboardPlaceholderCopy(
            systemImage: "square.grid.3x3.fill",
            badgeText: "SERVER SUPPORT",
            title: "Needs server support",
            message:
                "Time-sliced distribution heatmaps require a newer Observe server "
                + "with sliced distribution support."
        )
    }

    private static func validatePlannedStepMatch(
        widgetPlan: DashboardWidgetPlan?,
        actualStepSeconds: Int64
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation>? {
        let plannedStep = MetricWidgetResolvedConfig.resolvePlannedDistributionRequest(widgetPlan: widgetPlan)?.step
        guard let plannedStep, let expectedStepSeconds = Int64(exactly: plannedStep) else {
            return nil
        }
        guard expectedStepSeconds != actualStepSeconds else {
            return nil
        }
        return .dataError(
            title: "Mismatched distribution step",
            message:
                "Server returned step \(actualStepSeconds)s, "
                + "which does not match requested step \(expectedStepSeconds)s."
        )
    }

    private static func rankDistributionSeries(
        _ seriesList: [MetricDistributionSeries],
        metricName: String,
        groupBy: [String],
        top: Int?,
        expectedBinCount: Int
    ) throws(DistributionValidationFailure) -> [RankedDistributionSeries] {
        var validated: [RankedDistributionSeries] = []
        validated.reserveCapacity(seriesList.count)

        for series in seriesList {
            guard let slices = series.slices, !slices.isEmpty else {
                throw DistributionValidationFailure(
                    message: "Distribution heatmap series is missing chronological time slices."
                )
            }
            for slice in slices where !slice.isMissing {
                guard let counts = slice.counts, counts.count == expectedBinCount else {
                    throw DistributionValidationFailure(
                        message: "Distribution slice bin counts do not match shared value boundaries."
                    )
                }
            }
            validated.append(
                RankedDistributionSeries(
                    series: series,
                    displayLabel: displayLabel(for: series, metricName: metricName, groupBy: groupBy),
                    slices: slices
                )
            )
        }

        validated.sort { lhs, rhs in
            if lhs.series.count != rhs.series.count {
                return lhs.series.count > rhs.series.count
            }
            return lhs.displayLabel != rhs.displayLabel
                ? lhs.displayLabel < rhs.displayLabel
                : lhs.series.id < rhs.series.id
        }
        if let top, top > 0 {
            return Array(validated.prefix(top))
        }
        return validated
    }

    // swiftlint:disable:next function_parameter_count
    private static func assembleDistributionPresentation(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        result: MetricDistributionResult,
        stepSeconds: Int64,
        boundaries: [Double],
        rankedSeries: [RankedDistributionSeries],
        locale: Locale
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        let rawUnit = resolveDistributionRawUnit(config: config, series: rankedSeries.map(\.series))
        let chartUnit = MetricChartPresentationBuilder.resolveChartUnit(rawUnit: rawUnit, aggregations: [])
        let intervals = buildDistributionIntervals(boundaries: boundaries, chartUnit: chartUnit, locale: locale)
        let summary = buildDistributionGroups(rankedSeries: rankedSeries, stepSeconds: stepSeconds)
        let timeDomain = resolveDistributionTimeDomain(
            groups: summary.groups,
            result: result,
            stepSeconds: stepSeconds
        )
        let model = ObserveDistributionHeatmapModel(
            groups: summary.groups,
            boundaries: boundaries,
            intervals: intervals,
            stepSeconds: stepSeconds,
            timeDomain: timeDomain,
            unit: chartUnit,
            rawUnit: rawUnit,
            maxCellCount: summary.maxCellCount,
            totalObservedSliceCount: summary.totalObservedSlices,
            totalMissingSliceCount: summary.totalMissingSlices
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let accessibilitySummary = ObserveDistributionHeatmapAccessibilityModel(
            title: title,
            model: model,
            locale: locale
        ).makeSummary()
        let subtitle = distributionSubtitle(stepSeconds: stepSeconds, groupBy: config.groupBy, top: config.top)
        return .loaded(
            HeatmapWidgetPresentation(
                content: .distribution(model),
                subtitle: subtitle,
                accessibilitySummary: accessibilitySummary
            )
        )
    }

    private static func buildDistributionIntervals(
        boundaries: [Double],
        chartUnit: ObserveChartUnit,
        locale: Locale
    ) -> [ObserveDistributionHeatmapInterval] {
        let binCount = boundaries.count - 1
        return (0..<binCount).map { binIndex in
            let lower = boundaries[binIndex]
            let upper = boundaries[binIndex + 1]
            let isLast = binIndex == binCount - 1
            let formattedRange = ObserveDistributionHeatmapInterval.formatIntervalRange(
                lower: lower,
                upper: upper,
                isUpperInclusive: isLast,
                unit: chartUnit,
                locale: locale
            )
            return ObserveDistributionHeatmapInterval(
                binIndex: binIndex,
                lower: lower,
                upper: upper,
                isUpperInclusive: isLast,
                formattedRange: formattedRange
            )
        }
    }

    private static func buildDistributionGroups(
        rankedSeries: [RankedDistributionSeries],
        stepSeconds: Int64
    ) -> DistributionGroupsSummary {
        var maxCellCount: Int64 = 0
        var totalObservedSlices = 0
        var totalMissingSlices = 0
        var groups: [ObserveDistributionHeatmapGroup] = []
        groups.reserveCapacity(rankedSeries.count)

        for entry in rankedSeries {
            let mappedSlices: [ObserveDistributionHeatmapSlice] = entry.slices.enumerated().map { index, slice in
                let end = slice.start.addingTimeInterval(TimeInterval(stepSeconds))
                if slice.isMissing {
                    totalMissingSlices += 1
                } else {
                    totalObservedSlices += 1
                    for value in slice.counts ?? [] where value > maxCellCount {
                        maxCellCount = value
                    }
                }
                return ObserveDistributionHeatmapSlice(
                    sliceIndex: index,
                    start: slice.start,
                    end: end,
                    totalCount: slice.count,
                    isMissing: slice.isMissing,
                    counts: slice.counts
                )
            }
            groups.append(
                ObserveDistributionHeatmapGroup(
                    id: entry.series.id,
                    label: entry.displayLabel,
                    totalCount: entry.series.count,
                    slices: mappedSlices
                )
            )
        }
        return DistributionGroupsSummary(
            groups: groups,
            maxCellCount: maxCellCount,
            totalObservedSlices: totalObservedSlices,
            totalMissingSlices: totalMissingSlices
        )
    }

    private static func resolveDistributionTimeDomain(
        groups: [ObserveDistributionHeatmapGroup],
        result: MetricDistributionResult,
        stepSeconds: Int64
    ) -> ClosedRange<Date> {
        if let firstSlice = groups.first?.slices.first, let lastSlice = groups.first?.slices.last {
            if lastSlice.end > firstSlice.start {
                return firstSlice.start...lastSlice.end
            }
        }
        if result.to > result.from {
            return result.from...result.to
        }
        return result.from...result.from.addingTimeInterval(TimeInterval(max(stepSeconds, 10)))
    }

    private static func resolveDistributionRawUnit(
        config: MetricWidgetResolvedConfig,
        series: [MetricDistributionSeries]
    ) -> String? {
        if let widgetUnit = config.widgetUnit {
            return widgetUnit
        }
        return
            series
            .compactMap(\.unit)
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    private static func displayLabel(
        for series: MetricDistributionSeries,
        metricName: String,
        groupBy: [String]
    ) -> String {
        guard !series.labels.isEmpty else {
            return metricName
        }
        let matchingKeys = groupBy.filter { series.labels[$0] != nil }
        let remainingKeys = series.labels.keys.filter { !matchingKeys.contains($0) }.sorted()
        let orderedKeys = matchingKeys + remainingKeys
        if orderedKeys.count == 1, let key = orderedKeys.first, let value = series.labels[key] {
            return value
        }
        return orderedKeys.compactMap { key in
            series.labels[key].map { "\(key)=\($0)" }
        }.joined(separator: ", ")
    }

    private static func distributionSubtitle(
        stepSeconds: Int64,
        groupBy: [String],
        top: Int?
    ) -> String {
        var parts = ["distribution", "step \(formatStepLabel(stepSeconds))"]
        if !groupBy.isEmpty {
            parts.append("by \(groupBy.joined(separator: ", "))")
        }
        if let top, top > 0 {
            parts.append("top \(top)")
        }
        return parts.joined(separator: " · ")
    }

    private static func formatStepLabel(_ stepSeconds: Int64) -> String {
        if stepSeconds % 3_600 == 0 {
            return "\(stepSeconds / 3_600)h"
        }
        if stepSeconds % 60 == 0 {
            return "\(stepSeconds / 60)m"
        }
        return "\(stepSeconds)s"
    }
}
