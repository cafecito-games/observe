// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Fleet health status tile grid displaying summary counts, optional partial-coverage disclosure,
/// and deterministic host/entity tiles with color, SF Symbol icon, and text labels.
public struct ObserveStatusGridView: View {
    public let model: ObserveStatusGridModel
    public let onSelectTile: ((ObserveStatusGridTile) -> Void)?

    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.dashboardPresentationMode) private var presentationMode
    @State private var measuredWidth: CGFloat?

    public init(
        model: ObserveStatusGridModel,
        onSelectTile: ((ObserveStatusGridTile) -> Void)? = nil
    ) {
        self.model = model
        self.onSelectTile = onSelectTile
    }

    private var isGlance: Bool {
        presentationMode == .glance
    }

    private var isCompact: Bool {
        horizontalSizeClass == .compact
    }

    private var isInteractive: Bool {
        presentationMode == .viewer && onSelectTile != nil
    }

    private var accessibilityModel: ObserveStatusGridAccessibilityModel {
        ObserveStatusGridAccessibilityModel(model: model, isInteractive: isInteractive)
    }

    private var columns: [GridItem] {
        let count = ObserveStatusGridLayout.columnCount(
            isCompact: isCompact,
            isGlance: isGlance,
            availableWidth: measuredWidth
        )
        let spacing: CGFloat = isGlance ? ObserveSpacing.md : ObserveSpacing.sm
        return Array(repeating: GridItem(.flexible(), spacing: spacing, alignment: .top), count: count)
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: isGlance ? ObserveSpacing.md : ObserveSpacing.sm) {
            summaryHeader
            if let partialText = model.summary.partialCoverageText {
                partialCoverageBanner(text: partialText)
            }
            tileGrid
        }
        .onGeometryChange(for: CGFloat.self) { proxy in
            proxy.size.width
        } action: { width in
            measuredWidth = width
        }
    }

    private var summaryHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(model.summary.headlineText)
                .font(isGlance ? DashboardGlanceTokens.bodySemibold : ObserveTypography.bodySemibold)
                .foregroundStyle(Color.observeTextPrimary)
                .monospacedDigit()

            if hasNonHealthyCounts {
                nonHealthyPills
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityModel.summaryLabel)
    }

    private var hasNonHealthyCounts: Bool {
        model.summary.failedCount > 0 || model.summary.degradedCount > 0 || model.summary.unknownCount > 0
    }

    private var nonHealthyPills: some View {
        HStack(spacing: ObserveSpacing.xs) {
            if model.summary.failedCount > 0 {
                summaryPill(
                    count: model.summary.failedCount,
                    suffix: "failed",
                    state: .failed
                )
            }
            if model.summary.degradedCount > 0 {
                summaryPill(
                    count: model.summary.degradedCount,
                    suffix: "degraded",
                    state: .degraded
                )
            }
            if model.summary.unknownCount > 0 {
                summaryPill(
                    count: model.summary.unknownCount,
                    suffix: "unknown",
                    state: .unknown
                )
            }
        }
    }

    private func summaryPill(
        count: Int,
        suffix: String,
        state: ObserveStatusGridState
    ) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: state.systemImage)
                .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
            Text("\(count) \(suffix)")
                .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
                .monospacedDigit()
        }
        .foregroundStyle(state.severity.color)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(state.severity.surfaceColor, in: Capsule())
        .overlay(
            Capsule()
                .strokeBorder(state.severity.borderColor, lineWidth: 1)
        )
    }

    private func partialCoverageBanner(text: String) -> some View {
        let bannerSeverity: ObserveSeverity = model.summary.hasHiddenUnhealthy ? .warning : .neutral
        return HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.circle.fill")
                .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
            Text(text)
                .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
                .lineLimit(2)
        }
        .foregroundStyle(bannerSeverity == .warning ? bannerSeverity.color : Color.observeTextSecondary)
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(bannerSeverity.surfaceColor, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .strokeBorder(bannerSeverity.borderColor, lineWidth: 1)
        )
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityModel.partialCoverageAnnouncement ?? text)
    }

    private var tileGrid: some View {
        let spacing: CGFloat = isGlance ? ObserveSpacing.md : ObserveSpacing.sm
        return LazyVGrid(columns: columns, alignment: .leading, spacing: spacing) {
            ForEach(model.tiles) { tile in
                tileView(for: tile)
            }
        }
    }

    @ViewBuilder
    private func tileView(for tile: ObserveStatusGridTile) -> some View {
        if isInteractive, let onSelectTile {
            Button {
                onSelectTile(tile)
            } label: {
                tileCardBody(for: tile, showDisclosure: true)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(tile.accessibilityLabel)
            .accessibilityHint(accessibilityModel.tileHint(for: tile) ?? "")
        } else {
            tileCardBody(for: tile, showDisclosure: false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(tile.accessibilityLabel)
        }
    }

    private func tileCardBody(for tile: ObserveStatusGridTile, showDisclosure: Bool) -> some View {
        VStack(alignment: .leading, spacing: isGlance ? ObserveSpacing.xs : ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xxs) {
                Image(systemName: tile.status.systemImage)
                    .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
                    .foregroundStyle(tile.status.severity.color)
                Text(tile.status.label)
                    .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
                    .foregroundStyle(tile.status.severity.color)
                    .lineLimit(1)
                Spacer(minLength: 0)
                if showDisclosure {
                    Image(systemName: "chevron.right")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(Color.observeTextTertiary)
                        .accessibilityHidden(true)
                }
            }

            Text(tile.label)
                .font(isGlance ? DashboardGlanceTokens.bodySemibold : ObserveTypography.bodySemibold)
                .foregroundStyle(Color.observeTextPrimary)
                .lineLimit(2)
                .minimumScaleFactor(0.85)
                .multilineTextAlignment(.leading)

            if model.showsTileValues, let formattedValue = tile.formattedValue {
                Text(formattedValue)
                    .font(isGlance ? DashboardGlanceTokens.statValue : ObserveTypography.statValue)
                    .foregroundStyle(Color.observeTextPrimary)
                    .monospacedDigit()
                    .lineLimit(1)
            }

            Text(tile.ageText)
                .font(isGlance ? DashboardGlanceTokens.caption : ObserveTypography.caption)
                .foregroundStyle(tile.isStale ? Color.observeTextSecondary : Color.observeTextTertiary)
                .monospacedDigit()
                .lineLimit(1)
        }
        .padding(isGlance ? ObserveSpacing.md : ObserveSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(tile.status.severity.surfaceColor, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .strokeBorder(tile.status.severity.borderColor, lineWidth: 1)
        )
    }
}
