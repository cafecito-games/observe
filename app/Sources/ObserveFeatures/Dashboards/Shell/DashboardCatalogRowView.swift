// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Pure presentation model for a single catalog row rendered in the iPad sidebar or compact list.
public struct DashboardCatalogRowPresentation: Sendable, Hashable {
    public let title: String
    public let source: DashboardSource
    public let indicator: DashboardBoardAlertIndicator
    public let metadataSummary: String?
    public let isUnavailable: Bool
    public let isSelected: Bool
    public let accessibilityLabel: String

    public static func make(
        entry: DashboardCatalogEntry,
        indicator: DashboardBoardAlertIndicator,
        isSelected: Bool,
        showsCompactMetadata: Bool
    ) -> DashboardCatalogRowPresentation {
        let isUnavailable = entry.effectiveDocument == nil && entry.documentState.isFailed
        let metadataSummary: String? =
            showsCompactMetadata
            ? makeCompactMetadata(entry: entry, isUnavailable: isUnavailable)
            : (isUnavailable ? "Unavailable" : nil)

        var accessibilityParts: [String] = [entry.title, entry.source.accessibilityLabel]
        if let indicatorLabel = indicator.accessibilityLabel {
            accessibilityParts.append(indicatorLabel)
        }
        if isUnavailable {
            accessibilityParts.append("Unavailable")
        }
        if isSelected {
            accessibilityParts.append("Selected")
        }

        return DashboardCatalogRowPresentation(
            title: entry.title,
            source: entry.source,
            indicator: indicator,
            metadataSummary: metadataSummary,
            isUnavailable: isUnavailable,
            isSelected: isSelected,
            accessibilityLabel: accessibilityParts.joined(separator: ", ")
        )
    }

    private static func makeCompactMetadata(
        entry: DashboardCatalogEntry,
        isUnavailable: Bool
    ) -> String? {
        if isUnavailable {
            return "Unavailable"
        }
        if entry.effectiveDocument == nil && (entry.isHydrating || entry.documentState.isLoading) {
            return "Loading…"
        }

        var parts: [String] = []
        if let project = entry.project?.trimmingCharacters(in: .whitespacesAndNewlines), !project.isEmpty {
            parts.append(project)
        }
        if let widgetCount = entry.widgetCount {
            parts.append(widgetCount == 1 ? "1 widget" : "\(widgetCount) widgets")
        }
        if entry.hasBuiltInOverride {
            parts.append("local override")
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

/// Reusable dashboard row displaying the four-state alert indicator, title, optional compact
/// metadata, and source provenance badge (`BUILT-IN`, `LOCAL`, `PUB`).
@MainActor
public struct DashboardCatalogRowView: View {
    public let presentation: DashboardCatalogRowPresentation

    public init(
        entry: DashboardCatalogEntry,
        indicator: DashboardBoardAlertIndicator,
        isSelected: Bool = false,
        showsCompactMetadata: Bool = false
    ) {
        self.presentation = DashboardCatalogRowPresentation.make(
            entry: entry,
            indicator: indicator,
            isSelected: isSelected,
            showsCompactMetadata: showsCompactMetadata
        )
    }

    public var body: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            DashboardBoardAlertIndicatorView(indicator: presentation.indicator)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(presentation.title)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                if let metadataSummary = presentation.metadataSummary {
                    Text(metadataSummary)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(
                            presentation.isUnavailable
                                ? ObserveColors.severityWarning
                                : ObserveColors.textSecondary
                        )
                        .lineLimit(1)
                }
            }

            Spacer(minLength: ObserveSpacing.xs)

            DashboardSourceBadge(source: presentation.source)
        }
        .padding(.vertical, ObserveSpacing.xxs)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(presentation.accessibilityLabel)
    }
}
