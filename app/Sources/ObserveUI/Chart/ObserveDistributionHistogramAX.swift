// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveDistributionHistogramChart`` for VoiceOver and Audio Graphs.
public struct ObserveHistogramAccessibilityModel: Sendable {
    public let title: String
    public let histogram: ObserveDistributionHistogramModel
    public let locale: Locale

    public init(
        title: String,
        histogram: ObserveDistributionHistogramModel,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.histogram = histogram
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting sample count, bin count, spread, and key estimated quantiles.
    public func makeSummary() -> String {
        let summary = histogram.summary
        guard summary.totalCount >= 1, !histogram.series.isEmpty else {
            return "\(title), no distribution samples available."
        }

        let sampleWord = summary.totalCount == 1 ? "sample" : "samples"
        let binCount = histogram.totalBinCount
        let binWord = binCount == 1 ? "bin" : "bins"
        let modePrefix = histogram.displayMode == .cdf ? "cumulative distribution, " : ""
        let header =
            "\(title), \(modePrefix)\(summary.formattedTotalCount) \(sampleWord) across \(binCount) \(binWord)"
        var parts = [header]

        if histogram.series.count > 1 {
            parts.append("\(histogram.series.count) groups")
        }
        parts.append("min \(summary.formattedMin)")
        if let formattedP50 = summary.formattedP50 {
            parts.append("estimated p50 \(formattedP50)")
        }
        if let formattedP99 = summary.formattedP99 {
            parts.append("estimated p99 \(formattedP99)")
        }
        parts.append("max \(summary.formattedMax)")
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing numeric value bins and sample counts (or CDF shares) to Audio Graphs.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = histogram.unit
        let capturedLocale = locale
        let xDomain = ObserveDistributionHistogramGeometry.xDomain(for: histogram)
        let yDomain = ObserveDistributionHistogramGeometry.yDomain(for: histogram)
        let xAxisTitle = capturedUnit.unitLabel.isEmpty ? "Value" : "Value (\(capturedUnit.unitLabel))"
        let xAxis = AXNumericDataAxisDescriptor(
            title: xAxisTitle,
            range: xDomain,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }
        let yAxis = makeYAxisDescriptor(yDomain: yDomain, locale: capturedLocale)
        let seriesDescriptors = makeSeriesDescriptors()

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: seriesDescriptors
        )
    }

    private func makeYAxisDescriptor(
        yDomain: ClosedRange<Double>,
        locale capturedLocale: Locale
    ) -> AXNumericDataAxisDescriptor {
        if histogram.displayMode == .cdf {
            return AXNumericDataAxisDescriptor(
                title: "Cumulative share (%)",
                range: yDomain,
                gridlinePositions: []
            ) { value in
                ObserveDistributionHistogramGeometry.formatCumulativePercent(value, locale: capturedLocale)
            }
        }
        return AXNumericDataAxisDescriptor(
            title: "Samples",
            range: yDomain,
            gridlinePositions: []
        ) { value in
            let rounded = Int64(max(0, value.rounded()))
            let countText = ObserveDistributionHistogramGeometry.formatSampleCount(
                rounded,
                locale: capturedLocale
            )
            return "\(countText) \(rounded == 1 ? "sample" : "samples")"
        }
    }

    private func makeSeriesDescriptors() -> [AXDataSeriesDescriptor] {
        let isCDF = histogram.displayMode == .cdf
        let isContinuousCDF = isCDF && !ObserveDistributionHistogramGeometry.isDegenerate(histogram)
        return histogram.series.map { item in
            let dataPoints = item.bins.map { bin in
                if isCDF {
                    return AXDataPoint(
                        x: bin.upper,
                        y: bin.cumulativePercent,
                        label: bin.cdfAccessibilitySummary
                    )
                }
                return AXDataPoint(
                    x: bin.midpoint,
                    y: Double(bin.count),
                    label: bin.accessibilitySummary
                )
            }
            return AXDataSeriesDescriptor(
                name: item.name,
                isContinuous: isContinuousCDF,
                dataPoints: dataPoints
            )
        }
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveDistributionHistogramChart``.
public struct ObserveHistogramAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveHistogramAccessibilityModel

    public init(model: ObserveHistogramAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
