// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if canImport(UIKit)
    import UIKit
#endif

/// Injectable haptic service for dashboard layout editing so column snapping emits at most one
/// light haptic per crossed column and commits normally even when haptic hardware is unavailable.
@MainActor
public protocol DashboardEditHapticFeedback: AnyObject {
    func prepareDividerDrag()
    func emitColumnCrossed()
}

#if canImport(UIKit)
    /// Default UIKit light-impact haptic provider for iPad dashboard editing.
    @MainActor
    public final class UIKitDashboardEditHaptics: DashboardEditHapticFeedback {
        private let generator: UIImpactFeedbackGenerator

        public init(style: UIImpactFeedbackGenerator.FeedbackStyle = .light) {
            self.generator = UIImpactFeedbackGenerator(style: style)
        }

        public func prepareDividerDrag() {
            generator.prepare()
        }

        public func emitColumnCrossed() {
            generator.impactOccurred()
            generator.prepare()
        }
    }
#endif

/// Platform factory resolving the default ``DashboardEditHapticFeedback`` implementation.
///
/// Uses UIKit tactile feedback on iOS/iPadOS and ``NoOpDashboardEditHaptics`` on macOS where
/// pointer-driven resizing intentionally emits no haptic feedback.
@MainActor
public enum SystemDashboardEditHaptics {
    public static func makeDefault() -> any DashboardEditHapticFeedback {
        #if canImport(UIKit)
            return UIKitDashboardEditHaptics()
        #else
            // Reviewed omission: macOS uses pointer editing with no haptic path (issue #510 / spec §3.1).
            return NoOpDashboardEditHaptics()
        #endif
    }
}

/// No-op haptic provider used when haptics are unavailable or suppressed.
@MainActor
public final class NoOpDashboardEditHaptics: DashboardEditHapticFeedback {
    public init() {}

    public func prepareDividerDrag() {}

    public func emitColumnCrossed() {}
}

/// Tracks snapped divider column deltas during an interactive drag and emits at most one light
/// haptic per crossed integer column boundary (never per pointer update and never when clamped).
public struct DashboardDividerHapticTracker: Sendable, Hashable {
    public private(set) var lastAppliedDelta: Int

    public init(initialDelta: Int = 0) {
        self.lastAppliedDelta = initialDelta
    }

    /// Updates the tracked column delta and returns `true` when the snapped column changed
    /// (emitting at most one light haptic per crossed column, never per pointer update and never
    /// when clamped).
    @discardableResult
    public mutating func recordAppliedDelta(_ appliedDelta: Int) -> Bool {
        guard appliedDelta != lastAppliedDelta else {
            return false
        }
        lastAppliedDelta = appliedDelta
        return true
    }
}
