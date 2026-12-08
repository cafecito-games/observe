// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Placeholder root screen for the **Traces** tab, replaced by trace exploration in issue #103.
@MainActor
public struct TracesTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: ObserveTab.traces.systemImage,
            title: "Traces",
            subtitle:
                "Connected to \(context.activeServer.displayName) (\(context.timeRange.shortLabel) window). "
                + "Slowest transactions and trace ID lookups will appear here."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.traces.title)
    }
}

/// Placeholder destination for ``TracesRoute/traceDetail(traceID:timeRange:)``, replaced in issue #103.
@MainActor
public struct TraceDetailPlaceholderView: View {
    public let traceID: String
    public let timeRange: TimeRange
    private let context: ObserveShellContext

    public init(
        traceID: String,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.traceID = traceID
        self.timeRange = timeRange
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: "list.bullet.indent",
            title: traceID,
            subtitle:
                "Trace waterfall for \(context.activeServer.displayName) over the \(timeRange.shortLabel) window."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Trace Detail")
        .navigationBarTitleDisplayMode(.inline)
    }
}
