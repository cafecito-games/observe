// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import Foundation
import SwiftUI

extension ObserveStackedAreaChart {
    @ChartContentBuilder
    internal func chartPlotContent() -> some ChartContent {
        ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
            stackedSeriesMarks(item: item, index: index)
        }

        if let threshold, threshold.value.isFinite {
            let thresholdUnit: ObserveChartUnit = mode == .percent ? .percent : unit
            RuleMark(y: .value("Threshold", threshold.value))
                .foregroundStyle(Color.observeChartThresholdRule)
                .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 4]))
                .annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                    Text(threshold.formattedLabel(unit: thresholdUnit))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextTertiary)
                }
        }

        if allowsInteraction, let inspection = activeInspection {
            RuleMark(x: .value("Selected", inspection.timestamp))
                .foregroundStyle(ObserveColors.textTertiary.opacity(0.6))
                .lineStyle(StrokeStyle(lineWidth: 1, dash: [2, 2]))
        }
    }

    @AxisContentBuilder
    internal func xAxisContent(xTicks: [Date], xDomain: ClosedRange<Date>) -> some AxisContent {
        AxisMarks(values: xTicks) { value in
            if let date = value.as(Date.self) {
                AxisValueLabel {
                    Text(ObserveChartTimeAxis.formatTick(date, in: xDomain))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                }
            }
        }
    }

    @AxisContentBuilder
    internal func yAxisContent() -> some AxisContent {
        if mode == .percent {
            AxisMarks(position: .leading, values: [0.0, 50.0, 100.0]) { value in
                AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                    .foregroundStyle(Color.observeChartGrid)
                if let numericValue = value.as(Double.self) {
                    AxisValueLabel {
                        Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: .percent))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextMuted)
                    }
                }
            }
        } else {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { value in
                AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                    .foregroundStyle(Color.observeChartGrid)
                if let numericValue = value.as(Double.self) {
                    AxisValueLabel {
                        Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: unit))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextMuted)
                    }
                }
            }
        }
    }

    @ChartContentBuilder
    private func stackedSeriesMarks(item: ObserveStackedAreaSeries, index: Int) -> some ChartContent {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)

        ForEach(item.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                RuleMark(
                    x: .value("Time", only.timestamp),
                    yStart: .value("Start", only.yStart),
                    yEnd: .value("End", only.yEnd)
                )
                .foregroundStyle(color.opacity(0.45))
                .lineStyle(StrokeStyle(lineWidth: 4, lineCap: .butt))

                PointMark(x: .value("Time", only.timestamp), y: .value(item.name, only.yEnd))
                    .foregroundStyle(color)
                    .symbolSize(24)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    AreaMark(
                        x: .value("Time", point.timestamp),
                        yStart: .value("Start", point.yStart),
                        yEnd: .value("End", point.yEnd),
                        series: .value("Area", "\(item.id)::\(segment.id)")
                    )
                    .foregroundStyle(color.opacity(0.28))
                }
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(item.name, point.yEnd),
                        series: .value("Stroke", "\(item.id)::stroke::\(segment.id)")
                    )
                    .foregroundStyle(color)
                    .lineStyle(pattern.strokeStyle(lineWidth: 1.75))
                }
            }
        }
    }

    internal func coverageBanner(_ notice: String) -> some View {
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

    internal func bucketInspectionBanner(
        _ inspection: ObserveStackedAreaBucketInspection,
        in xDomain: ClosedRange<Date>
    ) -> some View {
        let timeLabel = ObserveChartTimeAxis.formatTick(inspection.timestamp, in: xDomain)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.sm) {
                Text(timeLabel)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)

                switch inspection.state {
                case .populated(let entries, _, let formattedTotal, let isPartial):
                    ForEach(entries) { entry in
                        HStack(spacing: ObserveSpacing.xxs) {
                            ObserveChartPatternSwatch(color: entry.color, pattern: entry.strokePattern)
                            Text(entry.seriesName)
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textSecondary)
                            Text(formattedBucketEntryValue(entry))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textPrimary)
                        }
                    }
                    Text("Total \(formattedTotal)")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                    if isPartial {
                        Text("Partial")
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.severityWarning)
                    }
                case .zeroTotal:
                    Text("Zero total — share undefined")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.severityWarning)
                case .gap:
                    Text("Gap — no samples")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xxs)
        }
        .background(ObserveColors.surfaceElevated)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private func formattedBucketEntryValue(_ entry: ObserveStackedAreaBucketEntry) -> String {
        if mode == .percent, let share = entry.formattedSharePercent {
            return "\(share) (\(entry.formattedRawValue))"
        }
        return entry.formattedRawValue
    }

    internal var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    HStack(spacing: ObserveSpacing.xs) {
                        ObserveChartPatternSwatch(
                            color: item.color ?? ObserveColors.chartSeries(at: index),
                            pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                        )
                        Text(item.name)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                        if let summaryText = formattedLegendSummary(for: item) {
                            Text(summaryText)
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textPrimary)
                        }
                    }
                }
            }
        }
    }

    private func formattedLegendSummary(for item: ObserveStackedAreaSeries) -> String? {
        if mode == .percent {
            if let share = item.formattedSummaryShare, let raw = item.formattedSummaryValue {
                return "\(share) (\(raw))"
            }
            return item.formattedSummaryShare ?? item.formattedSummaryValue
        }
        return item.formattedSummaryValue
    }
}
