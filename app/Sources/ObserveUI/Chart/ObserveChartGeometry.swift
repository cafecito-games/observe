// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// A contiguous segment of a series where every point lies at or inside the breaching side of a threshold.
public struct ObserveChartBreachSegment: Sendable, Hashable, Identifiable {
    public let id: Int
    public let points: [ObserveChartPoint]

    public init(id: Int, points: [ObserveChartPoint]) {
        self.id = id
        self.points = points
    }
}

/// Pure geometric calculations for chart domains and interpolated threshold-breach segments.
public enum ObserveChartGeometry: Sendable {
    /// Computes contiguous breaching segments with linearly interpolated threshold crossings.
    public static func breachSegments(
        points: [ObserveChartPoint],
        threshold: ObserveChartThreshold
    ) -> [ObserveChartBreachSegment] {
        let sorted = points.sorted { $0.timestamp < $1.timestamp }
        guard !sorted.isEmpty else {
            return []
        }

        var segments: [ObserveChartBreachSegment] = []
        var activePoints: [ObserveChartPoint] = []

        func flushActive() {
            if activePoints.count >= 2 {
                segments.append(ObserveChartBreachSegment(id: segments.count, points: activePoints))
            }
            activePoints.removeAll(keepingCapacity: true)
        }

        for index in sorted.indices {
            let current = sorted[index]
            let currentBreaches = threshold.isBreaching(current.value)

            if index == sorted.startIndex {
                if currentBreaches {
                    activePoints.append(current)
                }
                continue
            }

            let previous = sorted[index - 1]
            let previousBreaches = threshold.isBreaching(previous.value)

            switch (previousBreaches, currentBreaches) {
            case (false, false):
                continue
            case (false, true):
                if let crossing = interpolatedCrossing(from: previous, to: current, thresholdValue: threshold.value) {
                    activePoints = [crossing, current]
                } else {
                    activePoints = [current]
                }
            case (true, true):
                activePoints.append(current)
            case (true, false):
                if let crossing = interpolatedCrossing(from: previous, to: current, thresholdValue: threshold.value) {
                    activePoints.append(crossing)
                }
                flushActive()
            }
        }

        flushActive()
        return segments
    }

    /// Computes a clean Y-axis domain covering all values and optional threshold with headroom.
    public static func yDomain(
        values: [Double],
        threshold: ObserveChartThreshold? = nil,
        baseline: ObserveChartYBaseline = .automatic,
        isHistogram: Bool = false
    ) -> ClosedRange<Double> {
        let finiteValues = values.filter(\.isFinite)
        var minValue = finiteValues.min() ?? 0
        var maxValue = finiteValues.max() ?? 1

        if let threshold, threshold.value.isFinite {
            minValue = min(minValue, threshold.value)
            maxValue = max(maxValue, threshold.value)
        }

        if isHistogram {
            let lower = min(0, minValue)
            let upper = max(maxValue, 1) * 1.1
            return lower...upper
        }

        let effectiveBaseline = resolvedBaseline(baseline, minValue: minValue, maxValue: maxValue)
        if effectiveBaseline == .zero && minValue >= 0 {
            minValue = 0
        }

        let span = maxValue - minValue
        if span <= 1e-9 {
            let padding = max(abs(maxValue) * 0.15, 1.0)
            let lower = effectiveBaseline == .zero && minValue >= 0 ? 0 : minValue - padding
            return lower...(maxValue + padding)
        }

        let topPadding = span * 0.14
        let bottomPadding = (effectiveBaseline == .zero && minValue == 0) ? 0 : span * 0.12
        var lower = minValue - bottomPadding
        var upper = maxValue + topPadding

        if let threshold {
            let minHeadroom = max(span * 0.18, 1e-6)
            switch threshold.direction {
            case .above:
                upper = max(upper, threshold.value + minHeadroom)
            case .below:
                lower = min(lower, threshold.value - minHeadroom)
            }
        }

        if effectiveBaseline == .zero && minValue >= 0 {
            lower = max(0, lower)
        }

        return lower...upper
    }

    /// Computes a non-empty X-axis date range from explicit bounds or sample timestamps.
    public static func xDomain(
        dates: [Date],
        explicitRange: ClosedRange<Date>? = nil
    ) -> ClosedRange<Date> {
        if let explicitRange {
            if explicitRange.upperBound > explicitRange.lowerBound {
                return explicitRange
            }
            return explicitRange.lowerBound...explicitRange.lowerBound.addingTimeInterval(60)
        }
        guard let earliest = dates.min(), let latest = dates.max() else {
            let reference = Date(timeIntervalSinceReferenceDate: 0)
            return reference...reference.addingTimeInterval(3600)
        }
        if latest > earliest {
            return earliest...latest
        }
        return earliest...earliest.addingTimeInterval(60)
    }

    private static func resolvedBaseline(
        _ baseline: ObserveChartYBaseline,
        minValue: Double,
        maxValue: Double
    ) -> ObserveChartYBaseline {
        guard baseline == .automatic else {
            return baseline
        }
        if minValue >= 0 && maxValue > 0 && minValue <= maxValue * 0.45 {
            return .zero
        }
        return .dataRange
    }

    private static func interpolatedCrossing(
        from start: ObserveChartPoint,
        to end: ObserveChartPoint,
        thresholdValue: Double
    ) -> ObserveChartPoint? {
        let deltaValue = end.value - start.value
        guard abs(deltaValue) > 1e-12 else {
            return nil
        }
        let fraction = (thresholdValue - start.value) / deltaValue
        guard fraction >= 0 && fraction <= 1 else {
            return nil
        }
        let deltaTime = end.timestamp.timeIntervalSince(start.timestamp)
        let crossingDate = start.timestamp.addingTimeInterval(deltaTime * fraction)
        return ObserveChartPoint(timestamp: crossingDate, value: thresholdValue)
    }
}
