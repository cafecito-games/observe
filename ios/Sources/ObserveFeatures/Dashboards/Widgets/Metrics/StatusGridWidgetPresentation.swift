// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure presentation model for a `status_grid` fleet health widget.
public struct StatusGridWidgetPresentation: Sendable, Equatable {
    public let gridModel: ObserveStatusGridModel
    public let subtitle: String
    public let severity: ObserveSeverity
    public let accessibilitySummary: String
    public let supportsTileDrilldown: Bool

    public init(
        gridModel: ObserveStatusGridModel,
        subtitle: String,
        severity: ObserveSeverity,
        accessibilitySummary: String,
        supportsTileDrilldown: Bool
    ) {
        self.gridModel = gridModel
        self.subtitle = subtitle
        self.severity = severity
        self.accessibilitySummary = accessibilitySummary
        self.supportsTileDrilldown = supportsTileDrilldown
    }
}

/// Deterministic, zero-wall-clock presentation builder for `status_grid` dashboard widgets.
public enum StatusGridWidgetPresentationBuilder: Sendable {
    internal static let defaultFreshnessSeconds: TimeInterval = 300

    internal struct ExtractedSample: Sendable, Equatable {
        let timestamp: Date
        let value: Double
    }

    internal struct GroupCandidate: Sendable, Equatable {
        let canonicalID: String
        let label: String
        let drilldownLabels: [String: String]
        let latestSample: ExtractedSample?
    }

    internal struct FinalizeInput: Sendable {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let candidates: [GroupCandidate]
        let referenceTime: Date
        let freshnessSeconds: TimeInterval
        let colourBy: DashboardColourThresholds
        let formatterUnit: String?
        let supportsTileDrilldown: Bool
        let locale: Locale
    }

    internal struct FreshnessResolutionError: Error {
        let title: String
        let message: String
    }

    private enum MetricExtractionOutcome {
        case candidates([GroupCandidate])
        case failure(title: String, message: String)
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<StatusGridWidgetPresentation> {
        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No host data", subtitle: "No reporting hosts in this time range.")
        }

        switch data {
        case .metric(let primary, _):
            return buildFromMetric(widget: widget, config: config, primary: primary, locale: locale)
        case .formula(let formulaData):
            return buildFromFormula(widget: widget, config: config, formulaData: formulaData, locale: locale)
        case .log, .logStream, .metricDistribution, .metricPair, .funnel, .issues, .alerts, .transactions,
            .serviceGraph, .sessions, .diagram, .metricTable:
            return .dataError(
                title: "Unsupported status grid source",
                message: "Status grid widgets require grouped metric or formula time-series data."
            )
        }
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<StatusGridWidgetPresentation> {
        guard let colourBy = validatedThresholds(widget.colourBy) else {
            return .dataError(
                title: "Invalid thresholds",
                message: "Status grid requires valid colour_by thresholds to classify tile health."
            )
        }

        let referenceTime = config.resolvedWindow?.to ?? primary.to
        let windowDuration = max(
            0,
            config.resolvedWindow?.duration ?? primary.to.timeIntervalSince(primary.from)
        )
        let effectiveStep = max(TimeRange.minimumStep, primary.step)
        let freshnessSeconds: TimeInterval
        switch resolveFreshnessSeconds(
            rawFreshness: widget.freshness,
            windowDuration: windowDuration,
            effectiveStep: effectiveStep
        ) {
        case .success(let resolved):
            freshnessSeconds = resolved
        case .failure(let error):
            return .dataError(title: error.title, message: error.message)
        }

        guard !primary.series.isEmpty else {
            return .empty(title: "No host data", subtitle: "No reporting hosts in this time range.")
        }

        switch extractMetricCandidates(primary: primary, config: config, referenceTime: referenceTime) {
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .candidates(let candidates):
            let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
            return finalizePresentation(
                FinalizeInput(
                    widget: widget,
                    config: config,
                    candidates: candidates,
                    referenceTime: referenceTime,
                    freshnessSeconds: freshnessSeconds,
                    colourBy: colourBy,
                    formatterUnit: formatterUnit,
                    supportsTileDrilldown: true,
                    locale: locale
                )
            )
        }
    }

    private static func extractMetricCandidates(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig,
        referenceTime: Date
    ) -> MetricExtractionOutcome {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        let aggKey = config.aggregation.rawValue
        var candidates: [GroupCandidate] = []
        candidates.reserveCapacity(ordered.count)

        for item in ordered {
            switch extractLatestSeriesSample(
                series: item.series,
                aggregationKey: aggKey,
                referenceTime: referenceTime
            ) {
            case .failure(let error):
                return .failure(title: error.title, message: error.message)
            case .success(let latest):
                candidates.append(
                    GroupCandidate(
                        canonicalID: item.canonicalID,
                        label: item.displayLabel,
                        drilldownLabels: item.series.labels,
                        latestSample: latest
                    )
                )
            }
        }
        return .candidates(candidates)
    }

    private static func extractLatestSeriesSample(
        series: MetricSeries,
        aggregationKey: String,
        referenceTime: Date
    ) -> Result<ExtractedSample?, FreshnessResolutionError> {
        var latest: ExtractedSample?
        var sawRequestedAgg = false
        var sawOtherAggValues = false

        for point in series.points {
            if let rawValue = point.values[aggregationKey] {
                sawRequestedAgg = true
                guard rawValue.isFinite else {
                    return .failure(
                        FreshnessResolutionError(
                            title: "Invalid metric data",
                            message: "Metric response contained non-finite values for '\(aggregationKey)'."
                        )
                    )
                }
                if point.timestamp <= referenceTime, point.count >= 1 {
                    if latest == nil || point.timestamp >= (latest?.timestamp ?? .distantPast) {
                        latest = ExtractedSample(timestamp: point.timestamp, value: rawValue)
                    }
                }
            } else if !point.values.isEmpty {
                sawOtherAggValues = true
            }
        }

        if !sawRequestedAgg && sawOtherAggValues {
            return .failure(
                FreshnessResolutionError(
                    title: "Missing aggregation",
                    message: "Metric response did not include requested aggregation '\(aggregationKey)'."
                )
            )
        }
        return .success(latest)
    }
}
