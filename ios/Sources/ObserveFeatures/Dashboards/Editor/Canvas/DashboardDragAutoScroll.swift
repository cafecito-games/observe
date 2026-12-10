// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

/// Pure edge-proximity auto-scroll direction and step calculator for spring-loaded canvas and
/// palette scrolling during drag gestures.
public enum DashboardDragAutoScrollDirection: Sendable, Hashable {
    case none
    case up(intensity: Double)
    case down(intensity: Double)
}

/// Computes spring-loaded auto-scroll velocity when a pointer drags near top or bottom edges.
public enum DashboardDragAutoScrollCalculator: Sendable {
    public static let defaultEdgeThreshold: CGFloat = 64

    /// Computes normalized scroll direction and intensity (`0...1`) for `pointerY` inside a
    /// viewport of `viewportHeight`.
    public static func evaluate(
        pointerY: CGFloat,
        viewportHeight: CGFloat,
        edgeThreshold: CGFloat = defaultEdgeThreshold
    ) -> DashboardDragAutoScrollDirection {
        guard pointerY.isFinite, viewportHeight.isFinite, edgeThreshold.isFinite else {
            return .none
        }
        guard viewportHeight > 0, edgeThreshold > 0 else {
            return .none
        }
        let clampedThreshold = min(edgeThreshold, viewportHeight / 2)
        guard clampedThreshold > 0 else { return .none }

        if pointerY < clampedThreshold {
            let depth = max(0, min(1, (clampedThreshold - pointerY) / clampedThreshold))
            return depth > 0 ? .up(intensity: Double(depth)) : .none
        }
        let bottomEdgeStart = viewportHeight - clampedThreshold
        if pointerY > bottomEdgeStart {
            let depth = max(0, min(1, (pointerY - bottomEdgeStart) / clampedThreshold))
            return depth > 0 ? .down(intensity: Double(depth)) : .none
        }
        return .none
    }
}
