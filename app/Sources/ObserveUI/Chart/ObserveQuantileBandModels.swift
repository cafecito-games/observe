// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// One finite quantile-band bucket specifying the lower and upper envelope bounds at `timestamp`.
public struct ObserveQuantileBandSample: Sendable, Hashable {
    public let timestamp: Date
    public let lower: Double
    public let upper: Double

    public init(timestamp: Date, lower: Double, upper: Double) {
        self.timestamp = timestamp
        self.lower = min(lower, upper)
        self.upper = max(lower, upper)
    }
}

/// One contiguous gap-free segment of shaded quantile-band samples.
public struct ObserveQuantileBandSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let samples: [ObserveQuantileBandSample]

    public init(id: String, samples: [ObserveQuantileBandSample]) {
        self.id = id
        self.samples = samples
    }
}

/// One named quantile line (for example, `p50` median or `p90` interior line) split into gap-free segments.
public struct ObserveQuantileLine: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let strokePattern: ObserveChartStrokePattern
    public let isPrimary: Bool
    public let segments: [ObserveChartLineSegment]
    public let summaryValue: Double?

    public var allPoints: [ObserveChartPoint] {
        segments.flatMap(\.points).sorted { $0.timestamp < $1.timestamp }
    }

    public init(
        id: String,
        label: String,
        strokePattern: ObserveChartStrokePattern,
        isPrimary: Bool,
        segments: [ObserveChartLineSegment],
        summaryValue: Double? = nil
    ) {
        self.id = id
        self.label = label
        self.strokePattern = strokePattern
        self.isPrimary = isPrimary
        self.segments = segments.filter { !$0.points.isEmpty }
        self.summaryValue = summaryValue
    }
}

/// Complete quantile-band series pairing a shaded min-to-max band with its interior/boundary quantile lines.
public struct ObserveQuantileBandSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let lowerLabel: String
    public let upperLabel: String
    public let bandSegments: [ObserveQuantileBandSegment]
    public let lines: [ObserveQuantileLine]
    public let color: Color?

    public var allBandSamples: [ObserveQuantileBandSample] {
        bandSegments.flatMap(\.samples).sorted { $0.timestamp < $1.timestamp }
    }

    public var allDates: [Date] {
        allBandSamples.map(\.timestamp) + lines.flatMap { $0.allPoints.map(\.timestamp) }
    }

    public var allValues: [Double] {
        allBandSamples.flatMap { [$0.lower, $0.upper] } + lines.flatMap { $0.allPoints.map(\.value) }
    }

    public init(
        id: String,
        name: String,
        lowerLabel: String,
        upperLabel: String,
        bandSegments: [ObserveQuantileBandSegment],
        lines: [ObserveQuantileLine],
        color: Color? = nil
    ) {
        self.id = id
        self.name = name
        self.lowerLabel = lowerLabel
        self.upperLabel = upperLabel
        self.bandSegments = bandSegments.filter { !$0.samples.isEmpty }
        self.lines = lines
        self.color = color
    }
}

/// Immutable accessibility model backing ``ObserveQuantileBandChart`` for VoiceOver and Audio Graphs.
public struct ObserveQuantileBandAccessibilityModel: Sendable {
    public let title: String
    public let series: [ObserveQuantileBandSeries]
    public let unit: ObserveChartUnit
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThresholdRule?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        series: [ObserveQuantileBandSeries],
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

    /// Spoken VoiceOver summary describing quantile bounds, primary interior line, and threshold.
    public func makeSummary() -> String {
        let nonEmpty = series.filter { !$0.allBandSamples.isEmpty || $0.lines.contains { !$0.allPoints.isEmpty } }
        guard let first = nonEmpty.first else {
            return "\(title), no quantile data available."
        }
        if nonEmpty.count == 1 {
            return makeSingleSummary(first)
        }
        let names = nonEmpty.map(\.name).joined(separator: ", ")
        var parts = ["\(title), \(nonEmpty.count) quantile bands: \(names)"]
        if let threshold {
            parts.append("threshold \(threshold.op.accessibilityDescription) \(formatValue(threshold.value))")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing each quantile line, upper/lower bounds, and optional threshold.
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

    private func makeSingleSummary(_ first: ObserveQuantileBandSeries) -> String {
        var parts = ["\(title), band \(first.lowerLabel) to \(first.upperLabel)"]
        if let latestBand = first.allBandSamples.last {
            parts.append("latest band \(formatValue(latestBand.lower)) to \(formatValue(latestBand.upper))")
        }
        if let primaryLine = first.lines.first(where: \.isPrimary) {
            let latestPrimary = primaryLine.summaryValue ?? primaryLine.allPoints.last?.value
            if let latestPrimary {
                parts.append("\(primaryLine.label) \(formatValue(latestPrimary))")
            }
        }
        if let threshold {
            parts.append("threshold \(threshold.op.accessibilityDescription) \(formatValue(threshold.value))")
        }
        return parts.joined(separator: ", ") + "."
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
        let title = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
        return AXNumericDataAxisDescriptor(title: title, range: yDomain, gridlinePositions: []) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }
    }

    private func makeSeriesDescriptors(origin: Date, duration: TimeInterval) -> [AXDataSeriesDescriptor] {
        var descriptors: [AXDataSeriesDescriptor] = []
        for item in series {
            descriptors.append(contentsOf: descriptorsForBandSeries(item, origin: origin))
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

    private func descriptorsForBandSeries(
        _ item: ObserveQuantileBandSeries,
        origin: Date
    ) -> [AXDataSeriesDescriptor] {
        let prefix = series.count > 1 ? "\(item.name) " : ""
        var result: [AXDataSeriesDescriptor] = []
        for line in item.lines {
            let segments = line.segments.filter { !$0.points.isEmpty }
            let baseName = "\(prefix)\(line.label) (\(line.strokePattern.accessibilityDescription))"
            for (segIndex, segment) in segments.enumerated() {
                let dataPoints = segment.points.sorted { $0.timestamp < $1.timestamp }.map { point in
                    AXDataPoint(
                        x: point.timestamp.timeIntervalSince(origin),
                        y: point.value,
                        label: "\(prefix)\(line.label), \(formatTick(point.timestamp)): \(formatValue(point.value))"
                    )
                }
                let name = segments.count > 1 ? "\(baseName), segment \(segIndex + 1)" : baseName
                result.append(
                    AXDataSeriesDescriptor(name: name, isContinuous: dataPoints.count > 1, dataPoints: dataPoints)
                )
            }
        }
        let nonEmptyBands = item.bandSegments.filter { !$0.samples.isEmpty }
        let bandBaseName = "\(prefix)\(item.upperLabel) band upper"
        for (segIndex, segment) in nonEmptyBands.enumerated() {
            let upperPoints = segment.samples.sorted { $0.timestamp < $1.timestamp }.map { sample in
                AXDataPoint(
                    x: sample.timestamp.timeIntervalSince(origin),
                    y: sample.upper,
                    label: "\(prefix)\(item.upperLabel), \(formatTick(sample.timestamp)): \(formatValue(sample.upper))"
                )
            }
            let name = nonEmptyBands.count > 1 ? "\(bandBaseName), segment \(segIndex + 1)" : bandBaseName
            result.append(
                AXDataSeriesDescriptor(name: name, isContinuous: upperPoints.count > 1, dataPoints: upperPoints)
            )
        }
        return result
    }

    private func formatValue(_ value: Double) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
    }

    private func formatTick(_ date: Date) -> String {
        ObserveChartTimeAxis.formatTick(date, in: xDomain, timeZone: timeZone, locale: locale)
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveQuantileBandChart``.
public struct ObserveQuantileBandAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveQuantileBandAccessibilityModel

    public init(model: ObserveQuantileBandAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
