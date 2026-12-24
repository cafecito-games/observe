// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import Foundation
import SwiftUI

extension ObserveSegmentedTimeSeriesChart {
    @ChartContentBuilder
    internal func thresholdBandMark(
        threshold: ObserveChartThreshold,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>
    ) -> some ChartContent {
        let clamped = min(max(threshold.value, yDomain.lowerBound), yDomain.upperBound)
        let bandStart = threshold.direction == .above ? clamped : yDomain.lowerBound
        let bandEnd = threshold.direction == .above ? yDomain.upperBound : clamped
        if bandEnd > bandStart {
            RectangleMark(
                xStart: .value("Start", xDomain.lowerBound),
                xEnd: .value("End", xDomain.upperBound),
                yStart: .value("Breach Start", bandStart),
                yEnd: .value("Breach End", bandEnd)
            )
            .foregroundStyle(threshold.severity.color.opacity(0.08))
            .accessibilityHidden(true)
        }
    }

    @ChartContentBuilder
    internal func thresholdRuleMark(threshold: ObserveChartThresholdRule) -> some ChartContent {
        RuleMark(y: .value("Threshold", threshold.value))
            .foregroundStyle(Color.observeChartThresholdRule)
            .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 4]))
            .annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                Text(threshold.formattedLabel(unit: unit))
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(Color.observeTextTertiary)
            }
    }

    @ChartContentBuilder
    internal func baselineMarks(baseline: ObserveBaselineChartSeries, index: Int) -> some ChartContent {
        let baseColor = (baseline.color ?? ObserveColors.chartSeries(at: index)).opacity(0.50)
        let dashedStyle = ObserveChartStrokePattern.dashed.strokeStyle(lineWidth: 1.5)

        ForEach(baseline.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                PointMark(x: .value("Time", only.timestamp), y: .value(baseline.name, only.value))
                    .foregroundStyle(baseColor)
                    .symbolSize(20)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(baseline.name, point.value),
                        series: .value("Series", "baseline::\(baseline.id)::\(segment.id)")
                    )
                    .foregroundStyle(baseColor)
                    .lineStyle(dashedStyle)
                }
            }
        }
    }

    @ChartContentBuilder
    internal func seriesMarks(series item: ObserveSegmentedChartSeries, index: Int) -> some ChartContent {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)

        ForEach(item.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                PointMark(x: .value("Time", only.timestamp), y: .value(item.name, only.value))
                    .foregroundStyle(color)
                    .symbolSize(28)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(item.name, point.value),
                        series: .value("Series", "\(item.id)::\(segment.id)")
                    )
                    .foregroundStyle(color)
                    .lineStyle(pattern.strokeStyle(lineWidth: 2.0))
                }
            }
        }
    }

    internal static func makeHoverTooltipData(
        from snapshot: ObserveTimeSeriesTooltipSnapshot
    ) -> ObserveChartHoverTooltipData {
        ObserveChartHoverTooltipData(
            snappedDate: snapshot.selectedTimestamp,
            timestampText: snapshot.formattedSelectedTimestamp,
            rows: snapshot.entries.map { entry in
                ObserveChartHoverTooltipRow(
                    id: entry.id,
                    color: entry.color,
                    name: entry.seriesName,
                    value: entry.formattedCurrentValue ?? "—"
                )
            }
        )
    }

    internal static let tooltipScrollThreshold = 3
    internal static let tooltipScrollMaxHeight: CGFloat = 72

    internal func tooltipDisplayEntries(
        for snapshot: ObserveTimeSeriesTooltipSnapshot
    ) -> [ObserveTimeSeriesTooltipSeriesEntry] {
        snapshot.entries
    }

    internal func shouldScrollTooltip(for snapshot: ObserveTimeSeriesTooltipSnapshot) -> Bool {
        snapshot.entries.count > Self.tooltipScrollThreshold
    }

    internal func tooltipBanner(_ snapshot: ObserveTimeSeriesTooltipSnapshot) -> some View {
        let entries = tooltipDisplayEntries(for: snapshot)
        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(snapshot.formattedSelectedTimestamp)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(Color.observeTextTertiary)
            if shouldScrollTooltip(for: snapshot) {
                ScrollView(.vertical, showsIndicators: true) {
                    VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                        ForEach(entries) { entry in
                            tooltipEntryRow(entry)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: Self.tooltipScrollMaxHeight)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    ForEach(entries) { entry in
                        tooltipEntryRow(entry)
                    }
                }
            }
        }
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(ObserveColors.surfaceElevated.opacity(0.95), in: RoundedRectangle(cornerRadius: 6))
    }

    private func tooltipEntryRow(_ entry: ObserveTimeSeriesTooltipSeriesEntry) -> some View {
        let baselineSummary: String? = {
            if let baseVal = entry.formattedBaselineValue, let baseTime = entry.formattedBaselineOriginalTimestamp {
                return "vs \(baseVal) (\(baseTime))"
            }
            return entry.isBaselineGap ? "vs gap" : nil
        }()
        return HStack(spacing: ObserveSpacing.xs) {
            Circle()
                .fill(entry.color)
                .frame(width: 6, height: 6)
            Text(entry.seriesName)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(Color.observeTextSecondary)
                .lineLimit(1)
            Text(entry.formattedCurrentValue ?? "—")
                .font(ObserveTypography.codeCompact.monospacedDigit())
                .foregroundStyle(Color.observeTextPrimary)
            if entry.hasBaselineSeries, let baselineSummary {
                Text(baselineSummary)
                    .font(ObserveTypography.codeCompact.monospacedDigit())
                    .foregroundStyle(Color.observeTextTertiary)
                    .lineLimit(1)
            }
        }
    }

    @ViewBuilder
    internal var legendView: some View {
        switch legendStyle {
        case .hidden:
            EmptyView()
        case .compact:
            compactLegendView
        case .detailed:
            detailedLegendView
        }
    }

    private var compactLegendView: some View {
        let baselineLegendLabel = comparisonLabel ?? baselineSeries.first?.comparisonLabel
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    HStack(spacing: ObserveSpacing.xs) {
                        ObserveChartPatternSwatch(
                            color: item.color ?? ObserveColors.chartSeries(at: index),
                            pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                        )
                        Text(item.name)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextSecondary)
                    }
                }
                if !baselineSeries.isEmpty, let label = baselineLegendLabel {
                    let swatchColor = (baselineSeries.first?.color ?? ObserveColors.chartSeries(at: 0)).opacity(0.50)
                    HStack(spacing: ObserveSpacing.xs) {
                        ObserveChartPatternSwatch(color: swatchColor, pattern: .dashed)
                        Text(label)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextTertiary)
                    }
                }
            }
        }
    }

    private var detailedLegendView: some View {
        VStack(spacing: ObserveSpacing.xs) {
            ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                let summary =
                    item.formattedSummaryValue
                    ?? item.summaryValue.map { ObserveChartValueFormatter.formatValue($0, unit: unit) }
                HStack(spacing: ObserveSpacing.sm) {
                    ObserveChartPatternSwatch(
                        color: item.color ?? ObserveColors.chartSeries(at: index),
                        pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                    )
                    Text(item.name).font(ObserveTypography.code).foregroundStyle(Color.observeTextPrimary)
                        .lineLimit(1)
                    Spacer(minLength: ObserveSpacing.sm)
                    if let summary {
                        Text(summary).font(ObserveTypography.captionSemibold.monospacedDigit())
                            .foregroundStyle(Color.observeTextPrimary)
                    }
                }
            }
        }
    }
}
