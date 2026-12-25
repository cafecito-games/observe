// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Navigation hooks supplied by the host shell so concrete dashboard widget renderers can
/// drill down into existing Observe screens without coupling directly to `AppRouter`.
@MainActor
public struct DashboardNavigationActions {
    public let openAlertDetail: (@MainActor (String, TimeRange) -> Void)?
    public let openIssueDetail: (@MainActor (String, TimeRange) -> Void)?
    public let openScopedLogs: (@MainActor (LogScope) -> Void)?
    public let openMetricsQuery: (@MainActor (MetricScope) -> Void)?
    public let openTrace: (@MainActor (String, TimeRange) -> Void)?
    public let openScopedTrace: (@MainActor (TraceScope) -> Void)?
    public let openExternalURL: (@MainActor (URL) -> Void)?

    public init(
        openAlertDetail: (@MainActor (String, TimeRange) -> Void)? = nil,
        openIssueDetail: (@MainActor (String, TimeRange) -> Void)? = nil,
        openScopedLogs: (@MainActor (LogScope) -> Void)? = nil,
        openMetricsQuery: (@MainActor (MetricScope) -> Void)? = nil,
        openTrace: (@MainActor (String, TimeRange) -> Void)? = nil,
        openScopedTrace: (@MainActor (TraceScope) -> Void)? = nil,
        openExternalURL: (@MainActor (URL) -> Void)? = nil
    ) {
        self.openAlertDetail = openAlertDetail
        self.openIssueDetail = openIssueDetail
        self.openScopedLogs = openScopedLogs
        self.openMetricsQuery = openMetricsQuery
        self.openTrace = openTrace
        self.openScopedTrace = openScopedTrace
        self.openExternalURL = openExternalURL
    }

    /// Convenience factory wiring every navigation hook directly into `AppRouter`.
    ///
    /// Metric widget drill-downs route through ``AppRouter/openDashboardMetricQuery`` so Back
    /// returns to the originating dashboard rather than the standalone **Metrics** root.
    public init(
        router: AppRouter,
        openExternalURL: (@MainActor (URL) -> Void)? = nil
    ) {
        self.init(
            openAlertDetail: { ruleID, timeRange in
                router.openAlertDetail(ruleID: ruleID, timeRange: timeRange)
            },
            openIssueDetail: { groupID, timeRange in
                router.openIssueDetail(groupID: groupID, timeRange: timeRange)
            },
            openScopedLogs: { scope in
                router.openScopedLogs(scope)
            },
            openMetricsQuery: { scope in
                router.openDashboardMetricQuery(scope)
            },
            openTrace: { traceID, timeRange in
                router.openTrace(traceID: traceID, timeRange: timeRange)
            },
            openScopedTrace: { scope in
                router.openScopedTrace(scope)
            },
            openExternalURL: openExternalURL
        )
    }
}

/// Complete typed context delivered to a registered concrete dashboard widget renderer.
///
/// The card shell owns loading, failure, unsupported/unknown placeholders, stale-refresh banners,
/// and card chrome; concrete renderers receive only loaded data (or `nil` for static widgets such
/// as `note`) and render domain content plus domain-specific empty copy.
@MainActor
public struct DashboardWidgetRenderContext {
    public let widget: DashboardWidget
    public let position: DashboardWidgetPosition
    public let rowHeight: DashboardRowHeight
    public let columnSpan: Int
    public let widthMode: DashboardLayoutWidthMode
    public let presentationMode: DashboardPresentationMode
    public let document: DashboardDocument
    public let plan: DashboardQueryPlan?
    public let widgetPlan: DashboardWidgetPlan?
    public let data: DashboardWidgetData?
    public let annotationResults: [DashboardAnnotationRuntimeResult]
    public let isRefreshing: Bool
    public let baselineError: ObserveError?
    public let lastSucceededAt: Date?
    public let effectiveTimeRange: TimeRange
    public let resolvedWindow: DashboardAbsoluteWindow?
    public let issueSparkline: @MainActor (String) -> IssueSparklineState?
    public let tableSortOverride: TableSortState?
    public let onChangeTableSort: (@MainActor (TableSortState?) -> Void)?
    public let navigation: DashboardNavigationActions
    public let now: @Sendable () -> Date

    public init(
        widget: DashboardWidget,
        position: DashboardWidgetPosition,
        rowHeight: DashboardRowHeight,
        columnSpan: Int,
        widthMode: DashboardLayoutWidthMode,
        presentationMode: DashboardPresentationMode,
        document: DashboardDocument,
        plan: DashboardQueryPlan?,
        widgetPlan: DashboardWidgetPlan?,
        data: DashboardWidgetData?,
        annotationResults: [DashboardAnnotationRuntimeResult] = [],
        isRefreshing: Bool,
        baselineError: ObserveError? = nil,
        lastSucceededAt: Date?,
        effectiveTimeRange: TimeRange,
        resolvedWindow: DashboardAbsoluteWindow?,
        issueSparkline: @escaping @MainActor (String) -> IssueSparklineState?,
        tableSortOverride: TableSortState? = nil,
        onChangeTableSort: (@MainActor (TableSortState?) -> Void)? = nil,
        navigation: DashboardNavigationActions,
        now: @escaping @Sendable () -> Date = { Date() }
    ) {
        self.widget = widget
        self.position = position
        self.rowHeight = rowHeight
        self.columnSpan = columnSpan
        self.widthMode = widthMode
        self.presentationMode = presentationMode
        self.document = document
        self.plan = plan
        self.widgetPlan = widgetPlan
        self.data = data
        self.annotationResults = annotationResults
        self.isRefreshing = isRefreshing
        self.baselineError = baselineError
        self.lastSucceededAt = lastSucceededAt
        self.effectiveTimeRange = effectiveTimeRange
        self.resolvedWindow = resolvedWindow
        self.issueSparkline = issueSparkline
        self.tableSortOverride = tableSortOverride
        self.onChangeTableSort = onChangeTableSort
        self.navigation = navigation
        self.now = now
    }
}

/// Optional shell chrome overrides provided by a concrete widget renderer for a loaded card
/// (for example, severity border tinting, header subtitle, card-level tap navigation, or VoiceOver summary).
@MainActor
public struct DashboardWidgetCardChrome {
    public let subtitle: String?
    public let severity: ObserveSeverity
    public let headerStatus: DashboardWidgetHeaderStatus?
    public let accessibilityValue: String?
    public let accessibilityHint: String?
    public let copyableValue: String?
    public let menuActions: [DashboardWidgetCardMenuAction]
    public let onTap: (@MainActor () -> Void)?

    public init(
        subtitle: String? = nil,
        severity: ObserveSeverity = .neutral,
        headerStatus: DashboardWidgetHeaderStatus? = nil,
        accessibilityValue: String? = nil,
        accessibilityHint: String? = nil,
        copyableValue: String? = nil,
        menuActions: [DashboardWidgetCardMenuAction] = [],
        onTap: (@MainActor () -> Void)? = nil
    ) {
        self.subtitle = subtitle
        self.severity = severity
        self.headerStatus = headerStatus
        self.accessibilityValue = accessibilityValue
        self.accessibilityHint = accessibilityHint
        self.copyableValue = copyableValue
        self.menuActions = menuActions
        self.onTap = onTap
    }
}

/// Single registered concrete renderer entry pairing an optional card-chrome provider with a
/// view builder closure for loaded or static widget content.
@MainActor
public struct DashboardWidgetRegistration {
    public let chrome: (@MainActor (DashboardWidgetRenderContext) -> DashboardWidgetCardChrome)?
    public let makeBody: @MainActor (DashboardWidgetRenderContext) -> AnyView

    public init<Content: View>(
        chrome: (@MainActor (DashboardWidgetRenderContext) -> DashboardWidgetCardChrome)? = nil,
        @ViewBuilder makeBody: @escaping @MainActor (DashboardWidgetRenderContext) -> Content
    ) {
        self.chrome = chrome
        self.makeBody = { context in
            AnyView(makeBody(context))
        }
    }
}

/// Type-safe registry mapping recognized ``DashboardWidgetType`` values to concrete SwiftUI
/// widget renderers so sibling widget families register cleanly without a monolithic switch.
@MainActor
public struct DashboardWidgetRendererRegistry {
    private var registrations: [DashboardWidgetType: DashboardWidgetRegistration]

    /// Empty registry; unregistered loaded widgets render the viewer shell's default loaded summary.
    public static let empty = DashboardWidgetRendererRegistry()

    public init(registrations: [DashboardWidgetType: DashboardWidgetRegistration] = [:]) {
        self.registrations = registrations
    }

    /// Set of widget types currently registered in this registry.
    public var registeredTypes: Set<DashboardWidgetType> {
        Set(registrations.keys)
    }

    /// Returns `true` if a concrete renderer is registered for `type`.
    public func hasRenderer(for type: DashboardWidgetType) -> Bool {
        registrations[type] != nil
    }

    /// Returns the registered renderer for `kind`, or `nil` for unregistered or unsupported widget kinds.
    public func registration(for kind: DashboardWidgetKind) -> DashboardWidgetRegistration? {
        guard let knownType = kind.knownType else {
            return nil
        }
        return registrations[knownType]
    }

    /// Registers a concrete renderer for `type` using default neutral card chrome.
    public mutating func register<Content: View>(
        _ type: DashboardWidgetType,
        @ViewBuilder renderer: @escaping @MainActor (DashboardWidgetRenderContext) -> Content
    ) {
        registrations[type] = DashboardWidgetRegistration(makeBody: renderer)
    }

    /// Registers a concrete renderer for `type` with optional custom card chrome.
    public mutating func register(
        _ type: DashboardWidgetType,
        registration: DashboardWidgetRegistration
    ) {
        registrations[type] = registration
    }

    /// Merges registrations from `other` into `self` (later entries override earlier ones on conflict).
    public mutating func merge(_ other: DashboardWidgetRendererRegistry) {
        for (type, registration) in other.registrations {
            registrations[type] = registration
        }
    }

    /// Combines multiple independent widget family registries in order without merge conflicts.
    public static func combining(
        _ registries: [DashboardWidgetRendererRegistry]
    ) -> DashboardWidgetRendererRegistry {
        var combined = DashboardWidgetRendererRegistry()
        for registry in registries {
            combined.merge(registry)
        }
        return combined
    }

    /// Returns the complete Stage 3 widget renderer registry combining all metric, operational,
    /// and telemetry widget renderers (including explicit server-support placeholders).
    public static func allWidgets() -> DashboardWidgetRendererRegistry {
        combining([
            .metricWidgets(),
            .operationalWidgets(),
            .telemetryWidgets(),
            .diagramWidgets(),
        ])
    }

    /// Default live renderer registry wired into the dashboard shell and Glance presentation.
    public static var `default`: DashboardWidgetRendererRegistry {
        allWidgets()
    }
}
