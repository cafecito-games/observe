// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `state_timeline` dashboard widget.
public struct StateTimelineWidgetPresentation: Sendable, Equatable {
    public let timeline: ObserveStateTimelineModel
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        timeline: ObserveStateTimelineModel,
        aggregation: MetricAggregation,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.timeline = timeline
        self.aggregation = aggregation
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for grouped metric and formula `state_timeline` dashboard widgets.
public enum StateTimelineWidgetPresentationBuilder: Sendable {
    internal struct AssemblyContext {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let mappingRules: [ObserveStateTimelineMappingRule]
        let maxRows: Int
        let maxIntervals: Int
        let locale: Locale
    }

    private struct ExtractedSeries {
        let rows: [ObserveStateTimelineGeometry.SeriesInput]
        let timestamps: [Date]
        let hasAnyPresentSample: Bool
        let sawMissingRequestedAggregation: Bool
        let sawOtherSummaryAggregation: Bool
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        maxRows: Int = ObserveStateTimelineModel.defaultMaxRows,
        maxIntervals: Int = ObserveStateTimelineModel.defaultMaxIntervals,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<StateTimelineWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }
        if let firstFinding = DashboardStateMapValidator.validate(mappings: widget.stateMap).first {
            return .dataError(
                title: "Invalid state mapping",
                message: "\(firstFinding.field): \(firstFinding.message)"
            )
        }
        guard let data else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        let context = AssemblyContext(
            widget: widget,
            config: config,
            mappingRules: widget.stateMap.map {
                ObserveStateTimelineMappingRule(
                    label: $0.label,
                    tone: mapTone($0.tone),
                    value: $0.value,
                    min: $0.min,
                    max: $0.max
                )
            },
            maxRows: maxRows,
            maxIntervals: maxIntervals,
            locale: locale
        )

        switch data {
        case .metric(let primary, _):
            return buildFromMetric(primary: primary, context: context)
        case .formula(let formulaData):
            return buildFromFormula(formulaData: formulaData, context: context)
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "State timeline widget requires metric or formula telemetry data."
            )
        }
    }

    private static func buildFromMetric(
        primary: MetricQueryResult,
        context: AssemblyContext
    ) -> MetricWidgetOutcome<StateTimelineWidgetPresentation> {
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }
        let extracted = extractMetricSeries(primary: primary, config: context.config)
        guard !extracted.rows.isEmpty else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }
        let isMissingRequestedAggregation =
            extracted.sawMissingRequestedAggregation
            || (!extracted.hasAnyPresentSample && extracted.sawOtherSummaryAggregation)
        if isMissingRequestedAggregation {
            let aggName = context.config.aggregation.rawValue
            return .dataError(
                title: "Missing \(aggName) samples",
                message: "Server response did not include '\(aggName)' values for this timeline."
            )
        }
        guard extracted.hasAnyPresentSample else {
            return .empty(title: "No state data", subtitle: "No matching samples in this time range.")
        }

        let window = context.config.timeDomain(from: primary, fallbackDates: extracted.timestamps)
        let step = resolveStep(
            responseStep: primary.step,
            plannedStep: context.config.plannedStep,
            timestamps: extracted.timestamps,
            window: window
        )
        let unit = context.config.formatterUnit(from: primary, aggregation: context.config.aggregation)
        return assembleOutcome(
            rows: extracted.rows,
            window: window,
            step: step,
            formatterUnit: unit,
            context: context
        )
    }

    private static func extractMetricSeries(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> ExtractedSeries {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        var rows: [ObserveStateTimelineGeometry.SeriesInput] = []
        rows.reserveCapacity(ordered.count)
        var timestamps: [Date] = []
        var hasAnyPresentSample = false
        var sawMissingRequestedAggregation = false
        var sawOtherSummaryAggregation = false

        for item in ordered {
            if !item.series.summary.isEmpty && item.series.summary[config.aggregation.rawValue] == nil {
                sawOtherSummaryAggregation = true
            }
            var samples: [ObserveStateTimelineSample] = []
            samples.reserveCapacity(item.series.points.count)
            for point in item.series.points {
                if let rawValue = point.values[config.aggregation.rawValue] {
                    hasAnyPresentSample = true
                    timestamps.append(point.timestamp)
                    samples.append(ObserveStateTimelineSample(timestamp: point.timestamp, value: rawValue))
                } else if !point.values.isEmpty {
                    sawMissingRequestedAggregation = true
                }
            }
            rows.append(ObserveStateTimelineGeometry.SeriesInput(label: item.displayLabel, samples: samples))
        }
        return ExtractedSeries(
            rows: rows,
            timestamps: timestamps,
            hasAnyPresentSample: hasAnyPresentSample,
            sawMissingRequestedAggregation: sawMissingRequestedAggregation,
            sawOtherSummaryAggregation: sawOtherSummaryAggregation
        )
    }

    private static func mapTone(_ tone: DashboardStateTone) -> ObserveStateTimelineTone {
        switch tone {
        case .healthy: return .healthy
        case .warning: return .warning
        case .critical: return .critical
        case .info: return .info
        case .neutral: return .neutral
        }
    }
}
