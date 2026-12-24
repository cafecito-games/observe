// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

private enum ObserveChartPreviewData {
    static let referenceDate = Date(timeIntervalSince1970: 1_765_195_200)  // 2025-12-08 12:00:00 UTC

    static func hourlyPoints(_ values: [Double]) -> [ObserveChartPoint] {
        let count = max(values.count - 1, 1)
        let start = referenceDate.addingTimeInterval(-3600)
        let step = 3600.0 / Double(count)
        return values.enumerated().map { index, value in
            ObserveChartPoint(timestamp: start.addingTimeInterval(step * Double(index)), value: value)
        }
    }

    static let latencyBreachPoints: [ObserveChartPoint] = hourlyPoints([
        420, 445, 410, 465, 455, 505, 490, 595, 650, 780, 910, 1065, 1190, 1284,
    ])

    static let searchLatencyPoints: [ObserveChartPoint] = hourlyPoints([
        510, 525, 502, 534, 515, 528, 508, 520, 535, 512, 526, 540, 518, 531,
    ])

    static let webLatencyPoints: [ObserveChartPoint] = hourlyPoints([
        310, 295, 318, 300, 322, 305, 294, 315, 302, 320, 306, 312, 298, 303,
    ])

    static let crashFreePoints: [ObserveChartPoint] = hourlyPoints([
        99.82, 99.79, 99.81, 99.77, 99.74, 99.69, 99.64, 99.58, 99.51, 99.46, 99.42,
    ])

    static let issueHistogramBuckets: [ObserveChartHistogramBucket] = {
        let counts: [Double] = [
            6, 5, 7, 6, 8, 6, 5, 7, 6, 9, 8, 7,
            6, 8, 7, 9, 8, 10, 14, 22, 34, 46, 56, 60,
        ]
        let start = referenceDate.addingTimeInterval(-24 * 3600)
        return counts.enumerated().map { index, count in
            let bucketStart = start.addingTimeInterval(Double(index) * 3600)
            let bucketEnd = bucketStart.addingTimeInterval(3300)
            let tone: ObserveChartBarTone = index >= 19 ? .severity(.critical) : .neutral
            return ObserveChartHistogramBucket(
                id: "hour-\(index)",
                start: bucketStart,
                end: bucketEnd,
                value: count,
                tone: tone
            )
        }
    }()

    static let logVolumeBuckets: [ObserveChartHistogramBucket] = {
        let counts: [Double] = [
            8, 6, 9, 7, 10, 8, 11, 9, 8, 12, 10, 9, 13, 11, 10,
            14, 12, 16, 19, 21, 24, 26, 27, 25, 28, 26, 29, 27, 30, 28,
        ]
        let start = referenceDate.addingTimeInterval(-15 * 60)
        return counts.enumerated().map { index, count in
            let bucketStart = start.addingTimeInterval(Double(index) * 30)
            let bucketEnd = bucketStart.addingTimeInterval(26)
            let tone: ObserveChartBarTone
            if index >= 18 {
                tone = .severity(.critical)
            } else if index >= 15 {
                tone = .severity(.warning)
            } else {
                tone = .neutral
            }
            return ObserveChartHistogramBucket(
                id: "log-\(index)",
                start: bucketStart,
                end: bucketEnd,
                value: count,
                tone: tone
            )
        }
    }()
}

#Preview("Alert Threshold + Breach (Dark)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("api.latency.p99")
            .font(ObserveTypography.detailTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            name: "api.latency.p99",
            points: ObserveChartPreviewData.latencyBreachPoints,
            color: .severityCritical,
            unit: .milliseconds,
            threshold: .above(800, label: "threshold 800 ms"),
            showAreaFill: true
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#Preview("Alert Threshold + Breach (Light)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("api.latency.p99")
            .font(ObserveTypography.detailTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            name: "api.latency.p99",
            points: ObserveChartPreviewData.latencyBreachPoints,
            color: .severityCritical,
            unit: .milliseconds,
            threshold: .above(800, label: "threshold 800 ms"),
            showAreaFill: true
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.light)
}

#Preview("Below-Threshold Breach (Crash-Free Rate)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("sessions.crash_free_rate")
            .font(ObserveTypography.detailTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            name: "sessions.crash_free_rate",
            points: ObserveChartPreviewData.crashFreePoints,
            color: .severityWarning,
            unit: .percent,
            threshold: .below(99.5, label: "min 99.5%", severity: .warning),
            showAreaFill: false
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#Preview("Multi-Series Line + Legend (Dark)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("api.latency · p99 by service")
            .font(ObserveTypography.cardTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            series: [
                ObserveChartSeries(
                    name: "checkout-api",
                    points: ObserveChartPreviewData.latencyBreachPoints,
                    showTerminalPoint: true,
                    delta: .percentage(191, severity: .critical)
                ),
                ObserveChartSeries(
                    name: "search-api",
                    points: ObserveChartPreviewData.searchLatencyPoints,
                    delta: .percentage(2)
                ),
                ObserveChartSeries(
                    name: "web-bff",
                    points: ObserveChartPreviewData.webLatencyPoints,
                    delta: .percentage(-1)
                ),
            ],
            unit: .milliseconds,
            legend: .detailed
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#Preview("Multi-Series Line + Legend (Light)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("api.latency · p99 by service")
            .font(ObserveTypography.cardTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            series: [
                ObserveChartSeries(
                    name: "checkout-api",
                    points: ObserveChartPreviewData.latencyBreachPoints,
                    showTerminalPoint: true,
                    delta: .percentage(191, severity: .critical)
                ),
                ObserveChartSeries(
                    name: "search-api",
                    points: ObserveChartPreviewData.searchLatencyPoints,
                    delta: .percentage(2)
                ),
                ObserveChartSeries(
                    name: "web-bff",
                    points: ObserveChartPreviewData.webLatencyPoints,
                    delta: .percentage(-1)
                ),
            ],
            unit: .milliseconds,
            legend: .detailed
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.light)
}

#Preview("Area Fill Chart") {
    VStack(alignment: .leading, spacing: ObserveSpacing.md) {
        Text("checkout-api throughput")
            .font(ObserveTypography.cardTitle)
            .foregroundStyle(Color.observeTextPrimary)
        ObserveChart(
            name: "requests",
            points: ObserveChartPreviewData.latencyBreachPoints,
            color: .observeAccent,
            unit: .perSecond,
            showAreaFill: true
        )
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#Preview("Event & Log Histograms") {
    VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("EVENTS PER HOUR")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(Color.observeTextMuted)
            ObserveChart.histogram(
                buckets: ObserveChartPreviewData.issueHistogramBuckets,
                unit: .count,
                showAxes: false,
                accessibilityTitle: "Events per hour",
                height: 68
            )
        }
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("MATCHING LOG VOLUME")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(Color.observeTextMuted)
            ObserveChart.histogram(
                buckets: ObserveChartPreviewData.logVolumeBuckets,
                unit: .count,
                showAxes: false,
                accessibilityTitle: "Matching log volume",
                height: 30
            )
        }
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#Preview("Sparklines (Alert Card & Issue Row)") {
    VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("api.latency.p99")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(Color.observeTextPrimary)
            ObserveChart.sparkline(
                points: ObserveChartPreviewData.latencyBreachPoints,
                color: .severityCritical,
                threshold: .above(800),
                showAreaFill: true,
                unit: .milliseconds,
                accessibilityTitle: "api.latency.p99 last hour",
                height: 40
            )
        }
        .padding(ObserveSpacing.md)
        .background(Color.observeSurfaceCard, in: RoundedRectangle(cornerRadius: ObserveRadius.lg))

        HStack {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text("TimeoutError: query exceeded 5s")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(Color.observeTextPrimary)
                Text("412 events · checkout-api")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(Color.observeTextTertiary)
            }
            Spacer()
            ObserveChart.sparkline(
                points: ObserveChartPreviewData.latencyBreachPoints,
                color: .severityCritical,
                unit: .count,
                accessibilityTitle: "TimeoutError 24h trend",
                height: 26
            )
            .frame(width: 58)
        }
        .padding(ObserveSpacing.md)
        .background(Color.observeSurfaceCard, in: RoundedRectangle(cornerRadius: ObserveRadius.lg))
    }
    .padding(ObserveSpacing.xl)
    .background(Color.observeBackground)
    .preferredColorScheme(.dark)
}

#if DEBUG
    #Preview("Token parity (Dark)") {
        ObserveTokenParityGallery()
            .preferredColorScheme(.dark)
    }

    #Preview("Token parity (Light)") {
        ObserveTokenParityGallery()
            .preferredColorScheme(.light)
    }
#endif
