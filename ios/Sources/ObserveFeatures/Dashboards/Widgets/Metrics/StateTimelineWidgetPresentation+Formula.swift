// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StateTimelineWidgetPresentationBuilder {
    internal static func buildFromFormula(
        formulaData: DashboardFormulaWidgetData,
        context: AssemblyContext
    ) -> MetricWidgetOutcome<StateTimelineWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }

        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(
            widget: context.widget,
            formula: formulaData.primary
        )
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            groupBy: context.config.groupBy
        )

        var seriesRows: [ObserveStateTimelineGeometry.SeriesInput] = []
        seriesRows.reserveCapacity(ordered.count)
        var timestamps: [Date] = []
        var hasAnyPresentSample = false

        for item in ordered {
            let samples = item.series.points.map { point -> ObserveStateTimelineSample in
                timestamps.append(point.timestamp)
                if point.value != nil {
                    hasAnyPresentSample = true
                }
                return ObserveStateTimelineSample(timestamp: point.timestamp, value: point.value)
            }
            seriesRows.append(ObserveStateTimelineGeometry.SeriesInput(label: item.displayLabel, samples: samples))
        }

        guard !seriesRows.isEmpty, hasAnyPresentSample else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }

        let window = context.config.timeDomain(from: formulaData, fallbackDates: timestamps)
        let step = resolveStep(
            responseStep: formulaData.step,
            plannedStep: context.config.plannedStep,
            timestamps: timestamps,
            window: window
        )
        let unit = context.config.formulaFormatterUnit(aggregation: context.config.aggregation)
        return assembleOutcome(
            rows: seriesRows,
            window: window,
            step: step,
            formatterUnit: unit,
            context: context
        )
    }

    internal static func assembleOutcome(
        rows: [ObserveStateTimelineGeometry.SeriesInput],
        window: ClosedRange<Date>,
        step: TimeInterval,
        formatterUnit: String?,
        context: AssemblyContext
    ) -> MetricWidgetOutcome<StateTimelineWidgetPresentation> {
        let formatValue: (Double) -> String = { value in
            if let formatterUnit {
                return MetricWidgetDataExtractor.formatMetricValue(
                    value,
                    unit: formatterUnit,
                    locale: context.locale
                )
            }
            return ObserveStateTimelineGeometry.formatRawNumber(value)
        }

        do {
            let timeline = try ObserveStateTimelineGeometry.buildModel(
                seriesRows: rows,
                window: window,
                step: step,
                mappings: context.mappingRules,
                maxRows: context.maxRows,
                maxIntervals: context.maxIntervals,
                unitLabel: formatterUnit,
                formatValue: formatValue
            )
            let subtitle =
                "\(context.config.aggregation.rawValue) · \(timeline.rows.count) series"
                + " · \(ObserveStateTimelineGeometry.formatDuration(step)) step"
            let title = DashboardWidgetDisplayTitle.resolve(for: context.widget)
            let summary = ObserveStateTimelineAccessibilityModel(
                title: title,
                timeline: timeline,
                locale: context.locale
            ).makeSummary()
            return .loaded(
                StateTimelineWidgetPresentation(
                    timeline: timeline,
                    aggregation: context.config.aggregation,
                    subtitle: subtitle,
                    accessibilitySummary: summary
                )
            )
        } catch {
            return mapGeometryError(error)
        }
    }

    private static func mapGeometryError(
        _ error: ObserveStateTimelineGeometry.BuildError
    ) -> MetricWidgetOutcome<StateTimelineWidgetPresentation> {
        switch error {
        case .nonFiniteSample:
            return .dataError(
                title: "Invalid numeric sample",
                message: "Received a non-finite numeric sample; state timeline failed closed."
            )
        case .invalidStep:
            return .dataError(
                title: "Invalid bucket step",
                message: "State timeline requires a positive finite bucket step."
            )
        case .invalidWindow:
            return .dataError(
                title: "Invalid time window",
                message: "State timeline requires an end timestamp after the start timestamp."
            )
        }
    }

    internal static func resolveStep(
        responseStep: TimeInterval?,
        plannedStep: TimeInterval?,
        timestamps: [Date],
        window: ClosedRange<Date>
    ) -> TimeInterval {
        if let responseStep, responseStep.isFinite, responseStep > 0 {
            return responseStep
        }
        if let plannedStep, plannedStep.isFinite, plannedStep > 0 {
            return plannedStep
        }
        let sortedUnique = Array(Set(timestamps)).sorted()
        var minDelta: TimeInterval?
        if sortedUnique.count >= 2 {
            for index in 1..<sortedUnique.count {
                let delta = sortedUnique[index].timeIntervalSince(sortedUnique[index - 1])
                if delta > 0 {
                    minDelta = minDelta.map { min($0, delta) } ?? delta
                }
            }
        }
        if let minDelta, minDelta.isFinite, minDelta > 0 {
            return minDelta
        }
        let windowSpan = window.upperBound.timeIntervalSince(window.lowerBound)
        return windowSpan > 0 ? min(60, windowSpan) : 60
    }
}
