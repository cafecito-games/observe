// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Horizontal wrapping flow layout used for structured log attribute chips inside expanded rows.
internal struct ObserveFlowLayout: Layout {
    private let horizontalSpacing: CGFloat
    private let verticalSpacing: CGFloat

    internal init(horizontalSpacing: CGFloat = 6, verticalSpacing: CGFloat = 6) {
        self.horizontalSpacing = horizontalSpacing
        self.verticalSpacing = verticalSpacing
    }

    internal func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        let placement = computePlacement(maxWidth: maxWidth, subviews: subviews)
        return placement.size
    }

    internal func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        let placement = computePlacement(maxWidth: bounds.width, subviews: subviews)
        for (index, subview) in subviews.enumerated() where index < placement.origins.count {
            let origin = placement.origins[index]
            subview.place(
                at: CGPoint(x: bounds.minX + origin.x, y: bounds.minY + origin.y),
                proposal: ProposedViewSize(width: bounds.width, height: nil)
            )
        }
    }

    private func computePlacement(
        maxWidth: CGFloat,
        subviews: Subviews
    ) -> (size: CGSize, origins: [CGPoint]) {
        var origins: [CGPoint] = []
        origins.reserveCapacity(subviews.count)

        var cursorX: CGFloat = 0
        var cursorY: CGFloat = 0
        var rowHeight: CGFloat = 0
        var widestRow: CGFloat = 0

        for subview in subviews {
            let measured = subview.sizeThatFits(
                ProposedViewSize(width: maxWidth.isFinite ? maxWidth : nil, height: nil)
            )
            if cursorX > 0 && cursorX + measured.width > maxWidth {
                cursorX = 0
                cursorY += rowHeight + verticalSpacing
                rowHeight = 0
            }

            origins.append(CGPoint(x: cursorX, y: cursorY))
            cursorX += measured.width
            widestRow = max(widestRow, cursorX)
            cursorX += horizontalSpacing
            rowHeight = max(rowHeight, measured.height)
        }

        let totalHeight = origins.isEmpty ? 0 : cursorY + rowHeight
        return (CGSize(width: widestRow, height: totalHeight), origins)
    }
}
