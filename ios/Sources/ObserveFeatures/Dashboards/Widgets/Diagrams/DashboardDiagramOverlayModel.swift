// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Aggregated overlay presentation state for one bound target inside a Mermaid diagram.
public struct DashboardDiagramTargetOverlay: Sendable, Equatable, Identifiable {
    public var id: String { target }

    public let target: String
    public let displayLabel: String
    public let targetKind: DashboardMermaidTargetKind?
    public let readings: [DashboardDiagramBindingReading]
    public let worstKnownSeverity: ObserveSeverity
    public let hasPartialData: Bool
    public let hasStaleData: Bool
    public let hasNonFreshData: Bool
    public let primaryPillText: String
    public let accessibleStatusText: String

    public init(
        target: String,
        displayLabel: String,
        targetKind: DashboardMermaidTargetKind?,
        readings: [DashboardDiagramBindingReading],
        worstKnownSeverity: ObserveSeverity,
        hasPartialData: Bool,
        hasStaleData: Bool,
        hasNonFreshData: Bool,
        primaryPillText: String,
        accessibleStatusText: String
    ) {
        self.target = target
        self.displayLabel = displayLabel
        self.targetKind = targetKind
        self.readings = readings
        self.worstKnownSeverity = worstKnownSeverity
        self.hasPartialData = hasPartialData
        self.hasStaleData = hasStaleData
        self.hasNonFreshData = hasNonFreshData
        self.primaryPillText = primaryPillText
        self.accessibleStatusText = accessibleStatusText
    }
}

/// Complete diagram overlay model grouping live readings by stable target ID without ever
/// mutating or injecting values into the diagram's Mermaid source text.
public struct DashboardDiagramOverlayModel: Sendable, Equatable {
    public let targetOverlays: [DashboardDiagramTargetOverlay]
    public let overlaysByTarget: [String: DashboardDiagramTargetOverlay]
    public let worstKnownSeverity: ObserveSeverity
    public let hasPartialData: Bool
    public let hasStaleData: Bool
    public let summaryAccessibilityText: String

    public static let empty = DashboardDiagramOverlayModel(
        targetOverlays: [],
        overlaysByTarget: [:],
        worstKnownSeverity: .neutral,
        hasPartialData: false,
        hasStaleData: false,
        summaryAccessibilityText: "Static diagram with no metric bindings."
    )

    public init(
        targetOverlays: [DashboardDiagramTargetOverlay],
        overlaysByTarget: [String: DashboardDiagramTargetOverlay],
        worstKnownSeverity: ObserveSeverity,
        hasPartialData: Bool,
        hasStaleData: Bool,
        summaryAccessibilityText: String
    ) {
        self.targetOverlays = targetOverlays
        self.overlaysByTarget = overlaysByTarget
        self.worstKnownSeverity = worstKnownSeverity
        self.hasPartialData = hasPartialData
        self.hasStaleData = hasStaleData
        self.summaryAccessibilityText = summaryAccessibilityText
    }

    /// Groups `readings` by `target` in first-declaration order and derives per-target and
    /// diagram-wide severity, partial-data flags, compact pill text, and accessible descriptions.
    public static func build(
        document: DashboardMermaidDocument,
        readings: [DashboardDiagramBindingReading]
    ) -> DashboardDiagramOverlayModel {
        guard !readings.isEmpty else {
            return .empty
        }

        var orderedTargets: [String] = []
        var grouped: [String: [DashboardDiagramBindingReading]] = [:]
        for reading in readings {
            if grouped[reading.target] == nil {
                orderedTargets.append(reading.target)
            }
            grouped[reading.target, default: []].append(reading)
        }

        var overlays: [DashboardDiagramTargetOverlay] = []
        overlays.reserveCapacity(orderedTargets.count)
        var byTarget: [String: DashboardDiagramTargetOverlay] = [:]
        byTarget.reserveCapacity(orderedTargets.count)

        var overallSeverity: ObserveSeverity = .neutral
        var overallHasPartial = false
        var overallHasStale = false

        for targetID in orderedTargets {
            let targetReadings = grouped[targetID] ?? []
            let displayLabel = resolveDisplayLabel(for: targetID, in: document)
            let targetKind = document.targets.lookup(targetID)?.kind
            let overlay = makeTargetOverlay(
                target: targetID,
                displayLabel: displayLabel,
                targetKind: targetKind,
                readings: targetReadings
            )
            overlays.append(overlay)
            byTarget[targetID] = overlay
            overallSeverity = MetricWidgetResolvedConfig.highestSeverity(
                overallSeverity,
                overlay.worstKnownSeverity
            )
            if overlay.hasPartialData || overlay.hasNonFreshData {
                overallHasPartial = true
            }
            if overlay.hasStaleData {
                overallHasStale = true
            }
        }

        let summary = overlays.map(\.accessibleStatusText).joined(separator: "; ")
        return DashboardDiagramOverlayModel(
            targetOverlays: overlays,
            overlaysByTarget: byTarget,
            worstKnownSeverity: overallSeverity,
            hasPartialData: overallHasPartial,
            hasStaleData: overallHasStale,
            summaryAccessibilityText: summary
        )
    }

    private static func makeTargetOverlay(
        target: String,
        displayLabel: String,
        targetKind: DashboardMermaidTargetKind?,
        readings: [DashboardDiagramBindingReading]
    ) -> DashboardDiagramTargetOverlay {
        var worstSeverity: ObserveSeverity = .neutral
        var hasFreshValid = false
        var hasNonFresh = false
        var hasStale = false

        for reading in readings {
            switch reading.status {
            case .value(_, _, let severity, let isStale, _):
                worstSeverity = MetricWidgetResolvedConfig.highestSeverity(worstSeverity, severity)
                if isStale {
                    hasStale = true
                    hasNonFresh = true
                } else {
                    hasFreshValid = true
                }
            case .missing(let isStale):
                hasNonFresh = true
                if isStale {
                    hasStale = true
                }
            case .ambiguous, .failed, .loading:
                hasNonFresh = true
            }
        }

        let hasPartial = hasFreshValid && hasNonFresh
        let pillText = formatPrimaryPillText(for: readings)
        let accessibleText = formatAccessibleStatus(displayLabel: displayLabel, readings: readings)

        return DashboardDiagramTargetOverlay(
            target: target,
            displayLabel: displayLabel,
            targetKind: targetKind,
            readings: readings,
            worstKnownSeverity: worstSeverity,
            hasPartialData: hasPartial,
            hasStaleData: hasStale,
            hasNonFreshData: hasNonFresh,
            primaryPillText: pillText,
            accessibleStatusText: accessibleText
        )
    }

    internal static func formatReadingPill(_ reading: DashboardDiagramBindingReading) -> String {
        let prefix: String
        if let label = MetricWidgetResolvedConfig.nonEmptyTrimmed(reading.label) {
            prefix = "\(label) "
        } else {
            prefix = ""
        }
        switch reading.status {
        case .loading:
            return "\(prefix)…"
        case .value(_, let formatted, _, let isStale, let lastSucceededAt):
            if isStale {
                if let shortTime = formatStaleTimestamp(lastSucceededAt, includeSeconds: false) {
                    return "\(prefix)Stale (\(formatted) · \(shortTime))"
                }
                return "\(prefix)Stale (\(formatted))"
            }
            return "\(prefix)\(formatted)"
        case .missing(let isStale):
            return isStale ? "\(prefix)Stale (No data)" : "\(prefix)No data"
        case .ambiguous(let seriesCount, _):
            return "\(prefix)Ambiguous (\(seriesCount))"
        case .failed:
            return "\(prefix)Error"
        }
    }

    private static func formatPrimaryPillText(for readings: [DashboardDiagramBindingReading]) -> String {
        guard !readings.isEmpty else {
            return ""
        }
        if readings.count == 1, let single = readings.first {
            return formatReadingPill(single)
        }
        return readings.prefix(2).map(formatReadingPill).joined(separator: " · ")
    }

    private static func formatAccessibleStatus(
        displayLabel: String,
        readings: [DashboardDiagramBindingReading]
    ) -> String {
        guard !readings.isEmpty else {
            return displayLabel
        }
        let segments = readings.map(formatAccessibleReadingSegment)
        return "\(displayLabel): \(segments.joined(separator: ", "))"
    }

    internal static func formatAccessibleReadingSegment(
        _ reading: DashboardDiagramBindingReading
    ) -> String {
        let labelPrefix: String
        if let label = MetricWidgetResolvedConfig.nonEmptyTrimmed(reading.label) {
            labelPrefix = "\(label) "
        } else {
            labelPrefix = ""
        }
        switch reading.status {
        case .loading:
            return "\(labelPrefix)Loading"
        case .value(_, let formatted, let severity, let isStale, let lastSucceededAt):
            let severityLabel = accessibleSeveritySuffix(severity)
            if isStale {
                let timestampLabel = formatStaleTimestamp(lastSucceededAt, includeSeconds: true)
                let details = [formatted, severityLabel, timestampLabel.map { "as of \($0)" }].compactMap { $0 }
                return "\(labelPrefix)Stale (\(details.joined(separator: ", ")))"
            }
            if let severityLabel {
                return "\(labelPrefix)\(formatted) (\(severityLabel))"
            }
            return "\(labelPrefix)\(formatted)"
        case .missing(let isStale):
            return isStale ? "\(labelPrefix)Stale (No data)" : "\(labelPrefix)No data"
        case .ambiguous(let seriesCount, _):
            let noun = seriesCount == 1 ? "series" : "series"
            return "\(labelPrefix)Ambiguous (\(seriesCount) \(noun))"
        case .failed:
            return "\(labelPrefix)Error"
        }
    }
}

extension DashboardDiagramOverlayModel {
    internal static func formatStaleTimestamp(
        _ date: Date?,
        includeSeconds: Bool,
        timeZone: TimeZone = .gmt
    ) -> String? {
        guard let date else { return nil }
        let formatter = DateFormatter()
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = timeZone
        formatter.dateFormat = includeSeconds ? "HH:mm:ss 'UTC'" : "HH:mm"
        return formatter.string(from: date)
    }

    private static func accessibleSeveritySuffix(_ severity: ObserveSeverity) -> String? {
        switch severity {
        case .critical:
            return "Critical"
        case .warning:
            return "Warning"
        case .healthy:
            return "Healthy"
        case .neutral:
            return nil
        }
    }

    private static func resolveDisplayLabel(
        for targetID: String,
        in document: DashboardMermaidDocument
    ) -> String {
        if let flowchart = document.flowchart {
            if let node = flowchart.nodes.first(where: { $0.id == targetID }) {
                let text = node.label.text.trimmingCharacters(in: .whitespacesAndNewlines)
                return text.isEmpty ? node.id : text
            }
            if let edge = flowchart.edges.first(where: { $0.userDefinedID && $0.id == targetID }) {
                let text = edge.label?.text.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                return text.isEmpty ? edge.id : text
            }
        }
        if let architecture = document.architecture {
            if let service = architecture.services.first(where: { $0.id == targetID }) {
                return service.label.isEmpty ? service.id : service.label
            }
            if let group = architecture.groups.first(where: { $0.id == targetID }) {
                return group.label.isEmpty ? group.id : group.label
            }
        }
        if let sequence = document.sequence {
            if let participant = sequence.participants.first(where: { $0.id == targetID }) {
                return participant.label.isEmpty ? participant.id : participant.label
            }
        }
        if let state = document.state, let label = resolveStateDisplayLabel(for: targetID, in: state) {
            return label
        }
        return targetID
    }

    private static func resolveStateDisplayLabel(
        for targetID: String,
        in state: DashboardMermaidStateModel
    ) -> String? {
        if let node = state.states.first(where: { $0.id == targetID }) {
            let description = node.descriptions.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return description.isEmpty ? node.id : description
        }
        if let transition = state.transitions.first(where: { $0.selector == targetID }) {
            let trimmedLabel = transition.label.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedLabel.isEmpty {
                return "\(transition.fromDisplay) to \(transition.toDisplay) (\(trimmedLabel))"
            }
            return "\(transition.fromDisplay) to \(transition.toDisplay)"
        }
        return nil
    }
}
