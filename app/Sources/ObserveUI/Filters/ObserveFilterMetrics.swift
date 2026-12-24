// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import SwiftUI

/// Centralized layout, sizing, and focus tokens shared across Observe telemetry filter primitives.
public enum ObserveFilterMetrics: Sendable {
    #if os(macOS)
        /// Minimum interactive pointer hit target dimension (pointer hit target; macOS regular control height).
        public static let minimumTouchTarget: CGFloat = 28
    #else
        /// Minimum accessible touch target dimension (44×44 pt per Apple HIG).
        public static let minimumTouchTarget: CGFloat = 44
    #endif

    /// Default horizontal spacing between adjacent chips in a filter chip rail.
    public static let chipSpacing: CGFloat = ObserveSpacing.xs + ObserveSpacing.xxs

    /// Default horizontal pill padding inside filter chips.
    public static let chipHorizontalPadding: CGFloat = ObserveSpacing.sm + ObserveSpacing.xxs

    /// Default vertical pill padding inside filter chips.
    public static let chipVerticalPadding: CGFloat = ObserveSpacing.xs + 1

    /// Default vertical padding inside telemetry search fields.
    public static let searchFieldVerticalPadding: CGFloat = ObserveSpacing.sm

    /// Standard 1 pt border width under default contrast.
    public static let standardBorderWidth: CGFloat = 1

    /// Elevated border width under increased contrast.
    public static let increasedContrastBorderWidth: CGFloat = 1.5

    /// High-visibility stroke width for keyboard and input focus rings.
    public static let focusStrokeWidth: CGFloat = 2

    /// Standard checkmark badge box size at default Dynamic Type.
    public static let checkmarkBadgeSize: CGFloat = 22

    /// Visual opacity applied to disabled filter controls.
    public static let disabledOpacity: Double = 0.55

    /// Returns the border width appropriate for the active accessibility contrast setting.
    public static func borderWidth(for contrast: ColorSchemeContrast) -> CGFloat {
        contrast == .increased ? increasedContrastBorderWidth : standardBorderWidth
    }
}

/// Semantic visual tone for filter chips and chip labels.
public enum ObserveFilterChipTone: Sendable, Hashable {
    /// Default neutral chip presentation.
    case neutral
    /// Accent presentation for active or promoted filters.
    case accent
    /// Semantic severity presentation (`critical`, `warning`, `healthy`, or `neutral`).
    case severity(ObserveSeverity)
}

/// Visual presentation style for a clear-filters action inside a filter chip rail.
public enum ObserveFilterClearStyle: Sendable, Hashable {
    /// Inline accent text action (used in Logs and Traces filter rails).
    case inlineText
    /// Recessed capsule action with leading dismiss glyph (used in Issues filter bar).
    case capsule
}

/// Trailing accessory indicator rendered by `ObserveFilterRow`.
public enum ObserveFilterRowAccessory: Sendable, Hashable {
    /// No trailing indicator.
    case none
    /// Selection checkmark reflecting `isSelected` state.
    case checkmark(isSelected: Bool)
    /// Navigation disclosure chevron (`chevron.right`).
    case disclosure
    /// Accent add-filter icon (`plus`).
    case add
}

/// Resolved visual tokens for `ObserveFilterRow`, exposed for deterministic testing.
public struct ObserveFilterRowStyle: Sendable, Hashable {
    public let titleColor: Color
    public let valueColor: Color
    public let subtitleColor: Color
    public let countColor: Color
    public let accessoryColor: Color

    public init(
        titleColor: Color,
        valueColor: Color,
        subtitleColor: Color,
        countColor: Color,
        accessoryColor: Color
    ) {
        self.titleColor = titleColor
        self.valueColor = valueColor
        self.subtitleColor = subtitleColor
        self.countColor = countColor
        self.accessoryColor = accessoryColor
    }
}

/// Internal diagnostic hook allowing unit tests to verify fail-closed debug assertions
/// without terminating the test process.
@MainActor
internal enum ObserveFilterDiagnostics {
    internal static var onAssertionFailure: (@MainActor (String) -> Void)?

    internal static func reportFailure(_ message: String) {
        if let onAssertionFailure {
            onAssertionFailure(message)
            return
        }
        #if DEBUG
            assertionFailure(message)
        #endif
    }
}

@MainActor
internal struct FilterAccessibilityHintModifier: ViewModifier {
    internal let hint: String?

    internal func body(content: Content) -> some View {
        if let hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            content.accessibilityHint(hint)
        } else {
            content
        }
    }
}

@MainActor
internal struct FilterAccessibilityValueModifier: ViewModifier {
    internal let value: String?

    internal func body(content: Content) -> some View {
        if let value, !value.isEmpty {
            content.accessibilityValue(value)
        } else {
            content
        }
    }
}
