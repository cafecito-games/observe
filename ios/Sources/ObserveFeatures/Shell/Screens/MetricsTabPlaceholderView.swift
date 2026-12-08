// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Placeholder root screen for the **Metrics** tab, replaced by the metric explorer in issue #102.
@MainActor
public struct MetricsTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: ObserveTab.metrics.systemImage,
            title: "Metrics",
            subtitle:
                "Connected to \(context.activeServer.displayName) (\(context.timeRange.shortLabel) window). "
                + "Metric discovery and multi-series queries will appear here."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.metrics.title)
    }
}

/// Placeholder destination for ``MetricsRoute/query(metricName:timeRange:)``, replaced in issue #102.
@MainActor
public struct MetricsQueryPlaceholderView: View {
    public let metricName: String?
    public let timeRange: TimeRange
    private let context: ObserveShellContext

    public init(
        metricName: String?,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.metricName = metricName
        self.timeRange = timeRange
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: "chart.xyaxis.line",
            title: metricName ?? "Metric Query",
            subtitle:
                "Metric explorer for \(context.activeServer.displayName) over the \(timeRange.shortLabel) window."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Metric Query")
        .navigationBarTitleDisplayMode(.inline)
    }
}
