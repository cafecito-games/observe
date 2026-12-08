// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Modular plug-in registry mapping every tab root and typed route destination to a SwiftUI view.
///
/// Defaults to the five dedicated placeholder screen files (`NowTabPlaceholderView`,
/// `IssuesTabPlaceholderView`, `LogsTabPlaceholderView`, `MetricsTabPlaceholderView`,
/// `TracesTabPlaceholderView`) so parallel feature PRs can replace each screen independently
/// and tests or previews can inject custom views without modifying production shell code.
@MainActor
public struct ObserveShellScreenRegistry {
    public let makeNowRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeAlertDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView
    public let makeIssuesRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeIssueDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView
    public let makeLogsRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeScopedLogs: @MainActor (LogScope, ObserveShellContext) -> AnyView
    public let makeMetricsRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeMetricsQuery: @MainActor (String?, TimeRange, ObserveShellContext) -> AnyView
    public let makeTracesRoot: @MainActor (ObserveShellContext) -> AnyView
    public let makeTraceDetail: @MainActor (String, TimeRange, ObserveShellContext) -> AnyView

    public init(
        makeNowRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultNowRoot,
        makeAlertDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultAlertDetail,
        makeIssuesRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultIssuesRoot,
        makeIssueDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultIssueDetail,
        makeLogsRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultLogsRoot,
        makeScopedLogs: @escaping @MainActor (LogScope, ObserveShellContext) -> AnyView = Self.defaultScopedLogs,
        makeMetricsRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultMetricsRoot,
        makeMetricsQuery: @escaping @MainActor (String?, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultMetricsQuery,
        makeTracesRoot: @escaping @MainActor (ObserveShellContext) -> AnyView = Self.defaultTracesRoot,
        makeTraceDetail: @escaping @MainActor (String, TimeRange, ObserveShellContext) -> AnyView =
            Self.defaultTraceDetail
    ) {
        self.makeNowRoot = makeNowRoot
        self.makeAlertDetail = makeAlertDetail
        self.makeIssuesRoot = makeIssuesRoot
        self.makeIssueDetail = makeIssueDetail
        self.makeLogsRoot = makeLogsRoot
        self.makeScopedLogs = makeScopedLogs
        self.makeMetricsRoot = makeMetricsRoot
        self.makeMetricsQuery = makeMetricsQuery
        self.makeTracesRoot = makeTracesRoot
        self.makeTraceDetail = makeTraceDetail
    }

    /// Default screen registry backed by the per-tab placeholder views.
    public static var `default`: ObserveShellScreenRegistry {
        ObserveShellScreenRegistry()
    }

    public static func defaultNowRoot(_ context: ObserveShellContext) -> AnyView {
        AnyView(NowTabPlaceholderView(context: context))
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
        metricName: String?,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) -> AnyView {
        AnyView(MetricsQueryPlaceholderView(metricName: metricName, timeRange: timeRange, context: context))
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
}
