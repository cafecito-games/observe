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

/// Destination for ``MetricsRoute/query(_:)`` and
/// ``DashboardRoute/metricQuery(_:)`` wired into
/// ``ObserveShellScreenRegistry``.
@MainActor
public struct MetricsQueryPlaceholderView: View {
    public let scope: MetricScope
    private let context: ObserveShellContext

    public var metricName: String? {
        scope.metricName
    }

    public var timeRange: TimeRange {
        scope.timeRange
    }

    public init(
        scope: MetricScope,
        context: ObserveShellContext
    ) {
        self.scope = scope
        self.context = context
    }

    public init(
        metricName: String?,
        timeRange: TimeRange,
        context: ObserveShellContext
    ) {
        self.init(
            scope: MetricScope(metricName: metricName, timeRange: timeRange),
            context: context
        )
    }

    public var body: some View {
        MetricsView(
            context: context,
            initialQuery: scope.toExplorerQuery(),
            title: scope.metricName ?? "Metric Query",
            syncsWithShellTimeRange: false
        )
        .observeNavigationTitleDisplayMode(.inline)
    }
}
