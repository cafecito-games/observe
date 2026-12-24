// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Responsive width mode controlling how dashboard rows map onto presentation columns.
public enum DashboardLayoutWidthMode: String, Sendable, Hashable, CaseIterable {
    /// Regular width (iPad): 12-column row grid preserving explicit spans and trailing space.
    case regular
    /// Compact width (iPhone, narrow Slide Over): ignores spans and row grouping, one widget per row.
    case compact

    /// Resolves the dashboard width mode from SwiftUI's horizontal size class using
    /// ``ObserveShellLayoutMode`` as the single compact/regular decision point.
    public static func resolve(horizontalSizeClass: UserInterfaceSizeClass?) -> DashboardLayoutWidthMode {
        switch ObserveShellLayoutMode.resolve(horizontalSizeClass: horizontalSizeClass) {
        case .regularSplitView:
            return .regular
        case .compactTabs:
            return .compact
        }
    }
}

/// Pure geometric calculator mapping 12-column slot coordinates into horizontal pixel frames.
public struct DashboardRowColumnGeometry: Sendable, Hashable {
    public let containerWidth: CGFloat
    public let columnCount: Int
    public let columnSpacing: CGFloat

    public init(
        containerWidth: CGFloat,
        columnCount: Int = DashboardLayoutTokens.columnCount,
        columnSpacing: CGFloat = DashboardLayoutTokens.columnSpacing
    ) {
        self.containerWidth = max(0, containerWidth)
        self.columnCount = max(1, columnCount)
        self.columnSpacing = max(0, columnSpacing)
    }

    /// Width of a single column excluding inter-column gutters.
    public var singleColumnWidth: CGFloat {
        let totalSpacing = CGFloat(max(0, columnCount - 1)) * columnSpacing
        return max(0, (containerWidth - totalSpacing) / CGFloat(columnCount))
    }

    /// Leading x-offset within the row bounds for a 0-based starting column.
    public func xOffset(forColumnStart columnStart: Int) -> CGFloat {
        let clampedStart = min(max(0, columnStart), columnCount)
        return CGFloat(clampedStart) * (singleColumnWidth + columnSpacing)
    }

    /// Rendered width spanning `columnSpan` columns plus the `columnSpan - 1` internal gutters.
    public func width(forSpan columnSpan: Int) -> CGFloat {
        let clampedSpan = min(max(0, columnSpan), columnCount)
        guard clampedSpan > 0 else {
            return 0
        }
        return CGFloat(clampedSpan) * singleColumnWidth + CGFloat(clampedSpan - 1) * columnSpacing
    }

    /// Computed frame for a widget slot inside a row of `height`.
    public func frame(columnStart: Int, columnSpan: Int, height: CGFloat) -> CGRect {
        CGRect(
            x: xOffset(forColumnStart: columnStart),
            y: 0,
            width: width(forSpan: columnSpan),
            height: max(0, height)
        )
    }
}

/// Resolved placement of one widget within a visual row, retaining stable positional identity.
public struct DashboardResolvedWidgetSlot: Sendable, Hashable, Identifiable {
    /// Stable positional identity (`sectionID:rowIndex:widgetIndex`) preserved across state and width changes.
    public var id: DashboardWidgetPosition {
        widget.position
    }

    public let widget: DashboardWidget
    public let columnStart: Int
    public let columnSpan: Int

    public var position: DashboardWidgetPosition {
        widget.position
    }

    public init(widget: DashboardWidget, columnStart: Int, columnSpan: Int) {
        self.widget = widget
        self.columnStart = columnStart
        self.columnSpan = columnSpan
    }
}

/// Resolved visual row inside a section, ready for regular 12-column or compact single-column rendering.
public struct DashboardResolvedRow: Sendable, Hashable, Identifiable {
    public let id: String
    public let sourceRowIndex: Int
    public let height: DashboardRowHeight
    public let slots: [DashboardResolvedWidgetSlot]
    /// Number of unfilled columns remaining on the trailing edge of a 12-column row (`0...12`).
    public let trailingEmptyColumns: Int

    public init(
        id: String,
        sourceRowIndex: Int,
        height: DashboardRowHeight,
        slots: [DashboardResolvedWidgetSlot],
        trailingEmptyColumns: Int
    ) {
        self.id = id
        self.sourceRowIndex = sourceRowIndex
        self.height = height
        self.slots = slots
        self.trailingEmptyColumns = trailingEmptyColumns
    }
}

/// Resolved section in document order carrying expansion state, widget count, and visible rows.
public struct DashboardResolvedSection: Sendable, Hashable, Identifiable {
    public var id: String {
        section.id
    }

    public let section: DashboardSection
    public let sectionIndex: Int
    public let isExpanded: Bool
    public let widgetCount: Int
    /// Visual rows to render; empty when ``isExpanded`` is `false`.
    public let rows: [DashboardResolvedRow]

    public init(
        section: DashboardSection,
        sectionIndex: Int,
        isExpanded: Bool,
        widgetCount: Int,
        rows: [DashboardResolvedRow]
    ) {
        self.section = section
        self.sectionIndex = sectionIndex
        self.isExpanded = isExpanded
        self.widgetCount = widgetCount
        self.rows = rows
    }
}

/// Complete pure layout projection for a dashboard document at a given width mode and expansion state.
public struct DashboardResolvedBoardLayout: Sendable, Hashable {
    public let widthMode: DashboardLayoutWidthMode
    public let sections: [DashboardResolvedSection]

    public var visibleWidgetCount: Int {
        sections.reduce(0) { sectionTotal, section in
            sectionTotal
                + section.rows.reduce(0) { rowTotal, row in
                    rowTotal + row.slots.count
                }
        }
    }

    public var allVisibleSlots: [DashboardResolvedWidgetSlot] {
        sections.flatMap { section in
            section.rows.flatMap(\.slots)
        }
    }

    public init(widthMode: DashboardLayoutWidthMode, sections: [DashboardResolvedSection]) {
        self.widthMode = widthMode
        self.sections = sections
    }
}

/// Pure, deterministic layout resolver mapping a ``DashboardDocument`` onto regular 12-column rows
/// or compact single-widget rows while keeping every widget's ``DashboardWidgetPosition`` stable.
public enum DashboardLayoutResolver: Sendable {
    /// Fixed number of columns in every regular-width row (`12`).
    public static let totalColumns: Int = DashboardDocument.rowColumns

    /// Resolves all visible sections and rows for `document`.
    ///
    /// - Parameters:
    ///   - document: Decoded dashboard document to lay out.
    ///   - widthMode: `.regular` (12-column rows) or `.compact` (one full-width widget per row).
    ///   - isSectionExpanded: Closure determining whether a section is currently expanded.
    ///     Collapsed sections retain their header and `widgetCount` with zero rendered rows.
    ///   - visibleSectionIDs: Optional Glance section allowlist; when non-nil, only sections whose
    ///     `id` appears in this set are emitted, preserving document order.
    public static func resolve(
        document: DashboardDocument,
        widthMode: DashboardLayoutWidthMode,
        isSectionExpanded: (DashboardSection) -> Bool,
        visibleSectionIDs: Set<String>? = nil
    ) -> DashboardResolvedBoardLayout {
        var resolvedSections: [DashboardResolvedSection] = []
        resolvedSections.reserveCapacity(document.sections.count)

        for (sectionIndex, section) in document.sections.enumerated() {
            if let visibleSectionIDs, !visibleSectionIDs.contains(section.id) {
                continue
            }

            let widgetCount = section.rows.reduce(0) { $0 + $1.widgets.count }
            let expanded = isSectionExpanded(section)
            let rows = expanded ? resolveRows(for: section, widthMode: widthMode) : []

            resolvedSections.append(
                DashboardResolvedSection(
                    section: section,
                    sectionIndex: sectionIndex,
                    isExpanded: expanded,
                    widgetCount: widgetCount,
                    rows: rows
                )
            )
        }

        return DashboardResolvedBoardLayout(
            widthMode: widthMode,
            sections: resolvedSections
        )
    }

    /// Resolves all visual rows inside `section` for the requested `widthMode`.
    public static func resolveRows(
        for section: DashboardSection,
        widthMode: DashboardLayoutWidthMode
    ) -> [DashboardResolvedRow] {
        switch widthMode {
        case .regular:
            return resolveRegularRows(for: section)
        case .compact:
            return resolveCompactRows(for: section)
        }
    }

    private static func resolveRegularRows(for section: DashboardSection) -> [DashboardResolvedRow] {
        var result: [DashboardResolvedRow] = []

        for (rowIndex, row) in section.rows.enumerated() {
            guard !row.widgets.isEmpty else {
                continue
            }

            let chunks = partitionIntoFittingChunks(row.widgets)
            for (chunkIndex, chunk) in chunks.enumerated() {
                let rowID =
                    chunks.count == 1
                    ? "\(section.id):row:\(rowIndex)"
                    : "\(section.id):row:\(rowIndex):part:\(chunkIndex)"
                let resolved = resolveSingleRegularRow(
                    widgets: chunk,
                    rowID: rowID,
                    sourceRowIndex: rowIndex,
                    height: row.height
                )
                result.append(resolved)
            }
        }

        return result
    }

    private static func resolveCompactRows(for section: DashboardSection) -> [DashboardResolvedRow] {
        var result: [DashboardResolvedRow] = []

        for (rowIndex, row) in section.rows.enumerated() {
            for widget in row.widgets {
                let slot = DashboardResolvedWidgetSlot(
                    widget: widget,
                    columnStart: 0,
                    columnSpan: totalColumns
                )
                let compactRowID =
                    "\(section.id):compact:\(widget.position.rowIndex):\(widget.position.widgetIndex)"
                result.append(
                    DashboardResolvedRow(
                        id: compactRowID,
                        sourceRowIndex: rowIndex,
                        height: row.height,
                        slots: [slot],
                        trailingEmptyColumns: 0
                    )
                )
            }
        }

        return result
    }

    /// Splits a row into chunks that each fit cleanly within 12 columns.
    /// Valid server/CLI documents always produce a single chunk; corrupt unvalidated local
    /// documents wrap cleanly rather than collapsing widgets to zero width.
    private static func partitionIntoFittingChunks(_ widgets: [DashboardWidget]) -> [[DashboardWidget]] {
        var chunks: [[DashboardWidget]] = []
        var currentChunk: [DashboardWidget] = []
        var explicitSum = 0
        var unspecifiedCount = 0

        for widget in widgets {
            let normalizedSpan = normalizedExplicitSpan(widget.span)
            let nextExplicitSum = explicitSum + (normalizedSpan ?? 0)
            let nextUnspecifiedCount = unspecifiedCount + (normalizedSpan == nil ? 1 : 0)
            let fitsCurrent =
                nextExplicitSum <= totalColumns
                && (nextUnspecifiedCount == 0 || (totalColumns - nextExplicitSum) >= nextUnspecifiedCount)

            if !currentChunk.isEmpty && !fitsCurrent {
                chunks.append(currentChunk)
                currentChunk = [widget]
                explicitSum = normalizedSpan ?? 0
                unspecifiedCount = normalizedSpan == nil ? 1 : 0
            } else {
                currentChunk.append(widget)
                explicitSum = nextExplicitSum
                unspecifiedCount = nextUnspecifiedCount
            }
        }

        if !currentChunk.isEmpty {
            chunks.append(currentChunk)
        }
        return chunks
    }

    private static func resolveSingleRegularRow(
        widgets: [DashboardWidget],
        rowID: String,
        sourceRowIndex: Int,
        height: DashboardRowHeight
    ) -> DashboardResolvedRow {
        let normalizedSpans = widgets.map { normalizedExplicitSpan($0.span) }
        let explicitSum = normalizedSpans.compactMap { $0 }.reduce(0, +)
        let unspecifiedCount = normalizedSpans.filter { $0 == nil }.count

        let remainingColumns = max(0, totalColumns - explicitSum)
        let baseShare = unspecifiedCount > 0 ? remainingColumns / unspecifiedCount : 0
        let remainder = unspecifiedCount > 0 ? remainingColumns % unspecifiedCount : 0

        var slots: [DashboardResolvedWidgetSlot] = []
        slots.reserveCapacity(widgets.count)

        var currentColumn = 0
        var unspecifiedIndex = 0
        for (index, widget) in widgets.enumerated() {
            let assignedSpan: Int
            if let explicit = normalizedSpans[index] {
                assignedSpan = explicit
            } else {
                let extra = unspecifiedIndex < remainder ? 1 : 0
                assignedSpan = max(1, baseShare + extra)
                unspecifiedIndex += 1
            }

            slots.append(
                DashboardResolvedWidgetSlot(
                    widget: widget,
                    columnStart: currentColumn,
                    columnSpan: assignedSpan
                )
            )
            currentColumn += assignedSpan
        }

        let trailingEmptyColumns = max(0, totalColumns - currentColumn)
        return DashboardResolvedRow(
            id: rowID,
            sourceRowIndex: sourceRowIndex,
            height: height,
            slots: slots,
            trailingEmptyColumns: trailingEmptyColumns
        )
    }

    private static func normalizedExplicitSpan(_ rawSpan: Int?) -> Int? {
        guard let rawSpan, rawSpan > 0 else {
            return nil
        }
        return min(rawSpan, totalColumns)
    }
}
