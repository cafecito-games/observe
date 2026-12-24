// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of a dashboard section with an ephemeral SwiftUI UUID.
public struct DashboardSectionDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var sectionID: String
    public internal(set) var title: String
    public internal(set) var collapsed: Bool
    public internal(set) var rows: [DashboardRowDraft]
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.section)
    }

    public init(
        id: UUID = UUID(),
        sectionID: String,
        title: String,
        collapsed: Bool = false,
        rows: [DashboardRowDraft],
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.sectionID = sectionID
        self.title = title
        self.collapsed = collapsed
        self.rows = rows
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = ["id": .string(sectionID), "title": .string(title)]
            if collapsed { object["collapsed"] = .bool(true) }
            self.rawObject = object
        }
    }
}

/// Lossless mutable draft of a dashboard row with an ephemeral SwiftUI UUID.
public struct DashboardRowDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var height: DashboardRowHeight
    public internal(set) var widgets: [DashboardWidgetDraft]
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.row)
    }

    public init(
        id: UUID = UUID(),
        height: DashboardRowHeight,
        widgets: [DashboardWidgetDraft],
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.height = height
        self.widgets = widgets
        self.rawObject = rawObject ?? ["height": .string(height.rawValue)]
    }

    /// Resolves effective 12-column spans for every widget in this row using `ResolveRowSpans`.
    public func resolveEffectiveSpans(sectionID: String? = nil, rowIndex: Int? = nil) throws -> [Int] {
        let entity = DashboardEditEntityRef.row(
            id: id,
            sectionID: sectionID,
            rowIndex: rowIndex,
            field: "widgets"
        )
        guard !widgets.isEmpty else {
            throw DashboardEditError.invalidRowSpans(
                entity: entity,
                reason: "row must contain at least one widget."
            )
        }
        let totals = try validateDeclaredSpans(entity: entity)
        return distributeRemainingColumns(
            declaredSum: totals.declaredSum,
            undeclaredCount: totals.undeclaredCount
        )
    }

    private func validateDeclaredSpans(
        entity: DashboardEditEntityRef
    ) throws -> (declaredSum: Int, undeclaredCount: Int) {
        var declaredSum = 0
        var undeclaredCount = 0
        for (index, widget) in widgets.enumerated() {
            guard let span = widget.span else {
                undeclaredCount += 1
                continue
            }
            guard (1...DashboardDocument.rowColumns).contains(span) else {
                throw DashboardEditError.invalidRowSpans(
                    entity: entity,
                    reason:
                        "widget \(index) span \(span) must be between 1 and \(DashboardDocument.rowColumns)."
                )
            }
            declaredSum += span
        }
        guard declaredSum <= DashboardDocument.rowColumns else {
            throw DashboardEditError.invalidRowSpans(
                entity: entity,
                reason:
                    "declared spans sum to \(declaredSum), exceeding \(DashboardDocument.rowColumns) columns."
            )
        }
        let remaining = DashboardDocument.rowColumns - declaredSum
        if undeclaredCount > 0, remaining < undeclaredCount {
            throw DashboardEditError.invalidRowSpans(
                entity: entity,
                reason:
                    "remaining \(remaining) columns cannot give at least 1 column to each of "
                    + "\(undeclaredCount) widgets without a declared span."
            )
        }
        return (declaredSum, undeclaredCount)
    }

    private func distributeRemainingColumns(declaredSum: Int, undeclaredCount: Int) -> [Int] {
        let remaining = DashboardDocument.rowColumns - declaredSum
        let base = undeclaredCount > 0 ? remaining / undeclaredCount : 0
        var extra = undeclaredCount > 0 ? remaining % undeclaredCount : 0
        return widgets.map { widget in
            if let span = widget.span {
                return span
            }
            let width = base + (extra > 0 ? 1 : 0)
            if extra > 0 { extra -= 1 }
            return width
        }
    }
}
