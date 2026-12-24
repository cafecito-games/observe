// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Bounded group × time heatmap chart with perceptually ordered luminance tiers, non-color intensity
/// cues, visible legend, truncation notice, and per-cell VoiceOver labels.
@MainActor
public struct ObserveHeatmapChart: View {
    public let model: ObserveHeatmapModel
    public let accessibilityTitle: String

    private let cellLookup: [String: ObserveHeatmapCell]

    public init(
        model: ObserveHeatmapModel,
        accessibilityTitle: String = "Heatmap"
    ) {
        self.model = model
        self.accessibilityTitle = accessibilityTitle
        var lookup: [String: ObserveHeatmapCell] = [:]
        lookup.reserveCapacity(model.cells.count)
        for cell in model.cells {
            lookup[cell.id] = cell
        }
        self.cellLookup = lookup
    }

    public func accessibilityModel(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveHeatmapAccessibilityModel {
        ObserveHeatmapAccessibilityModel(
            title: accessibilityTitle,
            heatmap: model,
            timeZone: timeZone,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(timeZone: timeZone, locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()
        let showGlyphs = model.columns.count <= 24 && model.rows.count <= 12

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if model.wasTruncated, let notice = model.truncationNotice {
                truncationBanner(notice)
            }

            gridContent(showGlyphs: showGlyphs)

            timeAxisRow

            legendView
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveHeatmapAXBridge(model: accessibleModel))
    }

    private func truncationBanner(_ notice: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "info.circle.fill")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(notice)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private func gridContent(showGlyphs: Bool) -> some View {
        let rowHeight: CGFloat = model.rows.count > 16 ? 12 : 18

        return VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(model.rows.enumerated()), id: \.offset) { rowIndex, rowLabel in
                HStack(spacing: ObserveSpacing.xs) {
                    Text(rowLabel)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(width: 84, alignment: .leading)
                        .accessibilityHidden(true)

                    HStack(spacing: 1) {
                        ForEach(Array(model.columns.enumerated()), id: \.offset) { columnIndex, _ in
                            cellView(
                                rowIndex: rowIndex,
                                columnIndex: columnIndex,
                                rowHeight: rowHeight,
                                showGlyph: showGlyphs
                            )
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
            }
        }
    }

    @ViewBuilder
    private func cellView(
        rowIndex: Int,
        columnIndex: Int,
        rowHeight: CGFloat,
        showGlyph: Bool
    ) -> some View {
        if let cell = cellLookup["\(rowIndex):\(columnIndex)"] {
            ZStack {
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(cell.intensityTier.color)

                if showGlyph {
                    Text(cell.intensityTier.indicatorGlyph)
                        .font(.system(size: 7, weight: .bold))
                        .foregroundStyle(cell.intensityTier.indicatorColor)
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, minHeight: rowHeight, maxHeight: rowHeight)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(cell.accessibilityLabel(in: model.timeDomain))
        } else {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(ObserveColors.surfaceRecessed)
                .overlay(
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: 0.5)
                )
                .frame(maxWidth: .infinity, minHeight: rowHeight, maxHeight: rowHeight)
                .accessibilityHidden(true)
        }
    }

    private var timeAxisRow: some View {
        let duration = model.timeDomain.upperBound.timeIntervalSince(model.timeDomain.lowerBound)
        let ticks = ObserveChartTimeAxis.tickDates(
            in: model.timeDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration, compact: true)
        )
        return HStack(spacing: ObserveSpacing.xs) {
            Spacer()
                .frame(width: 84)
            HStack {
                ForEach(Array(ticks.enumerated()), id: \.offset) { index, tick in
                    if index > 0 {
                        Spacer(minLength: 0)
                    }
                    Text(ObserveChartTimeAxis.formatTick(tick, in: model.timeDomain))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private var legendView: some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let minText = model.formattedMinValue {
                Text(minText)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            HStack(spacing: 2) {
                ForEach(ObserveHeatmapIntensityTier.allCases, id: \.self) { tier in
                    ZStack {
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .fill(tier.color)
                        Text(tier.indicatorGlyph)
                            .font(.system(size: 7, weight: .bold))
                            .foregroundStyle(tier.indicatorColor)
                    }
                    .frame(width: 14, height: 12)
                    .accessibilityHidden(true)
                }
            }

            if let maxText = model.formattedMaxValue {
                Text(maxText)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(legendAccessibilityLabel)
    }

    private var legendAccessibilityLabel: String {
        if let minText = model.formattedMinValue, let maxText = model.formattedMaxValue {
            return "Intensity legend from \(minText) (very low) to \(maxText) (peak)"
        }
        return "Intensity legend from very low to peak"
    }
}
