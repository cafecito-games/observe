// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Display mode for ``ObserveDistributionHistogramChart``.
public enum ObserveDistributionHistogramDisplayMode: String, Sendable, Hashable, CaseIterable {
    case bars
    case cdf
}

/// Single value-range bucket displayed in an ``ObserveDistributionHistogramChart``.
public struct ObserveDistributionHistogramBin: Sendable, Hashable, Identifiable {
    public let id: String
    public let lower: Double
    public let upper: Double
    public let count: Int64
    public let formattedRange: String
    public let formattedCount: String
    public let cumulativeCount: Int64
    public let cumulativePercent: Double
    public let formattedCumulativeCount: String
    public let formattedCumulativePercent: String

    public init(
        id: String,
        lower: Double,
        upper: Double,
        count: Int64,
        formattedRange: String,
        formattedCount: String,
        cumulativeCount: Int64? = nil,
        cumulativePercent: Double = 0,
        formattedCumulativeCount: String? = nil,
        formattedCumulativePercent: String? = nil
    ) {
        let resolvedCumulativeCount = cumulativeCount ?? count
        self.id = id
        self.lower = lower
        self.upper = upper
        self.count = count
        self.formattedRange = formattedRange
        self.formattedCount = formattedCount
        self.cumulativeCount = resolvedCumulativeCount
        self.cumulativePercent = cumulativePercent
        self.formattedCumulativeCount =
            formattedCumulativeCount
            ?? ObserveDistributionHistogramGeometry.formatSampleCount(resolvedCumulativeCount)
        self.formattedCumulativePercent =
            formattedCumulativePercent
            ?? ObserveDistributionHistogramGeometry.formatCumulativePercent(cumulativePercent)
    }

    /// Arithmetic midpoint of `[lower, upper]`.
    public var midpoint: Double {
        (lower + upper) * 0.5
    }

    /// Spoken VoiceOver description for this bin (for example, `"10 ms – 15 ms: 42 samples"`).
    public var accessibilitySummary: String {
        let sampleWord = count == 1 ? "sample" : "samples"
        return "\(formattedRange): \(formattedCount) \(sampleWord)"
    }

    /// Spoken VoiceOver description for this bin in cumulative distribution (CDF) mode.
    public var cdfAccessibilitySummary: String {
        let upperLabel = formattedRange.components(separatedBy: " – ").last ?? formattedRange
        let sampleWord = count == 1 ? "sample" : "samples"
        let cumulativeWord = cumulativeCount == 1 ? "sample" : "samples"
        return "Up to \(upperLabel) (bin \(formattedRange)): \(formattedCount) \(sampleWord), "
            + "\(formattedCumulativeCount) cumulative \(cumulativeWord) (\(formattedCumulativePercent))"
    }
}

/// One distribution series plotted in an ``ObserveDistributionHistogramChart``.
public struct ObserveDistributionHistogramSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let totalCount: Int64
    public let minValue: Double
    public let maxValue: Double
    public let bins: [ObserveDistributionHistogramBin]
    public let color: Color?

    public init(
        id: String,
        name: String,
        totalCount: Int64,
        minValue: Double,
        maxValue: Double,
        bins: [ObserveDistributionHistogramBin],
        color: Color? = nil
    ) {
        self.id = id
        self.name = name
        self.totalCount = totalCount
        self.minValue = minValue
        self.maxValue = maxValue
        self.bins = bins
        self.color = color
    }
}

/// Summary statistics displayed beneath ``ObserveDistributionHistogramChart``.
public struct ObserveDistributionHistogramSummary: Sendable, Hashable {
    public let totalCount: Int64
    public let formattedTotalCount: String
    public let minValue: Double
    public let maxValue: Double
    public let formattedMin: String
    public let formattedMax: String
    public let p50: Double?
    public let p90: Double?
    public let p99: Double?
    public let formattedP50: String?
    public let formattedP90: String?
    public let formattedP99: String?

    public init(
        totalCount: Int64,
        formattedTotalCount: String,
        minValue: Double,
        maxValue: Double,
        formattedMin: String,
        formattedMax: String,
        p50: Double? = nil,
        p90: Double? = nil,
        p99: Double? = nil,
        formattedP50: String? = nil,
        formattedP90: String? = nil,
        formattedP99: String? = nil
    ) {
        self.totalCount = totalCount
        self.formattedTotalCount = formattedTotalCount
        self.minValue = minValue
        self.maxValue = maxValue
        self.formattedMin = formattedMin
        self.formattedMax = formattedMax
        self.p50 = p50
        self.p90 = p90
        self.p99 = p99
        self.formattedP50 = formattedP50
        self.formattedP90 = formattedP90
        self.formattedP99 = formattedP99
    }
}

/// Immutable value-distribution model rendered by ``ObserveDistributionHistogramChart``.
public struct ObserveDistributionHistogramModel: Sendable, Hashable {
    public let series: [ObserveDistributionHistogramSeries]
    public let unit: ObserveChartUnit
    public let valueDomain: ClosedRange<Double>
    public let summary: ObserveDistributionHistogramSummary
    public let threshold: ObserveChartThresholdRule?
    public let displayMode: ObserveDistributionHistogramDisplayMode

    public init(
        series: [ObserveDistributionHistogramSeries],
        unit: ObserveChartUnit,
        valueDomain: ClosedRange<Double>,
        summary: ObserveDistributionHistogramSummary,
        threshold: ObserveChartThresholdRule? = nil,
        displayMode: ObserveDistributionHistogramDisplayMode = .bars
    ) {
        self.series = series
        self.unit = unit
        self.valueDomain = valueDomain
        self.summary = summary
        self.threshold = threshold
        self.displayMode = displayMode
    }

    /// Total number of displayed bars across all series.
    public var totalBinCount: Int {
        series.reduce(0) { $0 + $1.bins.count }
    }
}

/// Pre-stacked bar segment emitted by ``ObserveDistributionHistogramGeometry`` for deterministic rendering.
public struct ObserveDistributionHistogramBarSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let seriesIndex: Int
    public let seriesName: String
    public let visualLower: Double
    public let visualUpper: Double
    public let yStart: Double
    public let yEnd: Double
    public let color: Color?

    public init(
        id: String,
        seriesIndex: Int,
        seriesName: String,
        visualLower: Double,
        visualUpper: Double,
        yStart: Double,
        yEnd: Double,
        color: Color?
    ) {
        self.id = id
        self.seriesIndex = seriesIndex
        self.seriesName = seriesName
        self.visualLower = visualLower
        self.visualUpper = visualUpper
        self.yStart = yStart
        self.yEnd = yEnd
        self.color = color
    }
}

/// Pure geometry, stacking, and unit-formatting helpers for ``ObserveDistributionHistogramChart``.
public enum ObserveDistributionHistogramGeometry: Sendable {
    private struct BinIntervalKey: Hashable {
        let lowerBits: UInt64
        let upperBits: UInt64

        init(lower: Double, upper: Double) {
            let normalizedLower = lower == 0 ? 0.0 : lower
            let normalizedUpper = upper == 0 ? 0.0 : upper
            self.lowerBits = normalizedLower.bitPattern
            self.upperBits = normalizedUpper.bitPattern
        }
    }

    /// Resolves the plotted X-axis domain, gracefully padding single-point distributions (`min == max`).
    public static func xDomain(for model: ObserveDistributionHistogramModel) -> ClosedRange<Double> {
        var lower = model.valueDomain.lowerBound
        var upper = model.valueDomain.upperBound
        if let threshold = model.threshold, threshold.value.isFinite {
            lower = min(lower, threshold.value)
            upper = max(upper, threshold.value)
        }
        guard lower.isFinite, upper.isFinite else {
            return 0...1
        }
        if upper <= lower {
            let halfSpan = degenerateHalfSpan(around: lower)
            return (lower - halfSpan)...(lower + halfSpan)
        }
        return lower...upper
    }

    /// Returns whether the raw distribution collapses to a single scalar value (`min == max`).
    public static func isDegenerate(_ model: ObserveDistributionHistogramModel) -> Bool {
        let rawSpan = model.valueDomain.upperBound - model.valueDomain.lowerBound
        guard rawSpan <= 0 else {
            return false
        }
        if let threshold = model.threshold, threshold.value.isFinite {
            return threshold.value == model.valueDomain.lowerBound
        }
        return true
    }

    /// Generates clean, non-crowded X-axis tick positions across `domain`.
    public static func xTicks(
        for model: ObserveDistributionHistogramModel,
        maxTicks: Int = 4
    ) -> [Double] {
        let domain = xDomain(for: model)
        if isDegenerate(model) {
            return [model.valueDomain.lowerBound]
        }
        let clampedTicks = max(maxTicks, 2)
        let span = domain.upperBound - domain.lowerBound
        guard span > 0 else {
            return [domain.lowerBound]
        }
        let step = span / Double(clampedTicks - 1)
        return (0..<clampedTicks).map { index in
            index == clampedTicks - 1 ? domain.upperBound : domain.lowerBound + step * Double(index)
        }
    }

    /// Builds deterministic stacked bar segments across all series with guaranteed visible bar widths.
    public static func stackedBars(
        for model: ObserveDistributionHistogramModel
    ) -> [ObserveDistributionHistogramBarSegment] {
        let domain = xDomain(for: model)
        let minimumBarWidth = max(domain.upperBound - domain.lowerBound, 1e-9) * 0.025
        let degenerate = isDegenerate(model)

        var stackedTotals: [BinIntervalKey: Double] = [:]
        var segments: [ObserveDistributionHistogramBarSegment] = []

        for (seriesIndex, series) in model.series.enumerated() {
            for bin in series.bins where bin.count >= 1 && bin.lower.isFinite && bin.upper.isFinite {
                let key = BinIntervalKey(lower: bin.lower, upper: bin.upper)
                let start = stackedTotals[key] ?? 0
                let end = start + Double(bin.count)
                stackedTotals[key] = end

                let bounds = visualBounds(
                    for: bin,
                    in: domain,
                    minimumWidth: minimumBarWidth,
                    isDegenerate: degenerate
                )
                segments.append(
                    ObserveDistributionHistogramBarSegment(
                        id: "\(series.id)::\(bin.id)",
                        seriesIndex: seriesIndex,
                        seriesName: series.name,
                        visualLower: bounds.lowerBound,
                        visualUpper: bounds.upperBound,
                        yStart: start,
                        yEnd: end,
                        color: series.color
                    )
                )
            }
        }
        return segments
    }

    /// Computes the Y-axis domain (`0...100` in CDF mode, or zero-based sample count headroom in bars mode).
    public static func yDomain(for model: ObserveDistributionHistogramModel) -> ClosedRange<Double> {
        if model.displayMode == .cdf {
            return 0.0...100.0
        }
        let maxHeight = stackedBars(for: model).map(\.yEnd).max() ?? 0
        guard maxHeight.isFinite, maxHeight > 0 else {
            return 0...1
        }
        return 0...max(maxHeight * 1.12, 1)
    }

    /// Formats a bin value interval in `unit` (`"9 ms"` when degenerate, `"10 ms – 15 ms"` otherwise).
    public static func formatValueRange(
        lower: Double,
        upper: Double,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let lowerText = ObserveChartValueFormatter.formatValue(lower, unit: unit, locale: locale)
        if abs(upper - lower) < 1e-9 {
            return lowerText
        }
        let upperText = ObserveChartValueFormatter.formatValue(upper, unit: unit, locale: locale)
        return lowerText == upperText ? lowerText : "\(lowerText) – \(upperText)"
    }

    /// Formats a compact X-axis value tick including its unit suffix so value axes remain self-explanatory.
    public static func formatValueAxisTick(
        _ value: Double,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return ""
        }
        let compact = ObserveChartValueFormatter.formatAxisTick(value, unit: unit, locale: locale)
        switch unit {
        case .milliseconds:
            return "\(compact) ms"
        case .custom(let suffix):
            let trimmed = suffix.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? compact : "\(compact) \(trimmed)"
        case .count, .seconds, .percent, .bytes, .perSecond, .perMinute:
            return compact
        }
    }

    /// Formats a non-negative integer sample count with grouping separators.
    public static func formatSampleCount(
        _ count: Int64,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let clamped = max(Int64(0), count)
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        return formatter.string(from: NSNumber(value: clamped)) ?? "\(clamped)"
    }

    private static func degenerateHalfSpan(around value: Double) -> Double {
        value == 0 ? 1.0 : max(abs(value) * 0.25, 0.5)
    }

    private static func visualBounds(
        for bin: ObserveDistributionHistogramBin,
        in domain: ClosedRange<Double>,
        minimumWidth: Double,
        isDegenerate: Bool
    ) -> ClosedRange<Double> {
        if isDegenerate {
            let halfBar = degenerateHalfSpan(around: bin.lower) * 0.28
            return (bin.lower - halfBar)...(bin.lower + halfBar)
        }
        if (bin.upper - bin.lower) >= minimumWidth {
            return bin.lower...bin.upper
        }
        let halfWidth = minimumWidth * 0.5
        let clampedLower = max(domain.lowerBound, bin.midpoint - halfWidth)
        let clampedUpper = min(domain.upperBound, clampedLower + minimumWidth)
        return clampedUpper > clampedLower ? clampedLower...clampedUpper : domain
    }
}
