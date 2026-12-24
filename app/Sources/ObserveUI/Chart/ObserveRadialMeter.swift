// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Pure, snapshot-testable arc geometry for ``ObserveRadialMeter``.
///
/// The gauge sweeps 240° clockwise from lower-left (`150°`) to lower-right (`390°`).
/// Visual arc fill clamps to `0...1`, and no filled arc is drawn when the value is
/// missing, zero, or negative.
public struct ObserveRadialMeterGeometry: Sendable, Hashable {
    public static let startAngleDegrees: Double = 150
    public static let sweepAngleDegrees: Double = 240
    public static let trackSpanFraction: Double = 240.0 / 360.0

    public let fillFraction: Double
    public let isOverflowing: Bool
    public let isUnderflowing: Bool

    public var hasFilledArc: Bool {
        fillFraction > 0
    }

    public var filledArcTrimEnd: Double {
        fillFraction * Self.trackSpanFraction
    }

    public init(presentation: ObserveLinearMeterPresentation?) {
        guard let presentation else {
            self.fillFraction = 0.0
            self.isOverflowing = false
            self.isUnderflowing = false
            return
        }
        let clampedFill =
            presentation.fillFraction.isFinite
            ? min(max(presentation.fillFraction, 0.0), 1.0)
            : 0.0
        self.fillFraction = clampedFill
        self.isOverflowing = presentation.isOverflowing
        self.isUnderflowing = presentation.isUnderflowing
    }
}

/// Radial gauge variant for budget/target meters, designed to remain legible in grayscale,
/// compact rows, regular cards, Glance mode, and under VoiceOver.
@MainActor
public struct ObserveRadialMeter: View {
    public let presentation: ObserveLinearMeterPresentation?
    public let accessibilityTitle: String
    public let isCompactLayout: Bool
    public let missingTargetText: String?

    private let geometry: ObserveRadialMeterGeometry

    public init(
        presentation: ObserveLinearMeterPresentation?,
        accessibilityTitle: String = "Meter",
        isCompactLayout: Bool = false,
        missingTargetText: String? = nil
    ) {
        self.presentation = presentation
        self.accessibilityTitle = accessibilityTitle
        self.isCompactLayout = isCompactLayout
        self.missingTargetText = missingTargetText
        self.geometry = ObserveRadialMeterGeometry(presentation: presentation)
    }

    public var body: some View {
        GeometryReader { proxy in
            let useCompact = isCompactLayout || proxy.size.height < 110
            if useCompact {
                compactLayout(in: proxy.size)
            } else {
                regularLayout(in: proxy.size)
            }
        }
        .frame(minHeight: isCompactLayout ? 68 : 112)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(presentation?.accessibilitySummary ?? "No data")
    }

    // MARK: - Responsive Layouts

    private func regularLayout(in size: CGSize) -> some View {
        let footerAllowance: CGFloat = 24
        let heightLimitedDiameter = max(size.height - footerAllowance, 0) / 0.84
        let widthLimitedDiameter = max(size.width - ObserveSpacing.md, 0)
        let dialDiameter = max(min(widthLimitedDiameter, heightLimitedDiameter, 260), 72)
        let strokeWidth = min(max(dialDiameter * 0.095, 6), 14)

        return VStack(spacing: ObserveSpacing.xs) {
            ZStack {
                radialArc(diameter: dialDiameter, strokeWidth: strokeWidth)

                VStack(spacing: ObserveSpacing.xxs) {
                    Text(primaryValueText)
                        .font(ObserveTypography.metricHero)
                        .foregroundStyle(valueColor)
                        .lineLimit(1)
                        .minimumScaleFactor(0.55)

                    if let presentation {
                        HStack(spacing: ObserveSpacing.xxs) {
                            if !presentation.isOverflowing, let symbol = severitySymbol {
                                Image(systemName: symbol)
                                    .font(ObserveTypography.captionSemibold)
                                    .foregroundStyle(presentation.severity.color)
                                    .accessibilityHidden(true)
                            }
                            Text(presentation.formattedRatio)
                                .font(ObserveTypography.statValue)
                                .foregroundStyle(ratioColor)
                                .lineLimit(1)
                                .minimumScaleFactor(0.7)
                        }
                    }

                    if presentation?.isOverflowing == true {
                        overflowBadge
                    }
                }
                .frame(maxWidth: dialDiameter * 0.68)
                .offset(y: dialDiameter * 0.03)
            }
            .frame(width: dialDiameter, height: dialDiameter)
            .frame(width: dialDiameter, height: dialDiameter * 0.84, alignment: .top)

            footerRow
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
    }

    private func compactLayout(in size: CGSize) -> some View {
        let dialDiameter = max(min(size.height - ObserveSpacing.sm, size.width * 0.34, 88), 52)
        let strokeWidth = min(max(dialDiameter * 0.12, 5), 10)

        return HStack(alignment: .center, spacing: ObserveSpacing.md) {
            ZStack {
                radialArc(diameter: dialDiameter, strokeWidth: strokeWidth)

                if let presentation {
                    if presentation.isOverflowing {
                        Image(systemName: "arrow.up.right")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(overflowForeground)
                            .accessibilityHidden(true)
                    } else if let symbol = severitySymbol {
                        Image(systemName: symbol)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(presentation.severity.color)
                            .accessibilityHidden(true)
                    }
                }
            }
            .frame(width: dialDiameter, height: dialDiameter)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(primaryValueText)
                    .font(ObserveTypography.metricHero)
                    .foregroundStyle(valueColor)
                    .lineLimit(1)
                    .minimumScaleFactor(0.65)

                if let presentation {
                    HStack(spacing: ObserveSpacing.xs) {
                        Text(presentation.formattedRatio)
                            .font(ObserveTypography.statValue)
                            .foregroundStyle(ratioColor)
                            .lineLimit(1)

                        if presentation.isOverflowing {
                            overflowBadge
                        } else if let symbol = severitySymbol {
                            Image(systemName: symbol)
                                .font(ObserveTypography.captionSemibold)
                                .foregroundStyle(presentation.severity.color)
                                .accessibilityHidden(true)
                        }
                    }
                }

                footerRow
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    // MARK: - Arc Drawing

    private func radialArc(diameter: CGFloat, strokeWidth: CGFloat) -> some View {
        let inset = strokeWidth / 2
        let radius = max((diameter - strokeWidth) / 2, 0)
        let endAngleRadians =
            (ObserveRadialMeterGeometry.startAngleDegrees
                + ObserveRadialMeterGeometry.sweepAngleDegrees) * .pi / 180.0
        let endOffsetX = cos(endAngleRadians) * radius
        let endOffsetY = sin(endAngleRadians) * radius

        return ZStack {
            Circle()
                .trim(from: 0, to: ObserveRadialMeterGeometry.trackSpanFraction)
                .stroke(
                    ObserveColors.surfaceTrack,
                    style: StrokeStyle(lineWidth: strokeWidth, lineCap: .round)
                )
                .rotationEffect(.degrees(ObserveRadialMeterGeometry.startAngleDegrees))

            if geometry.hasFilledArc {
                Circle()
                    .trim(from: 0, to: geometry.filledArcTrimEnd)
                    .stroke(
                        fillColor,
                        style: StrokeStyle(lineWidth: strokeWidth, lineCap: .round)
                    )
                    .rotationEffect(.degrees(ObserveRadialMeterGeometry.startAngleDegrees))
            }

            if geometry.isOverflowing {
                Circle()
                    .fill(ObserveColors.backgroundPrimary)
                    .frame(width: max(strokeWidth * 0.55, 4), height: max(strokeWidth * 0.55, 4))
                    .overlay(
                        Circle()
                            .stroke(overflowForeground, lineWidth: 1.5)
                    )
                    .offset(x: endOffsetX, y: endOffsetY)
            }
        }
        .padding(inset)
        .accessibilityHidden(true)
    }

    // MARK: - Captions & Badges

    @ViewBuilder
    private var footerRow: some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let targetCaption {
                Text(targetCaption)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }

            if presentation?.isOverflowing == true {
                Text("Over budget")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(overflowForeground)
                    .lineLimit(1)
            } else if presentation?.isUnderflowing == true {
                Text("Below zero")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
        }
    }

    private var overflowBadge: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: "arrow.up.right")
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text("OVER")
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
        }
        .foregroundStyle(overflowForeground)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(overflowSurface)
        .overlay(
            Capsule()
                .stroke(overflowBorder, lineWidth: 1)
        )
        .clipShape(Capsule())
    }
}

extension ObserveRadialMeter {
    // MARK: - Semantic Tokens

    private var primaryValueText: String {
        presentation?.formattedValue ?? "—"
    }

    private var targetCaption: String? {
        if let presentation {
            return "Target \(presentation.formattedTarget)"
        }
        if let missingTargetText, !missingTargetText.isEmpty {
            return "Target \(missingTargetText)"
        }
        return nil
    }

    private var severitySymbol: String? {
        guard let severity = presentation?.severity else {
            return nil
        }
        switch severity {
        case .critical:
            return "exclamationmark.octagon.fill"
        case .warning:
            return "exclamationmark.triangle.fill"
        case .healthy:
            return "checkmark.circle.fill"
        case .neutral:
            return nil
        }
    }

    private var fillColor: Color {
        guard let presentation else {
            return ObserveColors.surfaceTrack
        }
        switch presentation.severity {
        case .neutral:
            return presentation.isOverflowing ? ObserveColors.severityWarning : ObserveColors.accent
        case .critical, .warning, .healthy:
            return presentation.severity.color
        }
    }

    private var valueColor: Color {
        guard let presentation else {
            return ObserveColors.textSecondary
        }
        switch presentation.severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.textPrimary
        }
    }

    private var ratioColor: Color {
        guard let presentation else {
            return ObserveColors.textSecondary
        }
        if presentation.isOverflowing {
            return overflowForeground
        }
        return presentation.severity == .neutral ? ObserveColors.textSecondary : presentation.severity.color
    }

    private var overflowForeground: Color {
        presentation?.severity == .critical ? ObserveColors.severityCritical : ObserveColors.severityWarning
    }

    private var overflowSurface: Color {
        presentation?.severity == .critical
            ? ObserveColors.severityCriticalSurface : ObserveColors.severityWarningSurface
    }

    private var overflowBorder: Color {
        presentation?.severity == .critical
            ? ObserveColors.severityCriticalBorder : ObserveColors.severityWarningBorder
    }
}
