// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Pure, deterministic interval builder for discrete state timelines.
///
/// Classifies finite samples against disjoint exact-value or half-open `[min, max)` rules,
/// clips bucket edges to `[windowStart, windowEnd]`, preserves explicit missing-data gaps and
/// unmapped unknown codes distinctly, and merges adjacent equal states.
public enum ObserveStateTimelineGeometry: Sendable {
    /// Fail-closed geometry construction errors.
    public enum BuildError: Error, Sendable, Equatable {
        case invalidWindow
        case invalidStep
        case nonFiniteSample(timestamp: Date)
    }

    /// Input series row passed to ``buildModel``.
    public struct SeriesInput: Sendable, Hashable {
        public let label: String
        public let samples: [ObserveStateTimelineSample]

        public init(label: String, samples: [ObserveStateTimelineSample]) {
            self.label = label
            self.samples = samples
        }
    }

    /// Contiguity epsilon in seconds when merging adjacent buckets and inserting gaps.
    public static let mergeEpsilon: TimeInterval = 1e-6

    internal struct ClippedSample {
        let start: Date
        let end: Date
        let stateKind: ObserveStateTimelineStateKind
        let normalizedValue: Double
    }

    internal struct MutableInterval {
        var start: Date
        var end: Date
        var stateKind: ObserveStateTimelineStateKind
        var sampleCount: Int
        var minSampleValue: Double?
        var maxSampleValue: Double?
    }

    /// Normalizes IEEE-754 negative zero (`-0.0`) to positive zero (`0.0`).
    public static func normalizeZero(_ value: Double) -> Double {
        value == 0 ? 0 : value
    }

    /// Classifies finite sample `value` against disjoint `mappings`.
    public static func classify(
        _ value: Double,
        mappings: [ObserveStateTimelineMappingRule]
    ) -> ObserveStateTimelineStateKind {
        let normalized = normalizeZero(value)
        for (index, rule) in mappings.enumerated() where rule.matches(normalized) {
            return .mapped(mappingIndex: index, label: rule.label, tone: rule.tone)
        }
        return .unknown(rawValue: normalized)
    }

    /// Builds an exact, non-overlapping partition of `window` into merged state, unknown, and gap intervals.
    public static func buildIntervals(
        samples: [ObserveStateTimelineSample],
        window: ClosedRange<Date>,
        step: TimeInterval,
        mappings: [ObserveStateTimelineMappingRule],
        rowIndex: Int = 0,
        rowLabel: String = "",
        formatValue: ((Double) -> String)? = nil
    ) throws(BuildError) -> [ObserveStateTimelineInterval] {
        guard window.upperBound > window.lowerBound else {
            throw .invalidWindow
        }
        guard step.isFinite, step > 0 else {
            throw .invalidStep
        }

        var presentSamples: [(timestamp: Date, value: Double)] = []
        presentSamples.reserveCapacity(samples.count)
        for sample in samples {
            guard let rawValue = sample.value else {
                continue
            }
            guard rawValue.isFinite else {
                throw .nonFiniteSample(timestamp: sample.timestamp)
            }
            presentSamples.append((sample.timestamp, normalizeZero(rawValue)))
        }

        presentSamples.sort { lhs, rhs in
            lhs.timestamp < rhs.timestamp
        }

        let clipped = clipSamples(presentSamples, window: window, step: step, mappings: mappings)
        let merged = mergeAndInsertGaps(clipped: clipped, window: window)
        return finalizeIntervals(
            merged,
            rowIndex: rowIndex,
            rowLabel: rowLabel,
            formatValue: formatValue
        )
    }

    private static func clipSamples(
        _ presentSamples: [(timestamp: Date, value: Double)],
        window: ClosedRange<Date>,
        step: TimeInterval,
        mappings: [ObserveStateTimelineMappingRule]
    ) -> [ClippedSample] {
        var clipped: [ClippedSample] = []
        clipped.reserveCapacity(presentSamples.count)

        for index in presentSamples.indices {
            let sample = presentSamples[index]
            let stepEnd = sample.timestamp.addingTimeInterval(step)
            let rawEnd: Date =
                (index + 1 < presentSamples.count)
                ? min(stepEnd, presentSamples[index + 1].timestamp)
                : stepEnd
            let start = max(sample.timestamp, window.lowerBound)
            let end = min(rawEnd, window.upperBound)
            guard end > start else {
                continue
            }
            clipped.append(
                ClippedSample(
                    start: start,
                    end: end,
                    stateKind: classify(sample.value, mappings: mappings),
                    normalizedValue: sample.value
                )
            )
        }
        return clipped
    }

    private static func mergeAndInsertGaps(
        clipped: [ClippedSample],
        window: ClosedRange<Date>
    ) -> [MutableInterval] {
        guard let first = clipped.first else {
            return [makeGapInterval(start: window.lowerBound, end: window.upperBound)]
        }

        var result: [MutableInterval] = []
        result.reserveCapacity(clipped.count + 2)
        if first.start.timeIntervalSince(window.lowerBound) > mergeEpsilon {
            result.append(makeGapInterval(start: window.lowerBound, end: first.start))
        }

        for sample in clipped {
            appendOrMerge(sample, windowStart: window.lowerBound, into: &result)
        }

        if let last = result.last {
            if window.upperBound.timeIntervalSince(last.end) > mergeEpsilon {
                result.append(makeGapInterval(start: last.end, end: window.upperBound))
            } else {
                result[result.count - 1].end = window.upperBound
            }
        }
        return result
    }

    private static func appendOrMerge(
        _ sample: ClippedSample,
        windowStart: Date,
        into result: inout [MutableInterval]
    ) {
        guard var last = result.last else {
            result.append(makeSampleInterval(sample, start: windowStart))
            return
        }
        let gapDuration = sample.start.timeIntervalSince(last.end)
        if gapDuration > mergeEpsilon {
            result.append(makeGapInterval(start: last.end, end: sample.start))
            result.append(makeSampleInterval(sample, start: sample.start))
        } else if last.stateKind == sample.stateKind {
            last.end = sample.end
            last.sampleCount += 1
            last.minSampleValue =
                last.minSampleValue.map { min($0, sample.normalizedValue) } ?? sample.normalizedValue
            last.maxSampleValue =
                last.maxSampleValue.map { max($0, sample.normalizedValue) } ?? sample.normalizedValue
            result[result.count - 1] = last
        } else {
            result.append(makeSampleInterval(sample, start: last.end))
        }
    }

    private static func makeGapInterval(start: Date, end: Date) -> MutableInterval {
        MutableInterval(
            start: start,
            end: end,
            stateKind: .gap,
            sampleCount: 0,
            minSampleValue: nil,
            maxSampleValue: nil
        )
    }

    private static func makeSampleInterval(_ sample: ClippedSample, start: Date) -> MutableInterval {
        MutableInterval(
            start: start,
            end: sample.end,
            stateKind: sample.stateKind,
            sampleCount: 1,
            minSampleValue: sample.normalizedValue,
            maxSampleValue: sample.normalizedValue
        )
    }

    private static func finalizeIntervals(
        _ intervals: [MutableInterval],
        rowIndex: Int,
        rowLabel: String,
        formatValue: ((Double) -> String)?
    ) -> [ObserveStateTimelineInterval] {
        let formatter = formatValue ?? formatRawNumber
        return intervals.enumerated().map { intervalIndex, item in
            let observedText = formatObservedValue(for: item, formatter: formatter)
            return ObserveStateTimelineInterval(
                id: "\(rowIndex):\(intervalIndex)",
                rowIndex: rowIndex,
                rowLabel: rowLabel,
                start: item.start,
                end: item.end,
                stateKind: item.stateKind,
                sampleCount: item.sampleCount,
                minSampleValue: item.minSampleValue,
                maxSampleValue: item.maxSampleValue,
                formattedObservedValue: observedText
            )
        }
    }

    private static func formatObservedValue(
        for item: MutableInterval,
        formatter: (Double) -> String
    ) -> String? {
        guard case .gap = item.stateKind else {
            guard let minValue = item.minSampleValue, let maxValue = item.maxSampleValue else {
                return nil
            }
            if minValue == maxValue {
                return formatter(minValue)
            }
            return "\(formatter(minValue)) – \(formatter(maxValue))"
        }
        return nil
    }
}
