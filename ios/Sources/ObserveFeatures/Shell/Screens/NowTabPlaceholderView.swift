// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Placeholder root screen for the **Now** tab, replaced by the live triage feed in issue #97.
@MainActor
public struct NowTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: ObserveTab.now.systemImage,
            title: "Now",
            subtitle:
                "Connected to \(context.activeServer.displayName) (\(context.timeRange.shortLabel) window). "
                + "Firing, pending, and healthy alert summaries will appear here."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.now.title)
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
