// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Single vertex along a cumulative distribution function (CDF) curve emitted by
/// ``ObserveDistributionHistogramGeometry/cdfPolylineVertices(for:)``.
public struct ObserveDistributionCDFVertex: Sendable, Hashable, Identifiable {
    public let id: String
    public let seriesID: String
    public let seriesIndex: Int
    public let seriesName: String
    public let x: Double
    public let y: Double
    public let isPointMarker: Bool
    public let color: Color?

    public init(
        id: String,
        seriesID: String,
        seriesIndex: Int,
        seriesName: String,
        x: Double,
        y: Double,
        isPointMarker: Bool = false,
        color: Color? = nil
    ) {
        self.id = id
        self.seriesID = seriesID
        self.seriesIndex = seriesIndex
        self.seriesName = seriesName
        self.x = x
        self.y = y
        self.isPointMarker = isPointMarker
        self.color = color
    }
}

/// Per-series bucket readout resolved for interactive CDF inspection tooltips.
public struct ObserveDistributionCDFInspectionEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let seriesIndex: Int
    public let seriesName: String
    public let binRange: String
    public let binCount: Int64
    public let formattedBinCount: String
    public let cumulativeCount: Int64
    public let formattedCumulativeCount: String
    public let cumulativePercent: Double
    public let formattedCumulativePercent: String
    public let upperBound: Double
    public let color: Color?

    public init(
        id: String,
        seriesIndex: Int,
        seriesName: String,
        binRange: String,
        binCount: Int64,
        formattedBinCount: String,
        cumulativeCount: Int64,
        formattedCumulativeCount: String,
        cumulativePercent: Double,
        formattedCumulativePercent: String,
        upperBound: Double,
        color: Color? = nil
    ) {
        self.id = id
        self.seriesIndex = seriesIndex
        self.seriesName = seriesName
        self.binRange = binRange
        self.binCount = binCount
        self.formattedBinCount = formattedBinCount
        self.cumulativeCount = cumulativeCount
        self.formattedCumulativeCount = formattedCumulativeCount
        self.cumulativePercent = cumulativePercent
        self.formattedCumulativePercent = formattedCumulativePercent
        self.upperBound = upperBound
        self.color = color
    }
}

/// Interactive CDF inspection snapshot resolved for a selected X value across all series.
public struct ObserveDistributionCDFInspectionSnapshot: Sendable, Hashable {
    public let selectedX: Double
    public let formattedSelectedX: String
    public let entries: [ObserveDistributionCDFInspectionEntry]

    public init(
        selectedX: Double,
        formattedSelectedX: String,
        entries: [ObserveDistributionCDFInspectionEntry]
    ) {
        self.selectedX = selectedX
        self.formattedSelectedX = formattedSelectedX
        self.entries = entries
    }
}

extension ObserveDistributionHistogramGeometry {
    /// Builds deterministic, monotonic non-decreasing per-series CDF polyline vertices (`0%–100%`),
    /// preserving flat zero-density plateaus across bucket gaps and degenerate single-value series.
    public static func cdfPolylineVertices(
        for model: ObserveDistributionHistogramModel
    ) -> [ObserveDistributionCDFVertex] {
        model.series.enumerated().flatMap { seriesIndex, series in
            cdfSeriesVertices(for: series, seriesIndex: seriesIndex)
        }
    }

    private static func cdfSeriesVertices(
        for series: ObserveDistributionHistogramSeries,
        seriesIndex: Int
    ) -> [ObserveDistributionCDFVertex] {
        let validBins = series.bins.filter {
            $0.count >= 1 && $0.lower.isFinite && $0.upper.isFinite && $0.lower <= $0.upper
        }
        guard !validBins.isEmpty else { return [] }

        let resolvedPercents = resolveCumulativePercents(for: validBins, totalCount: series.totalCount)
        let isSeriesDegenerate =
            series.minValue == series.maxValue
            || (validBins.count == 1 && validBins[0].lower == validBins[0].upper)

        if isSeriesDegenerate, let singleBin = validBins.first {
            return [
                makeCDFVertex(series: series, seriesIndex: seriesIndex, suffix: "step-0", x: singleBin.upper, y: 0.0),
                makeCDFVertex(
                    series: series,
                    seriesIndex: seriesIndex,
                    suffix: "point-0",
                    x: singleBin.upper,
                    y: 100.0,
                    isPointMarker: true
                ),
            ]
        }

        var vertices: [ObserveDistributionCDFVertex] = []
        if validBins[0].lower < validBins[0].upper {
            vertices.append(
                makeCDFVertex(series: series, seriesIndex: seriesIndex, suffix: "start", x: validBins[0].lower, y: 0.0)
            )
        }
        for (binIndex, bin) in validBins.enumerated() {
            if binIndex > 0, bin.lower > validBins[binIndex - 1].upper {
                vertices.append(
                    makeCDFVertex(
                        series: series,
                        seriesIndex: seriesIndex,
                        suffix: "plateau-\(binIndex)",
                        x: bin.lower,
                        y: resolvedPercents[binIndex - 1]
                    )
                )
            }
            vertices.append(
                makeCDFVertex(
                    series: series,
                    seriesIndex: seriesIndex,
                    suffix: "bin-\(binIndex)",
                    x: bin.upper,
                    y: resolvedPercents[binIndex]
                )
            )
        }
        return vertices
    }

    private static func makeCDFVertex(
        series: ObserveDistributionHistogramSeries,
        seriesIndex: Int,
        suffix: String,
        x: Double,
        y: Double,
        isPointMarker: Bool = false
    ) -> ObserveDistributionCDFVertex {
        ObserveDistributionCDFVertex(
            id: "\(series.id)::\(suffix)",
            seriesID: series.id,
            seriesIndex: seriesIndex,
            seriesName: series.name,
            x: x,
            y: y,
            isPointMarker: isPointMarker,
            color: series.color
        )
    }

    /// Resolves the active bucket per series for an interactive CDF selection at `xValue`,
    /// preserving right-endpoint inclusivity (`<= upper`) across contiguous buckets and zero-density gaps.
    public static func cdfInspectionSnapshot(
        at xValue: Double,
        in model: ObserveDistributionHistogramModel,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveDistributionCDFInspectionSnapshot? {
        guard xValue.isFinite, !model.series.isEmpty else {
            return nil
        }

        var entries: [ObserveDistributionCDFInspectionEntry] = []
        entries.reserveCapacity(model.series.count)

        for (seriesIndex, series) in model.series.enumerated() {
            let validBins = series.bins.filter {
                $0.count >= 1 && $0.lower.isFinite && $0.upper.isFinite && $0.lower <= $0.upper
            }
            guard !validBins.isEmpty else { continue }

            let resolvedCounts = resolveCumulativeCounts(for: validBins)
            let resolvedPercents = resolveCumulativePercents(for: validBins, totalCount: series.totalCount)
            let selectedIndex = activeBinIndex(at: xValue, in: validBins)
            let activeBin = validBins[selectedIndex]
            let cumulativeCount = resolvedCounts[selectedIndex]
            let cumulativePercent = resolvedPercents[selectedIndex]

            entries.append(
                ObserveDistributionCDFInspectionEntry(
                    id: series.id,
                    seriesIndex: seriesIndex,
                    seriesName: series.name,
                    binRange: activeBin.formattedRange,
                    binCount: activeBin.count,
                    formattedBinCount: activeBin.formattedCount,
                    cumulativeCount: cumulativeCount,
                    formattedCumulativeCount: formatSampleCount(cumulativeCount, locale: locale),
                    cumulativePercent: cumulativePercent,
                    formattedCumulativePercent: formatCumulativePercent(cumulativePercent, locale: locale),
                    upperBound: activeBin.upper,
                    color: series.color
                )
            )
        }

        guard !entries.isEmpty else {
            return nil
        }

        return ObserveDistributionCDFInspectionSnapshot(
            selectedX: xValue,
            formattedSelectedX: ObserveChartValueFormatter.formatValue(xValue, unit: model.unit, locale: locale),
            entries: entries
        )
    }

    /// Formats a cumulative percentage in `0...100` cleanly (for example, `"20%"`, `"50%"`, `"99.5%"`, `"100%"`).
    public static func formatCumulativePercent(
        _ percent: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard percent.isFinite else {
            return "0%"
        }
        let clamped = min(max(percent, 0.0), 100.0)
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = false
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = 1
        let text = formatter.string(from: NSNumber(value: clamped)) ?? "\(Int(clamped.rounded()))"
        return "\(text)%"
    }

    private static func activeBinIndex(at xValue: Double, in bins: [ObserveDistributionHistogramBin]) -> Int {
        guard let first = bins.first else {
            return 0
        }
        if xValue < first.lower {
            return 0
        }
        for (index, bin) in bins.enumerated() {
            if xValue >= bin.lower && xValue <= bin.upper {
                return index
            }
            if xValue < bin.lower {
                return max(index - 1, 0)
            }
        }
        return bins.count - 1
    }

    private static func resolveCumulativeCounts(for bins: [ObserveDistributionHistogramBin]) -> [Int64] {
        let hasPrecomputed = bins.last.map { $0.cumulativePercent > 0 } ?? false
        if hasPrecomputed {
            return bins.map(\.cumulativeCount)
        }
        var running: Int64 = 0
        return bins.map { bin in
            let (next, overflow) = running.addingReportingOverflow(bin.count)
            running = overflow ? Int64.max : next
            return running
        }
    }

    private static func resolveCumulativePercents(
        for bins: [ObserveDistributionHistogramBin],
        totalCount: Int64
    ) -> [Double] {
        let hasPrecomputed = bins.last.map { $0.cumulativePercent > 0 } ?? false
        if hasPrecomputed {
            return bins.enumerated().map { index, bin in
                let clamped = min(max(bin.cumulativePercent, 0.0), 100.0)
                return index == bins.count - 1 ? 100.0 : clamped
            }
        }
        let counts = resolveCumulativeCounts(for: bins)
        let denominator = max(totalCount, counts.last ?? 1)
        return counts.enumerated().map { index, cumulativeCount in
            if index == counts.count - 1 {
                return 100.0
            }
            return min(max((Double(cumulativeCount) / Double(denominator)) * 100.0, 0.0), 100.0)
        }
    }
}
