// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveUI

/// Responsive layout mode for the `alert_status` dashboard widget.
public enum DashboardAlertStatusLayoutMode: String, Sendable, Hashable, CaseIterable {
    /// Three side-by-side labelled tiles (`FIRING`, `PENDING`, `HEALTHY`).
    case regular
    /// Three side-by-side icon + count tiles with hover tooltips and full VoiceOver labels.
    case compact
    /// Three stacked full-width rows with icon, title-case label, and right-aligned count.
    case stacked
}

/// Responsive layout mode for the `alert_list` dashboard widget.
public enum DashboardAlertListLayoutMode: String, Sendable, Hashable, CaseIterable {
    /// Single-line rule ID with text status pill, chevron, and inline metadata.
    case regular
    /// Two-line rule ID with icon-only status badge, non-truncating metadata, and dedicated group key line.
    case compact
}

/// Platform family used to resolve platform-specific typography width thresholds.
public enum DashboardAlertLayoutPlatform: String, Sendable, Hashable, CaseIterable {
    case macOS
    case iOS

    public static var current: DashboardAlertLayoutPlatform {
        #if os(macOS)
            return .macOS
        #else
            return .iOS
        #endif
    }
}

/// Pure, unit-tested responsive layout resolver for `alert_status` and `alert_list` widgets.
public enum DashboardAlertWidgetLayout: Sendable {
    /// Resolves the `alert_status` layout mode from widget content width (inside card padding)
    /// and whether an accessibility Dynamic Type size is active.
    public static func statusMode(
        contentWidth: CGFloat,
        isAccessibilitySize: Bool,
        platform: DashboardAlertLayoutPlatform = .current
    ) -> DashboardAlertStatusLayoutMode {
        if isAccessibilitySize {
            return .stacked
        }

        let regularMinWidth: CGFloat
        let compactMinWidth: CGFloat
        switch platform {
        case .macOS:
            regularMinWidth = DashboardLayoutTokens.alertStatusRegularMinWidthMacOS
            compactMinWidth = DashboardLayoutTokens.alertStatusCompactMinWidthMacOS
        case .iOS:
            regularMinWidth = DashboardLayoutTokens.alertStatusRegularMinWidthIOS
            compactMinWidth = DashboardLayoutTokens.alertStatusCompactMinWidthIOS
        }

        if contentWidth >= regularMinWidth {
            return .regular
        }
        if contentWidth >= compactMinWidth {
            return .compact
        }
        return .stacked
    }

    /// Resolves the `alert_list` layout mode from widget content width (inside card padding).
    public static func listMode(
        contentWidth: CGFloat,
        platform: DashboardAlertLayoutPlatform = .current
    ) -> DashboardAlertListLayoutMode {
        _ = platform
        return contentWidth >= DashboardLayoutTokens.alertListRegularMinWidth ? .regular : .compact
    }

    /// Reports whether stacked `alert_status` rows have room for their single-line title-case label
    /// (`>= 96pt`) before dropping to icon + count only.
    public static func showsStackedRowLabel(contentWidth: CGFloat) -> Bool {
        contentWidth >= DashboardLayoutTokens.alertStatusStackedLabelMinWidth
    }
}

/// Pure per-bucket display and accessibility model for `alert_status` tiles and stacked rows.
public struct DashboardAlertStatusBucket: Sendable, Hashable, Identifiable {
    public let id: String
    public let uppercaseLabel: String
    public let titleCaseLabel: String
    public let systemImage: String
    public let count: Int
    public let accentSeverity: ObserveSeverity
    public let spokenLabel: String
    public let tooltipLabel: String

    public init(
        id: String,
        uppercaseLabel: String,
        titleCaseLabel: String,
        systemImage: String,
        count: Int,
        accentSeverity: ObserveSeverity
    ) {
        self.id = id
        self.uppercaseLabel = uppercaseLabel
        self.titleCaseLabel = titleCaseLabel
        self.systemImage = systemImage
        self.count = count
        self.accentSeverity = accentSeverity
        self.spokenLabel = "\(titleCaseLabel): \(count)"
        let ruleWord = count == 1 ? "rule" : "rules"
        self.tooltipLabel = "\(titleCaseLabel): \(count) \(ruleWord)"
    }
}

/// Ordered candidate for compact `alert_list` metadata lines (`ViewThatFits`), dropping trailing
/// fields gracefully without ever truncating or abbreviating the severity word.
public struct DashboardAlertListMetadataCandidate: Sendable, Hashable {
    public let severityLabel: String
    public let durationLabel: String?
    public let formattedLastValue: String?

    /// Joined display string for deterministic testing and inspection.
    public var displayText: String {
        var parts = [severityLabel]
        if let durationLabel {
            parts.append(durationLabel)
        }
        if let formattedLastValue {
            parts.append(formattedLastValue)
        }
        return parts.joined(separator: " · ")
    }

    /// Returns candidates from widest to narrowest:
    /// `[severity · duration · value]` -> `[severity · duration]` -> `[severity]`.
    public static func candidates(for row: DashboardAlertListRow) -> [DashboardAlertListMetadataCandidate] {
        var result: [DashboardAlertListMetadataCandidate] = []
        if let formattedLastValue = row.formattedLastValue {
            result.append(
                DashboardAlertListMetadataCandidate(
                    severityLabel: row.severityLabel,
                    durationLabel: row.durationLabel,
                    formattedLastValue: formattedLastValue
                )
            )
        }
        result.append(
            DashboardAlertListMetadataCandidate(
                severityLabel: row.severityLabel,
                durationLabel: row.durationLabel,
                formattedLastValue: nil
            )
        )
        result.append(
            DashboardAlertListMetadataCandidate(
                severityLabel: row.severityLabel,
                durationLabel: nil,
                formattedLastValue: nil
            )
        )
        return result
    }
}
