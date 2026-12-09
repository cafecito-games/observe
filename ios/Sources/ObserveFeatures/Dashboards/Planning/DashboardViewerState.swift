// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Viewer-owned interactive state supplied to ``DashboardQueryPlanner``.
public struct DashboardViewerState: Sendable, Hashable {
    /// Optional time range override selected in the viewer header; inherits `document.range` when `nil`.
    public let rangeOverride: TimeRange?
    /// Persisted or user-selected template variable values keyed by variable name.
    public let selectedVariables: [String: String]
    /// Per-section expansion overrides keyed by `DashboardSection.id` (`true` = expanded, `false` = collapsed).
    /// Sections absent from this map fall back to `!section.collapsed`.
    public let sectionExpansionOverrides: [String: Bool]

    public init(
        rangeOverride: TimeRange? = nil,
        selectedVariables: [String: String] = [:],
        sectionExpansionOverrides: [String: Bool] = [:]
    ) {
        self.rangeOverride = rangeOverride
        self.selectedVariables = selectedVariables
        self.sectionExpansionOverrides = sectionExpansionOverrides
    }

    /// Returns whether `section` is expanded under this viewer state.
    public func isSectionExpanded(_ section: DashboardSection) -> Bool {
        if let override = sectionExpansionOverrides[section.id] {
            return override
        }
        return !section.collapsed
    }
}

/// Metric-name dimension metadata supplied to ``DashboardQueryPlanner`` for `from: dimension` variable discovery.
///
/// Wraps responses returned by `MetricService.fetchMetricNames(project:)` without introducing a new endpoint.
public struct DashboardMetricDiscovery: Sendable, Hashable {
    /// Unscoped or flat metric metadata entries. When a query specifies an effective project and
    /// ``metricsByProject`` has no entry for that project string, these entries are filtered by `projectID`.
    public let metrics: [MetricNameInfo]
    /// Optional per-project results returned by `MetricService.fetchMetricNames(project:)`, keyed by the
    /// effective project identifier or slug passed to the service.
    public let metricsByProject: [String: [MetricNameInfo]]

    public init(
        metrics: [MetricNameInfo] = [],
        metricsByProject: [String: [MetricNameInfo]] = [:]
    ) {
        self.metrics = metrics
        self.metricsByProject = metricsByProject
    }

    /// Returns metadata entries matching `metricName` within `effectiveProject`.
    internal func matchingMetrics(
        named metricName: String,
        effectiveProject: String?
    ) -> [MetricNameInfo] {
        if let effectiveProject {
            if let projectEntries = metricsByProject[effectiveProject] {
                return projectEntries.filter { $0.name == metricName }
            }
            return metrics.filter { $0.name == metricName && $0.projectID == effectiveProject }
        }
        return metrics.filter { $0.name == metricName }
    }
}
