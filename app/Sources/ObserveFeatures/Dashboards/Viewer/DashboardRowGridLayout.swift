// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import ObserveUI
import SwiftUI

/// Layout value carrying a widget slot's 12-column `(columnStart, columnSpan)` placement
/// into ``DashboardRowGridLayout``.
internal struct DashboardSlotPlacement: Sendable, Hashable {
    let columnStart: Int
    let columnSpan: Int

    static let fullWidth = DashboardSlotPlacement(
        columnStart: 0,
        columnSpan: DashboardLayoutTokens.columnCount
    )
}

internal struct DashboardSlotPlacementKey: LayoutValueKey {
    static let defaultValue: DashboardSlotPlacement = .fullWidth
}

extension View {
    internal func dashboardSlotPlacement(columnStart: Int, columnSpan: Int) -> some View {
        layoutValue(
            key: DashboardSlotPlacementKey.self,
            value: DashboardSlotPlacement(columnStart: columnStart, columnSpan: columnSpan)
        )
    }
}

/// Custom SwiftUI `Layout` rendering one regular-width dashboard row across 12 columns.
///
/// Uses ``DashboardRowColumnGeometry`` to position each widget at its exact explicit/shared column
/// width, leaves trailing space untouched on under-filled explicit rows, enforces a uniform height
/// across all cards in the row, and grows cleanly with Dynamic Type without clipping or
/// `GeometryReader` inside a vertical `ScrollView`.
internal struct DashboardRowGridLayout: Layout {
    let columnCount: Int
    let columnSpacing: CGFloat
    let minimumRowHeight: CGFloat

    init(
        columnCount: Int = DashboardLayoutTokens.columnCount,
        columnSpacing: CGFloat = DashboardLayoutTokens.columnSpacing,
        minimumRowHeight: CGFloat
    ) {
        self.columnCount = max(1, columnCount)
        self.columnSpacing = max(0, columnSpacing)
        self.minimumRowHeight = max(0, minimumRowHeight)
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        guard !subviews.isEmpty else {
            return CGSize(width: proposal.width ?? 0, height: 0)
        }

        let totalWidth = max(0, proposal.width ?? 0)
        let geometry = DashboardRowColumnGeometry(
            containerWidth: totalWidth,
            columnCount: columnCount,
            columnSpacing: columnSpacing
        )

        var maxSubviewHeight = minimumRowHeight
        for subview in subviews {
            let placement = subview[DashboardSlotPlacementKey.self]
            let slotWidth = geometry.width(forSpan: placement.columnSpan)
            let measured = subview.sizeThatFits(
                ProposedViewSize(width: slotWidth, height: nil)
            )
            if measured.height > maxSubviewHeight {
                maxSubviewHeight = measured.height
            }
        }

        return CGSize(width: totalWidth, height: maxSubviewHeight)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        guard !subviews.isEmpty else {
            return
        }

        let geometry = DashboardRowColumnGeometry(
            containerWidth: bounds.width,
            columnCount: columnCount,
            columnSpacing: columnSpacing
        )

        for subview in subviews {
            let placement = subview[DashboardSlotPlacementKey.self]
            let frame = geometry.frame(
                columnStart: placement.columnStart,
                columnSpan: placement.columnSpan,
                height: bounds.height
            )
            subview.place(
                at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: frame.width, height: bounds.height)
            )
        }
    }
}

/// Wrapping horizontal flow layout used for header actions and template variable pickers so
/// controls wrap cleanly across narrow widths and large Dynamic Type sizes without nested scrolling.
internal struct DashboardFlowLayout: Layout {
    let horizontalSpacing: CGFloat
    let verticalSpacing: CGFloat

    init(
        horizontalSpacing: CGFloat = ObserveSpacing.sm,
        verticalSpacing: CGFloat = ObserveSpacing.sm
    ) {
        self.horizontalSpacing = max(0, horizontalSpacing)
        self.verticalSpacing = max(0, verticalSpacing)
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        let arrangement = arrange(subviews: subviews, maxWidth: maxWidth)
        return arrangement.totalSize
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        let arrangement = arrange(subviews: subviews, maxWidth: bounds.width)
        for (subview, frame) in zip(subviews, arrangement.frames) {
            subview.place(
                at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: frame.width, height: frame.height)
            )
        }
    }

    private func arrange(
        subviews: Subviews,
        maxWidth: CGFloat
    ) -> (frames: [CGRect], totalSize: CGSize) {
        let constrainedWidth = maxWidth.isFinite ? max(0, maxWidth) : CGFloat.greatestFiniteMagnitude
        var frames: [CGRect] = []
        frames.reserveCapacity(subviews.count)

        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var lineHeight: CGFloat = 0
        var widestLine: CGFloat = 0

        for subview in subviews {
            let measured = subview.sizeThatFits(
                ProposedViewSize(width: constrainedWidth, height: nil)
            )
            let itemWidth = min(measured.width, constrainedWidth)
            let itemHeight = measured.height

            if currentX > 0 && currentX + itemWidth > constrainedWidth {
                widestLine = max(widestLine, currentX - horizontalSpacing)
                currentX = 0
                currentY += lineHeight + verticalSpacing
                lineHeight = 0
            }

            frames.append(CGRect(x: currentX, y: currentY, width: itemWidth, height: itemHeight))
            currentX += itemWidth + horizontalSpacing
            lineHeight = max(lineHeight, itemHeight)
        }

        if currentX > 0 {
            widestLine = max(widestLine, currentX - horizontalSpacing)
        }

        let resolvedWidth = maxWidth.isFinite ? maxWidth : widestLine
        let resolvedHeight = subviews.isEmpty ? 0 : currentY + lineHeight
        return (frames, CGSize(width: resolvedWidth, height: resolvedHeight))
    }
}
