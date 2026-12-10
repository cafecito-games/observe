// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import ObserveUI
import SwiftUI

/// Role of a subview placed inside ``DashboardEditRowGridLayout``.
public enum DashboardEditRowElementRole: Sendable, Hashable {
    case widget(columnStart: Int, columnSpan: Int)
    case divider(afterColumn: Int)
    case insertionCaret(atColumn: Int)
}

internal struct DashboardEditRowElementRoleKey: LayoutValueKey {
    static let defaultValue: DashboardEditRowElementRole = .widget(
        columnStart: 0,
        columnSpan: DashboardLayoutTokens.columnCount
    )
}

extension View {
    internal func dashboardEditRowRole(_ role: DashboardEditRowElementRole) -> some View {
        layoutValue(key: DashboardEditRowElementRoleKey.self, value: role)
    }
}

/// Pure geometric calculator for edit-mode 12-column rows supporting left-to-right and
/// right-to-left layouts, restrained visible dividers with at least 44pt accessible hit targets,
/// and line-only in-row insertion carets.
public struct DashboardEditRowFrameGeometry: Sendable, Hashable {
    public let containerWidth: CGFloat
    public let columnCount: Int
    public let columnSpacing: CGFloat
    public let layoutDirection: LayoutDirection
    public let minimumDividerHitWidth: CGFloat
    public let insertionCaretHitWidth: CGFloat

    public init(
        containerWidth: CGFloat,
        columnCount: Int = DashboardLayoutTokens.columnCount,
        columnSpacing: CGFloat = DashboardLayoutTokens.columnSpacing,
        layoutDirection: LayoutDirection = .leftToRight,
        minimumDividerHitWidth: CGFloat = DashboardLayoutTokens.minimumTouchTarget,
        insertionCaretHitWidth: CGFloat = 28
    ) {
        self.containerWidth = max(0, containerWidth)
        self.columnCount = max(1, columnCount)
        self.columnSpacing = max(0, columnSpacing)
        self.layoutDirection = layoutDirection
        self.minimumDividerHitWidth = max(DashboardLayoutTokens.minimumTouchTarget, minimumDividerHitWidth)
        self.insertionCaretHitWidth = max(16, insertionCaretHitWidth)
    }

    public var singleColumnWidth: CGFloat {
        let totalSpacing = CGFloat(max(0, columnCount - 1)) * columnSpacing
        return max(0, (containerWidth - totalSpacing) / CGFloat(columnCount))
    }

    public var columnPitch: CGFloat {
        singleColumnWidth + columnSpacing
    }

    /// Physical horizontal frame for a widget slot spanning `columnSpan` columns from `columnStart`,
    /// mirrored cleanly in right-to-left layouts.
    public func widgetFrame(columnStart: Int, columnSpan: Int, height: CGFloat) -> CGRect {
        let clampedStart = min(max(0, columnStart), columnCount)
        let clampedSpan = min(max(0, columnSpan), columnCount - clampedStart)
        let width: CGFloat =
            clampedSpan > 0
            ? CGFloat(clampedSpan) * singleColumnWidth + CGFloat(clampedSpan - 1) * columnSpacing
            : 0
        let logicalX = CGFloat(clampedStart) * columnPitch
        let physicalX =
            layoutDirection == .rightToLeft ? max(0, containerWidth - logicalX - width) : logicalX
        return CGRect(x: physicalX, y: 0, width: width, height: max(0, height))
    }

    /// Physical frame for a divider centered in the gutter after `afterColumn` (`1..<columnCount`),
    /// always preserving at least `minimumDividerHitWidth` (>= 44pt) for accessible touch targeting.
    public func dividerFrame(afterColumn: Int, height: CGFloat) -> CGRect {
        let clampedColumn = min(max(1, afterColumn), max(1, columnCount - 1))
        let logicalCenterX =
            CGFloat(clampedColumn) * singleColumnWidth
            + CGFloat(clampedColumn - 1) * columnSpacing
            + columnSpacing / 2
        let physicalCenterX =
            layoutDirection == .rightToLeft ? containerWidth - logicalCenterX : logicalCenterX
        let width = minimumDividerHitWidth
        return CGRect(
            x: physicalCenterX - width / 2,
            y: 0,
            width: width,
            height: max(DashboardLayoutTokens.minimumTouchTarget, height)
        )
    }

    /// Physical frame for an in-row vertical insertion caret at column boundary `atColumn`
    /// (`0...columnCount`).
    public func insertionCaretFrame(atColumn: Int, height: CGFloat) -> CGRect {
        let clampedColumn = min(max(0, atColumn), columnCount)
        let logicalCenterX: CGFloat
        if clampedColumn == 0 {
            logicalCenterX = 0
        } else if clampedColumn == columnCount {
            logicalCenterX = containerWidth
        } else {
            logicalCenterX =
                CGFloat(clampedColumn) * singleColumnWidth
                + CGFloat(clampedColumn - 1) * columnSpacing
                + columnSpacing / 2
        }
        let physicalCenterX =
            layoutDirection == .rightToLeft ? containerWidth - logicalCenterX : logicalCenterX
        return CGRect(
            x: physicalCenterX - insertionCaretHitWidth / 2,
            y: 0,
            width: insertionCaretHitWidth,
            height: max(DashboardLayoutTokens.minimumTouchTarget, height)
        )
    }
}

/// Custom 12-column SwiftUI `Layout` for edit-mode rows placing widgets, accessible divider hit
/// targets, and line-only vertical insertion carets while supporting RTL and Dynamic Type growth.
internal struct DashboardEditRowGridLayout: Layout {
    let columnCount: Int
    let columnSpacing: CGFloat
    let minimumRowHeight: CGFloat
    let layoutDirection: LayoutDirection

    init(
        columnCount: Int = DashboardLayoutTokens.columnCount,
        columnSpacing: CGFloat = DashboardLayoutTokens.columnSpacing,
        minimumRowHeight: CGFloat,
        layoutDirection: LayoutDirection
    ) {
        self.columnCount = max(1, columnCount)
        self.columnSpacing = max(0, columnSpacing)
        self.minimumRowHeight = max(0, minimumRowHeight)
        self.layoutDirection = layoutDirection
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        let totalWidth = max(0, proposal.width ?? 0)
        guard !subviews.isEmpty else {
            return CGSize(width: totalWidth, height: 0)
        }

        let geometry = DashboardEditRowFrameGeometry(
            containerWidth: totalWidth,
            columnCount: columnCount,
            columnSpacing: columnSpacing,
            layoutDirection: layoutDirection
        )

        var maxHeight = minimumRowHeight
        for subview in subviews {
            guard case .widget(let columnStart, let columnSpan) = subview[DashboardEditRowElementRoleKey.self]
            else {
                continue
            }
            let frame = geometry.widgetFrame(
                columnStart: columnStart,
                columnSpan: columnSpan,
                height: 0
            )
            let measured = subview.sizeThatFits(ProposedViewSize(width: frame.width, height: nil))
            if measured.height > maxHeight {
                maxHeight = measured.height
            }
        }
        return CGSize(width: totalWidth, height: maxHeight)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        guard !subviews.isEmpty else { return }

        let geometry = DashboardEditRowFrameGeometry(
            containerWidth: bounds.width,
            columnCount: columnCount,
            columnSpacing: columnSpacing,
            layoutDirection: layoutDirection
        )

        for subview in subviews {
            let role = subview[DashboardEditRowElementRoleKey.self]
            let frame: CGRect
            switch role {
            case .widget(let columnStart, let columnSpan):
                frame = geometry.widgetFrame(
                    columnStart: columnStart,
                    columnSpan: columnSpan,
                    height: bounds.height
                )
            case .divider(let afterColumn):
                frame = geometry.dividerFrame(afterColumn: afterColumn, height: bounds.height)
            case .insertionCaret(let atColumn):
                frame = geometry.insertionCaretFrame(atColumn: atColumn, height: bounds.height)
            }

            subview.place(
                at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: frame.width, height: frame.height)
            )
        }
    }
}
