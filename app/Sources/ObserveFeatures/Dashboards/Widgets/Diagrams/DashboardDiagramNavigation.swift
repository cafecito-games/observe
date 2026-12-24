// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Destination resolved when drilling down from a bound Mermaid diagram target.
public enum DashboardDiagramDrillDownDestination: Sendable, Equatable {
    case metrics(MetricScope)
    case logs(LogScope)
}

/// Selectable drill-down target presented when a diagram element has one or more bound queries.
public struct DashboardDiagramDrillDownOption: Sendable, Equatable, Identifiable {
    public let id: String
    public let title: String
    public let subtitle: String?
    public let destination: DashboardDiagramDrillDownDestination

    public init(
        id: String,
        title: String,
        subtitle: String? = nil,
        destination: DashboardDiagramDrillDownDestination
    ) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.destination = destination
    }
}

/// Pure scoped drill-down builder translating bound diagram readings into exact ``MetricScope``
/// and ``LogScope`` values preserving project, `$variable` filters, aggregation, step, and window.
public enum DashboardDiagramNavigation: Sendable {
    /// Builds deterministic drill-down options for every binding attached to `overlay`.
    @MainActor
    public static func drillDownOptions(
        for overlay: DashboardDiagramTargetOverlay,
        context: DashboardWidgetRenderContext
    ) -> [DashboardDiagramDrillDownOption] {
        var options: [DashboardDiagramDrillDownOption] = []
        var seenDestinations: Set<String> = []

        for reading in overlay.readings {
            let effectiveRange = resolveTimeRange(for: reading, context: context)
            let readingOptions = optionsForReading(
                reading,
                effectiveRange: effectiveRange,
                document: context.document
            )
            for option in readingOptions where seenDestinations.insert(option.id).inserted {
                options.append(option)
            }
        }
        return options
    }

    /// Invokes the appropriate host navigation action for `destination`.
    @MainActor
    public static func execute(
        _ destination: DashboardDiagramDrillDownDestination,
        navigation: DashboardNavigationActions
    ) {
        switch destination {
        case .metrics(let scope):
            navigation.openMetricsQuery?(scope)
        case .logs(let scope):
            navigation.openScopedLogs?(scope)
        }
    }

    @MainActor
    private static func resolveTimeRange(
        for reading: DashboardDiagramBindingReading,
        context: DashboardWidgetRenderContext
    ) -> TimeRange {
        if let range = relativeTimeRange(from: context.widget.range) {
            return range
        }
        let queryRange = reading.queryName.flatMap { context.document.queries[$0]?.range }
        if let range = relativeTimeRange(from: queryRange) {
            return range
        }
        if let bindingWindow = reading.resolvedWindow, let boardWindow = context.resolvedWindow {
            if bindingWindow != boardWindow {
                return bindingWindow.timeRange
            }
        }
        return context.effectiveTimeRange
    }

    private static func relativeTimeRange(from rawRange: String?) -> TimeRange? {
        guard let trimmed = MetricWidgetResolvedConfig.nonEmptyTrimmed(rawRange),
            let seconds = DashboardDurationParser.parsePositiveDuration(trimmed)
        else {
            return nil
        }
        return .relative(seconds)
    }

    private static func optionsForReading(
        _ reading: DashboardDiagramBindingReading,
        effectiveRange: TimeRange,
        document: DashboardDocument
    ) -> [DashboardDiagramDrillDownOption] {
        let baseTitle =
            MetricWidgetResolvedConfig.nonEmptyTrimmed(reading.label)
            ?? reading.queryName
            ?? reading.formulaExpression
            ?? reading.target

        switch reading.primaryRequest {
        case .metric(let request):
            return [
                metricOption(
                    reading: reading,
                    request: request,
                    baseTitle: baseTitle,
                    effectiveRange: effectiveRange
                )
            ]
        case .log(let request):
            return [
                logOption(
                    reading: reading,
                    request: request,
                    baseTitle: baseTitle,
                    effectiveRange: effectiveRange
                )
            ]
        case .metricBatch(let batchRequest):
            return batchLeafOptions(
                reading: reading,
                batchRequest: batchRequest,
                effectiveRange: effectiveRange,
                document: document
            )
        case .metricDistribution, .logStream, .issues, .alerts, .transactions, .serviceGraph, .sessions:
            return []
        }
    }

    private static func metricOption(
        reading: DashboardDiagramBindingReading,
        request: CanonicalMetricRequest,
        baseTitle: String,
        effectiveRange: TimeRange
    ) -> DashboardDiagramDrillDownOption {
        let scope = MetricScope(
            project: request.project,
            metricName: request.name,
            timeRange: effectiveRange,
            aggregations: request.aggregations,
            groupBy: request.groupBy,
            whereFilters: dictionary(from: request.whereFilters),
            topK: request.top,
            stepOverride: request.step
        )
        return DashboardDiagramDrillDownOption(
            id: "metric-\(reading.bindingIndex)-\(request.name)-\(request.project ?? "")",
            title: baseTitle,
            subtitle: request.name,
            destination: .metrics(scope)
        )
    }

    private static func logOption(
        reading: DashboardDiagramBindingReading,
        request: CanonicalLogRequest,
        baseTitle: String,
        effectiveRange: TimeRange
    ) -> DashboardDiagramDrillDownOption {
        let scope = LogScope(
            timeRange: effectiveRange,
            project: request.project,
            query: request.search,
            levels: request.levels,
            service: request.service,
            serverID: request.serverID,
            environment: request.environment,
            release: request.release,
            attributes: dictionary(from: request.attributes),
            traceID: request.traceID
        )
        return DashboardDiagramDrillDownOption(
            id: "log-\(reading.bindingIndex)-\(request.project ?? "")-\(request.search ?? "")",
            title: baseTitle,
            subtitle: "Logs",
            destination: .logs(scope)
        )
    }

    private static func batchLeafOptions(
        reading: DashboardDiagramBindingReading,
        batchRequest: CanonicalMetricBatchRequest,
        effectiveRange: TimeRange,
        document: DashboardDocument
    ) -> [DashboardDiagramDrillDownOption] {
        let relevantLeafNames: Set<String>
        if let rawFormula = reading.formulaExpression {
            let analysis = DashboardFormulaLinter.analyze(
                rawFormula,
                symbols: DashboardFormulaSymbols(document: document)
            )
            relevantLeafNames = Set(analysis.resolvedLeafQueries)
        } else {
            relevantLeafNames = Set(batchRequest.queries.map(\.name))
        }

        let matchingQueries = batchRequest.queries.filter { query in
            relevantLeafNames.isEmpty || relevantLeafNames.contains(query.name)
        }
        return matchingQueries.compactMap { leaf in
            batchLeafOption(
                for: leaf,
                reading: reading,
                step: batchRequest.step,
                effectiveRange: effectiveRange
            )
        }
    }

    private static func batchLeafOption(
        for leaf: CanonicalBatchMetricQuery,
        reading: DashboardDiagramBindingReading,
        step: TimeInterval,
        effectiveRange: TimeRange
    ) -> DashboardDiagramDrillDownOption? {
        if leaf.source == .logs {
            let split = splitLogFilters(leaf.whereFilters)
            let scope = LogScope(
                timeRange: effectiveRange,
                project: leaf.project,
                query: leaf.search,
                levels: leaf.levels,
                service: split.service,
                serverID: split.serverID,
                environment: split.environment,
                release: split.release,
                attributes: split.attributes,
                traceID: split.traceID
            )
            return DashboardDiagramDrillDownOption(
                id: "batch-log-\(reading.bindingIndex)-\(leaf.name)",
                title: leaf.name,
                subtitle: "Formula log operand",
                destination: .logs(scope)
            )
        }
        guard let metricName = leaf.metric else { return nil }
        let scope = MetricScope(
            project: leaf.project,
            metricName: metricName,
            timeRange: effectiveRange,
            aggregations: leaf.aggregation.map { [$0] } ?? [reading.aggregation],
            groupBy: leaf.groupBy,
            whereFilters: dictionary(from: leaf.whereFilters),
            stepOverride: step
        )
        return DashboardDiagramDrillDownOption(
            id: "batch-metric-\(reading.bindingIndex)-\(leaf.name)-\(metricName)",
            title: leaf.name,
            subtitle: metricName,
            destination: .metrics(scope)
        )
    }

    private struct SplitLogFilters {
        var service: String?
        var serverID: String?
        var environment: String?
        var release: String?
        var traceID: String?
        var attributes: [String: String] = [:]
    }

    private static func splitLogFilters(_ filters: [DashboardCanonicalFilter]) -> SplitLogFilters {
        var result = SplitLogFilters()
        for filter in filters {
            switch filter.key {
            case "service": result.service = filter.value
            case "server_id": result.serverID = filter.value
            case "env", "environment": result.environment = filter.value
            case "release": result.release = filter.value
            case "trace_id": result.traceID = filter.value
            default: result.attributes[filter.key] = filter.value
            }
        }
        return result
    }

    private static func dictionary(from filters: [DashboardCanonicalFilter]) -> [String: String] {
        var result: [String: String] = [:]
        result.reserveCapacity(filters.count)
        for filter in filters {
            result[filter.key] = filter.value
        }
        return result
    }
}
