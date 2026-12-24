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
