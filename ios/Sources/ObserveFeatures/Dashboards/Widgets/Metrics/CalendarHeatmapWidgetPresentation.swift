// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `calendar_heatmap` dashboard widget.
public struct CalendarHeatmapWidgetPresentation: Sendable, Equatable {
    public let calendarModel: ObserveCalendarHeatmapModel
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        calendarModel: ObserveCalendarHeatmapModel,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.calendarModel = calendarModel
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for `calendar_heatmap` dashboard widgets.
///
/// Aggregates sparse UTC-aligned metric or batch log-count buckets into local Gregorian calendar
/// days in the declared IANA time zone with exact DST, leap-day, and partial-boundary semantics.
public enum CalendarHeatmapWidgetPresentationBuilder: Sendable {
    internal static let maxCalendarDays = 3_660

    internal enum SourcePayload {
        case metric(
            points: [MetricPoint],
            aggregation: MetricAggregation,
            stepSeconds: TimeInterval,
            unit: ObserveChartUnit
        )
        case logBatch(
            points: [BatchMetricPoint],
            stepSeconds: TimeInterval,
            unit: ObserveChartUnit
        )

        var missingLabel: String {
            switch self {
            case .metric:
                return "No data"
            case .logBatch:
                return "No matching logs"
            }
        }

        var unit: ObserveChartUnit {
            switch self {
            case .metric(_, _, _, let unit), .logBatch(_, _, let unit):
                return unit
            }
        }

        var stepSeconds: TimeInterval {
            switch self {
            case .metric(_, _, let stepSeconds, _), .logBatch(_, let stepSeconds, _):
                return stepSeconds
            }
        }
    }

    internal struct PayloadError: Error {
        let outcome: MetricWidgetOutcome<CalendarHeatmapWidgetPresentation>
    }

    internal struct RollupContext {
        let window: DashboardAbsoluteWindow
        let timeZone: TimeZone
        let zoneIdentifier: String
        let weekStart: ObserveCalendarHeatmapWeekStart
        let colourScale: ObserveCalendarHeatmapColourScale
        let unit: ObserveChartUnit
        let missingLabel: String
        let title: String
    }

    internal struct PendingDay {
        let dayKey: CalendarDayKey
        let weekdayName: String
        let isPartial: Bool
        let partialCoverageSummary: String?
        let rawValue: Double?
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil
    ) -> MetricWidgetOutcome<CalendarHeatmapWidgetPresentation> {
        let zoneIdentifier = widget.effectiveTimeZone
        guard let timeZone = DashboardTimeZoneResolver.resolve(zoneIdentifier) else {
            return .dataError(
                title: "Invalid time zone",
                message: "Unsupported time_zone '\(zoneIdentifier)'."
            )
        }
        guard let data else {
            return .empty(title: "No calendar data", subtitle: "No matching samples in this time range.")
        }
        guard let window = resolveWindow(widgetPlan: widgetPlan, data: data, resolvedWindow: resolvedWindow) else {
            return .empty(title: "No calendar data", subtitle: "No time range available for calendar heatmap.")
        }
        guard window.to >= window.from else {
            return .dataError(
                title: "Invalid time range",
                message: "Calendar heatmap window end precedes window start."
            )
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: window
        )
        let input = ExtractionInput(
            widget: widget,
            document: document,
            config: config,
            widgetPlan: widgetPlan,
            window: window,
            timeZone: timeZone
        )

        switch extractPayload(data: data, input: input) {
        case .failure(let failure):
            return failure.outcome
        case .success(let payload):
            let context = RollupContext(
                window: window,
                timeZone: timeZone,
                zoneIdentifier: zoneIdentifier,
                weekStart: mapWeekStart(widget.effectiveWeekStart),
                colourScale: mapColourScale(widget.effectiveColourScale),
                unit: payload.unit,
                missingLabel: payload.missingLabel,
                title: DashboardWidgetDisplayTitle.resolve(for: widget)
            )
            return buildCalendarModel(payload: payload, context: context)
        }
    }
}

extension CalendarHeatmapWidgetPresentationBuilder {
    private struct ExtractionInput {
        let widget: DashboardWidget
        let document: DashboardDocument
        let config: MetricWidgetResolvedConfig
        let widgetPlan: DashboardWidgetPlan?
        let window: DashboardAbsoluteWindow
        let timeZone: TimeZone
    }

    private static func resolveWindow(
        widgetPlan: DashboardWidgetPlan?,
        data: DashboardWidgetData,
        resolvedWindow: DashboardAbsoluteWindow?
    ) -> DashboardAbsoluteWindow? {
        if let resolvedWindow {
            return resolvedWindow
        }
        if case .executable(let execution) = widgetPlan?.state {
            switch execution.primaryRequest {
            case .metric(let request):
                return request.window
            case .metricBatch(let request):
                return request.window
            default:
                break
            }
        }
        switch data {
        case .metric(let result, _):
            return DashboardAbsoluteWindow(from: result.from, to: result.to)
        case .formula(let formulaData):
            return DashboardAbsoluteWindow(from: formulaData.from, to: formulaData.to)
        default:
            return nil
        }
    }

    private static func extractPayload(
        data: DashboardWidgetData,
        input: ExtractionInput
    ) -> Result<SourcePayload, PayloadError> {
        switch data {
        case .metric(let primary, _):
            return extractMetricPayload(result: primary, input: input)
        case .formula(let formulaData):
            return extractLogBatchPayload(formulaData: formulaData, input: input)
        default:
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Unexpected payload",
                        message: "Calendar heatmap requires metric or bucketed log-count data."
                    )
                )
            )
        }
    }

    private static func extractMetricPayload(
        result: MetricQueryResult,
        input: ExtractionInput
    ) -> Result<SourcePayload, PayloadError> {
        guard result.series.count <= 1 else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Multiple series returned",
                        message: "Calendar heatmaps expect a single ungrouped series; received \(result.series.count)."
                    )
                )
            )
        }
        guard let aggregation = resolveMetricAggregation(input: input) else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Unsupported aggregation",
                        message: "Calendar heatmap requires an additive aggregation (sum, count, or rate)."
                    )
                )
            )
        }
        let stepSeconds = resolveMetricStep(result: result, input: input)
        guard stepSeconds.isFinite, stepSeconds > 0 else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Invalid bucket step",
                        message: "Calendar heatmap received a non-positive bucket step."
                    )
                )
            )
        }
        let unit = input.config.chartUnit(from: result, aggregations: [aggregation])
        return .success(
            .metric(
                points: result.series.first?.points ?? [],
                aggregation: aggregation,
                stepSeconds: stepSeconds,
                unit: unit
            )
        )
    }

    private static func extractLogBatchPayload(
        formulaData: DashboardFormulaWidgetData,
        input: ExtractionInput
    ) -> Result<SourcePayload, PayloadError> {
        let formulaResult = formulaData.primary
        guard formulaResult.series.count <= 1 else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Multiple series returned",
                        message: "Calendar heatmaps expect a single ungrouped series; "
                            + "received \(formulaResult.series.count)."
                    )
                )
            )
        }
        let stepSeconds =
            formulaData.step > 0
            ? formulaData.step
            : CalendarHeatmapStepResolver.resolveStep(for: input.window, in: input.timeZone)
        let unit = input.config.formulaChartUnit(aggregation: .count)
        return .success(
            .logBatch(
                points: formulaResult.series.first?.points ?? [],
                stepSeconds: stepSeconds,
                unit: unit
            )
        )
    }

    private static func resolveMetricAggregation(input: ExtractionInput) -> MetricAggregation? {
        let additive: Set<MetricAggregation> = [.sum, .count, .rate]
        if case .executable(let execution) = input.widgetPlan?.state {
            if case .metric(let request) = execution.primaryRequest, let plannedAgg = request.aggregations.first {
                return additive.contains(plannedAgg) ? plannedAgg : nil
            }
        }
        let namedAgg = input.widget.query.flatMap { input.document.queries[$0]?.aggregation }
        let candidate = input.widget.aggregation ?? namedAgg
        guard let candidate, additive.contains(candidate) else {
            return nil
        }
        return candidate
    }

    private static func resolveMetricStep(
        result: MetricQueryResult,
        input: ExtractionInput
    ) -> TimeInterval {
        if result.step > 0 {
            return result.step
        }
        if case .executable(let execution) = input.widgetPlan?.state {
            if case .metric(let request) = execution.primaryRequest, request.step > 0 {
                return request.step
            }
        }
        return CalendarHeatmapStepResolver.resolveStep(for: input.window, in: input.timeZone)
    }

    private static func mapWeekStart(_ weekStart: DashboardWeekStart) -> ObserveCalendarHeatmapWeekStart {
        switch weekStart {
        case .monday:
            return .monday
        case .sunday:
            return .sunday
        }
    }

    private static func mapColourScale(_ colourScale: DashboardColourScale) -> ObserveCalendarHeatmapColourScale {
        switch colourScale {
        case .sequential:
            return .sequential
        case .severity:
            return .severity
        }
    }
}
