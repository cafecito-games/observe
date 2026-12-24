// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Semantic severity states used across alerts, issues, logs, and charts.
public enum ObserveSeverity: String, Sendable, CaseIterable, Hashable {
    case critical
    case warning
    case healthy
    case neutral

    /// Primary foreground and stroke color for this severity.
    public var color: Color {
        switch self {
        case .critical:
            return .severityCritical
        case .warning:
            return .severityWarning
        case .healthy:
            return .severityHealthy
        case .neutral:
            return .severityNeutral
        }
    }

    /// Tinted background surface color for banners, chips, and badges of this severity.
    public var surfaceColor: Color {
        switch self {
        case .critical:
            return .severityCriticalSurface
        case .warning:
            return .severityWarningSurface
        case .healthy:
            return .severityHealthySurface
        case .neutral:
            return .observeSurfaceCard
        }
    }

    /// Border color paired with `surfaceColor` for banners and chips of this severity.
    public var borderColor: Color {
        switch self {
        case .critical:
            return .severityCriticalBorder
        case .warning:
            return .severityWarningBorder
        case .healthy:
            return .severityHealthyBorder
        case .neutral:
            return .observeBorderDefault
        }
    }

    /// Concise VoiceOver label describing the severity state.
    public var accessibilityLabel: String {
        switch self {
        case .critical:
            return "Critical"
        case .warning:
            return "Warning"
        case .healthy:
            return "Healthy"
        case .neutral:
            return "Neutral"
        }
    }
}

/// Dynamic semantic color tokens that adapt automatically to light and dark appearances.
public enum ObserveColors: Sendable {
    // MARK: Surfaces
    public static let backgroundPrimary = dynamicColor(name: "backgroundPrimary", \.backgroundPrimary)
    public static let backgroundSecondary = dynamicColor(name: "backgroundSecondary", \.backgroundSecondary)
    public static let surfaceRecessed = dynamicColor(name: "surfaceRecessed", \.surfaceRecessed)
    public static let surfaceCard = dynamicColor(name: "surfaceCard", \.surfaceCard)
    public static let surfaceElevated = dynamicColor(name: "surfaceElevated", \.surfaceElevated)
    public static let surfaceControl = dynamicColor(name: "surfaceControl", \.surfaceControl)
    public static let surfaceSelected = dynamicColor(name: "surfaceSelected", \.surfaceSelected)
    public static let surfaceTrack = dynamicColor(name: "surfaceTrack", \.surfaceTrack)

    // MARK: Borders and Separators
    public static let borderSubtle = dynamicColor(name: "borderSubtle", \.borderSubtle)
    public static let borderDefault = dynamicColor(name: "borderDefault", \.borderDefault)
    public static let borderStrong = dynamicColor(name: "borderStrong", \.borderStrong)

    // MARK: Text
    public static let textPrimary = dynamicColor(name: "textPrimary", \.textPrimary)
    public static let textSecondary = dynamicColor(name: "textSecondary", \.textSecondary)
    public static let textTertiary = dynamicColor(name: "textTertiary", \.textTertiary)
    public static let textMuted = dynamicColor(name: "textMuted", \.textMuted)
    public static let textOnAccent = dynamicColor(name: "textOnAccent", \.textOnAccent)

    // MARK: Accent and Interactive
    public static let accent = dynamicColor(name: "accent", \.accent)
    public static let accentText = dynamicColor(name: "accentText", \.accentText)
    public static let accentSurface = dynamicColor(name: "accentSurface", \.accentSurface)
    public static let accentBorder = dynamicColor(name: "accentBorder", \.accentBorder)

    // MARK: Severity
    public static let severityCritical = dynamicColor(name: "severityCritical", \.severityCritical)
    public static let severityCriticalSurface = dynamicColor(name: "severityCriticalSurface", \.severityCriticalSurface)
    public static let severityCriticalBorder = dynamicColor(name: "severityCriticalBorder", \.severityCriticalBorder)

    public static let severityWarning = dynamicColor(name: "severityWarning", \.severityWarning)
    public static let severityWarningSurface = dynamicColor(name: "severityWarningSurface", \.severityWarningSurface)
    public static let severityWarningBorder = dynamicColor(name: "severityWarningBorder", \.severityWarningBorder)

    public static let severityHealthy = dynamicColor(name: "severityHealthy", \.severityHealthy)
    public static let severityHealthySurface = dynamicColor(name: "severityHealthySurface", \.severityHealthySurface)
    public static let severityHealthyBorder = dynamicColor(name: "severityHealthyBorder", \.severityHealthyBorder)

    public static let severityNeutral = dynamicColor(name: "severityNeutral", \.severityNeutral)

    // MARK: Charts
    public static let chartGrid = dynamicColor(name: "chartGrid", \.chartGrid)
    public static let chartThresholdRule = dynamicColor(name: "chartThresholdRule", \.chartThresholdRule)
    public static let chartNeutralBar = dynamicColor(name: "chartNeutralBar", \.chartNeutralBar)

    /// The six dynamic series colors for multi-series charts, adapting to light and dark mode.
    public static let chartSeriesPalette: [Color] = (0..<ObserveColorPalette.dark.chartSeries.count).map { index in
        dynamicColor(name: "chartSeries.\(index)") { palette in
            palette.chartSeriesColor(at: index)
        }
    }

    /// Returns the dynamic chart series color for any series index.
    public static func chartSeries(at index: Int) -> Color {
        let count = chartSeriesPalette.count
        let safeIndex = ((index % count) + count) % count
        return chartSeriesPalette[safeIndex]
    }

    private static func dynamicColor(
        name: String,
        _ keyPath: KeyPath<ObserveColorPalette, ObserveRGBColor> & Sendable
    ) -> Color {
        dynamicColor(name: name) { palette in
            palette[keyPath: keyPath]
        }
    }

    private static func dynamicColor(
        name: String,
        _ select: @Sendable (ObserveColorPalette) -> ObserveRGBColor
    ) -> Color {
        ObserveDynamicColor.make(name: name, light: select(.light), dark: select(.dark))
    }
}

extension Color {
    // MARK: Severity
    public static let severityCritical = ObserveColors.severityCritical
    public static let severityCriticalSurface = ObserveColors.severityCriticalSurface
    public static let severityCriticalBorder = ObserveColors.severityCriticalBorder

    public static let severityWarning = ObserveColors.severityWarning
    public static let severityWarningSurface = ObserveColors.severityWarningSurface
    public static let severityWarningBorder = ObserveColors.severityWarningBorder

    public static let severityHealthy = ObserveColors.severityHealthy
    public static let severityHealthySurface = ObserveColors.severityHealthySurface
    public static let severityHealthyBorder = ObserveColors.severityHealthyBorder

    public static let severityNeutral = ObserveColors.severityNeutral

    // MARK: Surfaces
    public static let observeBackground = ObserveColors.backgroundPrimary
    public static let observeBackgroundSecondary = ObserveColors.backgroundSecondary
    public static let observeSurfaceRecessed = ObserveColors.surfaceRecessed
    public static let observeSurfaceCard = ObserveColors.surfaceCard
    public static let observeSurfaceElevated = ObserveColors.surfaceElevated
    public static let observeSurfaceControl = ObserveColors.surfaceControl
    public static let observeSurfaceSelected = ObserveColors.surfaceSelected
    public static let observeSurfaceTrack = ObserveColors.surfaceTrack

    // MARK: Borders
    public static let observeBorderSubtle = ObserveColors.borderSubtle
    public static let observeBorderDefault = ObserveColors.borderDefault
    public static let observeBorderStrong = ObserveColors.borderStrong

    // MARK: Text
    public static let observeTextPrimary = ObserveColors.textPrimary
    public static let observeTextSecondary = ObserveColors.textSecondary
    public static let observeTextTertiary = ObserveColors.textTertiary
    public static let observeTextMuted = ObserveColors.textMuted
    public static let observeTextOnAccent = ObserveColors.textOnAccent

    // MARK: Accent
    public static let observeAccent = ObserveColors.accent
    public static let observeAccentText = ObserveColors.accentText
    public static let observeAccentSurface = ObserveColors.accentSurface
    public static let observeAccentBorder = ObserveColors.accentBorder

    // MARK: Charts
    public static let observeChartGrid = ObserveColors.chartGrid
    public static let observeChartThresholdRule = ObserveColors.chartThresholdRule
    public static let observeChartNeutralBar = ObserveColors.chartNeutralBar

    /// Returns the dynamic chart series color for any series index.
    public static func observeChartSeries(at index: Int) -> Color {
        ObserveColors.chartSeries(at: index)
    }
}
