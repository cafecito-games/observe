// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveSegmentedTimeSeriesChart``.
public struct ObserveSegmentedChartAXModel: Sendable {
    public let title: String
    public let series: [ObserveSegmentedChartSeries]
    public let unit: ObserveChartUnit
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThresholdRule?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        series: [ObserveSegmentedChartSeries],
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

    /// Builds a spoken VoiceOver summary of every series and optional threshold status.
    public func makeSummary() -> String {
        let nonEmpty = series.filter { !$0.allPoints.isEmpty }
        guard !nonEmpty.isEmpty else {
            return "\(title), no data available."
        }
        if nonEmpty.count == 1, let single = nonEmpty.first {
            return makeSingleSeriesSummary(single)
        }
        let names = nonEmpty.map(\.name).joined(separator: ", ")
        var parts = ["\(nonEmpty.count) series: \(names)"]
        if let threshold {
            let thresholdText = formatValue(threshold.value)
            parts.append("threshold \(threshold.op.accessibilityDescription) \(thresholdText)")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing axes, series with dash-pattern labels, and threshold rule.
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

    private func makeSingleSeriesSummary(_ single: ObserveSegmentedChartSeries) -> String {
        let points = single.allPoints
        let values = points.map(\.value)
        let minText = formatValue(values.min() ?? 0)
        let maxText = formatValue(values.max() ?? 0)
        let latest = points.last?.value ?? 0
        var parts = ["\(single.name), latest \(formatValue(latest)), range \(minText) to \(maxText)"]
        if let threshold {
            let state = threshold.isTriggered(by: latest) ? "breaching" : "within"
            let thresholdText = formatValue(threshold.value)
            parts.append("\(state) threshold \(threshold.op.accessibilityDescription) \(thresholdText)")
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
        for (index, item) in series.enumerated() {
            let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
            let baseTitle = series.count > 1 ? "\(item.name) (\(pattern.accessibilityDescription))" : item.name
            let nonEmptySegments = item.segments.filter { !$0.points.isEmpty }
            for (segIndex, segment) in nonEmptySegments.enumerated() {
                let points = segment.points.sorted { $0.timestamp < $1.timestamp }.map { point in
                    let offset = point.timestamp.timeIntervalSince(origin)
                    let timeText = ObserveChartTimeAxis.formatTick(
                        point.timestamp,
                        in: xDomain,
                        timeZone: timeZone,
                        locale: locale
                    )
                    return AXDataPoint(
                        x: offset,
                        y: point.value,
                        label: "\(item.name), \(timeText): \(formatValue(point.value))"
                    )
                }
                let segTitle = nonEmptySegments.count > 1 ? "\(baseTitle), segment \(segIndex + 1)" : baseTitle
                descriptors.append(
                    AXDataSeriesDescriptor(name: segTitle, isContinuous: points.count > 1, dataPoints: points)
                )
            }
        }

        if let threshold, threshold.value.isFinite {
            let thresholdTitle = threshold.formattedLabel(unit: unit, locale: locale)
            let thresholdPoints = [
                AXDataPoint(x: 0, y: threshold.value, label: thresholdTitle),
                AXDataPoint(x: duration, y: threshold.value, label: thresholdTitle),
            ]
            descriptors.append(
                AXDataSeriesDescriptor(name: thresholdTitle, isContinuous: true, dataPoints: thresholdPoints)
            )
        }
        return descriptors
    }

    private func formatValue(_ value: Double) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveSegmentedTimeSeriesChart``.
public struct ObserveSegmentedChartAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveSegmentedChartAXModel

    public init(model: ObserveSegmentedChartAXModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
