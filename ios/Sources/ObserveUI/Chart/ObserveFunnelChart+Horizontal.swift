// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

extension ObserveFunnelChart {
    internal var horizontalFunnelBody: some View {
        ScrollView(.horizontal, showsIndicators: stages.count > 5) {
            HStack(alignment: .bottom, spacing: ObserveSpacing.xs) {
                ForEach(Array(stages.enumerated()), id: \.element.id) { index, stage in
                    if index > 0 {
                        horizontalStepConnector(for: stage)
                    }
                    horizontalStageColumn(stage, index: index)
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        }
    }

    private func horizontalStepConnector(for stage: ObserveFunnelStage) -> some View {
        let isIncrease = stage.anomalies.contains(.nonMonotonicIncrease)
        let toneColor: Color = isIncrease ? ObserveColors.severityWarning : ObserveColors.textTertiary

        return VStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: isIncrease ? "arrow.up.right" : "chevron.right")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(toneColor)

            Text(stage.formattedStepConversion)
                .font(ObserveTypography.microLabel.monospacedDigit())
                .foregroundStyle(isIncrease ? ObserveColors.severityWarning : ObserveColors.textSecondary)
                .lineLimit(1)

            if let formattedDelta = stage.formattedStepDelta {
                Text(formattedDelta)
                    .font(ObserveTypography.microLabel.monospacedDigit())
                    .foregroundStyle(toneColor)
                    .lineLimit(2)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(width: 68)
        .padding(.bottom, ObserveSpacing.lg)
        .accessibilityHidden(true)
    }

    private func horizontalStageColumn(_ stage: ObserveFunnelStage, index: Int) -> some View {
        VStack(alignment: .center, spacing: ObserveSpacing.xs) {
            Text(stage.formattedCount)
                .font(ObserveTypography.codeCompact.monospacedDigit())
                .foregroundStyle(stage.isMissingData ? ObserveColors.textTertiary : ObserveColors.textPrimary)
                .lineLimit(1)
                .minimumScaleFactor(0.8)

            ZStack(alignment: .bottom) {
                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                    .fill(ObserveColors.surfaceTrack)

                if stage.isMissingData {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .strokeBorder(
                            ObserveColors.borderStrong,
                            style: StrokeStyle(lineWidth: 1, dash: [4, 3])
                        )
                } else if stage.barFraction > 0 {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .fill(stageFillColor(for: stage, index: index))
                        .frame(height: max(84 * CGFloat(stage.barFraction), 6))
                }
            }
            .frame(width: 44, height: 84)
            .accessibilityHidden(true)

            Text("\(stage.ordinal). \(stage.label)")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.center)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)

            Text(stage.formattedOverallConversion)
                .font(ObserveTypography.caption.monospacedDigit())
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)

            if stage.hasAnomalies {
                stageAnomalyBadges(stage.anomalies)
            }
        }
        .frame(minWidth: 96, maxWidth: 132)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(stage.accessibilityLabel)
        .accessibilityValue(stage.accessibilityValue)
    }
}
