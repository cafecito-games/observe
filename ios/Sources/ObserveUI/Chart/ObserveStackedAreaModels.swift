// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// One stacked sample recording both the individual series contribution and cumulative band bounds.
public struct ObserveStackedAreaPoint: Sendable, Hashable {
    public let timestamp: Date
    public let rawValue: Double
    public let yStart: Double
    public let yEnd: Double

    public init(timestamp: Date, rawValue: Double, yStart: Double, yEnd: Double) {
        self.timestamp = timestamp
        self.rawValue = rawValue
        self.yStart = yStart
        self.yEnd = yEnd
    }
}

/// One contiguous gap-free segment of stacked points belonging to a stacked-area series.
public struct ObserveStackedAreaSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let points: [ObserveStackedAreaPoint]

    public init(id: String, points: [ObserveStackedAreaPoint]) {
        self.id = id
        self.points = points
    }
}

/// One series in an ``ObserveStackedAreaChart`` with precomputed cumulative bounds and stroke pattern.
public struct ObserveStackedAreaSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let segments: [ObserveStackedAreaSegment]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?

    public var allPoints: [ObserveStackedAreaPoint] {
        segments.flatMap(\.points).sorted { $0.timestamp < $1.timestamp }
    }

    public init(
        id: String,
        name: String,
        segments: [ObserveStackedAreaSegment],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil
    ) {
        self.id = id
        self.name = name
        self.segments = segments.filter { !$0.points.isEmpty }
        self.color = color
        self.strokePattern = strokePattern
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
    }
}

/// Unstacked input series consumed by ``ObserveStackedAreaGeometry/stack(inputs:allKnownTimestamps:bucketStep:)``.
public struct ObserveStackedAreaInputSeries: Sendable, Hashable {
    public let id: String
    public let name: String
    public let valuesByTimestamp: [Date: Double]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?

    public init(
        id: String,
        name: String,
        valuesByTimestamp: [Date: Double],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil
    ) {
        self.id = id
        self.name = name
        self.valuesByTimestamp = valuesByTimestamp
        self.color = color
        self.strokePattern = strokePattern
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
    }
}

/// Pure additive stacking geometry that preserves bucket gaps without fabricating zeroes.
public enum ObserveStackedAreaGeometry: Sendable {
    private struct StackAccumulator {
        var active: [[ObserveStackedAreaPoint]]
        var finished: [[ObserveStackedAreaSegment]]
        let inputs: [ObserveStackedAreaInputSeries]
        let maxGap: TimeInterval?

        init(inputs: [ObserveStackedAreaInputSeries], maxGap: TimeInterval?) {
            self.active = Array(repeating: [], count: inputs.count)
            self.finished = Array(repeating: [], count: inputs.count)
            self.inputs = inputs
            self.maxGap = maxGap
        }

        mutating func flush(seriesIndex: Int) {
            let current = active[seriesIndex]
            guard !current.isEmpty else {
                return
            }
            let segIndex = finished[seriesIndex].count
            finished[seriesIndex].append(
                ObserveStackedAreaSegment(id: "\(inputs[seriesIndex].id)-seg-\(segIndex)", points: current)
            )
            active[seriesIndex].removeAll(keepingCapacity: true)
        }

        mutating func appendTimestamp(_ timestamp: Date) {
            var positiveBaseline = 0.0
            var negativeBaseline = 0.0

            for index in inputs.indices {
                guard let rawValue = inputs[index].valuesByTimestamp[timestamp], rawValue.isFinite else {
                    flush(seriesIndex: index)
                    continue
                }
                if exceedsGap(seriesIndex: index, timestamp: timestamp) {
                    flush(seriesIndex: index)
                }
                let bounds = stackedBounds(
                    rawValue: rawValue,
                    positiveBaseline: &positiveBaseline,
                    negativeBaseline: &negativeBaseline
                )
                active[index].append(
                    ObserveStackedAreaPoint(
                        timestamp: timestamp,
                        rawValue: rawValue,
                        yStart: bounds.lower,
                        yEnd: bounds.upper
                    )
                )
            }
        }

        private func exceedsGap(seriesIndex: Int, timestamp: Date) -> Bool {
            guard let maxGap, let previous = active[seriesIndex].last?.timestamp else {
                return false
            }
            return timestamp.timeIntervalSince(previous) > maxGap
        }

        private func stackedBounds(
            rawValue: Double,
            positiveBaseline: inout Double,
            negativeBaseline: inout Double
        ) -> (lower: Double, upper: Double) {
            if rawValue >= 0 {
                let start = positiveBaseline
                let end = start + rawValue
                positiveBaseline = end
                return (start, end)
            }
            let end = negativeBaseline
            let start = end + rawValue
            negativeBaseline = start
            return (start, end)
        }
    }

    /// Stacks ordered `inputs` bottom-to-top by timestamp while breaking segments across missing buckets
    /// or non-finite values.
    public static func stack(
        inputs: [ObserveStackedAreaInputSeries],
        allKnownTimestamps: [Date] = [],
        bucketStep: TimeInterval? = nil
    ) -> [ObserveStackedAreaSeries] {
        guard !inputs.isEmpty else {
            return []
        }

        let sortedTimestamps = collectSortedTimestamps(inputs: inputs, known: allKnownTimestamps)
        let maxGap: TimeInterval? =
            if let bucketStep, bucketStep.isFinite, bucketStep > 0 {
                bucketStep * 1.5
            } else {
                nil
            }

        var accumulator = StackAccumulator(inputs: inputs, maxGap: maxGap)
        for timestamp in sortedTimestamps {
            accumulator.appendTimestamp(timestamp)
        }
        for index in inputs.indices {
            accumulator.flush(seriesIndex: index)
        }

        return inputs.enumerated().map { index, input in
            ObserveStackedAreaSeries(
                id: input.id,
                name: input.name,
                segments: accumulator.finished[index],
                color: input.color ?? ObserveColors.chartSeries(at: index),
                strokePattern: input.strokePattern ?? ObserveChartStrokePattern.pattern(at: index),
                summaryValue: input.summaryValue,
                formattedSummaryValue: input.formattedSummaryValue
            )
        }
    }

    private static func collectSortedTimestamps(
        inputs: [ObserveStackedAreaInputSeries],
        known: [Date]
    ) -> [Date] {
        var timestampSet = Set(known)
        for input in inputs {
            for (timestamp, value) in input.valuesByTimestamp where value.isFinite {
                timestampSet.insert(timestamp)
            }
        }
        return timestampSet.sorted()
    }
}

/// Immutable accessibility model backing ``ObserveStackedAreaChart`` for VoiceOver and Audio Graphs.
public struct ObserveStackedAreaAccessibilityModel: Sendable {
    public let title: String
    public let series: [ObserveStackedAreaSeries]
    public let unit: ObserveChartUnit
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThresholdRule?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        series: [ObserveStackedAreaSeries],
        unit: ObserveChartUnit,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>,
        threshold: ObserveChartThresholdRule? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.series = series
        self.unit = unit
        self.xDomain = xDomain
        self.yDomain = yDomain
        self.threshold = threshold
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Spoken VoiceOver summary describing stacked series count, names, peak total, and threshold.
    public func makeSummary() -> String {
        let nonEmpty = series.filter { !$0.allPoints.isEmpty }
        guard !nonEmpty.isEmpty else {
            return "\(title), no stacked data available."
        }
        let peakTotal = nonEmpty.flatMap(\.allPoints).map(\.yEnd).max() ?? 0
        let names = nonEmpty.map(\.name).joined(separator: ", ")
        var parts = [
            "\(title), \(nonEmpty.count) stacked series: \(names)",
            "peak total \(formatValue(peakTotal))",
        ]
        if let threshold {
            parts.append("threshold \(threshold.op.accessibilityDescription) \(formatValue(threshold.value))")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing each stacked series with stroke pattern and cumulative totals.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let origin = xDomain.lowerBound
        let duration = max(xDomain.upperBound.timeIntervalSince(origin), 1.0)
        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: makeXAxis(origin: origin, duration: duration),
            yAxis: makeYAxis(),
            additionalAxes: [],
            series: makeSeriesDescriptors(origin: origin, duration: duration)
        )
    }

    private func makeXAxis(origin: Date, duration: TimeInterval) -> AXNumericDataAxisDescriptor {
        let capturedRange = xDomain
        let capturedTimeZone = timeZone
        let capturedLocale = locale
        return AXNumericDataAxisDescriptor(title: "Time", range: 0...duration, gridlinePositions: []) { offset in
            ObserveChartTimeAxis.formatTick(
                origin.addingTimeInterval(offset),
                in: capturedRange,
                timeZone: capturedTimeZone,
                locale: capturedLocale
            )
        }
    }

    private func makeYAxis() -> AXNumericDataAxisDescriptor {
        let capturedUnit = unit
        let capturedLocale = locale
        let title = unit.unitLabel.isEmpty ? "Total" : "Total (\(unit.unitLabel))"
        return AXNumericDataAxisDescriptor(title: title, range: yDomain, gridlinePositions: []) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }
    }

    private func makeSeriesDescriptors(origin: Date, duration: TimeInterval) -> [AXDataSeriesDescriptor] {
        var descriptors: [AXDataSeriesDescriptor] = []
        for (index, item) in series.enumerated() {
            let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
            let baseName = "\(item.name) (\(pattern.accessibilityDescription))"
            let nonEmptySegments = item.segments.filter { !$0.points.isEmpty }
            for (segIndex, segment) in nonEmptySegments.enumerated() {
                let dataPoints = segment.points.sorted { $0.timestamp < $1.timestamp }.map { point in
                    let timeText = ObserveChartTimeAxis.formatTick(
                        point.timestamp,
                        in: xDomain,
                        timeZone: timeZone,
                        locale: locale
                    )
                    let rawText = formatValue(point.rawValue)
                    let totalText = formatValue(point.yEnd)
                    return AXDataPoint(
                        x: point.timestamp.timeIntervalSince(origin),
                        y: point.yEnd,
                        label: "\(item.name), \(timeText): \(rawText), cumulative \(totalText)"
                    )
                }
                let segName = nonEmptySegments.count > 1 ? "\(baseName), segment \(segIndex + 1)" : baseName
                descriptors.append(
                    AXDataSeriesDescriptor(name: segName, isContinuous: dataPoints.count > 1, dataPoints: dataPoints)
                )
            }
        }
        if let threshold, threshold.value.isFinite {
            let label = threshold.formattedLabel(unit: unit, locale: locale)
            descriptors.append(
                AXDataSeriesDescriptor(
                    name: label,
                    isContinuous: true,
                    dataPoints: [
                        AXDataPoint(x: 0, y: threshold.value, label: label),
                        AXDataPoint(x: duration, y: threshold.value, label: label),
                    ]
                )
            )
        }
        return descriptors
    }

    private func formatValue(_ value: Double) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveStackedAreaChart``.
public struct ObserveStackedAreaAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveStackedAreaAccessibilityModel

    public init(model: ObserveStackedAreaAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
