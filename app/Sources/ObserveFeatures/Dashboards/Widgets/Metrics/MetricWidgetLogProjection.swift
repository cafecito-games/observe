// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension MetricWidgetDataExtractor {
    /// Returns a fail-closed data error message when a log page is incomplete (`hasMore == true`).
    public static func truncatedLogPageMessage(for page: LogPage) -> String? {
        guard page.hasMore else {
            return nil
        }
        if page.logs.isEmpty {
            return
                "Log search did not finish scanning this window (no matches so far); "
                + "narrow the time range or filters for an exact count."
        }
        return
            "Log query returned an incomplete page (\(page.logs.count) matches so far, "
            + "more history unsearched); narrow the time range or filters for an exact count."
    }

    /// Projects log records into deterministic grouped counts for log-backed `stat`/`meter`/`bar` widgets.
    public static func logGroupCounts(
        from page: LogPage,
        groupBy: [String]
    ) -> [(label: String, count: Double)] {
        guard !page.logs.isEmpty else {
            return []
        }
        let keys = groupBy.isEmpty ? ["service"] : groupBy
        var counts: [String: Double] = [:]
        for record in page.logs {
            let groupLabel = logGroupLabel(for: record, groupBy: keys)
            counts[groupLabel, default: 0] += 1
        }
        return counts.map { (label: $0.key, count: $0.value) }
    }

    /// Single `(category, series, count)` bucket returned by ``logCategorySeriesCounts(from:categoryBy:seriesBy:)``.
    public struct LogCategorySeriesCount: Sendable, Equatable {
        public let categoryKey: String
        public let seriesKey: String
        public let count: Double
    }

    /// Outcome of projecting log records into `(category, series, count)` counts for multi-series bars.
    public enum LogCategorySeriesProjection: Sendable, Equatable {
        case counts([LogCategorySeriesCount])
        case missingDimension(key: String)
    }

    /// Projects log records into deterministic `(category, series, count)` counts for multi-series
    /// log-backed `bar` widgets, failing closed when any record lacks `categoryBy` or `seriesBy`.
    public static func logCategorySeriesCounts(
        from page: LogPage,
        categoryBy: String,
        seriesBy: String
    ) -> LogCategorySeriesProjection {
        guard !page.logs.isEmpty else { return .counts([]) }
        struct Pair: Hashable { let category, series: String }
        var counts: [Pair: Double] = [:]
        for record in page.logs {
            guard let categoryValue = strictLogDimensionValue(for: record, key: categoryBy) else {
                return .missingDimension(key: categoryBy)
            }
            guard let seriesValue = strictLogDimensionValue(for: record, key: seriesBy) else {
                return .missingDimension(key: seriesBy)
            }
            counts[Pair(category: categoryValue, series: seriesValue), default: 0] += 1
        }
        let sorted =
            counts
            .map { LogCategorySeriesCount(categoryKey: $0.key.category, seriesKey: $0.key.series, count: $0.value) }
            .sorted { $0.categoryKey != $1.categoryKey ? $0.categoryKey < $1.categoryKey : $0.seriesKey < $1.seriesKey }
        return .counts(sorted)
    }

    /// Buckets log records into sorted timestamp counts for log-backed sparklines/timeseries/stacked_area.
    public static func bucketedLogSeries(
        from page: LogPage,
        groupBy: [String],
        bucketStep: TimeInterval
    ) -> [(label: String, points: [Date: Double])] {
        guard !page.logs.isEmpty else {
            return []
        }
        let step = (bucketStep.isFinite && bucketStep > 0) ? bucketStep : 60
        var seriesBuckets: [String: [Date: Double]] = [:]

        for record in page.logs {
            let label = groupBy.isEmpty ? "logs" : logGroupLabel(for: record, groupBy: groupBy)
            let epoch = record.timestamp.timeIntervalSince1970
            let bucketStart = Date(timeIntervalSince1970: floor(epoch / step) * step)
            seriesBuckets[label, default: [:]][bucketStart, default: 0] += 1
        }

        return seriesBuckets.keys.sorted().map { label in
            (label: label, points: seriesBuckets[label] ?? [:])
        }
    }

    private static func logGroupLabel(for record: LogRecord, groupBy: [String]) -> String {
        let values = groupBy.map { key -> String in
            let raw = logDimensionValue(for: record, key: key)
            return groupBy.count == 1 ? raw : "\(key)=\(raw)"
        }
        return values.joined(separator: ", ")
    }

    private static func logDimensionValue(for record: LogRecord, key: String) -> String {
        strictLogDimensionValue(for: record, key: key) ?? "unknown"
    }

    internal static func optionalLogDimensionValue(for record: LogRecord, key: String) -> String? {
        strictLogDimensionValue(for: record, key: key)
    }

    private static func strictLogDimensionValue(for record: LogRecord, key: String) -> String? {
        let raw: String?
        switch key {
        case "service":
            raw = record.service
        case "level":
            raw = record.level.rawValue
        case "env", "environment":
            raw = record.environment
        case "release":
            raw = record.release
        case "server_id":
            raw = record.serverID
        default:
            raw = stringValue(for: record.attributes[key])
        }
        guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return nil
        }
        return raw
    }

    private static func stringValue(for json: JSONValue?) -> String? {
        guard let json else {
            return nil
        }
        switch json {
        case .string(let text):
            return text
        case .integer(let num):
            return String(num)
        case .double(let num):
            return String(num)
        case .bool(let flag):
            return flag ? "true" : "false"
        case .null, .array, .object:
            return nil
        }
    }
}

/// Shared view host rendering ``MetricWidgetOutcome`` cases consistently across all metric widgets.
@MainActor
internal struct MetricWidgetOutcomeView<ContentModel: Sendable & Equatable, LoadedView: View>: View {
    let outcome: MetricWidgetOutcome<ContentModel>
    let emptySystemImage: String
    @ViewBuilder let makeLoaded: (ContentModel) -> LoadedView

    var body: some View {
        switch outcome {
        case .loaded(let model):
            makeLoaded(model)
        case .empty(let title, let subtitle):
            DashboardWidgetEmptyView(
                systemImage: emptySystemImage,
                title: title,
                subtitle: subtitle
            )
        case .dataError(let title, let message):
            DashboardWidgetFailureView(
                title: title,
                message: message,
                severity: .warning
            )
        case .serverSupportRequired(let copy):
            DashboardWidgetPlaceholderView(
                systemImage: copy.systemImage,
                badgeText: copy.badgeText,
                title: copy.title,
                message: copy.message
            )
        }
    }
}

/// Inputs describing card-chrome overrides for a resolved metric widget.
internal struct MetricWidgetChromeDescriptor: Sendable {
    let subtitle: String?
    let severity: ObserveSeverity
    let accessibilityValue: String
    let metricName: String?
    let isPlaceholder: Bool
}

/// Shared card chrome factory for metric widgets.
@MainActor
internal enum MetricWidgetChromeFactory {
    static func make(
        context: DashboardWidgetRenderContext,
        descriptor: MetricWidgetChromeDescriptor
    ) -> DashboardWidgetCardChrome {
        let status: DashboardWidgetHeaderStatus?
        switch descriptor.severity {
        case .critical:
            status = DashboardWidgetHeaderStatus(
                label: "Critical",
                systemImage: "exclamationmark.octagon.fill",
                severity: .critical
            )
        case .warning:
            status = DashboardWidgetHeaderStatus(
                label: "Warning",
                systemImage: "exclamationmark.triangle.fill",
                severity: .warning
            )
        case .healthy, .neutral:
            status = nil
        }

        let drilldownScope = resolveDrilldownScope(context: context, descriptor: descriptor)
        let onTap: (@MainActor () -> Void)?
        let accessibilityHint: String?
        if let scope = drilldownScope, let openMetrics = context.navigation.openMetricsQuery {
            let target = scope.metricName ?? "metric"
            onTap = { openMetrics(scope) }
            accessibilityHint = "Opens metric explorer for \(target)."
        } else {
            onTap = nil
            accessibilityHint = nil
        }

        return DashboardWidgetCardChrome(
            subtitle: descriptor.subtitle,
            severity: descriptor.severity,
            headerStatus: status,
            accessibilityValue: descriptor.accessibilityValue,
            accessibilityHint: accessibilityHint,
            onTap: onTap
        )
    }

    internal static func resolveDrilldownScope(
        context: DashboardWidgetRenderContext,
        descriptor: MetricWidgetChromeDescriptor
    ) -> MetricScope? {
        guard !descriptor.isPlaceholder,
            context.navigation.openMetricsQuery != nil
        else {
            return nil
        }

        let namedQuery = resolvedNamedQuery(for: context)
        let effectiveRange = DashboardTelemetryNavigation.effectiveTimeRange(for: context)
        let stepOverride = explicitStepOverride(widget: context.widget, namedQuery: namedQuery)

        if let widgetPlan = context.widgetPlan {
            return plannedDrilldownScope(
                widgetPlan: widgetPlan,
                timeRange: effectiveRange,
                stepOverride: stepOverride
            )
        }

        return fallbackDrilldownScope(
            context: context,
            descriptor: descriptor,
            namedQuery: namedQuery,
            timeRange: effectiveRange,
            stepOverride: stepOverride
        )
    }

    private static func plannedDrilldownScope(
        widgetPlan: DashboardWidgetPlan,
        timeRange: TimeRange,
        stepOverride: TimeInterval?
    ) -> MetricScope? {
        guard case .executable(let execution) = widgetPlan.state else {
            return nil
        }
        switch execution.primaryRequest {
        case .metric(let request):
            guard let metricName = MetricWidgetResolvedConfig.nonEmptyTrimmed(request.name) else {
                return nil
            }
            return MetricScope(
                project: request.project,
                metricName: metricName,
                timeRange: timeRange,
                aggregations: request.aggregations,
                groupBy: request.groupBy,
                whereFilters: DashboardCanonicalFilter.dictionary(from: request.whereFilters),
                topK: request.top,
                stepOverride: stepOverride
            )
        case .metricDistribution(let request):
            guard let metricName = MetricWidgetResolvedConfig.nonEmptyTrimmed(request.name) else {
                return nil
            }
            return MetricScope(
                project: request.project,
                metricName: metricName,
                timeRange: timeRange,
                aggregations: [],
                groupBy: request.groupBy,
                whereFilters: DashboardCanonicalFilter.dictionary(from: request.whereFilters),
                topK: request.top,
                stepOverride: stepOverride
            )
        case .log, .logStream, .metricBatch, .issues, .alerts, .transactions, .serviceGraph, .sessions:
            return nil
        }
    }

    private static func fallbackDrilldownScope(
        context: DashboardWidgetRenderContext,
        descriptor: MetricWidgetChromeDescriptor,
        namedQuery: DashboardNamedQuery?,
        timeRange: TimeRange,
        stepOverride: TimeInterval?
    ) -> MetricScope? {
        guard MetricWidgetResolvedConfig.nonEmptyTrimmed(context.widget.formula) == nil,
            context.widget.source != .logs,
            namedQuery?.source != .logs,
            let metricName = MetricWidgetResolvedConfig.nonEmptyTrimmed(descriptor.metricName)
        else {
            return nil
        }

        var mergedWhere = namedQuery?.whereFilters ?? [:]
        for (key, value) in context.widget.whereFilters {
            mergedWhere[key] = value
        }

        let project =
            MetricWidgetResolvedConfig.nonEmptyTrimmed(context.widget.project)
            ?? MetricWidgetResolvedConfig.nonEmptyTrimmed(namedQuery?.project)
            ?? MetricWidgetResolvedConfig.nonEmptyTrimmed(context.document.project)
        let groupBy =
            context.widget.groupBy.isEmpty ? (namedQuery?.groupBy ?? []) : context.widget.groupBy
        let aggregations = fallbackAggregations(widget: context.widget, namedQuery: namedQuery)

        return MetricScope(
            project: project,
            metricName: metricName,
            timeRange: timeRange,
            aggregations: aggregations,
            groupBy: groupBy,
            whereFilters: mergedWhere,
            topK: context.widget.top ?? namedQuery?.top,
            stepOverride: stepOverride
        )
    }

    private static func fallbackAggregations(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) -> [MetricAggregation] {
        switch widget.kind {
        case .known(.quantileBand):
            if !widget.aggregations.isEmpty {
                return MetricWidgetResolvedConfig.canonicalPercentileOrder(widget.aggregations)
            }
            return MetricWidgetResolvedConfig.defaultQuantileBandAggregations
        case .known(.histogram), .known(.boxPlot):
            return []
        case .known(.calendarHeatmap):
            return [widget.aggregation ?? namedQuery?.aggregation ?? .sum]
        case .known(.statusGrid), .known(.stateTimeline):
            return [widget.aggregation ?? namedQuery?.aggregation ?? .last]
        default:
            return [widget.aggregation ?? namedQuery?.aggregation ?? .avg]
        }
    }

    private static func resolvedNamedQuery(
        for context: DashboardWidgetRenderContext
    ) -> DashboardNamedQuery? {
        guard let queryName = MetricWidgetResolvedConfig.nonEmptyTrimmed(context.widget.query) else {
            return nil
        }
        return context.document.queries[queryName]
    }

    private static func explicitStepOverride(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) -> TimeInterval? {
        let rawStep =
            MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.step)
            ?? MetricWidgetResolvedConfig.nonEmptyTrimmed(namedQuery?.step)
        return rawStep.flatMap(DashboardDurationParser.parsePositiveDuration)
    }
}
