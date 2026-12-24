// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical request identity for `GET /v1/metrics/distribution`.
public struct CanonicalMetricDistributionRequest: Sendable, Hashable {
    public let project: String?
    public let name: String
    public let window: DashboardAbsoluteWindow
    public let whereFilters: [DashboardCanonicalFilter]
    public let groupBy: [String]
    public let top: Int?
    public let step: TimeInterval?

    public init(
        project: String?,
        name: String,
        window: DashboardAbsoluteWindow,
        whereFilters: [DashboardCanonicalFilter],
        groupBy: [String],
        top: Int?,
        step: TimeInterval? = nil
    ) {
        self.project = project
        self.name = name
        self.window = window
        self.whereFilters = whereFilters.sorted()
        self.groupBy = Array(Set(groupBy)).sorted()
        self.top = top.flatMap { $0 > 0 ? $0 : nil }
        self.step = step
    }

    /// ObserveKit ``MetricDistributionQuery`` ready for `MetricService.fetchMetricDistribution(_:)`.
    public var distributionQuery: MetricDistributionQuery {
        MetricDistributionQuery(
            project: project,
            name: name,
            timeRange: window.timeRange,
            step: step,
            whereFilters: DashboardCanonicalFilter.dictionary(from: whereFilters),
            groupBy: groupBy,
            top: top
        )
    }
}
