// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Root screen entry point for the **Issues** tab wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct IssuesTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        IssuesView(context: context)
    }
}

/// Route destination for ``IssuesRoute/issueDetail(groupID:timeRange:)`` wired into ``ObserveShellScreenRegistry``.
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
        IssueDetailView(
            groupID: groupID,
            timeRange: timeRange,
            context: context
        )
    }
}
