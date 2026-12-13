// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

/// One value interval along the shared vertical axis of a time-sliced distribution heatmap.
///
/// Every bin includes its lower bound (`[lower, upper)`). Only the final bin includes its
/// upper bound (`[lower, upper]`).
public struct ObserveDistributionHeatmapInterval: Sendable, Hashable, Identifiable {
    public var id: Int {
        binIndex
    }

    public let binIndex: Int
    public let lower: Double
    public let upper: Double
    public let isUpperInclusive: Bool
    public let formattedRange: String

    public var midpoint: Double {
        (lower + upper) * 0.5
    }

    public init(
        binIndex: Int,
        lower: Double,
        upper: Double,
        isUpperInclusive: Bool,
        formattedRange: String
    ) {
        self.binIndex = binIndex
        self.lower = lower
        self.upper = upper
        self.isUpperInclusive = isUpperInclusive
        self.formattedRange = formattedRange
    }

    /// Formats mathematical interval notation with unit (for example, `"[10 ms, 20 ms)"` or `"[20 ms, 30 ms]"`).
    public static func formatIntervalRange(
        lower: Double,
        upper: Double,
        isUpperInclusive: Bool,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let lowerText = ObserveChartValueFormatter.formatValue(lower, unit: unit, locale: locale)
        let upperText = ObserveChartValueFormatter.formatValue(upper, unit: unit, locale: locale)
        let closingBracket = isUpperInclusive ? "]" : ")"
        return "[\(lowerText), \(upperText)\(closingBracket)"
    }
}

/// One chronological Unix-aligned time slice column in a time-sliced distribution heatmap.
public struct ObserveDistributionHeatmapSlice: Sendable, Hashable, Identifiable {
    public var id: Int {
        sliceIndex
    }

    public let sliceIndex: Int
    public let start: Date
    public let end: Date
    public let totalCount: Int64
    public let isMissing: Bool
    public let counts: [Int64]?

    public init(
        sliceIndex: Int,
        start: Date,
        end: Date,
        totalCount: Int64,
        isMissing: Bool,
        counts: [Int64]?
    ) {
        self.sliceIndex = sliceIndex
        self.start = start
        self.end = end
        self.totalCount = totalCount
        self.isMissing = isMissing
        self.counts = counts
    }

    /// Sample count at `binIndex`, or `nil` when this slice is missing or `binIndex` is out of range.
    public func sampleCount(atBinIndex binIndex: Int) -> Int64? {
        guard !isMissing, let counts, counts.indices.contains(binIndex) else {
            return nil
        }
        return counts[binIndex]
    }
}

/// One grouped (or ungrouped) series rendered on the shared value boundaries of a distribution heatmap.
public struct ObserveDistributionHeatmapGroup: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let totalCount: Int64
    public let slices: [ObserveDistributionHeatmapSlice]

    public var observedSliceCount: Int {
        slices.reduce(0) { $0 + ($1.isMissing ? 0 : 1) }
    }

    public var missingSliceCount: Int {
        slices.reduce(0) { $0 + ($1.isMissing ? 1 : 0) }
    }

    public init(
        id: String,
        label: String,
        totalCount: Int64,
        slices: [ObserveDistributionHeatmapSlice]
    ) {
        self.id = id
        self.label = label
        self.totalCount = totalCount
        self.slices = slices
    }
}

/// Interactive cell or missing-slice selection backing the distribution heatmap callout and VoiceOver text.
public struct ObserveDistributionHeatmapCellSelection: Sendable, Hashable {
    public let groupID: String
    public let groupLabel: String
    public let sliceIndex: Int
    public let binIndex: Int
    public let formattedTimeRange: String
    public let formattedValueBounds: String
    public let sampleCount: Int64?
    public let sliceTotalCount: Int64
    public let isMissingSlice: Bool
    public let intensityTier: ObserveHeatmapIntensityTier?

    public init(
        groupID: String,
        groupLabel: String,
        sliceIndex: Int,
        binIndex: Int,
        formattedTimeRange: String,
        formattedValueBounds: String,
        sampleCount: Int64?,
        sliceTotalCount: Int64,
        isMissingSlice: Bool,
        intensityTier: ObserveHeatmapIntensityTier?
    ) {
        self.groupID = groupID
        self.groupLabel = groupLabel
        self.sliceIndex = sliceIndex
        self.binIndex = binIndex
        self.formattedTimeRange = formattedTimeRange
        self.formattedValueBounds = formattedValueBounds
        self.sampleCount = sampleCount
        self.sliceTotalCount = sliceTotalCount
        self.isMissingSlice = isMissingSlice
        self.intensityTier = intensityTier
    }

    /// Spoken VoiceOver description distinguishing missing slices from observed zero-count and active cells.
    public func accessibilityLabel(
        includeGroupLabel: Bool,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let prefix = includeGroupLabel ? "\(groupLabel), " : ""
        if isMissingSlice {
            return "\(prefix)\(formattedTimeRange): No data (missing slice)."
        }
        let count = sampleCount ?? 0
        let countText = ObserveDistributionHistogramGeometry.formatSampleCount(count, locale: locale)
        let totalText = ObserveDistributionHistogramGeometry.formatSampleCount(sliceTotalCount, locale: locale)
        let sampleWord = count == 1 ? "sample" : "samples"
        if count == 0 {
            return
                "\(prefix)\(formattedTimeRange), \(formattedValueBounds): 0 observed samples of \(totalText) in slice."
        }
        let tierText = intensityTier.map { ", \($0.accessibilityLabel)" } ?? ""
        return "\(prefix)\(formattedTimeRange), \(formattedValueBounds): "
            + "\(countText) \(sampleWord) of \(totalText) in slice\(tierText)."
    }
}

/// Visual rendering classification for one cell in a time-sliced distribution heatmap.
public enum ObserveDistributionHeatmapCellAppearance: Sendable, Hashable {
    case missingSlice
    case observedZero
    case observedCount(Int64, tier: ObserveHeatmapIntensityTier)
}

/// Immutable, pure model rendered by ``ObserveDistributionHeatmapChart``.
public struct ObserveDistributionHeatmapModel: Sendable, Hashable {
    public let groups: [ObserveDistributionHeatmapGroup]
    public let boundaries: [Double]
    public let intervals: [ObserveDistributionHeatmapInterval]
    public let stepSeconds: Int64
    public let timeDomain: ClosedRange<Date>
    public let unit: ObserveChartUnit
    public let rawUnit: String?
    public let maxCellCount: Int64
    public let totalObservedSliceCount: Int
    public let totalMissingSliceCount: Int

    public init(
        groups: [ObserveDistributionHeatmapGroup],
        boundaries: [Double],
        intervals: [ObserveDistributionHeatmapInterval],
        stepSeconds: Int64,
        timeDomain: ClosedRange<Date>,
        unit: ObserveChartUnit,
        rawUnit: String?,
        maxCellCount: Int64,
        totalObservedSliceCount: Int,
        totalMissingSliceCount: Int
    ) {
        self.groups = groups
        self.boundaries = boundaries
        self.intervals = intervals
        self.stepSeconds = stepSeconds
        self.timeDomain = timeDomain
        self.unit = unit
        self.rawUnit = rawUnit
        self.maxCellCount = maxCellCount
        self.totalObservedSliceCount = totalObservedSliceCount
        self.totalMissingSliceCount = totalMissingSliceCount
    }

    /// Resolves the active group for `groupID`, defaulting to the highest-volume first group.
    public func group(id groupID: String?) -> ObserveDistributionHeatmapGroup? {
        if let groupID, let matched = groups.first(where: { $0.id == groupID }) {
            return matched
        }
        return groups.first
    }

    /// Maps an observed non-zero sample count linearly across `1...maxCellCount` to an intensity tier.
    public func intensityTier(forSampleCount count: Int64) -> ObserveHeatmapIntensityTier? {
        guard count > 0 else {
            return nil
        }
        let denominator = max(maxCellCount, 1)
        let normalized = Double(min(count, denominator)) / Double(denominator)
        return ObserveHeatmapIntensityTier.from(normalizedIntensity: normalized)
    }

    /// Classifies the visual state of `(sliceIndex, binIndex)` inside `group`.
    public func cellAppearance(
        in group: ObserveDistributionHeatmapGroup,
        sliceIndex: Int,
        binIndex: Int
    ) -> ObserveDistributionHeatmapCellAppearance {
        guard group.slices.indices.contains(sliceIndex) else {
            return .missingSlice
        }
        let slice = group.slices[sliceIndex]
        if slice.isMissing {
            return .missingSlice
        }
        let count = slice.sampleCount(atBinIndex: binIndex) ?? 0
        guard let tier = intensityTier(forSampleCount: count) else {
            return .observedZero
        }
        return .observedCount(count, tier: tier)
    }

    /// Builds a formatted selection model for `(groupID, sliceIndex, binIndex)`.
    public func selection(
        groupID: String?,
        sliceIndex: Int,
        binIndex: Int,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveDistributionHeatmapCellSelection? {
        guard let activeGroup = group(id: groupID),
            activeGroup.slices.indices.contains(sliceIndex),
            intervals.indices.contains(binIndex)
        else {
            return nil
        }
        let slice = activeGroup.slices[sliceIndex]
        let interval = intervals[binIndex]
        let timeRangeText = Self.formatSliceTimeRange(
            start: slice.start,
            end: slice.end,
            in: timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        let sampleCount = slice.sampleCount(atBinIndex: binIndex)
        let tier = sampleCount.flatMap { intensityTier(forSampleCount: $0) }

        return ObserveDistributionHeatmapCellSelection(
            groupID: activeGroup.id,
            groupLabel: activeGroup.label,
            sliceIndex: sliceIndex,
            binIndex: binIndex,
            formattedTimeRange: timeRangeText,
            formattedValueBounds: interval.formattedRange,
            sampleCount: sampleCount,
            sliceTotalCount: slice.totalCount,
            isMissingSlice: slice.isMissing,
            intensityTier: tier
        )
    }

    /// Selects ascending boundary indices for Y-axis ticks (3–4 compact, 5–6 regular).
    public func yAxisTickIndices(isCompact: Bool) -> [Int] {
        guard boundaries.count >= 2 else {
            return Array(boundaries.indices)
        }
        let targetCount = isCompact ? min(4, boundaries.count) : min(6, boundaries.count)
        guard targetCount >= 2 else {
            return [0]
        }
        let lastIndex = boundaries.count - 1
        var indices: [Int] = []
        indices.reserveCapacity(targetCount)
        for tickPosition in 0..<targetCount {
            let scaled = Double(tickPosition) * Double(lastIndex) / Double(targetCount - 1)
            let boundaryIndex = Int(scaled.rounded())
            if indices.last != boundaryIndex {
                indices.append(boundaryIndex)
            }
        }
        if indices.last != lastIndex {
            indices.append(lastIndex)
        }
        return indices
    }

    /// Maps a point inside the plot canvas to `(sliceIndex, binIndex)` with Y ascending bottom-to-top.
    public static func cellIndices(
        forPoint point: CGPoint,
        in size: CGSize,
        sliceCount: Int,
        binCount: Int
    ) -> (sliceIndex: Int, binIndex: Int)? {
        guard sliceCount > 0, binCount > 0, size.width > 0, size.height > 0 else {
            return nil
        }
        let clampedX = min(max(point.x, 0), size.width - 0.001)
        let clampedY = min(max(point.y, 0), size.height - 0.001)
        let sliceIndex = min(max(Int((clampedX / size.width) * CGFloat(sliceCount)), 0), sliceCount - 1)
        let rowFromTop = min(max(Int((clampedY / size.height) * CGFloat(binCount)), 0), binCount - 1)
        let binIndex = (binCount - 1) - rowFromTop
        return (sliceIndex: sliceIndex, binIndex: binIndex)
    }

    /// Formats a slice time interval (`start – end`) matching the chart time axis scale.
    public static func formatSliceTimeRange(
        start: Date,
        end: Date,
        in timeDomain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let startText = ObserveChartTimeAxis.formatTick(start, in: timeDomain, timeZone: timeZone, locale: locale)
        let endText = ObserveChartTimeAxis.formatTick(end, in: timeDomain, timeZone: timeZone, locale: locale)
        return "\(startText) – \(endText)"
    }
}
