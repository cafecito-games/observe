// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesWidgetPresentationBuilder {
    internal struct BaselineResolution {
        let series: [ObserveBaselineChartSeries]
        let comparisonLabel: String?
        let warning: String?
    }

    internal struct BaselineWindowSpec {
        let offset: TimeInterval
        let from: Date
        let to: Date
        let currentFrom: Date
        let isAdjacent: Bool
    }

    internal static func comparisonLabel(for compare: DashboardCompareMode?) -> String? {
        guard let compare else {
            return nil
        }
        switch compare {
        case .previousWindow:
            return "Previous window"
        case .offset(let raw):
            return "−\(raw)"
        }
    }

    internal static func canonicalLabelKey(for labels: [String: String]) -> String {
        guard !labels.isEmpty else {
            return ""
        }
        return labels.keys.sorted().map { key in
            let value = labels[key] ?? ""
            return "\(key.utf8.count):\(key)=\(value.utf8.count):\(value);"
        }.joined()
    }

    internal static func canonicalSeriesID(fallback: String, labels: [String: String]) -> String {
        labels.isEmpty ? fallback : canonicalLabelKey(for: labels)
    }

    internal static func resolveBaselineWindow(
        widget: DashboardWidget,
        widgetPlan: DashboardWidgetPlan?,
        timeDomain: ClosedRange<Date>
    ) -> BaselineWindowSpec? {
        guard let compare = widget.compare else {
            return nil
        }
        let resolvedOffset = resolveComparisonOffsetSeconds(
            compare: compare,
            widgetPlan: widgetPlan,
            timeDomain: timeDomain
        )
        guard let offset = resolvedOffset, offset.isFinite, offset > 0 else {
            return nil
        }
        let baselineFrom = timeDomain.lowerBound.addingTimeInterval(-offset)
        let baselineTo = timeDomain.upperBound.addingTimeInterval(-offset)
        let isAdjacent = abs(baselineTo.timeIntervalSince(timeDomain.lowerBound)) <= 1e-6
        return BaselineWindowSpec(
            offset: offset,
            from: baselineFrom,
            to: baselineTo,
            currentFrom: timeDomain.lowerBound,
            isAdjacent: isAdjacent
        )
    }

    private static func resolveComparisonOffsetSeconds(
        compare: DashboardCompareMode,
        widgetPlan: DashboardWidgetPlan?,
        timeDomain: ClosedRange<Date>
    ) -> TimeInterval? {
        if case .executable(let execution) = widgetPlan?.state, let planned = execution.comparisonOffset {
            if planned.isFinite && planned > 0 {
                return planned
            }
        }
        switch compare {
        case .previousWindow:
            let duration = timeDomain.upperBound.timeIntervalSince(timeDomain.lowerBound)
            return (duration.isFinite && duration > 0) ? duration : nil
        case .offset(let raw):
            return DashboardDurationParser.parsePositiveDuration(raw)
        }
    }

    internal static func isInBaselineWindow(_ timestamp: Date, window: BaselineWindowSpec) -> Bool {
        if window.isAdjacent {
            return timestamp >= window.from && timestamp < window.currentFrom
        }
        return timestamp >= window.from && timestamp <= window.to
    }

    internal static func formatBaselineErrorWarning(_ error: ObserveError) -> String {
        let presentation = ObserveFailurePresentation(
            error: error,
            serverURL: nil,
            context: .authenticatedRequest
        )
        let title = presentation.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return title.isEmpty ? "Baseline unavailable" : "Baseline unavailable: \(title)"
    }

    internal static func buildMetricBaseline(
        context: BuildContext,
        currentItems: [(ordered: MetricOrderedSeries, built: ObserveSegmentedChartSeries)],
        previousWindow: MetricQueryResult?,
        timeDomain: ClosedRange<Date>
    ) -> BaselineResolution {
        let label = comparisonLabel(for: context.widget.compare)
        if let baselineError = context.baselineError {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: formatBaselineErrorWarning(baselineError)
            )
        }
        guard let label,
            let previousWindow,
            let windowSpec = resolveBaselineWindow(
                widget: context.widget,
                widgetPlan: context.widgetPlan,
                timeDomain: timeDomain
            )
        else {
            return BaselineResolution(series: [], comparisonLabel: label, warning: nil)
        }
        return pairMetricBaselines(
            context: context,
            label: label,
            currentItems: currentItems,
            previousWindow: previousWindow,
            windowSpec: windowSpec
        )
    }

    private static func pairMetricBaselines(
        context: BuildContext,
        label: String,
        currentItems: [(ordered: MetricOrderedSeries, built: ObserveSegmentedChartSeries)],
        previousWindow: MetricQueryResult,
        windowSpec: BaselineWindowSpec
    ) -> BaselineResolution {
        let baselineByKey = Dictionary(
            previousWindow.series.map { (canonicalLabelKey(for: $0.labels), $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let formatterUnit = context.config.formatterUnit(from: previousWindow, aggregation: context.config.aggregation)
        var builtBaselines: [ObserveBaselineChartSeries] = []
        var sawNonFinite = false
        var sawMissingAggregation = false

        for pair in currentItems {
            guard let matched = baselineByKey[canonicalLabelKey(for: pair.ordered.series.labels)] else {
                continue
            }
            let extracted = extractShiftedMetricBaselineSegments(
                from: matched,
                aggregation: context.config.aggregation,
                step: previousWindow.step,
                window: windowSpec,
                seriesIDPrefix: "baseline-\(pair.built.id)"
            )
            sawNonFinite = sawNonFinite || extracted.sawNonFinite
            sawMissingAggregation = sawMissingAggregation || (extracted.segments.isEmpty && extracted.sawOtherValues)
            let summary = resolveBaselineMetricSummary(for: matched, aggregation: context.config.aggregation)
            sawNonFinite = sawNonFinite || summary.sawNonFinite
            guard !extracted.sawNonFinite, !summary.sawNonFinite, !extracted.segments.isEmpty else {
                continue
            }
            let formatted = summary.value.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: context.locale)
            }
            builtBaselines.append(
                ObserveBaselineChartSeries(
                    id: "baseline::\(pair.built.id)",
                    pairedSeriesID: pair.built.id,
                    name: pair.built.name,
                    comparisonLabel: label,
                    segments: extracted.segments,
                    color: pair.built.color,
                    summaryValue: summary.value,
                    formattedSummaryValue: formatted,
                    windowRange: windowSpec.from...windowSpec.to
                )
            )
        }

        return finalizeBaselineResolution(
            builtBaselines: builtBaselines,
            label: label,
            sawNonFinite: sawNonFinite,
            missingAggName: sawMissingAggregation ? context.config.aggregation.rawValue : nil
        )
    }

    internal static func buildFormulaBaseline(
        context: BuildContext,
        currentItems: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)],
        formulaData: DashboardFormulaWidgetData,
        timeDomain: ClosedRange<Date>
    ) -> BaselineResolution {
        let label = comparisonLabel(for: context.widget.compare)
        if let baselineError = context.baselineError {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: formatBaselineErrorWarning(baselineError)
            )
        }
        guard let label,
            let baselineResult = formulaData.baseline,
            let windowSpec = resolveBaselineWindow(
                widget: context.widget,
                widgetPlan: context.widgetPlan,
                timeDomain: timeDomain
            )
        else {
            return BaselineResolution(series: [], comparisonLabel: label, warning: nil)
        }
        return pairFormulaBaselines(
            context: context,
            currentItems: currentItems,
            baselineResult: baselineResult,
            formulaData: formulaData,
            windowSpec: windowSpec
        )
    }

    private static func pairFormulaBaselines(
        context: BuildContext,
        currentItems: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)],
        baselineResult: BatchFormulaResult,
        formulaData: DashboardFormulaWidgetData,
        windowSpec: BaselineWindowSpec
    ) -> BaselineResolution {
        let label = comparisonLabel(for: context.widget.compare) ?? "Previous window"
        let baselineByKey = Dictionary(
            baselineResult.series.map { (canonicalLabelKey(for: $0.labels), $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let formatterUnit = context.config.formulaFormatterUnit(aggregation: context.config.aggregation)
        var builtBaselines: [ObserveBaselineChartSeries] = []
        var sawNonFinite = false

        for pair in currentItems {
            guard let matched = baselineByKey[canonicalLabelKey(for: pair.ordered.series.labels)] else { continue }
            let extracted = extractShiftedFormulaBaselineSegments(
                from: matched,
                step: formulaData.step,
                window: windowSpec,
                seriesIDPrefix: "baseline-\(pair.built.id)"
            )
            let summary = resolveBaselineFormulaSummary(
                for: matched,
                output: baselineResult.output,
                aggregation: context.config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            sawNonFinite = sawNonFinite || extracted.sawNonFinite || summary.sawNonFinite
            guard !extracted.sawNonFinite, !summary.sawNonFinite, !extracted.segments.isEmpty else { continue }
            let formatted = summary.value.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: context.locale)
            }
            builtBaselines.append(
                ObserveBaselineChartSeries(
                    id: "baseline::\(pair.built.id)",
                    pairedSeriesID: pair.built.id,
                    name: pair.built.name,
                    comparisonLabel: label,
                    segments: extracted.segments,
                    color: pair.built.color,
                    summaryValue: summary.value,
                    formattedSummaryValue: formatted,
                    windowRange: windowSpec.from...windowSpec.to
                )
            )
        }

        return finalizeBaselineResolution(
            builtBaselines: builtBaselines,
            label: label,
            sawNonFinite: sawNonFinite,
            missingAggName: nil
        )
    }

    internal static func finalizeBaselineResolution(
        builtBaselines: [ObserveBaselineChartSeries],
        label: String,
        sawNonFinite: Bool,
        missingAggName: String?
    ) -> BaselineResolution {
        if sawNonFinite {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: "Baseline unavailable: baseline contained non-finite values."
            )
        }
        if let missingAggName {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: "Baseline unavailable: baseline omitted '\(missingAggName)'."
            )
        }
        guard builtBaselines.isEmpty else {
            return BaselineResolution(series: builtBaselines, comparisonLabel: label, warning: nil)
        }
        return BaselineResolution(
            series: [],
            comparisonLabel: label,
            warning: "No baseline samples in comparison window."
        )
    }
}
