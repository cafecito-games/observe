// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Single virtualised row inside the trace waterfall.
///
/// Renders depth-indented span name, a linear proportional bar (or explicit sub-pixel pin marker
/// when narrower than `2 pt` so short spans are never silently clipped), formatted duration, and
/// multi-cue error styling (critical surface tint, 2 pt leading rail, exclamation badge, and
/// diagonal hatch pattern on the bar) so errors remain unmistakable when desaturated.
@MainActor
internal struct TraceWaterfallRowView: View {
    let row: TraceWaterfallRow
    let geometry: TraceSpanBarGeometry
    let trackWidth: CGFloat
    let isSelected: Bool
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: TraceWaterfallLayout.columnSpacing) {
                spanNameColumn
                timelineTrack
                durationColumn
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.sm)
            .frame(minHeight: 36)
            .background(rowBackground)
            .overlay(alignment: .leading) {
                if let railColor = leadingRailColor {
                    Rectangle()
                        .fill(railColor)
                        .frame(width: 2)
                }
            }
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(rowBorderColor, lineWidth: isSelected ? 1 : 0)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
    }

    private var spanNameColumn: some View {
        let clampedDepth = min(row.depth, TraceWaterfallLayout.maxVisualDepth)
        let leadingIndent = CGFloat(clampedDepth) * TraceWaterfallLayout.indentStep

        return HStack(spacing: ObserveSpacing.xs) {
            if let iconName = row.visualTreatment.iconSystemName {
                Image(systemName: iconName)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .accessibilityHidden(true)
            }

            if row.depth > TraceWaterfallLayout.maxVisualDepth {
                Text("L\(row.depth)")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
            }

            Text(row.displayName)
                .font(ObserveTypography.codeCompact.weight(row.isError || row.depth == 0 ? .semibold : .regular))
                .foregroundStyle(nameTextColor)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .padding(.leading, leadingIndent)
        .frame(width: TraceWaterfallLayout.nameColumnWidth, alignment: .leading)
    }

    private var timelineTrack: some View {
        ZStack(alignment: .leading) {
            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                .fill(ObserveColors.surfaceRecessed)
                .frame(width: trackWidth, height: TraceWaterfallLayout.barHeight)

            switch geometry.visibility {
            case .visible:
                visibleBarView
            case .beforeViewport:
                Image(systemName: "chevron.left.2")
                    .font(.system(size: 8, weight: .semibold))
                    .foregroundStyle(barFillColor)
                    .padding(.leading, ObserveSpacing.xxs)
            case .afterViewport:
                HStack {
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right.2")
                        .font(.system(size: 8, weight: .semibold))
                        .foregroundStyle(barFillColor)
                        .padding(.trailing, ObserveSpacing.xxs)
                }
                .frame(width: trackWidth)
            }
        }
        .frame(width: trackWidth, height: TraceWaterfallLayout.barHeight)
    }

    @ViewBuilder
    private var visibleBarView: some View {
        let barLeading = CGFloat(geometry.leadingPoints)
        let barWidth = max(CGFloat(geometry.renderedWidthPoints), 1)

        if geometry.isSubPixelIndicator {
            // Distinct hollow pin marker indicating a true sub-pixel span at the current zoom level.
            Capsule()
                .fill(ObserveColors.backgroundPrimary)
                .overlay(
                    Capsule()
                        .stroke(barFillColor, lineWidth: 1.5)
                )
                .frame(width: barWidth, height: TraceWaterfallLayout.barHeight + 2)
                .offset(x: barLeading)
        } else {
            ZStack {
                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                    .fill(barFillColor)

                if row.visualTreatment.usesPatternedBar {
                    DiagonalStripePattern()
                        .stroke(ObserveColors.backgroundPrimary.opacity(0.4), lineWidth: 1.2)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                                .stroke(ObserveSeverity.critical.borderColor, lineWidth: 1)
                        )
                }
            }
            .frame(width: barWidth, height: TraceWaterfallLayout.barHeight)
            .offset(x: barLeading)
        }
    }

    private var durationColumn: some View {
        Text(TraceWaterfallBuilder.formatRowDuration(milliseconds: row.durationMilliseconds))
            .font(ObserveTypography.codeCompact.weight(row.isError ? .semibold : .regular))
            .foregroundStyle(durationTextColor)
            .lineLimit(1)
            .minimumScaleFactor(0.8)
            .frame(width: TraceWaterfallLayout.durationColumnWidth, alignment: .trailing)
    }

    private var barFillColor: Color {
        if row.isError {
            return ObserveSeverity.critical.color
        }
        return ObserveColors.chartSeries(at: row.servicePaletteIndex)
    }

    private var rowBackground: Color {
        if row.isError {
            return ObserveSeverity.critical.surfaceColor
        }
        if isSelected {
            return ObserveColors.surfaceSelected
        }
        return .clear
    }

    private var leadingRailColor: Color? {
        if row.visualTreatment.usesLeadingAccentRail {
            return ObserveSeverity.critical.color
        }
        if isSelected {
            return ObserveColors.accent
        }
        return nil
    }

    private var rowBorderColor: Color {
        if row.isError {
            return ObserveSeverity.critical.borderColor
        }
        return ObserveColors.accentBorder
    }

    private var nameTextColor: Color {
        if row.isError {
            return ObserveSeverity.critical.color
        }
        if row.depth == 0 || isSelected {
            return ObserveColors.textPrimary
        }
        return ObserveColors.textSecondary
    }

    private var durationTextColor: Color {
        if row.isError {
            return ObserveSeverity.critical.color
        }
        if row.depth == 0 || isSelected {
            return ObserveColors.textPrimary
        }
        return ObserveColors.textMuted
    }

    private var accessibilitySummary: String {
        let formattedDuration = TraceWaterfallBuilder.formatRowDuration(milliseconds: row.durationMilliseconds)
        let formattedOffset = TraceWaterfallBuilder.formatRowDuration(milliseconds: row.offsetMilliseconds)
        var parts = [
            row.displayName,
            row.serviceName,
            "duration \(formattedDuration)",
            "offset \(formattedOffset)",
            "depth \(row.depth)",
        ]
        if row.isError {
            parts.append("error")
        }
        if geometry.isSubPixelIndicator {
            parts.append("short span, use Focus to zoom in")
        }
        return parts.joined(separator: ", ")
    }
}

/// Diagonal hatch stroke overlay drawn on error bars so error spans remain distinguishable from
/// healthy service bars even when viewed in pure grayscale.
private struct DiagonalStripePattern: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        let spacing: CGFloat = 5
        var cursorX = -rect.height
        while cursorX < rect.width + rect.height {
            path.move(to: CGPoint(x: cursorX, y: rect.maxY))
            path.addLine(to: CGPoint(x: cursorX + rect.height, y: rect.minY))
            cursorX += spacing
        }
        return path
    }
}
