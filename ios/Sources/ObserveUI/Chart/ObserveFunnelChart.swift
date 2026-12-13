// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Ordered conversion funnel visualization supporting vertical proportional stage bars and
/// regular-width horizontal stage columns with explicit step conversion, drop-off, overall
/// conversion, anomaly callouts, compact adaptation, and VoiceOver + Audio Graphs support.
@MainActor
public struct ObserveFunnelChart: View {
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass

    public let stages: [ObserveFunnelStage]
    public let layout: ObserveFunnelLayoutMode
    public let preferCompactLayout: Bool
    public let endToEndConversionText: String?
    public let anomalyBanner: String?
    public let accessibilityTitle: String

    public init(
        stages: [ObserveFunnelStage],
        layout: ObserveFunnelLayoutMode = .vertical,
        preferCompactLayout: Bool = false,
        endToEndConversionText: String? = nil,
        anomalyBanner: String? = nil,
        accessibilityTitle: String = "Conversion funnel"
    ) {
        self.stages = stages
        self.layout = layout
        self.preferCompactLayout = preferCompactLayout
        self.endToEndConversionText = endToEndConversionText
        self.anomalyBanner = anomalyBanner
        self.accessibilityTitle = accessibilityTitle
    }

    /// Resolves the effective layout, always adapting `.horizontal` to `.vertical` on compact widths.
    public var effectiveLayout: ObserveFunnelLayoutMode {
        if preferCompactLayout || horizontalSizeClass == .compact {
            return .vertical
        }
        return layout
    }

    public func accessibilityModel() -> ObserveFunnelAccessibilityModel {
        ObserveFunnelAccessibilityModel(
            title: accessibilityTitle,
            stages: stages,
            endToEndConversionText: endToEndConversionText,
            anomalyBanner: anomalyBanner
        )
    }

    public func makeAccessibilityDescriptor() -> AXChartDescriptor {
        accessibilityModel().makeChartDescriptor()
    }

    public var body: some View {
        let model = accessibilityModel()

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if let anomalyBanner, !anomalyBanner.isEmpty {
                anomalyBannerView(anomalyBanner)
            }

            switch effectiveLayout {
            case .vertical:
                verticalFunnelBody
            case .horizontal:
                horizontalFunnelBody
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(model.makeSummary())
        .accessibilityChartDescriptor(ObserveFunnelAXBridge(model: model))
    }

    private func anomalyBannerView(_ message: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityWarningSurface, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Warning: \(message)")
    }

    private var verticalFunnelBody: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(Array(stages.enumerated()), id: \.element.id) { index, stage in
                if index > 0 {
                    verticalStepConnector(for: stage)
                }
                verticalStageRow(stage, index: index)
            }
        }
    }

    private func verticalStepConnector(for stage: ObserveFunnelStage) -> some View {
        let isIncrease = stage.anomalies.contains(.nonMonotonicIncrease)
        let connectorColor: Color = isIncrease ? ObserveColors.severityWarning : ObserveColors.textTertiary
        let symbolName = isIncrease ? "arrow.up.right" : "arrow.down"

        return HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: symbolName)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(connectorColor)

            Text(stage.formattedStepConversion)
                .font(ObserveTypography.captionSemibold.monospacedDigit())
                .foregroundStyle(isIncrease ? ObserveColors.severityWarning : ObserveColors.textSecondary)

            if let formattedDelta = stage.formattedStepDelta {
                Text("(\(formattedDelta))")
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(connectorColor)
                    .lineLimit(1)
            }
        }
        .padding(.leading, ObserveSpacing.sm)
        .accessibilityHidden(true)
    }

    private func verticalStageRow(_ stage: ObserveFunnelStage, index: Int) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text("\(stage.ordinal). \(stage.label)")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)

                Spacer(minLength: ObserveSpacing.sm)

                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                    Text(stage.formattedCount)
                        .font(ObserveTypography.code.monospacedDigit())
                        .foregroundStyle(stage.isMissingData ? ObserveColors.textTertiary : ObserveColors.textPrimary)
                        .lineLimit(1)

                    Text(stage.formattedOverallConversion)
                        .font(ObserveTypography.captionSemibold.monospacedDigit())
                        .foregroundStyle(ObserveColors.textSecondary)
                        .frame(minWidth: 44, alignment: .trailing)
                        .lineLimit(1)
                }
            }

            proportionalHorizontalBar(for: stage, index: index)

            if stage.hasAnomalies {
                stageAnomalyBadges(stage.anomalies)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(stage.accessibilityLabel)
        .accessibilityValue(stage.accessibilityValue)
    }

    private func proportionalHorizontalBar(for stage: ObserveFunnelStage, index: Int) -> some View {
        GeometryReader { geometry in
            let fullWidth = max(geometry.size.width, 0)
            let fillWidth: CGFloat =
                stage.isMissingData
                ? 0
                : max(fullWidth * CGFloat(stage.barFraction), stage.barFraction > 0 ? 4 : 0)

            ZStack(alignment: .leading) {
                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                    .fill(ObserveColors.surfaceTrack)

                if stage.isMissingData {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .strokeBorder(
                            ObserveColors.borderStrong,
                            style: StrokeStyle(lineWidth: 1, dash: [4, 3])
                        )
                } else if fillWidth > 0 {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .fill(stageFillColor(for: stage, index: index))
                        .frame(width: min(fillWidth, fullWidth))
                }
            }
        }
        .frame(height: 12)
        .accessibilityHidden(true)
    }

    internal func stageAnomalyBadges(_ anomalies: [ObserveFunnelAnomalyFlag]) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            ForEach(anomalies, id: \.self) { anomaly in
                HStack(spacing: ObserveSpacing.xxs) {
                    Image(systemName: anomaly.systemImageName)
                        .font(ObserveTypography.microLabel)
                    Text(anomaly.badgeText)
                        .font(ObserveTypography.microLabel)
                }
                .foregroundStyle(ObserveColors.severityWarning)
                .padding(.horizontal, ObserveSpacing.xs)
                .padding(.vertical, 2)
                .background(ObserveColors.severityWarningSurface, in: Capsule())
            }
        }
        .accessibilityHidden(true)
    }

    internal func stageFillColor(for stage: ObserveFunnelStage, index: Int) -> Color {
        if stage.anomalies.contains(.nonMonotonicIncrease) {
            return ObserveColors.severityWarning
        }
        return ObserveColors.chartSeries(at: index)
    }
}
