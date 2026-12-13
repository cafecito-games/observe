// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Swift Charts `SectorMark` pie and donut chart with optional donut center total, configurable
/// slice labels, an always-present ranked text percentage breakdown, compact/regular layout
/// adaptation, and full VoiceOver + Audio Graphs accessibility.
@MainActor
public struct ObservePieChart: View {
    /// Minimum slice fraction required before drawing an inline annotation directly on the arc.
    public static let minimumInlineAnnotationShare: Double = 0.08

    @Environment(\.horizontalSizeClass) private var horizontalSizeClass

    public let slices: [ObservePieSlice]
    public let style: ObservePieStyle
    public let labelMode: ObservePieLabelMode
    public let showTotal: Bool
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let accessibilityTitle: String

    public init(
        slices: [ObservePieSlice],
        style: ObservePieStyle = .pie,
        labelMode: ObservePieLabelMode = .percent,
        showTotal: Bool = false,
        total: Double,
        formattedTotal: String,
        unit: ObserveChartUnit = .count,
        accessibilityTitle: String = "Pie chart"
    ) {
        self.slices = slices
        self.style = style
        self.labelMode = labelMode
        self.showTotal = showTotal
        self.total = total
        self.formattedTotal = formattedTotal
        self.unit = unit
        self.accessibilityTitle = accessibilityTitle
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObservePieAccessibilityModel {
        ObservePieAccessibilityModel(
            title: accessibilityTitle,
            style: style,
            slices: slices,
            total: total,
            formattedTotal: formattedTotal,
            unit: unit,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let model = accessibilityModel()

        Group {
            if horizontalSizeClass == .regular {
                HStack(alignment: .center, spacing: ObserveSpacing.lg) {
                    sectorChart
                        .frame(minWidth: 148, idealWidth: 168, maxWidth: 184, minHeight: 148, idealHeight: 168)

                    breakdownList
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    sectorChart
                        .frame(maxWidth: .infinity)
                        .frame(height: 168)

                    breakdownList
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(model.makeSummary())
        .accessibilityChartDescriptor(ObservePieAXBridge(model: model))
    }

    private var sectorChart: some View {
        Chart(slices) { slice in
            SectorMark(
                angle: .value("Value", slice.value),
                innerRadius: .ratio(style.innerRadiusRatio),
                angularInset: slices.count > 1 ? 1.5 : 0
            )
            .cornerRadius(ObserveRadius.xs)
            .foregroundStyle(sliceColor(for: slice))
            .annotation(position: .overlay) {
                if let text = inlineAnnotationText(for: slice) {
                    Text(text)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .padding(.horizontal, ObserveSpacing.xs)
                        .padding(.vertical, ObserveSpacing.xxs)
                        .background(ObserveColors.surfaceCard.opacity(0.88), in: Capsule())
                        .lineLimit(1)
                        .minimumScaleFactor(0.75)
                }
            }
        }
        .chartLegend(.hidden)
        .chartBackground { proxy in
            if style == .donut && showTotal {
                GeometryReader { geometry in
                    if let plotFrame = proxy.plotFrame {
                        let frame = geometry[plotFrame]
                        donutCenterTotal
                            .frame(maxWidth: frame.width * 0.54)
                            .position(x: frame.midX, y: frame.midY)
                    }
                }
            }
        }
        .accessibilityHidden(true)
    }

    private var donutCenterTotal: some View {
        VStack(spacing: ObserveSpacing.xxs) {
            Text("TOTAL")
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)

            Text(formattedTotal)
                .font(ObserveTypography.statValue)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .minimumScaleFactor(0.65)
        }
        .multilineTextAlignment(.center)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Total \(formattedTotal)")
    }

    private var breakdownList: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(slices) { slice in
                breakdownRow(for: slice)
            }

            Divider()
                .overlay(ObserveColors.borderSubtle)
                .padding(.vertical, ObserveSpacing.xxs)

            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text("Total")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)

                Spacer(minLength: ObserveSpacing.sm)

                Text(formattedTotal)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Total: \(formattedTotal)")
        }
    }

    private func breakdownRow(for slice: ObservePieSlice) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
            HStack(alignment: .center, spacing: ObserveSpacing.xs) {
                sliceSwatch(for: slice)

                VStack(alignment: .leading, spacing: 0) {
                    Text(slice.label)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)

                    if slice.isOther && slice.groupedCount > 1 {
                        Text("\(slice.groupedCount) groups")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .lineLimit(1)
                    }
                }
            }

            Spacer(minLength: ObserveSpacing.sm)

            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text(slice.formattedPercentage)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text(slice.formattedValue)
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(slice.accessibilitySummary)
    }

    @ViewBuilder
    private func sliceSwatch(for slice: ObservePieSlice) -> some View {
        if slice.isOther {
            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                .fill(sliceColor(for: slice))
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .stroke(ObserveColors.borderStrong, lineWidth: 1)
                )
                .frame(width: 10, height: 10)
                .accessibilityHidden(true)
        } else {
            Circle()
                .fill(sliceColor(for: slice))
                .frame(width: 10, height: 10)
                .accessibilityHidden(true)
        }
    }

    private func inlineAnnotationText(for slice: ObservePieSlice) -> String? {
        guard labelMode != .none, slice.share >= Self.minimumInlineAnnotationShare else {
            return nil
        }
        return slice.annotationText(for: labelMode)
    }

    private func sliceColor(for slice: ObservePieSlice) -> Color {
        slice.isOther ? ObserveColors.chartNeutralBar : ObserveColors.chartSeries(at: slice.paletteIndex)
    }
}
