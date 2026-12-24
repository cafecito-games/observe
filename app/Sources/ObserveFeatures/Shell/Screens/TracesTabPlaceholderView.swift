// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Root screen entry point for the **Traces** tab wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct TracesTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        TracesTabView(context: context)
    }
}

/// Route destination for ``TracesRoute/traceDetail(traceID:timeRange:)`` and
/// ``TracesRoute/scopedTraceDetail(_:)`` wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct TraceDetailPlaceholderView: View {
    public let traceID: String
    public let timeRange: TimeRange
    public let projectID: String?
    private let context: ObserveShellContext

    public init(
        traceID: String,
        timeRange: TimeRange,
        projectID: String? = nil,
        context: ObserveShellContext
    ) {
        self.traceID = traceID
        self.timeRange = timeRange
        self.projectID = projectID
        self.context = context
    }

    public var body: some View {
        TraceDetailView(
            traceID: traceID,
            timeRange: timeRange,
            projectID: projectID,
            context: context
        )
    }
}
