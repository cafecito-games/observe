// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Placeholder root screen for the **Issues** tab, replaced by the issue list in issue #99.
@MainActor
public struct IssuesTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: ObserveTab.issues.systemImage,
            title: "Issues",
            subtitle:
                "Connected to \(context.activeServer.displayName) (\(context.timeRange.shortLabel) window). "
                + "Unresolved error groups and triage actions will appear here."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.issues.title)
    }
}

/// Placeholder destination for ``IssuesRoute/issueDetail(groupID:timeRange:)``, replaced in issue #100.
@MainActor
public struct IssueDetailPlaceholderView: View {
    public let groupID: String
    public let timeRange: TimeRange
    private let context: ObserveShellContext

    public init(
        groupID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.groupID = groupID
        self.timeRange = timeRange
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: "exclamationmark.triangle",
            title: groupID,
            subtitle:
                "Issue detail for \(context.activeServer.displayName) over the \(timeRange.shortLabel) window."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Issue Detail")
        .navigationBarTitleDisplayMode(.inline)
    }
}
