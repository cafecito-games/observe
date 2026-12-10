// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Root screen for the **Metrics** tab wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct MetricsTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        MetricsView(
            context: context,
            title: ObserveTab.metrics.title,
            syncsWithShellTimeRange: true
        )
    }
}

/// Destination for ``MetricsRoute/query(metricName:timeRange:)`` and
/// ``DashboardRoute/metricQuery(metricName:timeRange:)`` wired into
/// ``ObserveShellScreenRegistry``.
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
        MetricsView(
            context: context,
            initialMetricName: metricName,
            initialTimeRange: timeRange,
            title: metricName ?? "Metric Query",
            syncsWithShellTimeRange: false
        )
        .navigationBarTitleDisplayMode(.inline)
    }
}
