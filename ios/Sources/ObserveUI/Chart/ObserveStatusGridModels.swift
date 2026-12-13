// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

/// Health classification state for a single entity tile in ``ObserveStatusGridView``.
public enum ObserveStatusGridState: String, Sendable, Hashable, CaseIterable {
    case healthy
    case degraded
    case failed
    case unknown

    /// Semantic severity color and surface mapping for this health state.
    public var severity: ObserveSeverity {
        switch self {
        case .healthy:
            return .healthy
        case .degraded:
            return .warning
        case .failed:
            return .critical
        case .unknown:
            return .neutral
        }
    }

    /// Non-color text label displayed alongside the status icon.
    public var label: String {
        switch self {
        case .healthy:
            return "Healthy"
        case .degraded:
            return "Degraded"
        case .failed:
            return "Failed"
        case .unknown:
            return "Unknown"
        }
    }

    /// SF Symbol icon paired with color and text for accessibility and glanceability.
    public var systemImage: String {
        switch self {
        case .healthy:
            return "checkmark.circle.fill"
        case .degraded:
            return "exclamationmark.triangle.fill"
        case .failed:
            return "xmark.octagon.fill"
        case .unknown:
            return "questionmark.circle.fill"
        }
    }

    /// Urgency sort rank used when ordering tiles by severity (`failed -> degraded -> unknown -> healthy`).
    public var severitySortRank: Int {
        switch self {
        case .failed:
            return 0
        case .degraded:
            return 1
        case .unknown:
            return 2
        case .healthy:
            return 3
        }
    }
}

/// Single host, instance, or service tile rendered inside ``ObserveStatusGridView``.
public struct ObserveStatusGridTile: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let status: ObserveStatusGridState
    public let formattedValue: String?
    public let ageText: String
    public let isStale: Bool
    public let drilldownLabels: [String: String]
    public let accessibilityLabel: String

    public init(
        id: String,
        label: String,
        status: ObserveStatusGridState,
        formattedValue: String? = nil,
        ageText: String,
        isStale: Bool = false,
        drilldownLabels: [String: String] = [:],
        accessibilityLabel: String? = nil
    ) {
        self.id = id
        self.label = label
        self.status = status
        self.formattedValue = formattedValue
        self.ageText = ageText
        self.isStale = isStale
        self.drilldownLabels = drilldownLabels
        if let accessibilityLabel {
            self.accessibilityLabel = accessibilityLabel
        } else {
            self.accessibilityLabel = ObserveStatusGridAccessibilityModel.makeTileLabel(
                label: label,
                status: status,
                formattedValue: formattedValue,
                ageText: ageText
            )
        }
    }
}

/// Fleet health summary counts and partial-coverage disclosure for ``ObserveStatusGridView``.
public struct ObserveStatusGridSummary: Sendable, Hashable {
    public let healthyCount: Int
    public let degradedCount: Int
    public let failedCount: Int
    public let unknownCount: Int
    public let displayedCount: Int
    public let discoveredCount: Int
    public let isPartialCoverage: Bool
    public let hasHiddenUnhealthy: Bool
    public let headlineText: String

    public var omittedCount: Int {
        max(0, discoveredCount - displayedCount)
    }

    public var partialCoverageText: String? {
        guard isPartialCoverage else {
            return nil
        }
        return "Partial coverage · showing \(displayedCount) of \(discoveredCount)"
    }

    /// Card-level chrome severity derived from displayed states and hidden unhealthy groups.
    public var cardSeverity: ObserveSeverity {
        if failedCount > 0 {
            return .critical
        }
        if degradedCount > 0 || unknownCount > 0 || hasHiddenUnhealthy {
            return .warning
        }
        if isPartialCoverage {
            return .neutral
        }
        return .healthy
    }

    public init(
        healthyCount: Int,
        degradedCount: Int,
        failedCount: Int,
        unknownCount: Int,
        displayedCount: Int,
        discoveredCount: Int,
        isPartialCoverage: Bool,
        hasHiddenUnhealthy: Bool,
        headlineText: String? = nil
    ) {
        self.healthyCount = max(0, healthyCount)
        self.degradedCount = max(0, degradedCount)
        self.failedCount = max(0, failedCount)
        self.unknownCount = max(0, unknownCount)
        self.displayedCount = max(0, displayedCount)
        self.discoveredCount = max(self.displayedCount, discoveredCount)
        self.isPartialCoverage = isPartialCoverage
        self.hasHiddenUnhealthy = hasHiddenUnhealthy
        if let headlineText {
            self.headlineText = headlineText
        } else if isPartialCoverage {
            self.headlineText = "\(self.healthyCount) of \(self.displayedCount) shown healthy"
        } else {
            self.headlineText = "\(self.healthyCount) of \(self.displayedCount) healthy"
        }
    }
}

/// Pure render model consumed by ``ObserveStatusGridView``.
public struct ObserveStatusGridModel: Sendable, Hashable {
    public let title: String
    public let summary: ObserveStatusGridSummary
    public let tiles: [ObserveStatusGridTile]
    public let showsTileValues: Bool

    public init(
        title: String,
        summary: ObserveStatusGridSummary,
        tiles: [ObserveStatusGridTile],
        showsTileValues: Bool = false
    ) {
        self.title = title
        self.summary = summary
        self.tiles = tiles
        self.showsTileValues = showsTileValues
    }
}

/// Responsive column calculation for ``ObserveStatusGridView``.
public enum ObserveStatusGridLayout: Sendable {
    /// Minimum tile width in regular interactive viewer mode.
    public static let regularMinimumTileWidth: CGFloat = 152

    /// Minimum tile width in wall-readable Glance mode.
    public static let glanceMinimumTileWidth: CGFloat = 220

    /// Computes deterministic grid column count for compact, regular, and Glance presentations.
    ///
    /// Compact horizontal size classes always use 2 columns; regular viewer uses 3–6 columns
    /// based on available width; Glance mode uses 3–4 larger wall-readable columns.
    public static func columnCount(
        isCompact: Bool,
        isGlance: Bool,
        availableWidth: CGFloat? = nil
    ) -> Int {
        if isCompact {
            return 2
        }
        guard let availableWidth, availableWidth.isFinite, availableWidth > 0 else {
            return 3
        }
        if isGlance {
            let spacing = ObserveSpacing.md
            let computed = Int(floor((availableWidth + spacing) / (glanceMinimumTileWidth + spacing)))
            return min(4, max(3, computed))
        }
        let spacing = ObserveSpacing.sm
        let computed = Int(floor((availableWidth + spacing) / (regularMinimumTileWidth + spacing)))
        return min(6, max(3, computed))
    }
}

/// Pure VoiceOver label and hint projection for ``ObserveStatusGridView``.
public struct ObserveStatusGridAccessibilityModel: Sendable, Hashable {
    public let model: ObserveStatusGridModel
    public let isInteractive: Bool

    public init(model: ObserveStatusGridModel, isInteractive: Bool) {
        self.model = model
        self.isInteractive = isInteractive
    }

    /// Combined fleet health summary announced for the header strip.
    public var summaryLabel: String {
        var segments: [String] = [model.summary.headlineText]
        if model.summary.failedCount > 0 {
            segments.append("\(model.summary.failedCount) failed")
        }
        if model.summary.degradedCount > 0 {
            segments.append("\(model.summary.degradedCount) degraded")
        }
        if model.summary.unknownCount > 0 {
            segments.append("\(model.summary.unknownCount) unknown")
        }
        if let partialAnnouncement = partialCoverageAnnouncement {
            segments.append(partialAnnouncement)
        }
        return segments.joined(separator: ", ")
    }

    /// Spoken partial-coverage announcement when `top` caps displayed tiles.
    public var partialCoverageAnnouncement: String? {
        guard let baseText = model.summary.partialCoverageText else {
            return nil
        }
        if model.summary.hasHiddenUnhealthy {
            return "\(baseText). Includes omitted unhealthy hosts."
        }
        return baseText
    }

    /// Spoken VoiceOver hint for an individual tile, or `nil` when non-interactive.
    public func tileHint(for tile: ObserveStatusGridTile) -> String? {
        guard isInteractive else {
            return nil
        }
        return "Opens metric explorer for \(tile.label)."
    }

    /// Builds a consistent VoiceOver label combining entity name, status, optional value, and sample age.
    public static func makeTileLabel(
        label: String,
        status: ObserveStatusGridState,
        formattedValue: String?,
        ageText: String
    ) -> String {
        var parts: [String] = [label, status.label]
        if let formattedValue, !formattedValue.isEmpty {
            parts.append(formattedValue)
        }
        if !ageText.isEmpty {
            parts.append(ageText)
        }
        return parts.joined(separator: ", ")
    }
}
