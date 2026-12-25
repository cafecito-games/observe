// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import ObserveKit
import SwiftUI

/// Presentation scale applied across dashboard cards and rows so Glance mode can reuse
/// the viewer layout and widget renderers without maintaining a second view hierarchy.
public enum DashboardPresentationMode: String, Sendable, Hashable, CaseIterable {
    /// Standard interactive read-only viewer chrome and typography scale.
    case viewer
    /// Wall-readable chromeless Glance display scale.
    case glance
}

private struct DashboardPresentationModeKey: EnvironmentKey {
    static let defaultValue: DashboardPresentationMode = .viewer
}

extension EnvironmentValues {
    /// Active dashboard presentation mode (`viewer` by default; `glance` for wall display).
    public var dashboardPresentationMode: DashboardPresentationMode {
        get { self[DashboardPresentationModeKey.self] }
        set { self[DashboardPresentationModeKey.self] = newValue }
    }
}

/// Centralized layout and sizing tokens for responsive dashboard grids and cards.
public enum DashboardLayoutTokens: Sendable {
    /// Fixed 12-column grid matching the canonical dashboard document contract.
    public static let columnCount: Int = DashboardDocument.rowColumns

    /// Horizontal gutter between adjacent widget cards in a regular-width row.
    public static let columnSpacing: CGFloat = ObserveSpacing.md

    /// Vertical spacing between adjacent rows within a dashboard section.
    public static let rowSpacing: CGFloat = ObserveSpacing.md

    /// Vertical spacing between consecutive dashboard sections.
    public static let sectionSpacing: CGFloat = ObserveSpacing.xl

    #if os(macOS)
        /// Minimum interactive pointer hit target dimension (pointer hit target; macOS regular control height).
        public static let minimumTouchTarget: CGFloat = 28
    #else
        /// Minimum accessible touch target dimension (44×44 pt per Apple HIG).
        public static let minimumTouchTarget: CGFloat = 44
    #endif

    /// Named row minimum heights for standard interactive viewer presentation.
    public static let compactRowMinimumHeight: CGFloat = 128
    public static let mediumRowMinimumHeight: CGFloat = 216
    public static let tallRowMinimumHeight: CGFloat = 304

    /// Named row minimum heights for wall-readable Glance presentation.
    public static let glanceCompactRowMinimumHeight: CGFloat = 184
    public static let glanceMediumRowMinimumHeight: CGFloat = 280
    public static let glanceTallRowMinimumHeight: CGFloat = 380

    // MARK: Alert Widget Responsive Thresholds

    // Derived from the widest uppercase status tile label ("PENDING" + status icon + horizontal
    // tile padding) at each platform's `ObserveTypography.microLabel` size, multiplied by 3 tiles
    // plus 2 `ObserveSpacing.sm` inter-tile gaps.

    /// Minimum content width (inside card padding) for `alert_status` regular labelled tiles on macOS.
    public static let alertStatusRegularMinWidthMacOS: CGFloat = 280
    /// Minimum content width (inside card padding) for `alert_status` compact icon+count tiles on macOS.
    public static let alertStatusCompactMinWidthMacOS: CGFloat = 168

    /// Minimum content width (inside card padding) for `alert_status` regular labelled tiles on iOS/iPadOS.
    public static let alertStatusRegularMinWidthIOS: CGFloat = 300
    /// Minimum content width (inside card padding) for `alert_status` compact icon+count tiles on iOS/iPadOS.
    public static let alertStatusCompactMinWidthIOS: CGFloat = 180

    /// Minimum content width (inside card padding) for `alert_list` regular row layout.
    public static let alertListRegularMinWidth: CGFloat = 340

    /// Minimum row height for stacked `alert_status` rows on macOS.
    public static let alertStatusStackedRowMinHeightMacOS: CGFloat = 28
    /// Minimum row height for stacked `alert_status` rows on iOS/iPadOS.
    public static let alertStatusStackedRowMinHeightIOS: CGFloat = 36

    /// Minimum width reserved for a widget card title beside a header status badge before
    /// ``DashboardWidgetCardShell`` falls back to stacking the badge above a full-width title.
    public static let cardHeaderTitleMinWidth: CGFloat = 96

    /// Minimum content width required for stacked `alert_status` rows to display a single-line
    /// label beside the icon and count before dropping to icon + count only.
    public static let alertStatusStackedLabelMinWidth: CGFloat = 96

    #if os(macOS)
        /// Active platform threshold for `alert_status` regular labelled tiles.
        public static let alertStatusRegularMinWidth: CGFloat = alertStatusRegularMinWidthMacOS
        /// Active platform threshold for `alert_status` compact icon+count tiles.
        public static let alertStatusCompactMinWidth: CGFloat = alertStatusCompactMinWidthMacOS
        /// Active platform minimum row height for stacked `alert_status` rows.
        public static let alertStatusStackedRowMinHeight: CGFloat = alertStatusStackedRowMinHeightMacOS
    #else
        /// Active platform threshold for `alert_status` regular labelled tiles.
        public static let alertStatusRegularMinWidth: CGFloat = alertStatusRegularMinWidthIOS
        /// Active platform threshold for `alert_status` compact icon+count tiles.
        public static let alertStatusCompactMinWidth: CGFloat = alertStatusCompactMinWidthIOS
        /// Active platform minimum row height for stacked `alert_status` rows.
        public static let alertStatusStackedRowMinHeight: CGFloat = alertStatusStackedRowMinHeightIOS
    #endif

    /// Returns the centralized minimum height token for a named row height and presentation mode.
    public static func minimumHeight(
        for rowHeight: DashboardRowHeight,
        mode: DashboardPresentationMode = .viewer
    ) -> CGFloat {
        switch (rowHeight, mode) {
        case (.compact, .viewer):
            return compactRowMinimumHeight
        case (.medium, .viewer):
            return mediumRowMinimumHeight
        case (.tall, .viewer):
            return tallRowMinimumHeight
        case (.compact, .glance):
            return glanceCompactRowMinimumHeight
        case (.medium, .glance):
            return glanceMediumRowMinimumHeight
        case (.tall, .glance):
            return glanceTallRowMinimumHeight
        }
    }

    /// Returns the internal card padding for the active presentation mode.
    public static func cardPadding(for mode: DashboardPresentationMode = .viewer) -> CGFloat {
        switch mode {
        case .viewer:
            return ObserveSpacing.md
        case .glance:
            return DashboardGlanceTokens.cardPadding
        }
    }

    /// Returns horizontal column spacing for the active presentation mode.
    public static func columnSpacing(for mode: DashboardPresentationMode = .viewer) -> CGFloat {
        switch mode {
        case .viewer:
            return columnSpacing
        case .glance:
            return DashboardGlanceTokens.columnSpacing
        }
    }

    /// Returns vertical row spacing for the active presentation mode.
    public static func rowSpacing(for mode: DashboardPresentationMode = .viewer) -> CGFloat {
        switch mode {
        case .viewer:
            return rowSpacing
        case .glance:
            return DashboardGlanceTokens.rowSpacing
        }
    }

    /// Returns vertical section spacing for the active presentation mode.
    public static func sectionSpacing(for mode: DashboardPresentationMode = .viewer) -> CGFloat {
        switch mode {
        case .viewer:
            return sectionSpacing
        case .glance:
            return DashboardGlanceTokens.sectionSpacing
        }
    }
}

/// Visual provenance badge displaying `BUILT-IN`, `LOCAL`, or `PUB` with semantic contrast
/// and explicit VoiceOver labeling independent of color.
@MainActor
public struct DashboardSourceBadge: View {
    public let source: DashboardSource

    public init(source: DashboardSource) {
        self.source = source
    }

    public var badgeText: String {
        switch source {
        case .builtIn:
            return "BUILT-IN"
        case .local:
            return "LOCAL"
        case .published:
            return "PUB"
        }
    }

    public var spokenLabel: String {
        switch source {
        case .builtIn:
            return "Built-in dashboard"
        case .local:
            return "Local dashboard"
        case .published:
            return "Published dashboard"
        }
    }

    public var body: some View {
        Text(badgeText)
            .font(ObserveTypography.microLabel)
            .tracking(ObserveTypography.sectionHeaderTracking)
            .foregroundStyle(foregroundColor)
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(backgroundColor)
            .overlay(
                Capsule()
                    .stroke(borderColor, lineWidth: 1)
            )
            .clipShape(Capsule())
            .accessibilityLabel(spokenLabel)
    }

    private var foregroundColor: Color {
        switch source {
        case .builtIn:
            return ObserveColors.textSecondary
        case .local:
            return ObserveColors.accentText
        case .published:
            return ObserveColors.severityHealthy
        }
    }

    private var backgroundColor: Color {
        switch source {
        case .builtIn:
            return ObserveColors.surfaceControl
        case .local:
            return ObserveColors.accentSurface
        case .published:
            return ObserveColors.severityHealthySurface
        }
    }

    private var borderColor: Color {
        switch source {
        case .builtIn:
            return ObserveColors.borderDefault
        case .local:
            return ObserveColors.accentBorder
        case .published:
            return ObserveColors.severityHealthyBorder
        }
    }
}
