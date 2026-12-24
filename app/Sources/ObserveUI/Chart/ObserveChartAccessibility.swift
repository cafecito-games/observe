// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model used to build an `AXChartDescriptor` for VoiceOver and Audio Graphs.
public struct ObserveChartAccessibilityModel: Sendable {
    public enum Content: Sendable {
        case lines([ObserveChartSeries])
        case histogram([ObserveChartHistogramBucket])
    }

    public let title: String
    public let content: Content
    public let unit: ObserveChartUnit
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThreshold?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        content: Content,
        unit: ObserveChartUnit,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>,
        threshold: ObserveChartThreshold? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.content = content
        self.unit = unit
        self.xDomain = xDomain
        self.yDomain = yDomain
        self.threshold = threshold
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Generates an `AXChartDescriptor` exposing axes, series, threshold reference, and summary.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let origin = xDomain.lowerBound
        let duration = max(xDomain.upperBound.timeIntervalSince(origin), 1.0)
        let capturedRange = xDomain
        let capturedTimeZone = timeZone
        let capturedLocale = locale
        let capturedUnit = unit

        let xAxis = AXNumericDataAxisDescriptor(
            title: "Time",
            range: 0...duration,
            gridlinePositions: []
        ) { offset in
            let date = origin.addingTimeInterval(offset)
            return ObserveChartTimeAxis.formatTick(
                date,
                in: capturedRange,
                timeZone: capturedTimeZone,
                locale: capturedLocale
            )
        }

        let yAxisTitle = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: yDomain,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: buildSeriesDescriptors(origin: origin)
        )
    }

    /// Builds a concise, spoken VoiceOver summary of the chart's content and threshold state.
    public func makeSummary() -> String {
        switch content {
        case .lines(let allSeries):
            return makeLinesSummary(allSeries)
        case .histogram(let buckets):
            return makeHistogramSummary(buckets)
        }
    }

    private func makeLinesSummary(_ allSeries: [ObserveChartSeries]) -> String {
        let nonEmpty = allSeries.filter { !$0.points.isEmpty }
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
            parts.append("threshold at \(thresholdText)")
        }
        return parts.joined(separator: ", ") + "."
    }

    private func makeSingleSeriesSummary(_ series: ObserveChartSeries) -> String {
        let sorted = series.points.sorted { $0.timestamp < $1.timestamp }
        let values = sorted.map(\.value)
        let minText = formatValue(values.min() ?? 0)
        let maxText = formatValue(values.max() ?? 0)
        let latestValue = sorted.last?.value ?? 0
        let latestText = formatValue(latestValue)
        var parts = ["\(series.name), latest \(latestText), range \(minText) to \(maxText)"]
        if let threshold {
            let state = threshold.isBreaching(latestValue) ? "breaching" : "within"
            let direction = threshold.direction == .above ? "above" : "below"
            parts.append("\(state) threshold \(direction) \(formatValue(threshold.value))")
        }
        return parts.joined(separator: ", ") + "."
    }

    private func makeHistogramSummary(_ buckets: [ObserveChartHistogramBucket]) -> String {
        guard !buckets.isEmpty else {
            return "\(title), no buckets available."
        }
        let values = buckets.map(\.value)
        let peakText = formatValue(values.max() ?? 0)
        let totalText = formatValue(values.reduce(0, +))
        return "\(title), \(buckets.count) buckets, peak \(peakText), total \(totalText)."
    }

    private func buildSeriesDescriptors(origin: Date) -> [AXDataSeriesDescriptor] {
        switch content {
        case .lines(let allSeries):
            var descriptors = allSeries.enumerated().map { index, series in
                lineSeriesDescriptor(series: series, index: index, totalSeries: allSeries.count, origin: origin)
            }
            if let threshold {
                descriptors.append(thresholdSeriesDescriptor(threshold: threshold, origin: origin))
            }
            return descriptors
        case .histogram(let buckets):
            return [histogramSeriesDescriptor(buckets: buckets, origin: origin)]
        }
    }

    private func lineSeriesDescriptor(
        series: ObserveChartSeries,
        index: Int,
        totalSeries: Int,
        origin: Date
    ) -> AXDataSeriesDescriptor {
        let sorted = series.points.sorted { $0.timestamp < $1.timestamp }
        let pattern = series.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
        let dataPoints = sorted.map { point in
            let offset = point.timestamp.timeIntervalSince(origin)
            let timeText = formatTick(point.timestamp)
            let valueText = formatValue(point.value)
            return AXDataPoint(x: offset, y: point.value, label: "\(series.name), \(timeText): \(valueText)")
        }
        let seriesName =
            totalSeries > 1
            ? "\(series.name) (\(pattern.accessibilityDescription))"
            : series.name
        return AXDataSeriesDescriptor(name: seriesName, isContinuous: true, dataPoints: dataPoints)
    }

    private func thresholdSeriesDescriptor(
        threshold: ObserveChartThreshold,
        origin: Date
    ) -> AXDataSeriesDescriptor {
        let fallbackTitle = "Threshold \(formatValue(threshold.value))"
        let thresholdTitle = threshold.label ?? fallbackTitle
        let duration = max(xDomain.upperBound.timeIntervalSince(origin), 1.0)
        let thresholdPoints = [
            AXDataPoint(x: 0, y: threshold.value, label: thresholdTitle),
            AXDataPoint(x: duration, y: threshold.value, label: thresholdTitle),
        ]
        return AXDataSeriesDescriptor(name: thresholdTitle, isContinuous: true, dataPoints: thresholdPoints)
    }

    private func histogramSeriesDescriptor(
        buckets: [ObserveChartHistogramBucket],
        origin: Date
    ) -> AXDataSeriesDescriptor {
        let sorted = buckets.sorted { $0.start < $1.start }
        let dataPoints = sorted.map { bucket in
            let offset = bucket.start.timeIntervalSince(origin)
            let timeText = bucket.label ?? formatTick(bucket.start)
            let valueText = formatValue(bucket.value)
            let toneSuffix = bucket.tone.accessibilityTag.map { ", \($0)" } ?? ""
            return AXDataPoint(x: offset, y: bucket.value, label: "\(timeText): \(valueText)\(toneSuffix)")
        }
        return AXDataSeriesDescriptor(name: title, isContinuous: false, dataPoints: dataPoints)
    }

    private func formatValue(_ value: Double) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
    }

    private func formatTick(_ date: Date) -> String {
        ObserveChartTimeAxis.formatTick(date, in: xDomain, timeZone: timeZone, locale: locale)
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge attached to every `ObserveChart`.
public struct ObserveChartAccessibilityRepresentable: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveChartAccessibilityModel

    public init(model: ObserveChartAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
