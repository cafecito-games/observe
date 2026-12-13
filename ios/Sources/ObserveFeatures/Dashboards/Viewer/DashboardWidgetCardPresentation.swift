// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Resolves human-readable fallback titles for widgets whose document `title` is omitted.
public enum DashboardWidgetDisplayTitle: Sendable {
    private static let metricBackedTypes: Set<DashboardWidgetType> = [
        .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .pie, .heatmap, .histogram, .boxPlot,
    ]

    private static let defaultTitles: [DashboardWidgetType: String] = [
        .stat: "Stat",
        .meter: "Meter",
        .alertStatus: "Alert status",
        .sessionHealth: "Session health",
        .timeseries: "Time series",
        .quantileBand: "Quantile band",
        .stackedArea: "Stacked area",
        .logVolume: "Log volume",
        .bar: "Top values",
        .pie: "Pie chart",
        .heatmap: "Heatmap",
        .histogram: "Distribution",
        .boxPlot: "Box plot",
        .issueList: "Issues",
        .alertList: "Alerts",
        .logStream: "Live logs",
        .transactions: "Transactions",
        .note: "Note",
    ]

    public static func resolve(for widget: DashboardWidget) -> String {
        let explicit = widget.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !explicit.isEmpty {
            return explicit
        }

        switch widget.kind {
        case .unsupported(let rawType, _):
            let trimmed = rawType.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? "Unknown widget" : trimmed
        case .known(let widgetType):
            if metricBackedTypes.contains(widgetType) {
                let metric = widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                if !metric.isEmpty {
                    return metric
                }
            }
            return defaultTitles[widgetType] ?? widgetType.rawValue
        }
    }
}

/// Explicit, honest placeholder copy for non-error unsupported or server-feature-gated widgets.
public struct DashboardPlaceholderCopy: Sendable, Hashable {
    public let systemImage: String
    public let badgeText: String
    public let title: String
    public let message: String

    public init(systemImage: String, badgeText: String, title: String, message: String) {
        self.systemImage = systemImage
        self.badgeText = badgeText
        self.title = title
        self.message = message
    }
}

/// Honest per-widget render phase derived from ``DashboardWidgetRuntimeState``.
public enum DashboardWidgetCardPhase: Sendable, Equatable {
    case loading
    case loaded(DashboardWidgetData)
    case empty(DashboardWidgetData)
    case staleRefresh(data: DashboardWidgetData, error: ObserveError)
    case failed(ObserveError)
    case planningFailed(DashboardPlanningError)
    case serverSupportRequired(DashboardServerSupportFeature)
    case unknownWidget(rawType: String)
    case staticContent
}

/// Pure presentation model deciding how one widget card shell renders and speaks its state.
public struct DashboardWidgetCardPresentation: Sendable, Equatable {
    public let position: DashboardWidgetPosition
    public let title: String
    public let phase: DashboardWidgetCardPhase
    public let isRefreshing: Bool
    public let lastSucceededAt: Date?
    public let canRetry: Bool
    public let headerStatus: DashboardWidgetHeaderStatus?
    public let placeholderCopy: DashboardPlaceholderCopy?
    public let accessibilityValue: String

    public static func make(
        widget: DashboardWidget,
        runtimeState: DashboardWidgetRuntimeState?,
        hasConcreteRenderer: Bool,
        serverURL: URL? = nil
    ) -> DashboardWidgetCardPresentation {
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        guard let runtimeState else {
            return makePrePlan(widget: widget, title: title)
        }

        switch runtimeState {
        case .collapsed:
            return simple(widget: widget, title: title, phase: .loading, accessibilityValue: "Collapsed")
        case .staticWidget:
            return simple(
                widget: widget,
                title: title,
                phase: .staticContent,
                accessibilityValue: "Static content"
            )
        case .placeholder(let reason):
            return makePlaceholder(widget: widget, title: title, reason: reason)
        case .planningFailed(let planningError):
            return simple(
                widget: widget,
                title: title,
                phase: .planningFailed(planningError),
                accessibilityValue: "Configuration error. \(planningError.localizedDescription)"
            )
        case .executable(let execution):
            return makeExecutable(
                widget: widget,
                title: title,
                execution: execution,
                hasConcreteRenderer: hasConcreteRenderer,
                serverURL: serverURL
            )
        }
    }

    private static func simple(
        widget: DashboardWidget,
        title: String,
        phase: DashboardWidgetCardPhase,
        isRefreshing: Bool = false,
        accessibilityValue: String
    ) -> DashboardWidgetCardPresentation {
        DashboardWidgetCardPresentation(
            position: widget.position,
            title: title,
            phase: phase,
            isRefreshing: isRefreshing,
            lastSucceededAt: nil,
            canRetry: false,
            headerStatus: nil,
            placeholderCopy: nil,
            accessibilityValue: accessibilityValue
        )
    }

    private static func makePrePlan(
        widget: DashboardWidget,
        title: String
    ) -> DashboardWidgetCardPresentation {
        switch widget.kind {
        case .unsupported(let rawType, _):
            return makePlaceholder(widget: widget, title: title, reason: .unsupportedWidgetType(rawType))
        case .known(.note):
            return simple(
                widget: widget,
                title: title,
                phase: .staticContent,
                accessibilityValue: "Static content"
            )
        case .known:
            return simple(
                widget: widget,
                title: title,
                phase: .loading,
                isRefreshing: true,
                accessibilityValue: "Loading"
            )
        }
    }

    private static func makePlaceholder(
        widget: DashboardWidget,
        title: String,
        reason: DashboardPlaceholderReason
    ) -> DashboardWidgetCardPresentation {
        let (phase, copy) = placeholderPhaseAndCopy(widget: widget, reason: reason)
        return DashboardWidgetCardPresentation(
            position: widget.position,
            title: title,
            phase: phase,
            isRefreshing: false,
            lastSucceededAt: nil,
            canRetry: false,
            headerStatus: nil,
            placeholderCopy: copy,
            accessibilityValue: "\(copy.title). \(copy.message)"
        )
    }

    private static func placeholderPhaseAndCopy(
        widget: DashboardWidget,
        reason: DashboardPlaceholderReason
    ) -> (DashboardWidgetCardPhase, DashboardPlaceholderCopy) {
        switch reason {
        case .serverSupportRequired(let feature):
            return (.serverSupportRequired(feature), serverSupportPlaceholderCopy(for: feature, widget: widget))
        case .unsupportedWidgetType(let rawType):
            let trimmed = rawType.trimmingCharacters(in: .whitespacesAndNewlines)
            let safeType = trimmed.isEmpty ? "unknown" : trimmed
            return (
                .unknownWidget(rawType: safeType),
                DashboardPlaceholderCopy(
                    systemImage: "square.dashed",
                    badgeText: "UNSUPPORTED",
                    title: "Unsupported widget",
                    message: "Widget type '\(safeType)' is not supported in this version of Observe."
                )
            )
        }
    }

    private static func serverSupportPlaceholderCopy(
        for feature: DashboardServerSupportFeature,
        widget: DashboardWidget
    ) -> DashboardPlaceholderCopy {
        let spec: (image: String, message: String) =
            switch feature {
            case .formula:
                ("function", "Formula-backed widgets require server formula evaluation before they can render.")
            case .histogram:
                widget.kind == .known(.boxPlot)
                    ? (
                        "slider.horizontal.below.rectangle",
                        "Box plots require server distribution quartile support before they can render."
                    )
                    : (
                        "chart.bar.xaxis",
                        "Distribution histograms require server bucket distribution support before they can render."
                    )
            case .distributionHeatmap:
                (
                    "square.grid.3x3.fill",
                    "Time-sliced distribution heatmaps require a newer Observe server with sliced distribution support."
                )
            }
        return DashboardPlaceholderCopy(
            systemImage: spec.image,
            badgeText: "SERVER SUPPORT",
            title: "Needs server support",
            message: spec.message
        )
    }

    private static func makeExecutable(
        widget: DashboardWidget,
        title: String,
        execution: DashboardWidgetExecutionState,
        hasConcreteRenderer: Bool,
        serverURL: URL?
    ) -> DashboardWidgetCardPresentation {
        switch execution.loadState {
        case .idle,
            .loading:
            return simple(
                widget: widget,
                title: title,
                phase: .loading,
                isRefreshing: execution.isRefreshing,
                accessibilityValue: "Loading"
            )

        case .failed(let error):
            let failure = ObserveFailurePresentation(
                error: error,
                serverURL: serverURL,
                context: .authenticatedRequest
            )
            return DashboardWidgetCardPresentation(
                position: widget.position,
                title: title,
                phase: .failed(error),
                isRefreshing: false,
                lastSucceededAt: execution.lastSucceededAt,
                canRetry: failure.offersRetry,
                headerStatus: nil,
                placeholderCopy: nil,
                accessibilityValue: "Failed to load. \(failure.title). \(failure.message)"
            )

        case .loaded(let data):
            return makeLoaded(
                widget: widget,
                data: data,
                execution: execution,
                hasConcreteRenderer: hasConcreteRenderer,
                serverURL: serverURL
            )
        }
    }

    private static func makeLoaded(
        widget: DashboardWidget,
        data: DashboardWidgetData,
        execution: DashboardWidgetExecutionState,
        hasConcreteRenderer: Bool,
        serverURL: URL?
    ) -> DashboardWidgetCardPresentation {
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        if let refreshError = execution.refreshError {
            let failure = ObserveFailurePresentation(
                error: refreshError,
                serverURL: serverURL,
                context: .authenticatedRequest
            )
            let status = DashboardWidgetHeaderStatus(
                label: "Stale",
                systemImage: "exclamationmark.triangle.fill",
                severity: failure.requiresReenrollment ? .critical : .warning,
                showsSpinner: execution.isRefreshing
            )
            return DashboardWidgetCardPresentation(
                position: widget.position,
                title: title,
                phase: .staleRefresh(data: data, error: refreshError),
                isRefreshing: execution.isRefreshing,
                lastSucceededAt: execution.lastSucceededAt,
                canRetry: failure.offersRetry,
                headerStatus: status,
                placeholderCopy: nil,
                accessibilityValue: "Showing last loaded data. Refresh failed: \(failure.title)"
            )
        }

        let isEmpty = !hasConcreteRenderer && data.isEmptyForShell
        let phase: DashboardWidgetCardPhase = isEmpty ? .empty(data) : .loaded(data)
        let baseLabel = isEmpty ? "No data" : "Loaded"
        let accessibilityValue = execution.isRefreshing ? "\(baseLabel), refreshing" : baseLabel

        return DashboardWidgetCardPresentation(
            position: widget.position,
            title: title,
            phase: phase,
            isRefreshing: execution.isRefreshing,
            lastSucceededAt: execution.lastSucceededAt,
            canRetry: false,
            headerStatus: nil,
            placeholderCopy: nil,
            accessibilityValue: accessibilityValue
        )
    }
}

extension DashboardWidgetData {
    /// Returns `true` when this payload carries no displayable telemetry items for default shell rendering.
    public var isEmptyForShell: Bool {
        switch self {
        case .metric(let primary, _):
            return primary.series.allSatisfy { $0.points.isEmpty && $0.summary.isEmpty }
        case .metricDistribution(let result):
            return result.series.isEmpty || result.series.allSatisfy { $0.buckets.isEmpty || $0.count < 1 }
        case .formula(let formulaData):
            return MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary)
        case .log(let primary, _, _):
            return primary.logs.isEmpty
        case .logStream(let snapshot):
            return snapshot.entries.isEmpty
        case .issues(let issues, _):
            return issues.isEmpty
        case .alerts(_, let filteredStates, _):
            return filteredStates.isEmpty
        case .transactions(let records):
            return records.isEmpty
        case .sessions(let rollups):
            return rollups.isEmpty
        }
    }

    /// Concise honest summary shown by the shell only when no concrete renderer is registered yet.
    public var shellFallbackSummary: String {
        switch self {
        case .metric(let primary, _):
            return "\(primary.series.count) metric series loaded"
        case .metricDistribution(let result):
            return "\(result.series.count) distribution series loaded"
        case .formula(let formulaData):
            return "\(formulaData.primary.series.count) formula series loaded"
        case .log(let primary, _, _):
            let count = primary.logs.count
            return "\(count) log \(count == 1 ? "record" : "records") loaded"
        case .logStream(let snapshot):
            let count = snapshot.entries.count
            return "\(count) live log \(count == 1 ? "entry" : "entries") buffered"
        case .issues(let issues, _):
            let count = issues.count
            return "\(count) \(count == 1 ? "issue" : "issues") loaded"
        case .alerts(_, let filteredStates, _):
            let count = filteredStates.count
            return "\(count) \(count == 1 ? "alert rule" : "alert rules") loaded"
        case .transactions(let records):
            let count = records.count
            return "\(count) \(count == 1 ? "transaction" : "transactions") loaded"
        case .sessions(let rollups):
            let count = rollups.count
            return "\(count) \(count == 1 ? "session rollup" : "session rollups") loaded"
        }
    }
}
