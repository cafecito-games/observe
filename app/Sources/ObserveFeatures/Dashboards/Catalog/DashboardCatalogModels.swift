// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardSource {
    /// Visible source badge text displayed in catalog rows and dashboard headers.
    public var badgeText: String {
        switch self {
        case .builtIn:
            return "BUILT-IN"
        case .local:
            return "LOCAL"
        case .published:
            return "PUB"
        }
    }

    /// Spoken label describing the board provenance for VoiceOver accessibility.
    public var accessibilityLabel: String {
        switch self {
        case .builtIn:
            return "Built-in"
        case .local:
            return "Local"
        case .published:
            return "Published"
        }
    }

    /// Deterministic catalog section order: built-in first, then local, then published.
    public var catalogSortRank: Int {
        switch self {
        case .builtIn:
            return 0
        case .local:
            return 1
        case .published:
            return 2
        }
    }
}

/// Composite catalog identity pairing board provenance with a source-scoped stable identifier.
///
/// Keeps built-in, local, and published dashboards completely distinct even when they share the
/// same storage dashboard name (for example, a server-published board named `on-call`).
public struct DashboardCatalogID: Sendable, Hashable, Codable, CustomStringConvertible {
    public let source: DashboardSource
    public let stableID: String

    public init(source: DashboardSource, stableID: String) {
        self.source = source
        self.stableID = stableID
    }

    public var description: String {
        "\(source.rawValue):\(stableID)"
    }

    /// Canonical composite identity for the synthesized built-in *On call* dashboard.
    public static let builtInOnCall = DashboardCatalogID(
        source: .builtIn,
        stableID: BuiltInDashboards.onCallID
    )
}

/// Single merged dashboard entry exposed by ``DashboardCatalogStore``.
public struct DashboardCatalogEntry: Sendable, Hashable, Identifiable {
    /// Composite catalog identity `(source, stableID)`.
    public let id: DashboardCatalogID
    /// Dashboard storage identifier (`document.dashboard` or `summary.name`).
    public let dashboardName: String
    /// Human-readable display title.
    public let title: String
    /// Default project ID or slug when known from the summary or decoded document.
    public let project: String?
    /// Total widget count when known from the summary or decoded document.
    public let widgetCount: Int?
    /// Server revision for `.published` entries; `nil` for `.builtIn` and `.local`.
    public let revision: Int64?
    /// Most recent modification timestamp when known.
    public let updatedAt: Date?
    /// Author/updater identifier for `.published` entries; `nil` otherwise.
    public let updatedBy: String?
    /// `true` when this `.builtIn` entry is currently backed by a device-local override.
    public let hasBuiltInOverride: Bool
    /// Current loading, hydrated, or failure state of the entry's decoded ``DashboardDocument``.
    public let documentState: Loadable<DashboardDocument>
    /// Last-good decoded document retained across in-flight revision refreshes and refresh failures.
    public let lastGoodDocument: DashboardDocument?
    /// Non-destructive per-entry refresh error surfaced while ``lastGoodDocument`` remains visible.
    public let refreshError: ObserveError?
    /// `true` while a published revision hydration request is currently in flight for this entry.
    public let isHydrating: Bool
    /// Full hydrated ``DashboardRecord`` for `.published` entries when loaded.
    public let publishedRecord: DashboardRecord?
    /// Preserved raw local JSON bytes for `.local` rows and overridden `.builtIn` rows, including
    /// corrupt rows whose bytes must never be silently overwritten or deleted.
    public let localRawJSON: Data?

    public init(
        id: DashboardCatalogID,
        dashboardName: String,
        title: String,
        project: String? = nil,
        widgetCount: Int? = nil,
        revision: Int64? = nil,
        updatedAt: Date? = nil,
        updatedBy: String? = nil,
        hasBuiltInOverride: Bool = false,
        documentState: Loadable<DashboardDocument>,
        lastGoodDocument: DashboardDocument? = nil,
        refreshError: ObserveError? = nil,
        isHydrating: Bool = false,
        publishedRecord: DashboardRecord? = nil,
        localRawJSON: Data? = nil
    ) {
        self.id = id
        self.dashboardName = dashboardName
        self.title = title
        self.project = project
        self.widgetCount = widgetCount
        self.revision = revision
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
        self.hasBuiltInOverride = hasBuiltInOverride
        self.documentState = documentState
        self.lastGoodDocument = lastGoodDocument ?? documentState.value
        self.refreshError = refreshError
        self.isHydrating = isHydrating
        self.publishedRecord = publishedRecord
        self.localRawJSON = localRawJSON
    }

    public var source: DashboardSource {
        id.source
    }

    public var stableID: String {
        id.stableID
    }

    public var badgeText: String {
        id.source.badgeText
    }

    /// Built-in boards can never be deleted; local and published boards may be deleted by Stage 4.
    public var isDeletable: Bool {
        id.source != .builtIn
    }

    /// `true` when this built-in board has a device-local override that can be reset.
    public var canResetBuiltInOverride: Bool {
        id.source == .builtIn && hasBuiltInOverride
    }

    /// Best available decoded document (loaded document or retained last-good document).
    public var effectiveDocument: DashboardDocument? {
        documentState.value ?? lastGoodDocument
    }

    /// Deterministic catalog ordering:
    /// 1. Built-in first, then local, then published.
    /// 2. Case-insensitive title, then case-insensitive dashboard name.
    /// 3. Exact title, exact dashboard name, and composite `stableID` as total tie-breakers.
    public static func areInCatalogOrder(
        _ lhs: DashboardCatalogEntry,
        _ rhs: DashboardCatalogEntry
    ) -> Bool {
        if lhs.source.catalogSortRank != rhs.source.catalogSortRank {
            return lhs.source.catalogSortRank < rhs.source.catalogSortRank
        }

        let titleComparison = lhs.title.localizedCaseInsensitiveCompare(rhs.title)
        if titleComparison != .orderedSame {
            return titleComparison == .orderedAscending
        }

        let nameComparison = lhs.dashboardName.localizedCaseInsensitiveCompare(rhs.dashboardName)
        if nameComparison != .orderedSame {
            return nameComparison == .orderedAscending
        }

        if lhs.title != rhs.title {
            return lhs.title < rhs.title
        }
        if lhs.dashboardName != rhs.dashboardName {
            return lhs.dashboardName < rhs.dashboardName
        }
        return lhs.id.stableID < rhs.id.stableID
    }
}
