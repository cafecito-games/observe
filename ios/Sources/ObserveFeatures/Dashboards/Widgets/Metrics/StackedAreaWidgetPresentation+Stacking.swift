// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StackedAreaWidgetPresentationBuilder {
    private struct FinalizeContext {
        let request: StackBuildRequest
        let stacked: [ObserveStackedAreaSeries]
        let mode: ObserveStackedAreaMode
        let coverage: ObserveStackedAreaCoverage
        let zeroTotalTimestamps: Set<Date>
        let timeDomain: ClosedRange<Date>
        let subtitle: String
    }

    internal static func validatePercentThreshold(
        for widget: DashboardWidget
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation>? {
        guard widget.effectiveStackMode == .percent, let threshold = widget.threshold else {
            return nil
        }
        guard threshold.value.isFinite, threshold.value >= 0, threshold.value <= 100 else {
            return .dataError(
                title: "Invalid threshold",
                message: "Threshold value must be between 0 and 100 when stack_mode is percent."
            )
        }
        return nil
    }

    internal static func stackAndFinalize(
        _ request: StackBuildRequest
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        let mode: ObserveStackedAreaMode = request.widget.effectiveStackMode == .percent ? .percent : .absolute
        if mode == .percent {
            return stackNormalizedAndFinalize(request)
        }
        let stacked = ObserveStackedAreaGeometry.stack(
            inputs: request.inputs,
            allKnownTimestamps: request.allKnownTimestamps,
            bucketStep: request.bucketStep
        )
        let allDates = stacked.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = request.resolveTimeDomain(allDates)
        return finalizeLoaded(
            FinalizeContext(
                request: request,
                stacked: stacked,
                mode: .absolute,
                coverage: .complete,
                zeroTotalTimestamps: [],
                timeDomain: timeDomain,
                subtitle: request.baseSubtitle
            )
        )
    }

    private static func stackNormalizedAndFinalize(
        _ request: StackBuildRequest
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        let normalizedResult = ObserveStackedAreaGeometry.stackNormalized(
            inputs: request.inputs,
            allKnownTimestamps: request.allKnownTimestamps,
            bucketStep: request.bucketStep,
            topSeriesLimit: request.config.top,
            expectedSeriesCount: request.expectedSeriesCount
        )
        switch normalizedResult {
        case .failure(.negativeContribution(_, let seriesName, _, let value)):
            return .dataError(
                title: "Negative values in 100% stacked area",
                message: "Series '\(seriesName)' contained negative contribution \(value); "
                    + "100% stacked area requires non-negative values."
            )
        case .success(let normalized):
            guard normalized.hasPlottablePoints else {
                if normalized.coverage.zeroTotalBucketCount > 0 {
                    return .empty(
                        title: "No percentage shares",
                        subtitle: "All matching buckets summed to zero, so percentage shares are undefined."
                    )
                }
                return .empty(title: "No stacked data", subtitle: "No matching samples in this time range.")
            }
            let enriched = attachWindowSummaryShares(to: normalized.series, locale: request.locale)
            let allDates = enriched.flatMap { $0.allPoints.map(\.timestamp) } + Array(normalized.zeroTotalTimestamps)
            let timeDomain = request.resolveTimeDomain(allDates)
            let subtitle = request.baseSubtitle.isEmpty ? "100%" : "\(request.baseSubtitle) · 100%"
            return finalizeLoaded(
                FinalizeContext(
                    request: request,
                    stacked: enriched,
                    mode: .percent,
                    coverage: normalized.coverage,
                    zeroTotalTimestamps: normalized.zeroTotalTimestamps,
                    timeDomain: timeDomain,
                    subtitle: subtitle
                )
            )
        }
    }

    private static func attachWindowSummaryShares(
        to series: [ObserveStackedAreaSeries],
        locale: Locale
    ) -> [ObserveStackedAreaSeries] {
        let rawTotals: [Double]
        let summaryCandidates = series.compactMap { item -> Double? in
            guard let summary = item.summaryValue, summary.isFinite, summary >= 0 else {
                return nil
            }
            return summary
        }
        if summaryCandidates.count == series.count, summaryCandidates.reduce(0.0, +) > 0 {
            rawTotals = summaryCandidates
        } else {
            rawTotals = series.map { item in
                item.allPoints.reduce(0.0) { $0 + max(0.0, $1.rawValue) }
            }
        }
        let grandTotal = rawTotals.reduce(0.0, +)
        guard grandTotal > 0 else {
            return series
        }
        return zip(series, rawTotals).map { item, rawTotal in
            if item.allPoints.isEmpty, item.summaryValue == nil {
                return item
            }
            let share = (rawTotal / grandTotal) * 100.0
            let formattedShare = ObserveChartValueFormatter.formatValue(share, unit: .percent, locale: locale)
            return ObserveStackedAreaSeries(
                id: item.id,
                name: item.name,
                segments: item.segments,
                color: item.color,
                strokePattern: item.strokePattern,
                summaryValue: item.summaryValue,
                formattedSummaryValue: item.formattedSummaryValue,
                summarySharePercent: share,
                formattedSummaryShare: formattedShare
            )
        }
    }

    private static func finalizeLoaded(
        _ context: FinalizeContext
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        let request = context.request
        let title = DashboardWidgetDisplayTitle.resolve(for: request.widget)
        let yDomain: ClosedRange<Double> =
            if context.mode == .percent {
                0...100
            } else {
                ObserveChartGeometry.yDomain(
                    values: context.stacked.flatMap { $0.allPoints.flatMap { [$0.yStart, $0.yEnd] } },
                    threshold: request.config.thresholdRule?.directionalThreshold,
                    baseline: .zero
                )
            }
        let summary = ObserveStackedAreaAccessibilityModel(
            title: title,
            series: context.stacked,
            unit: request.unit,
            mode: context.mode,
            coverage: context.coverage,
            xDomain: context.timeDomain,
            yDomain: yDomain,
            threshold: request.config.thresholdRule,
            locale: request.locale
        ).makeSummary()

        return .loaded(
            StackedAreaWidgetPresentation(
                series: context.stacked,
                unit: request.unit,
                stackMode: context.mode,
                coverage: context.coverage,
                zeroTotalTimestamps: context.zeroTotalTimestamps,
                bucketStep: request.bucketStep,
                expectedSeriesCount: max(context.stacked.count, request.expectedSeriesCount),
                timeDomain: context.timeDomain,
                threshold: request.config.thresholdRule,
                aggregation: request.aggregation,
                subtitle: context.subtitle,
                accessibilitySummary: summary
            )
        )
    }
}
