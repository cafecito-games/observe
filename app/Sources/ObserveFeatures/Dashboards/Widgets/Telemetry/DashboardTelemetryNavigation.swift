// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure navigation scope and formatting helpers shared across dashboard log, transaction, and
/// session-health widgets.
public enum DashboardTelemetryNavigation: Sendable {
    /// Resolves the effective ``TimeRange`` for a dashboard widget, honoring explicit widget or
    /// named-query range overrides before falling back to the board's active time range.
    @MainActor
    public static func effectiveTimeRange(for context: DashboardWidgetRenderContext) -> TimeRange {
        let namedQuery = resolvedNamedQuery(for: context)
        let rawOverride =
            normalizedOptional(context.widget.range)
            ?? normalizedOptional(namedQuery?.range)
        if let rawOverride, let seconds = DashboardDurationParser.parsePositiveDuration(rawOverride) {
            return .relative(seconds)
        }

        let requestWindow = plannedRequestWindow(for: context)
        if let requestWindow, let boardWindow = context.resolvedWindow, requestWindow != boardWindow {
            return requestWindow.timeRange
        }

        return context.effectiveTimeRange
    }

    /// Resolves the active absolute time window for a widget when available.
    @MainActor
    public static func resolvedWindow(for context: DashboardWidgetRenderContext) -> DashboardAbsoluteWindow? {
        if let planned = plannedRequestWindow(for: context) {
            return planned
        }
        if let boardWindow = context.resolvedWindow {
            return boardWindow
        }
        let parameters = effectiveTimeRange(for: context).queryParameters(now: context.now())
        return DashboardAbsoluteWindow(from: parameters.from, to: parameters.to)
    }

    /// Builds a ``LogScope`` preserving the widget's effective search, severity levels, service,
    /// environment, trace ID, structured attributes, and time range for opening scoped Logs.
    @MainActor
    public static func logScope(for context: DashboardWidgetRenderContext) -> LogScope {
        let effectiveRange = effectiveTimeRange(for: context)
        if let plannedScope = plannedLogScope(for: context, effectiveRange: effectiveRange) {
            return plannedScope
        }
        return fallbackLogScope(for: context, effectiveRange: effectiveRange)
    }

    /// Resolves the canonical log request limit when planned or configured on the widget.
    @MainActor
    public static func resolvedLogLimit(for context: DashboardWidgetRenderContext) -> Int? {
        if case .executable(let execution) = context.widgetPlan?.state {
            if case .log(let request) = execution.primaryRequest {
                return request.limit
            }
        }
        return context.widget.limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// Resolves the canonical transaction request limit when planned or configured on the widget.
    @MainActor
    public static func resolvedTransactionLimit(for context: DashboardWidgetRenderContext) -> Int? {
        if case .executable(let execution) = context.widgetPlan?.state {
            if case .transactions(let request) = execution.primaryRequest {
                return request.limit
            }
        }
        return context.widget.limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// Resolves the effective session filter from the compiled plan or widget declaration.
    @MainActor
    public static func resolvedSessionFilter(
        for context: DashboardWidgetRenderContext
    ) -> DashboardSessionHealthFilter {
        if case .executable(let execution) = context.widgetPlan?.state {
            if case .sessions(let request) = execution.primaryRequest {
                return DashboardSessionHealthFilter(
                    project: request.project,
                    release: request.release,
                    environment: request.environment,
                    window: request.window
                )
            }
        }
        let fallbackProject =
            normalizedOptional(context.widget.project)
            ?? normalizedOptional(context.document.project)
        return DashboardSessionHealthFilter(
            project: fallbackProject,
            release: normalizedOptional(context.widget.release),
            environment: normalizedOptional(context.widget.environment),
            window: resolvedWindow(for: context)
        )
    }

    @MainActor
    private static func plannedLogScope(
        for context: DashboardWidgetRenderContext,
        effectiveRange: TimeRange
    ) -> LogScope? {
        guard case .executable(let execution) = context.widgetPlan?.state else {
            return nil
        }
        switch execution.primaryRequest {
        case .log(let request):
            return LogScope(
                timeRange: effectiveRange,
                project: request.project,
                query: request.search,
                levels: request.levels,
                service: request.service,
                environment: request.environment,
                attributes: dictionary(from: request.attributes),
                traceID: request.traceID
            )
        case .logStream(let request):
            return LogScope(
                timeRange: effectiveRange,
                project: request.project,
                query: request.search,
                levels: request.levels,
                service: request.service,
                environment: request.environment,
                attributes: dictionary(from: request.attributes),
                traceID: request.traceID
            )
        case .metric, .metricDistribution, .metricBatch, .issues, .alerts, .transactions, .serviceGraph, .sessions:
            return nil
        }
    }

    @MainActor
    private static func fallbackLogScope(
        for context: DashboardWidgetRenderContext,
        effectiveRange: TimeRange
    ) -> LogScope {
        let namedQuery = resolvedNamedQuery(for: context)
        let search =
            normalizedOptional(context.widget.search)
            ?? normalizedOptional(namedQuery?.search)
        let rawLevels = context.widget.levels.isEmpty ? (namedQuery?.levels ?? []) : context.widget.levels
        let levels = Array(Set(rawLevels)).sorted()
        let split = splitWhereFilters(namedQuery: namedQuery, widget: context.widget)

        return LogScope(
            timeRange: effectiveRange,
            project: normalizedOptional(context.widget.project)
                ?? normalizedOptional(namedQuery?.project)
                ?? normalizedOptional(context.document.project),
            query: search,
            levels: levels,
            service: split.service,
            environment: split.environment,
            attributes: split.attributes,
            traceID: split.traceID
        )
    }

    private struct FallbackSplitFilters {
        var service: String?
        var environment: String?
        var traceID: String?
        var attributes: [String: String] = [:]
    }

    private static func splitWhereFilters(
        namedQuery: DashboardNamedQuery?,
        widget: DashboardWidget
    ) -> FallbackSplitFilters {
        var merged = namedQuery?.whereFilters ?? [:]
        for (key, value) in widget.whereFilters {
            merged[key] = value
        }

        var result = FallbackSplitFilters()
        for key in merged.keys.sorted() {
            guard let rawValue = merged[key] else {
                continue
            }
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedValue = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty, !trimmedValue.isEmpty else {
                continue
            }
            switch trimmedKey {
            case "service":
                result.service = trimmedValue
            case "env", "environment":
                result.environment = trimmedValue
            case "trace_id":
                result.traceID = trimmedValue
            case "server_id", "release":
                continue
            default:
                result.attributes[trimmedKey] = trimmedValue
            }
        }
        return result
    }

    @MainActor
    private static func resolvedNamedQuery(for context: DashboardWidgetRenderContext) -> DashboardNamedQuery? {
        guard let queryName = normalizedOptional(context.widget.query) else {
            return nil
        }
        return context.document.queries[queryName]
    }

    @MainActor
    private static func plannedRequestWindow(for context: DashboardWidgetRenderContext) -> DashboardAbsoluteWindow? {
        guard case .executable(let execution) = context.widgetPlan?.state else {
            return nil
        }
        switch execution.primaryRequest {
        case .log(let request):
            return request.window
        case .transactions(let request):
            return request.window
        case .serviceGraph(let request):
            return request.window
        case .sessions(let request):
            return request.window
        case .metric(let request):
            return request.window
        case .metricDistribution(let request):
            return request.window
        case .metricBatch(let request):
            return request.window
        case .logStream, .issues, .alerts:
            return nil
        }
    }

    private static func dictionary(from filters: [DashboardCanonicalFilter]) -> [String: String] {
        var result: [String: String] = [:]
        result.reserveCapacity(filters.count)
        for filter in filters {
            result[filter.key] = filter.value
        }
        return result
    }

    private static func normalizedOptional(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}

/// Pure formatting utilities for telemetry dashboard widgets that never emit `NaN`, `Inf`, or
/// misleadingly rounded percentages.
public enum DashboardTelemetryFormatting: Sendable {
    private static let posixLocale = Locale(identifier: "en_US_POSIX")

    /// Formats a non-negative integer count with grouping separators (`1,284`).
    public static func formatCount(_ count: Int64) -> String {
        let clamped = max(Int64(0), count)
        let formatter = NumberFormatter()
        formatter.locale = posixLocale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        return formatter.string(from: NSNumber(value: clamped)) ?? "\(clamped)"
    }

    /// Formats a non-negative integer count with grouping separators (`1,284`).
    public static func formatCount(_ count: Int) -> String {
        formatCount(Int64(max(0, count)))
    }

    /// Formats a non-negative duration in milliseconds (`24 ms`, `1.42 s`), returning `"—"` for
    /// negative or non-finite values.
    public static func formatDurationMilliseconds(_ milliseconds: Double) -> String {
        guard milliseconds.isFinite, milliseconds >= 0 else {
            return "—"
        }
        if milliseconds >= 1_000 {
            return ObserveChartValueFormatter.formatValue(milliseconds / 1_000, unit: .seconds, locale: posixLocale)
        }
        return ObserveChartValueFormatter.formatValue(milliseconds, unit: .milliseconds, locale: posixLocale)
    }

    /// Formats sample throughput per second (`12.4/s`, `3.2/min`, `<0.1/min`), returning `"—"` when
    /// unavailable, negative, or non-finite.
    public static func formatThroughput(perSecond: Double?) -> String {
        guard let perSecond, perSecond.isFinite, perSecond >= 0 else {
            return "—"
        }
        if perSecond == 0 {
            return "0/s"
        }
        if perSecond >= 1 {
            return ObserveChartValueFormatter.formatValue(perSecond, unit: .perSecond, locale: posixLocale)
        }
        let perMinute = perSecond * 60
        if perMinute < 0.05 {
            return "<0.1/min"
        }
        return ObserveChartValueFormatter.formatValue(perMinute, unit: .perMinute, locale: posixLocale)
    }

    /// Formats a ratio in `0...1` as a percentage string (`0%`, `4.2%`, `99.94%`, `100%`), returning
    /// `"—"` for non-finite or out-of-range ratios. When `hasNonZeroRemainder` is `true`, prevents
    /// values like `0.99999` from rounding up to a misleading `"100%"` and values like `0.00001`
    /// from rounding down to `"0%"`.
    public static func formatRatioPercent(
        _ ratio: Double?,
        maxFractionDigits: Int = 2,
        hasNonZeroRemainder: Bool = false,
        hasNonZeroNumerator: Bool = false
    ) -> String {
        guard let ratio, ratio.isFinite, ratio >= 0, ratio <= 1 else {
            return "—"
        }
        let percentage = ratio * 100
        let formatted = formatPercentNumber(percentage, maxFractionDigits: maxFractionDigits)
        if hasNonZeroRemainder && formatted == "100" {
            return maxFractionDigits >= 2 ? "99.99%" : "99.9%"
        }
        if hasNonZeroNumerator && formatted == "0" {
            return maxFractionDigits >= 2 ? "<0.01%" : "<0.1%"
        }
        return "\(formatted)%"
    }

    private static func formatPercentNumber(_ percentage: Double, maxFractionDigits: Int) -> String {
        let formatter = NumberFormatter()
        formatter.locale = posixLocale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = false
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = max(0, maxFractionDigits)
        return formatter.string(from: NSNumber(value: percentage)) ?? "\(percentage)"
    }
}
