// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Provenance of a ``DashboardEditSession`` baseline.
public enum DashboardEditOrigin: Sendable, Hashable {
    case published(record: DashboardRecord)
    case local(record: LocalDashboardRecord)
    case builtIn(stableID: String, isOverride: Bool)
    case duplicate(sourceEntry: DashboardCatalogID?)
    case newBoard

    /// Catalog source corresponding to this session's origin.
    public var source: DashboardSource {
        switch self {
        case .published:
            return .published
        case .local, .duplicate, .newBoard:
            return .local
        case .builtIn:
            return .builtIn
        }
    }

    /// Server revision when initialized from a published record, or `nil` for local/unpublished boards.
    public var baselineRevision: Int64? {
        if case .published(let record) = self {
            return record.revision
        }
        return nil
    }
}

/// Ephemeral-UUID selection state driven by the canvas and persistent right inspector.
///
/// Selection is keyed by session-scoped UUIDs rather than wire positions so inserting, moving,
/// or resizing siblings never breaks or shifts the active selection.
public enum DashboardEditSelection: Sendable, Hashable {
    case board
    case section(UUID)
    case row(UUID)
    case widget(UUID)
    case variable(UUID)
    case namedQuery(UUID)
    case namedFormula(UUID)
}

/// Compiled positional coordinate of a row within a dashboard document.
public struct DashboardRowPosition: Sendable, Hashable, CustomStringConvertible {
    public let sectionID: String
    public let rowIndex: Int

    public var description: String {
        "\(sectionID):\(rowIndex)"
    }

    public init(sectionID: String, rowIndex: Int) {
        self.sectionID = sectionID
        self.rowIndex = rowIndex
    }
}

/// Current structural location of a widget draft inside a ``DashboardDocumentDraft``.
public struct DashboardWidgetDraftLocation: Sendable, Hashable {
    public let sectionID: UUID
    public let sectionKey: String
    public let sectionIndex: Int
    public let rowID: UUID
    public let rowIndex: Int
    public let widgetID: UUID
    public let widgetIndex: Int

    /// Recomputed positional wire coordinate for this widget location.
    public var wirePosition: DashboardWidgetPosition {
        DashboardWidgetPosition(
            sectionID: sectionKey,
            rowIndex: rowIndex,
            widgetIndex: widgetIndex
        )
    }

    public init(
        sectionID: UUID,
        sectionKey: String,
        sectionIndex: Int,
        rowID: UUID,
        rowIndex: Int,
        widgetID: UUID,
        widgetIndex: Int
    ) {
        self.sectionID = sectionID
        self.sectionKey = sectionKey
        self.sectionIndex = sectionIndex
        self.rowID = rowID
        self.rowIndex = rowIndex
        self.widgetID = widgetID
        self.widgetIndex = widgetIndex
    }
}

/// Current structural location of a row draft inside a ``DashboardDocumentDraft``.
public struct DashboardRowDraftLocation: Sendable, Hashable {
    public let sectionID: UUID
    public let sectionKey: String
    public let sectionIndex: Int
    public let rowID: UUID
    public let rowIndex: Int

    /// Recomputed positional wire coordinate for this row location.
    public var rowPosition: DashboardRowPosition {
        DashboardRowPosition(sectionID: sectionKey, rowIndex: rowIndex)
    }

    public init(
        sectionID: UUID,
        sectionKey: String,
        sectionIndex: Int,
        rowID: UUID,
        rowIndex: Int
    ) {
        self.sectionID = sectionID
        self.sectionKey = sectionKey
        self.sectionIndex = sectionIndex
        self.rowID = rowID
        self.rowIndex = rowIndex
    }
}

/// Deterministic compiled output of a ``DashboardDocumentDraft``.
///
/// Carries canonical JSON bytes (sorted keys, unescaped forward slashes, finite numbers, zero
/// ephemeral IDs), the ObserveKit-decoded ``DashboardDocument``, and the bidirectional mapping
/// between ephemeral edit UUIDs and their compiled positional coordinates.
public struct DashboardCompiledSnapshot: Sendable, Hashable {
    public let canonicalJSON: Data
    public let document: DashboardDocument
    public let sectionIndicesByID: [UUID: Int]
    public let rowPositionsByID: [UUID: DashboardRowPosition]
    public let widgetPositionsByID: [UUID: DashboardWidgetPosition]

    public init(
        canonicalJSON: Data,
        document: DashboardDocument,
        sectionIndicesByID: [UUID: Int],
        rowPositionsByID: [UUID: DashboardRowPosition],
        widgetPositionsByID: [UUID: DashboardWidgetPosition]
    ) {
        self.canonicalJSON = canonicalJSON
        self.document = document
        self.sectionIndicesByID = sectionIndicesByID
        self.rowPositionsByID = rowPositionsByID
        self.widgetPositionsByID = widgetPositionsByID
    }
}

/// Immutable baseline captured when an edit session opens, saves locally, publishes, or reloads.
public struct DashboardEditBaseline: Sendable, Hashable {
    public let origin: DashboardEditOrigin
    public let revision: Int64?
    public let draft: DashboardDocumentDraft
    public let snapshot: DashboardCompiledSnapshot

    /// Immutable storage identifier (`document.dashboard`) owned by this session.
    public var dashboardName: String {
        draft.dashboard
    }

    /// Canonical raw JSON bytes of the baseline document, including all unknown fields and widgets.
    public var canonicalJSON: Data {
        snapshot.canonicalJSON
    }

    /// ObserveKit-decoded baseline ``DashboardDocument``.
    public var document: DashboardDocument {
        snapshot.document
    }

    public init(
        origin: DashboardEditOrigin,
        revision: Int64?,
        draft: DashboardDocumentDraft,
        snapshot: DashboardCompiledSnapshot
    ) {
        self.origin = origin
        self.revision = revision
        self.draft = draft
        self.snapshot = snapshot
    }
}
