// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `log_volume` dashboard widget.
///
/// Renders stacked severity bars deterministically with `.error` and `.fatal` on top, non-color
/// severity count badges, honest bounded-sample captions when evidence is truncated, and
/// `AXChartDescriptor` accessibility over the underlying ``LogVolumeSummary``.
@MainActor
public struct DashboardLogVolumeWidgetView: View {
    public let presentation: DashboardLogVolumePresentation
    public let rowHeight: DashboardRowHeight
    public let presentationMode: DashboardPresentationMode

    public init(
        presentation: DashboardLogVolumePresentation,
        rowHeight: DashboardRowHeight = .medium,
        presentationMode: DashboardPresentationMode = .viewer
    ) {
        self.presentation = presentation
        self.rowHeight = rowHeight
        self.presentationMode = presentationMode
    }

    public var body: some View {
        if presentation.isEmpty {
            if presentation.isTruncated {
                DashboardWidgetEmptyView(
                    systemImage: "chart.bar.xaxis",
                    title: "Search incomplete",
                    subtitle: "No matches found in the portion searched so far. Narrow the time range or filters."
                )
            } else {
                DashboardWidgetEmptyView(
                    systemImage: "chart.bar.xaxis",
                    title: "No matching logs",
                    subtitle: "No logs matched this query in the selected time range."
                )
            }
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                levelSummaryStrip

                stackedHistogramChart
                    .frame(height: resolvedChartHeight)

                if let sampleCaption = presentation.sampleCaption {
                    truncationNotice(sampleCaption)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private var resolvedChartHeight: CGFloat {
        switch (rowHeight, presentationMode) {
        case (.compact, .viewer):
            return 64
        case (.medium, .viewer):
            return 108
        case (.tall, .viewer):
            return 164
        case (.compact, .glance):
            return 92
        case (.medium, .glance):
            return 148
        case (.tall, .glance):
            return 216
        }
    }

    private var levelSummaryStrip: some View {
        ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
            ForEach(presentation.levelSummaries) { summary in
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: summary.symbolName)
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(color(for: summary.level))
                        .accessibilityHidden(true)

                    Text("\(summary.code) \(DashboardTelemetryFormatting.formatCount(summary.count))")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(textColor(for: summary.level))
                }
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xxs)
                .background(surfaceColor(for: summary.level))
                .overlay(
                    Capsule()
                        .stroke(borderColor(for: summary.level), lineWidth: 1)
                )
                .clipShape(Capsule())
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(summary.level.rawValue): \(summary.count)")
            }
        }
    }

    private var stackedHistogramChart: some View {
        let xDomain = presentation.windowStart...presentation.windowEnd
        let maxY = max(Double(presentation.peakBucketCount), 1)
        let yDomain = 0.0...(maxY * 1.1)
        let duration = presentation.windowEnd.timeIntervalSince(presentation.windowStart)
        let tickDates = ObserveChartTimeAxis.tickDates(
            in: xDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration, compact: rowHeight == .compact)
        )
        let accessibleChart = ObserveChart.histogram(
            buckets: presentation.histogramSummary.buckets,
            unit: .count,
            timeRange: xDomain,
            showAxes: rowHeight != .compact,
            accessibilityTitle: "Log volume by severity"
        )
        let accessibleModel = accessibleChart.accessibilityModel()

        return Chart {
            stackedBarMarks
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: yDomain)
        .chartLegend(.hidden)
        .chartXAxis(rowHeight == .compact ? .hidden : .visible)
        .chartYAxis(rowHeight == .compact ? .hidden : .visible)
        .chartXAxis {
            AxisMarks(values: tickDates) { value in
                if let date = value.as(Date.self) {
                    AxisValueLabel {
                        Text(ObserveChartTimeAxis.formatTick(date, in: xDomain))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textMuted)
                    }
                }
            }
        }
        .chartYAxis {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { value in
                AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                    .foregroundStyle(ObserveColors.chartGrid)
                if let numericValue = value.as(Double.self) {
                    AxisValueLabel {
                        Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: .count))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textMuted)
                    }
                }
            }
        }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Log volume histogram")
        .accessibilityValue(presentation.accessibilitySummary)
        .accessibilityChartDescriptor(LogVolumeChartDescriptor(model: accessibleModel))
    }

    @ChartContentBuilder
    private var stackedBarMarks: some ChartContent {
        ForEach(presentation.segments) { segment in
            let span = max(segment.end.timeIntervalSince(segment.start), 0)
            let inset = span * 0.1
            let xStart = segment.start.addingTimeInterval(inset)
            let xEnd = segment.end.addingTimeInterval(-inset)
            RectangleMark(
                xStart: .value("Start", xStart),
                xEnd: .value("End", xEnd > xStart ? xEnd : segment.end),
                yStart: .value("Base", Double(segment.yStart)),
                yEnd: .value("Top", Double(segment.yEnd))
            )
            .foregroundStyle(color(for: segment.level))
            .cornerRadius(ObserveRadius.xs)
        }
    }

    private func truncationNotice(_ message: String) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Image(systemName: presentation.isTruncated ? "info.circle.fill" : "clock.arrow.circlepath")
                .font(ObserveTypography.caption)
                .foregroundStyle(presentation.isTruncated ? ObserveColors.severityWarning : ObserveColors.textTertiary)
                .accessibilityHidden(true)

            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(presentation.isTruncated ? ObserveColors.severityWarning : ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
    }

    private func color(for level: LogLevel) -> Color {
        switch level {
        case .fatal:
            return ObserveColors.severityCritical
        case .error:
            return ObserveColors.severityCritical.opacity(0.78)
        case .warn:
            return ObserveColors.severityWarning
        case .info:
            return ObserveColors.accent
        case .debug:
            return ObserveColors.chartNeutralBar
        case .trace:
            return ObserveColors.textMuted.opacity(0.65)
        }
    }

    private func textColor(for level: LogLevel) -> Color {
        switch level {
        case .fatal, .error:
            return ObserveColors.severityCritical
        case .warn:
            return ObserveColors.severityWarning
        case .info:
            return ObserveColors.accentText
        case .debug, .trace:
            return ObserveColors.textSecondary
        }
    }

    private func surfaceColor(for level: LogLevel) -> Color {
        switch level {
        case .fatal, .error:
            return ObserveColors.severityCriticalSurface
        case .warn:
            return ObserveColors.severityWarningSurface
        case .info:
            return ObserveColors.accentSurface
        case .debug, .trace:
            return ObserveColors.surfaceControl
        }
    }

    private func borderColor(for level: LogLevel) -> Color {
        switch level {
        case .fatal, .error:
            return ObserveColors.severityCriticalBorder
        case .warn:
            return ObserveColors.severityWarningBorder
        case .info:
            return ObserveColors.accentBorder
        case .debug, .trace:
            return ObserveColors.borderDefault
        }
    }
}

private struct LogVolumeChartDescriptor: AXChartDescriptorRepresentable {
    let model: ObserveChartAccessibilityModel

    func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }

    func updateChartDescriptor(_ descriptor: AXChartDescriptor) {
        let updated = model.makeChartDescriptor()
        descriptor.title = updated.title
        descriptor.summary = updated.summary
        descriptor.xAxis = updated.xAxis
        descriptor.yAxis = updated.yAxis
        descriptor.series = updated.series
    }
}
