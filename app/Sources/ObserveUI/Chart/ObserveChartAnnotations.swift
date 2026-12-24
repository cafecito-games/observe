// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Visual and semantic category of an event marker overlaid on a time-series chart.
public enum ObserveChartAnnotationKind: String, Sendable, Hashable, CaseIterable {
    case deployment
    case incident

    /// SF Symbol distinguishing this event category without relying solely on colour.
    public var systemImage: String {
        switch self {
        case .deployment:
            return "arrow.up.circle.fill"
        case .incident:
            return "exclamationmark.triangle.fill"
        }
    }

    /// Foreground accent color paired with ``surfaceColor``.
    public var accentColor: Color {
        switch self {
        case .deployment:
            return ObserveColors.accent
        case .incident:
            return ObserveSeverity.critical.color
        }
    }

    /// Surface fill color paired with ``accentColor`` for marker pills and inspection rows.
    public var surfaceColor: Color {
        switch self {
        case .deployment:
            return ObserveColors.accentSurface
        case .incident:
            return ObserveSeverity.critical.surfaceColor
        }
    }

    /// Distinct vertical rule dash style for this event category.
    public var ruleStrokeStyle: StrokeStyle {
        switch self {
        case .deployment:
            return StrokeStyle(lineWidth: 1.0, dash: [3, 3])
        case .incident:
            return StrokeStyle(lineWidth: 1.25, dash: [5, 2])
        }
    }

    /// Deterministic sort priority placing incidents ahead of deployments at identical timestamps.
    internal var sortRank: Int {
        switch self {
        case .incident:
            return 0
        case .deployment:
            return 1
        }
    }

    public var singularLabel: String {
        switch self {
        case .deployment:
            return "Deployment"
        case .incident:
            return "Incident"
        }
    }

    public var pluralLabel: String {
        switch self {
        case .deployment:
            return "Deployments"
        case .incident:
            return "Incidents"
        }
    }
}

/// Sanitized, bounded time-series event annotation ready for deterministic clustering and rendering.
public struct ObserveChartAnnotationEvent: Sendable, Hashable, Identifiable {
    public let id: String
    public let timestamp: Date
    public let kind: ObserveChartAnnotationKind
    public let sourceIndex: Int
    public let categoryLabel: String
    public let label: String
    public let compactLabel: String
    public let service: String?
    public let environment: String?
    public let release: String?

    public init(
        id: String,
        timestamp: Date,
        kind: ObserveChartAnnotationKind,
        sourceIndex: Int = 0,
        categoryLabel: String? = nil,
        label: String,
        compactLabel: String? = nil,
        service: String? = nil,
        environment: String? = nil,
        release: String? = nil
    ) {
        self.id = id
        self.timestamp = timestamp
        self.kind = kind
        self.sourceIndex = sourceIndex
        self.categoryLabel = categoryLabel ?? kind.pluralLabel
        self.label = label
        self.compactLabel = compactLabel ?? label
        self.service = service
        self.environment = environment
        self.release = release
    }
}

/// One or more nearby or simultaneous ``ObserveChartAnnotationEvent`` items collapsed into a single
/// chart marker along the time axis.
public struct ObserveChartAnnotationCluster: Sendable, Hashable, Identifiable {
    public let id: String
    public let startTimestamp: Date
    public let endTimestamp: Date
    public let anchorTimestamp: Date
    public let events: [ObserveChartAnnotationEvent]

    public var count: Int {
        events.count
    }

    public var deploymentCount: Int {
        events.filter { $0.kind == .deployment }.count
    }

    public var incidentCount: Int {
        events.filter { $0.kind == .incident }.count
    }

    /// Incidents always take visual precedence inside mixed clusters.
    public var dominantKind: ObserveChartAnnotationKind {
        incidentCount > 0 ? .incident : .deployment
    }

    /// True when the cluster contains both deployment and incident events.
    public var isMixed: Bool {
        deploymentCount > 0 && incidentCount > 0
    }

    public var systemImage: String {
        dominantKind.systemImage
    }

    public var accentColor: Color {
        dominantKind.accentColor
    }

    public var surfaceColor: Color {
        dominantKind.surfaceColor
    }

    public var ruleStrokeStyle: StrokeStyle {
        dominantKind.ruleStrokeStyle
    }

    public var primaryLabel: String {
        events.first?.label ?? dominantKind.singularLabel
    }

    public var compactLabel: String {
        events.first?.compactLabel ?? dominantKind.singularLabel
    }

    public init(
        id: String,
        startTimestamp: Date,
        endTimestamp: Date,
        anchorTimestamp: Date,
        events: [ObserveChartAnnotationEvent]
    ) {
        self.id = id
        self.startTimestamp = startTimestamp
        self.endTimestamp = endTimestamp
        self.anchorTimestamp = anchorTimestamp
        self.events = events
    }

    /// Builds an accessible VoiceOver label naming category/kind, count, sanitized label, and timestamp.
    public func accessibilityDescription(
        in domain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let timeText = ObserveChartTimeAxis.formatTick(
            anchorTimestamp,
            in: domain,
            timeZone: timeZone,
            locale: locale
        )
        if count == 1, let single = events.first {
            return "\(single.kind.singularLabel), \(single.label), at \(timeText)"
        }
        var kindParts: [String] = []
        if incidentCount > 0 {
            kindParts.append(incidentCount == 1 ? "1 incident" : "\(incidentCount) incidents")
        }
        if deploymentCount > 0 {
            kindParts.append(deploymentCount == 1 ? "1 deployment" : "\(deploymentCount) deployments")
        }
        let breakdown = kindParts.joined(separator: " and ")
        return "\(count) events (\(breakdown)), including \(primaryLabel), at \(timeText)"
    }
}

/// Pure, deterministic, single-pass clusterer for time-series chart annotation events.
public enum ObserveChartAnnotationClusterer: Sendable {
    /// Minimum separation ratio along the plotted time axis for regular/medium/tall layouts.
    public static let regularSeparationRatio: Double = 0.04
    /// Minimum separation ratio along the plotted time axis for compact layouts.
    public static let compactSeparationRatio: Double = 0.08

    /// Filters events to inclusive `[domain.lowerBound, domain.upperBound]`, sorts deterministically,
    /// and merges nearby or simultaneous events anchored to each cluster's start timestamp.
    public static func cluster(
        events: [ObserveChartAnnotationEvent],
        in domain: ClosedRange<Date>,
        minimumSeparationRatio: Double = regularSeparationRatio
    ) -> [ObserveChartAnnotationCluster] {
        let inWindow = events.filter { event in
            domain.lowerBound <= event.timestamp && event.timestamp <= domain.upperBound
        }
        guard !inWindow.isEmpty else {
            return []
        }

        let sorted = inWindow.sorted { left, right in
            if left.timestamp != right.timestamp {
                return left.timestamp < right.timestamp
            }
            if left.kind.sortRank != right.kind.sortRank {
                return left.kind.sortRank < right.kind.sortRank
            }
            if left.sourceIndex != right.sourceIndex {
                return left.sourceIndex < right.sourceIndex
            }
            return left.id < right.id
        }

        let duration = max(domain.upperBound.timeIntervalSince(domain.lowerBound), 0)
        let effectiveRatio = minimumSeparationRatio.isFinite ? max(minimumSeparationRatio, 0) : 0
        let separationThreshold = duration * effectiveRatio

        var clusters: [ObserveChartAnnotationCluster] = []
        var currentEvents: [ObserveChartAnnotationEvent] = []
        var clusterStart = sorted[0].timestamp

        for event in sorted {
            if currentEvents.isEmpty {
                clusterStart = event.timestamp
                currentEvents.append(event)
            } else if event.timestamp.timeIntervalSince(clusterStart) <= separationThreshold {
                currentEvents.append(event)
            } else {
                if let built = makeCluster(from: currentEvents, in: domain) {
                    clusters.append(built)
                }
                currentEvents = [event]
                clusterStart = event.timestamp
            }
        }
        if let built = makeCluster(from: currentEvents, in: domain) {
            clusters.append(built)
        }
        return clusters
    }

    private static func makeCluster(
        from events: [ObserveChartAnnotationEvent],
        in domain: ClosedRange<Date>
    ) -> ObserveChartAnnotationCluster? {
        guard let first = events.first, let last = events.last else {
            return nil
        }
        let midpoint = (first.timestamp.timeIntervalSince1970 + last.timestamp.timeIntervalSince1970) / 2.0
        let anchor = min(max(Date(timeIntervalSince1970: midpoint), domain.lowerBound), domain.upperBound)
        return ObserveChartAnnotationCluster(
            id: events.map(\.id).joined(separator: "|"),
            startTimestamp: first.timestamp,
            endTimestamp: last.timestamp,
            anchorTimestamp: anchor,
            events: events
        )
    }
}
