// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Root screen entry point for the **Now** tab, hosting the live ``NowView`` backed by ``AlertsStore``.
@MainActor
public struct NowTabPlaceholderView: View {
    private let context: ObserveShellContext
    @State private var store: AlertsStore

    public init(context: ObserveShellContext) {
        self.context = context
        _store = State(
            initialValue: AlertsStore(
                alertService: context.services.alerts,
                metricService: context.services.metrics,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                },
                onSelectRule: { ruleID, timeRange in
                    context.router.openAlertDetail(ruleID: ruleID, timeRange: timeRange)
                }
            )
        )
    }

    public var body: some View {
        NowView(
            store: store,
            serverURL: context.activeServer.baseURL
        )
    }
}

/// Destination for ``NowRoute/alertDetail(ruleID:timeRange:)``, hosting the live ``AlertDetailView``
/// backed by ``AlertDetailStore``.
@MainActor
public struct AlertDetailPlaceholderView: View {
    public let ruleID: String
    public let timeRange: TimeRange
    private let context: ObserveShellContext
    @State private var store: AlertDetailStore

    public init(
        ruleID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.ruleID = ruleID
        self.timeRange = timeRange
        self.context = context
        let shouldForceRefresh = context.shellStore.consumePendingAlertForceRefresh(for: ruleID)
        _store = State(
            initialValue: AlertDetailStore(
                ruleID: ruleID,
                initialTimeRange: timeRange,
                alertService: context.services.alerts,
                metricService: context.services.metrics,
                logService: context.services.logs,
                issueService: context.services.issues,
                traceService: context.services.traces,
                invalidateCacheOnInitialLoad: shouldForceRefresh,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                },
                onOpenLogs: { scope in
                    context.router.openScopedLogs(scope)
                },
                onOpenIssue: { groupID, activeRange in
                    context.router.openIssueDetail(groupID: groupID, timeRange: activeRange)
                },
                onOpenTrace: { traceID, activeRange in
                    context.router.openTrace(traceID: traceID, timeRange: activeRange)
                }
            )
        )
    }

    public var body: some View {
        AlertDetailView(
            store: store,
            serverURL: context.activeServer.baseURL
        )
        .onChange(of: context.shellStore.pushAlertRefreshToken) { _, _ in
            guard context.shellStore.pushAlertRefreshRuleID == ruleID else {
                return
            }
            Task {
                await store.pullToRefresh()
            }
        }
    }
}
