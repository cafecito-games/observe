// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Pure, snapshot-testable presentation state for ``ObserveLinearMeter``.
///
/// The visual fill fraction clamps to `0...1`, while the numeric ratio and formatted percentage
/// intentionally remain un-clamped so values exceeding 100% of target stay truthful.
public struct ObserveLinearMeterPresentation: Sendable, Hashable {
    public let value: Double
    public let target: Double
    public let ratio: Double
    public let fillFraction: Double
    public let isOverflowing: Bool
    public let isUnderflowing: Bool
    public let formattedValue: String
    public let formattedTarget: String
    public let formattedRatio: String
    public let severity: ObserveSeverity
    public let accessibilitySummary: String

    public init(
        value: Double,
        target: Double,
        formattedValue: String,
        formattedTarget: String,
        severity: ObserveSeverity = .neutral,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        let safeValue = value.isFinite ? value : 0
        let safeTarget = (target.isFinite && target > 0) ? target : 1
        let computedRatio = safeValue / safeTarget
        let percentValue = computedRatio * 100.0

        self.value = safeValue
        self.target = safeTarget
        self.ratio = computedRatio
        self.fillFraction = min(max(computedRatio, 0.0), 1.0)
        self.isOverflowing = computedRatio > 1.0
        self.isUnderflowing = safeValue < 0.0
        self.formattedValue = formattedValue
        self.formattedTarget = formattedTarget
        self.formattedRatio = Self.formatPercentage(percentValue, locale: locale)
        self.severity = severity

        var parts = ["\(formattedValue) of \(formattedTarget)", self.formattedRatio]
        if self.isOverflowing {
            parts.append("exceeds target")
        } else if self.isUnderflowing {
            parts.append("below zero")
        }
        if severity != .neutral {
            parts.append(severity.accessibilityLabel.lowercased())
        }
        self.accessibilitySummary = parts.joined(separator: ", ")
    }

    private static func formatPercentage(_ percent: Double, locale: Locale) -> String {
        guard percent.isFinite else {
            return "—"
        }
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        formatter.minimumFractionDigits = 0
        let magnitude = abs(percent)
        if magnitude >= 100 || abs(percent.rounded() - percent) < 0.05 {
            formatter.maximumFractionDigits = 0
        } else {
            formatter.maximumFractionDigits = 1
        }
        let numberText = formatter.string(from: NSNumber(value: percent)) ?? String(percent)
        return "\(numberText)%"
    }
}

/// Linear budget/target fill meter designed to remain legible in grayscale and under VoiceOver.
@MainActor
public struct ObserveLinearMeter: View {
    public let presentation: ObserveLinearMeterPresentation
    public let accessibilityTitle: String

    public init(
        presentation: ObserveLinearMeterPresentation,
        accessibilityTitle: String = "Meter"
    ) {
        self.presentation = presentation
        self.accessibilityTitle = accessibilityTitle
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text(presentation.formattedValue)
                    .font(ObserveTypography.metricHero)
                    .foregroundStyle(valueColor)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)

                Spacer(minLength: ObserveSpacing.xs)

                HStack(spacing: ObserveSpacing.xs) {
                    if presentation.isOverflowing {
                        overflowIndicator
                    } else if let statusIcon = severitySymbol {
                        Image(systemName: statusIcon)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(presentation.severity.color)
                            .accessibilityHidden(true)
                    }

                    Text(presentation.formattedRatio)
                        .font(ObserveTypography.statValue)
                        .foregroundStyle(ratioColor)
                        .lineLimit(1)
                }
            }

            meterTrack

            HStack(spacing: ObserveSpacing.xs) {
                Text("Target \(presentation.formattedTarget)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)

                Spacer(minLength: ObserveSpacing.xs)

                if presentation.isOverflowing {
                    Text("Over budget")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(overflowForeground)
                } else if presentation.isUnderflowing {
                    Text("Below zero")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(presentation.accessibilitySummary)
    }

    private var meterTrack: some View {
        GeometryReader { geometry in
            let width = max(geometry.size.width, 0)
            let fillWidth = width * CGFloat(presentation.fillFraction)

            ZStack(alignment: .leading) {
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .fill(ObserveColors.surfaceTrack)

                if fillWidth > 0 {
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .fill(fillColor)
                        .frame(width: fillWidth)
                }

                if presentation.isOverflowing {
                    HStack(spacing: 0) {
                        Spacer(minLength: 0)
                        Rectangle()
                            .fill(ObserveColors.backgroundPrimary)
                            .frame(width: 2)
                            .padding(.trailing, 6)
                    }
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                }
            }
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(trackBorderColor, lineWidth: presentation.isOverflowing ? 1.5 : 1)
            )
        }
        .frame(height: 12)
        .accessibilityHidden(true)
    }

    private var overflowIndicator: some View {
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

    private var severitySymbol: String? {
        switch presentation.severity {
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
        switch presentation.severity {
        case .neutral:
            return presentation.isOverflowing ? ObserveColors.severityWarning : ObserveColors.accent
        case .critical, .warning, .healthy:
            return presentation.severity.color
        }
    }

    private var valueColor: Color {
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
        if presentation.isOverflowing {
            return overflowForeground
        }
        return presentation.severity == .neutral ? ObserveColors.textSecondary : presentation.severity.color
    }

    private var overflowForeground: Color {
        presentation.severity == .critical ? ObserveColors.severityCritical : ObserveColors.severityWarning
    }

    private var overflowSurface: Color {
        presentation.severity == .critical
            ? ObserveColors.severityCriticalSurface : ObserveColors.severityWarningSurface
    }

    private var overflowBorder: Color {
        presentation.severity == .critical
            ? ObserveColors.severityCriticalBorder : ObserveColors.severityWarningBorder
    }

    private var trackBorderColor: Color {
        if presentation.isOverflowing {
            return overflowBorder
        }
        return presentation.severity == .neutral ? ObserveColors.borderDefault : presentation.severity.borderColor
    }
}
