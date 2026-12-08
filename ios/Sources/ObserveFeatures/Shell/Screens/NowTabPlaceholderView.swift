// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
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

/// Placeholder destination for ``NowRoute/alertDetail(ruleID:timeRange:)``, replaced in issue #98.
@MainActor
public struct AlertDetailPlaceholderView: View {
    public let ruleID: String
    public let timeRange: TimeRange
    private let context: ObserveShellContext

    public init(
        ruleID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.ruleID = ruleID
        self.timeRange = timeRange
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: "bell.badge",
            title: ruleID,
            subtitle:
                "Alert detail for \(context.activeServer.displayName) over the \(timeRange.shortLabel) window."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Alert Detail")
        .navigationBarTitleDisplayMode(.inline)
    }
}
