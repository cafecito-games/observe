// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

extension ObserveCalendarHeatmapChart {
    internal func selectionStrip(for cell: ObserveCalendarHeatmapCell) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                Text("\(cell.weekdayName), \(cell.dayKey.description)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)

                Spacer(minLength: ObserveSpacing.xs)

                Text(cell.displayValueLabel(formattedZero: model.formattedZeroValue))
                    .font(ObserveTypography.codeCompact)
                    .fontWeight(.semibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                if cell.isPartial {
                    Text(cell.partialCoverageSummary ?? "Partial boundary day")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.severityWarning)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: ObserveSpacing.xs)

                Text(model.timeZoneIdentifier)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .accessibilityElement(children: .combine)
    }

    internal var legendView: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: ObserveSpacing.sm) {
                missingAndZeroLegend
                intensityScaleLegend
                Spacer(minLength: 0)
                timeZoneBadge
            }

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                HStack(spacing: ObserveSpacing.sm) {
                    missingAndZeroLegend
                    Spacer(minLength: 0)
                    timeZoneBadge
                }
                intensityScaleLegend
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(legendAccessibilityLabel)
    }

    private var missingAndZeroLegend: some View {
        HStack(spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xxs) {
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(ObserveColors.surfaceRecessed)
                    .overlay(
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .stroke(ObserveColors.borderDefault, style: StrokeStyle(lineWidth: 0.75, dash: [2, 1.5]))
                    )
                    .frame(width: 11, height: 11)
                Text("No data")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
            }

            HStack(spacing: ObserveSpacing.xxs) {
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(ObserveColors.surfaceTrack)
                    .overlay(
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 0.75)
                    )
                    .frame(width: 11, height: 11)
                Text("0")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
            }
        }
    }

    private var intensityScaleLegend: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            if let minText = model.formattedMinPositiveValue {
                Text(minText)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            HStack(spacing: 2) {
                ForEach(ObserveHeatmapIntensityTier.allCases, id: \.self) { tier in
                    ZStack {
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .fill(model.colourScale.color(for: tier))
                        Text(tier.indicatorGlyph)
                            .font(.system(size: 7, weight: .bold))
                            .foregroundStyle(model.colourScale.indicatorColor(for: tier))
                    }
                    .frame(width: 12, height: 11)
                }
            }

            if let maxText = model.formattedMaxPositiveValue {
                Text(maxText)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
    }

    private var timeZoneBadge: some View {
        Text(model.timeZoneIdentifier)
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.xs)
            .padding(.vertical, 2)
            .background(ObserveColors.surfaceControl)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private var legendAccessibilityLabel: String {
        var parts = ["Legend: No data, 0"]
        if let minText = model.formattedMinPositiveValue, let maxText = model.formattedMaxPositiveValue {
            parts.append("intensity from \(minText) to \(maxText)")
        } else {
            parts.append("intensity from very low to peak")
        }
        parts.append("time zone \(model.timeZoneIdentifier)")
        return parts.joined(separator: ", ")
    }
}
