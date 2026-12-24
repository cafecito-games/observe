// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesWidgetPresentationBuilder {
    private struct FormulaSeriesBundle {
        let pairs: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)]
        let sawNonFinite: Bool

        var series: [ObserveSegmentedChartSeries] {
            pairs.map(\.built)
        }
    }

    internal static func buildFromFormula(
        context: BuildContext,
        formulaData: DashboardFormulaWidgetData
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractFormulaSeries(
            widget: context.widget,
            config: context.config,
            formulaData: formulaData,
            locale: context.locale
        )
        guard !extracted.series.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: false,
                aggregation: context.config.aggregation
            )
        }

        let chartUnit = context.config.formulaChartUnit(aggregation: context.config.aggregation)
        let allDates = extracted.series.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = context.config.timeDomain(from: formulaData, fallbackDates: allDates)
        let baseline = buildFormulaBaseline(
            context: context,
            currentItems: extracted.pairs,
            formulaData: formulaData,
            timeDomain: timeDomain
        )
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            top: context.config.top
        )

        return finalizeLoaded(
            FinalizeInput(
                widget: context.widget,
                series: extracted.series,
                baseline: baseline,
                bucketStep: formulaData.step > 0 ? formulaData.step : nil,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: context.config,
                annotationContext: context.annotationContext,
                aggregation: context.config.aggregation,
                subtitle: subtitle
            )
        )
    }

    internal static func buildFromLogs(
        context: BuildContext,
        primary: LogPage,
        previousWindow: LogPage?,
        bucketStep: TimeInterval?
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        let step = bucketStep.flatMap { ($0.isFinite && $0 > 0) ? $0 : nil } ?? 60
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(
            from: primary,
            groupBy: context.config.groupBy,
            bucketStep: step
        )
        guard !bucketed.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let builtSeries = bucketed.enumerated().map { index, item in
            let logInput = LogSeriesInput(
                index: index, label: item.label, points: item.points,
                step: step, config: context.config, locale: context.locale
            )
            return makeLogSeries(logInput)
        }
        let allDates = builtSeries.flatMap { $0.allPoints.map(\.timestamp) }
        let effectiveWindow = plannedLogWindow(from: context.widgetPlan) ?? context.config.resolvedWindow
        let timeDomain = effectiveWindow.map { $0.from...$0.to } ?? ObserveChartGeometry.xDomain(dates: allDates)
        let baseline = buildLogBaseline(
            context: context, currentSeries: builtSeries, previousWindow: previousWindow,
            bucketStep: step, timeDomain: timeDomain
        )
        let chartUnit =
            context.config.widgetUnit.map {
                MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: [])
            } ?? .count
        return finalizeLoaded(
            FinalizeInput(
                widget: context.widget, series: builtSeries, baseline: baseline, bucketStep: step, unit: chartUnit,
                timeDomain: timeDomain, config: context.config, annotationContext: context.annotationContext,
                aggregation: .count, subtitle: "logs"
            )
        )
    }

    private static func plannedLogWindow(from widgetPlan: DashboardWidgetPlan?) -> DashboardAbsoluteWindow? {
        guard case .executable(let execution) = widgetPlan?.state,
            case .log(let logRequest) = execution.primaryRequest
        else {
            return nil
        }
        return logRequest.window
    }

    private static func makeLogSeries(_ input: LogSeriesInput) -> ObserveSegmentedChartSeries {
        let maxGap = input.step * 1.5
        let sorted = input.points.sorted { $0.key < $1.key }
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []

        for (timestamp, count) in sorted {
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: timestamp,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                segments.append(ObserveChartLineSegment(id: "\(input.label)-seg-\(segments.count)", points: active))
                active.removeAll(keepingCapacity: true)
            }
            active.append(ObserveChartPoint(timestamp: timestamp, value: count))
        }
        if !active.isEmpty {
            segments.append(ObserveChartLineSegment(id: "\(input.label)-seg-\(segments.count)", points: active))
        }

        let total = input.points.values.reduce(0, +)
        return ObserveSegmentedChartSeries(
            id: input.label,
            name: input.label,
            segments: segments,
            color: ObserveColors.chartSeries(at: input.index),
            strokePattern: ObserveChartStrokePattern.pattern(at: input.index),
            summaryValue: total,
            formattedSummaryValue: MetricWidgetDataExtractor.formatMetricValue(
                total,
                unit: input.config.widgetUnit,
                locale: input.locale
            )
        )
    }

    private static func extractFormulaSeries(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> FormulaSeriesBundle {
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(
            widget: widget,
            formula: formulaData.primary
        )
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )
        let formatterUnit = config.formulaFormatterUnit(aggregation: config.aggregation)
        var builtPairs: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)] = []
        var sawNonFinite = false

        for item in ordered {
            let seriesID = canonicalSeriesID(fallback: item.canonicalID, labels: item.series.labels)
            let extracted = MetricWidgetFormulaAdapter.extractSegments(
                from: item.series,
                step: formulaData.step,
                seriesIDPrefix: seriesID
            )
            sawNonFinite = sawNonFinite || extracted.sawNonFinite
            guard !extracted.segments.isEmpty else {
                continue
            }

            let summary = resolveFormulaSummary(
                for: item.series,
                output: formulaData.primary.output,
                aggregation: config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            sawNonFinite = sawNonFinite || summary.sawNonFinite

            let formattedSummary = summary.value.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
            }
            let built = ObserveSegmentedChartSeries(
                id: seriesID,
                name: item.displayLabel,
                segments: extracted.segments,
                color: ObserveColors.chartSeries(at: item.paletteIndex),
                strokePattern: item.strokePattern,
                summaryValue: summary.value,
                formattedSummaryValue: formattedSummary
            )
            builtPairs.append((ordered: item, built: built))
        }
        return FormulaSeriesBundle(pairs: builtPairs, sawNonFinite: sawNonFinite)
    }

    private static func resolveFormulaSummary(
        for series: BatchMetricSeries,
        output: BatchMetricOutput,
        aggregation: MetricAggregation,
        windowSeconds: TimeInterval
    ) -> (value: Double?, sawNonFinite: Bool) {
        switch MetricWidgetFormulaAdapter.summaryValue(
            for: series,
            output: output,
            aggregation: aggregation,
            windowSeconds: windowSeconds
        ) {
        case .value(let val):
            return (val, false)
        case .nonFinite:
            return (nil, true)
        case .missingAggregation, .empty:
            return (nil, false)
        }
    }
}
