// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Legend rendered beneath multi-series `ObserveChart` views, displaying each series' color, dash pattern,
/// optional summary value, and optional delta.
struct ObserveChartLegendView: View {
    let series: [ObserveChartSeries]
    let unit: ObserveChartUnit
    let style: ObserveChartLegendStyle

    var body: some View {
        switch style {
        case .hidden:
            EmptyView()
        case .compact:
            compactLegend
        case .detailed:
            detailedLegend
        }
    }

    private var compactLegend: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    HStack(spacing: ObserveSpacing.xs) {
                        SeriesPatternSwatch(
                            color: item.color ?? ObserveColors.chartSeries(at: index),
                            pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                        )
                        Text(item.name)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextSecondary)
                    }
                }
            }
        }
    }

    private var detailedLegend: some View {
        VStack(spacing: 0) {
            ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                detailedRow(for: item, index: index)
                if index < series.count - 1 {
                    Divider()
                        .overlay(Color.observeBorderSubtle)
                }
            }
        }
    }

    private func detailedRow(for item: ObserveChartSeries, index: Int) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            SeriesPatternSwatch(
                color: item.color ?? ObserveColors.chartSeries(at: index),
                pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
            )
            Text(item.name)
                .font(ObserveTypography.code)
                .foregroundStyle(Color.observeTextPrimary)
                .lineLimit(1)
            Spacer(minLength: ObserveSpacing.sm)
            if let summary = item.resolvedSummaryValue {
                Text(ObserveChartValueFormatter.formatValue(summary, unit: unit))
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(Color.observeTextPrimary)
            }
            if let delta = item.delta {
                Text(delta.label)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(delta.severity.color)
                    .frame(minWidth: 44, alignment: .trailing)
            }
        }
        .padding(.vertical, ObserveSpacing.sm)
    }
}

/// Visual legend swatch displaying a series' exact color and dash pattern.
private struct SeriesPatternSwatch: View {
    let color: Color
    let pattern: ObserveChartStrokePattern

    var body: some View {
        SwatchLineShape()
            .stroke(color, style: pattern.strokeStyle(lineWidth: 2.2))
            .frame(width: 20, height: 8)
            .accessibilityHidden(true)
    }
}

private struct SwatchLineShape: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.minX, y: rect.midY))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
        return path
    }
}
