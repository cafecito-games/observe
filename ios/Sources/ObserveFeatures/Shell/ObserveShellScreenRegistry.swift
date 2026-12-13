// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Modular plug-in registry mapping every tab root and typed route destination to a SwiftUI view.
///
/// Defaults to live dashboard catalog/viewer hosts alongside the four exploration screens
/// (`IssuesTabPlaceholderView`, `LogsTabPlaceholderView`, `MetricsTabPlaceholderView`,
/// `TracesTabPlaceholderView`) so feature modules, widget renderer registries, Glance mode hooks,
/// tests, and previews can plug in independently without modifying production shell code.
@MainActor
public struct ObserveShellScreenRegistry {
    public let dashboardRendererRegistry: DashboardWidgetRendererRegistry
    public let onEnterGlance: (@MainActor (DashboardStore, ObserveShellContext) -> Void)?
    public let makeDashboardsCatalogRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeDashboardViewer: @MainActor (DashboardCatalogID, ObserveShellContext) -> AnyView
    public let makeAlertDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView
    public let makeIssuesRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeIssueDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView
    public let makeLogsRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeScopedLogs: @MainActor (LogScope, ObserveShellContext) -> AnyView
    public let makeMetricsRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeMetricsQuery: @MainActor (MetricScope, ObserveShellContext) -> AnyView
    public let makeTracesRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeTraceDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView
    public let makeScopedTraceDetail: @MainActor (TraceScope, ObserveShellContext) -> AnyView

    public init(
        dashboardRendererRegistry: DashboardWidgetRendererRegistry = .default,
        onEnterGlance: (@MainActor (DashboardStore, ObserveShellContext) -> Void)? = nil,
        makeDashboardsCatalogRoot: @escaping @MainActor (ObserveShellContext) -> AnyView =
            Self.defaultDashboardsCatalogRoot,
        makeDashboardViewer: (@MainActor (DashboardCatalogID, ObserveShellContext) -> AnyView)? = nil,
        makeAlertDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultAlertDetail,
        makeIssuesRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultIssuesRoot,
        makeIssueDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultIssueDetail,
        makeLogsRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultLogsRoot,
        makeScopedLogs: @escaping @MainActor (LogScope, ObserveShellContext) -> AnyView = Self.defaultScopedLogs,
        makeMetricsRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultMetricsRoot,
        makeMetricsQuery: @escaping @MainActor (MetricScope, ObserveShellContext) -> AnyView =
            Self.defaultMetricsQuery,
        makeTracesRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultTracesRoot,
        makeTraceDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultTraceDetail,
        makeScopedTraceDetail: @escaping @MainActor (TraceScope, ObserveShellContext) -> AnyView =
            Self.defaultScopedTraceDetail
    ) {
        self.dashboardRendererRegistry = dashboardRendererRegistry
        self.onEnterGlance = onEnterGlance
        self.makeDashboardsCatalogRoot = makeDashboardsCatalogRoot
        self.makeDashboardViewer =
            makeDashboardViewer
            ?? { boardID, context in
                Self.defaultDashboardViewer(
                    boardID: boardID,
                    context: context,
                    rendererRegistry: dashboardRendererRegistry,
                    onEnterGlance: onEnterGlance
                )
            }
        self.makeAlertDetail = makeAlertDetail
        self.makeIssuesRoot = makeIssuesRoot
        self.makeIssueDetail = makeIssueDetail
        self.makeLogsRoot = makeLogsRoot
        self.makeScopedLogs = makeScopedLogs
        self.makeMetricsRoot = makeMetricsRoot
        self.makeMetricsQuery = makeMetricsQuery
        self.makeTracesRoot = makeTracesRoot
        self.makeTraceDetail = makeTraceDetail
        self.makeScopedTraceDetail = makeScopedTraceDetail
    }

    /// Default screen registry wiring the dashboard catalog/viewer shell and exploration screens.
    public static var `default`: ObserveShellScreenRegistry {
        ObserveShellScreenRegistry()
    }

    public static func defaultDashboardsCatalogRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(DashboardCatalogListView(context: context))
    }

    public static func defaultDashboardViewer(
        boardID: DashboardCatalogID,
        context: ObserveShellContext,
        rendererRegistry: DashboardWidgetRendererRegistry = .default,
        onEnterGlance: (@MainActor (DashboardStore, ObserveShellContext) -> Void)? = nil
    ) -> AnyView {
        let glanceHandler: (@MainActor (DashboardStore) -> Void)?
        if let onEnterGlance {
            glanceHandler = { store in
                onEnterGlance(store, context)
            }
        } else {
            glanceHandler = nil
        }
        return AnyView(
            DashboardBoardHostView(
                boardID: boardID,
                context: context,
                rendererRegistry: rendererRegistry,
                onEnterGlance: glanceHandler
            )
        )
    }

    public static func defaultAlertDetail(
        ruleID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(AlertDetailPlaceholderView(ruleID: ruleID, timeRange: timeRange, context: context))
    }

    public static func defaultIssuesRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(IssuesTabPlaceholderView(context: context))
    }

    public static func defaultIssueDetail(
        groupID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(IssueDetailPlaceholderView(groupID: groupID, timeRange: timeRange, context: context))
    }

    public static func defaultLogsRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(LogsTabPlaceholderView(context: context))
    }

    public static func defaultScopedLogs(scope: LogScope, context: ObserveShellContext) -> AnyView {
        AnyView(ScopedLogsPlaceholderView(scope: scope, context: context))
    }

    public static func defaultMetricsRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(MetricsTabPlaceholderView(context: context))
    }

    public static func defaultMetricsQuery(
        scope: MetricScope,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(MetricsQueryPlaceholderView(scope: scope, context: context))
    }

    public static func defaultTracesRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(TracesTabPlaceholderView(context: context))
    }

    public static func defaultTraceDetail(
        traceID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(TraceDetailPlaceholderView(traceID: traceID, timeRange: timeRange, context: context))
    }

    public static func defaultScopedTraceDetail(
        scope: TraceScope,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(
            TraceDetailPlaceholderView(
                traceID: scope.traceID,
                timeRange: scope.timeRange,
                projectID: scope.projectID,
                context: context
            )
        )
    }
}
