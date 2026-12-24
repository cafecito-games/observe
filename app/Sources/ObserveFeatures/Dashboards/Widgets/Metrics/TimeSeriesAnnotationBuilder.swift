// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable annotation overlay attached to a loaded `timeseries` presentation.
public struct TimeSeriesAnnotationOverlay: Sendable, Equatable {
    public static let empty = TimeSeriesAnnotationOverlay(
        events: [],
        clusters: [],
        unavailableLabels: [],
        isTruncated: false,
        sourceExecutionByEventID: [:]
    )

    public let events: [ObserveChartAnnotationEvent]
    public let clusters: [ObserveChartAnnotationCluster]
    public let unavailableLabels: [String]
    public let isTruncated: Bool
    public let sourceExecutionByEventID: [String: DashboardAnnotationExecution]

    public var isEmpty: Bool {
        events.isEmpty && unavailableLabels.isEmpty && !isTruncated
    }

    public init(
        events: [ObserveChartAnnotationEvent],
        clusters: [ObserveChartAnnotationCluster],
        unavailableLabels: [String],
        isTruncated: Bool,
        sourceExecutionByEventID: [String: DashboardAnnotationExecution]
    ) {
        self.events = events
        self.clusters = clusters
        self.unavailableLabels = unavailableLabels
        self.isTruncated = isTruncated
        self.sourceExecutionByEventID = sourceExecutionByEventID
    }
}

/// Pure, deterministic builder that extracts, sanitizes, clamps, deduplicates, and clusters
/// deployment and incident log events for `timeseries` charts and constructs scoped `LogScope`
/// drill-downs.
public enum TimeSeriesAnnotationBuilder: Sendable {
    public static let maxLabelLength = 64
    public static let maxCompactLabelLength = 32
    public static let minimumScopePaddingSeconds: TimeInterval = 30
    public static let maximumScopePaddingSeconds: TimeInterval = 300
    public static let scopePaddingFraction: Double = 0.05

    private struct OverlayAccumulator {
        var events: [ObserveChartAnnotationEvent] = []
        var sourceExecutionByEventID: [String: DashboardAnnotationExecution] = [:]
        var seenKeys: Set<String> = []
        var unavailableLabels: [String] = []
        var seenUnavailable: Set<String> = []
        var isTruncated = false
    }

    public static func build(
        from results: [DashboardAnnotationRuntimeResult],
        window: ClosedRange<Date>,
        isCompactLayout: Bool
    ) -> TimeSeriesAnnotationOverlay {
        guard !results.isEmpty else {
            return .empty
        }

        var accumulator = OverlayAccumulator()
        for (sourceIndex, result) in results.enumerated() {
            appendResult(result, sourceIndex: sourceIndex, window: window, into: &accumulator)
        }

        let separationRatio =
            isCompactLayout
            ? ObserveChartAnnotationClusterer.compactSeparationRatio
            : ObserveChartAnnotationClusterer.regularSeparationRatio
        let clusters = ObserveChartAnnotationClusterer.cluster(
            events: accumulator.events,
            in: window,
            minimumSeparationRatio: separationRatio
        )

        return TimeSeriesAnnotationOverlay(
            events: accumulator.events,
            clusters: clusters,
            unavailableLabels: accumulator.unavailableLabels,
            isTruncated: accumulator.isTruncated,
            sourceExecutionByEventID: accumulator.sourceExecutionByEventID
        )
    }

    private static func appendResult(
        _ result: DashboardAnnotationRuntimeResult,
        sourceIndex: Int,
        window: ClosedRange<Date>,
        into accumulator: inout OverlayAccumulator
    ) {
        let execution = result.execution
        let categoryLabel =
            sanitizeLabel(execution.displayCategoryLabel, maxLength: maxCompactLabelLength)
            ?? execution.kind.defaultCategoryLabel

        switch result.state {
        case .loading:
            return
        case .failed:
            if accumulator.seenUnavailable.insert(categoryLabel).inserted {
                accumulator.unavailableLabels.append(categoryLabel)
            }
        case .loaded(let page):
            if page.hasMore {
                accumulator.isTruncated = true
            }
            let chartKind = mapKind(execution.kind)
            for record in page.logs {
                guard window.lowerBound <= record.timestamp && record.timestamp <= window.upperBound else {
                    continue
                }
                let recordKey = record.persistedID?.description ?? record.id
                let dedupID = "\(sourceIndex)::\(execution.kind.rawValue)::\(recordKey)"
                guard accumulator.seenKeys.insert(dedupID).inserted else {
                    continue
                }
                let rawLabel = extractLabel(for: record, execution: execution)
                let fullLabel =
                    sanitizeLabel(rawLabel, maxLength: maxLabelLength) ?? execution.kind.singularLabel
                let compactLabel =
                    sanitizeLabel(rawLabel, maxLength: maxCompactLabelLength) ?? execution.kind.singularLabel
                let event = ObserveChartAnnotationEvent(
                    id: dedupID,
                    timestamp: record.timestamp,
                    kind: chartKind,
                    sourceIndex: sourceIndex,
                    categoryLabel: categoryLabel,
                    label: fullLabel,
                    compactLabel: compactLabel,
                    service: record.service.flatMap { sanitizeLabel($0, maxLength: maxCompactLabelLength) },
                    environment: record.environment.flatMap { sanitizeLabel($0, maxLength: maxCompactLabelLength) },
                    release: record.release.flatMap { sanitizeLabel($0, maxLength: maxCompactLabelLength) }
                )
                accumulator.events.append(event)
                accumulator.sourceExecutionByEventID[dedupID] = execution
            }
        }
    }

    private static func mapKind(_ kind: DashboardAnnotationKind) -> ObserveChartAnnotationKind {
        switch kind {
        case .deployment:
            return .deployment
        case .incident:
            return .incident
        }
    }
}
