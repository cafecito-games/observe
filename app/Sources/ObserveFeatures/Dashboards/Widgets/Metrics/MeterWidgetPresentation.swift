// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `meter` dashboard widget.
public struct MeterWidgetPresentation: Sendable, Equatable {
    public let meter: ObserveLinearMeterPresentation
    public let style: DashboardMeterStyle
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let severity: ObserveSeverity
    public let accessibilitySummary: String
}

/// Pure presentation builder for `meter` dashboard widgets.
public enum MeterWidgetPresentationBuilder: Sendable {
    private struct LoadedInput {
        let value: Double
        let target: Double
        let style: DashboardMeterStyle
        let unit: String?
        let aggregation: MetricAggregation
        let subtitle: String
        let config: MetricWidgetResolvedConfig
        let locale: Locale
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<MeterWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        guard let target = widget.of, target.isFinite, target > 0 else {
            return .dataError(
                title: "Invalid meter target",
                message: "Meter widget requires a finite positive 'of' target value."
            )
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No meter data", subtitle: "No matching samples in this time range.")
        }

        let style = widget.effectiveMeterStyle

        switch data {
        case .metric(let primary, _):
            return buildFromMetric(config: config, primary: primary, target: target, style: style, locale: locale)
        case .formula(let formulaData):
            return buildFromFormula(
                widget: widget,
                config: config,
                formulaData: formulaData,
                target: target,
                locale: locale
            )
        case .log(let primary, _, _):
            return buildFromLogs(config: config, primary: primary, target: target, style: style, locale: locale)
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "Meter widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        target: Double,
        style: DashboardMeterStyle,
        locale: Locale
    ) -> MetricWidgetOutcome<MeterWidgetPresentation> {
        let extraction = MetricWidgetDataExtractor.combinedScalarValue(
            from: primary,
            aggregation: config.aggregation,
            groupBy: config.groupBy
        )

        switch extraction {
        case .value(let currentValue):
            let unit = config.formatterUnit(from: primary, aggregation: config.aggregation)
            return makeLoaded(
                LoadedInput(
                    value: currentValue,
                    target: target,
                    style: style,
                    unit: unit,
                    aggregation: config.aggregation,
                    subtitle: config.aggregation.rawValue,
                    config: config,
                    locale: locale
                )
            )
        case .empty:
            return .empty(title: "No meter data", subtitle: "No matching samples in this time range.")
        case .missingAggregation(let agg):
            return .dataError(
                title: "Missing aggregation",
                message: "Metric response did not include requested aggregation '\(agg.rawValue)'."
            )
        case .nonFinite(let agg):
            return .dataError(
                title: "Invalid metric data",
                message: "Metric response contained non-finite values for '\(agg.rawValue)'."
            )
        }
    }

    private static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        target: Double,
        locale: Locale
    ) -> MetricWidgetOutcome<MeterWidgetPresentation> {
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(
            widget: widget,
            formula: formulaData.primary
        )
        let extraction = MetricWidgetFormulaAdapter.combinedScalarValue(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            aggregation: config.aggregation,
            groupBy: config.groupBy,
            windowSeconds: formulaData.windowDuration
        )

        switch extraction {
        case .value(let currentValue):
            let unit = config.formulaFormatterUnit(aggregation: config.aggregation)
            let subtitle = MetricWidgetFormulaAdapter.scalarSubtitle(
                aggregation: config.aggregation,
                aggregationOrder: widget.aggregationOrder
            )
            return makeLoaded(
                LoadedInput(
                    value: currentValue,
                    target: target,
                    style: widget.effectiveMeterStyle,
                    unit: unit,
                    aggregation: config.aggregation,
                    subtitle: subtitle,
                    config: config,
                    locale: locale
                )
            )
        case .empty:
            return .empty(title: "No meter data", subtitle: "No matching samples in this time range.")
        case .missingAggregation(let agg):
            return .dataError(
                title: "Missing aggregation",
                message: "Formula response did not include requested aggregation '\(agg.rawValue)'."
            )
        case .nonFinite(let agg):
            return .dataError(
                title: "Invalid formula data",
                message: "Formula response contained non-finite values for '\(agg.rawValue)'."
            )
        }
    }

    private static func buildFromLogs(
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        target: Double,
        style: DashboardMeterStyle,
        locale: Locale
    ) -> MetricWidgetOutcome<MeterWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        guard !primary.logs.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }
        return makeLoaded(
            LoadedInput(
                value: Double(primary.logs.count),
                target: target,
                style: style,
                unit: config.widgetUnit,
                aggregation: .count,
                subtitle: "logs",
                config: config,
                locale: locale
            )
        )
    }

    private static func makeLoaded(_ input: LoadedInput) -> MetricWidgetOutcome<MeterWidgetPresentation> {
        let formattedValue = MetricWidgetDataExtractor.formatMetricValue(
            input.value,
            unit: input.unit,
            locale: input.locale
        )
        let formattedTarget = MetricWidgetDataExtractor.formatMetricValue(
            input.target,
            unit: input.unit,
            locale: input.locale
        )
        let configuredSeverity = input.config.severity(for: input.value)
        let effectiveSeverity: ObserveSeverity =
            input.config.colourBy != nil
            ? configuredSeverity
            : (input.value > input.target ? .warning : .neutral)

        let meter = ObserveLinearMeterPresentation(
            value: input.value,
            target: input.target,
            formattedValue: formattedValue,
            formattedTarget: formattedTarget,
            severity: effectiveSeverity,
            locale: input.locale
        )

        return .loaded(
            MeterWidgetPresentation(
                meter: meter,
                style: input.style,
                aggregation: input.aggregation,
                subtitle: input.subtitle,
                severity: effectiveSeverity,
                accessibilitySummary: meter.accessibilitySummary
            )
        )
    }
}
