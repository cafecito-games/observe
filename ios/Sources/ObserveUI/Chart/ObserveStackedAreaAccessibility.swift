// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveStackedAreaChart`` for VoiceOver and Audio Graphs.
public struct ObserveStackedAreaAccessibilityModel: Sendable {
    public let title: String
    public let series: [ObserveStackedAreaSeries]
    public let unit: ObserveChartUnit
    public let mode: ObserveStackedAreaMode
    public let coverage: ObserveStackedAreaCoverage
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThresholdRule?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        series: [ObserveStackedAreaSeries],
        unit: ObserveChartUnit,
        mode: ObserveStackedAreaMode = .absolute,
        coverage: ObserveStackedAreaCoverage = .complete,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>,
        threshold: ObserveChartThresholdRule? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.series = series
        self.unit = unit
        self.mode = mode
        self.coverage = coverage
        self.xDomain = xDomain
        self.yDomain = yDomain
        self.threshold = threshold
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Spoken VoiceOver summary describing stacked series count, names, scale, threshold, and coverage.
    public func makeSummary() -> String {
        let nonEmpty = series.filter { !$0.allPoints.isEmpty }
        guard !nonEmpty.isEmpty else {
            return "\(title), no stacked data available."
        }
        let names = nonEmpty.map(\.name).joined(separator: ", ")
        var parts: [String]
        if mode == .percent {
            parts = [
                "\(title), 100% normalized stacked area, \(nonEmpty.count) stacked series: \(names)"
            ]
            let shareSummary = makePercentSeriesSummary(for: nonEmpty)
            if !shareSummary.isEmpty {
                parts.append(shareSummary)
            }
        } else {
            let peakTotal = nonEmpty.flatMap(\.allPoints).map(\.yEnd).max() ?? 0
            parts = [
                "\(title), \(nonEmpty.count) stacked series: \(names)",
                "peak total \(formatRawValue(peakTotal))",
            ]
        }
        if let threshold {
            let formattedThreshold = formatAxisValue(threshold.value)
            parts.append("threshold \(threshold.op.accessibilityDescription) \(formattedThreshold)")
        }
        if let notice = coverage.notice {
            parts.append(notice)
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing each stacked series with stroke pattern and point values.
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

    private func makePercentSeriesSummary(for nonEmpty: [ObserveStackedAreaSeries]) -> String {
        nonEmpty.compactMap { item -> String? in
            if let share = item.formattedSummaryShare, let raw = item.formattedSummaryValue {
                return "\(item.name) \(share) (\(raw))"
            }
            if let share = item.formattedSummaryShare {
                return "\(item.name) \(share)"
            }
            if let raw = item.formattedSummaryValue {
                return "\(item.name) \(raw)"
            }
            return nil
        }.joined(separator: ", ")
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
        let capturedLocale = locale
        if mode == .percent {
            return AXNumericDataAxisDescriptor(
                title: "Share (%)",
                range: 0...100,
                gridlinePositions: [0, 50, 100]
            ) { value in
                ObserveChartValueFormatter.formatValue(value, unit: .percent, locale: capturedLocale)
            }
        }
        let capturedUnit = unit
        let axisTitle = unit.unitLabel.isEmpty ? "Total" : "Total (\(unit.unitLabel))"
        return AXNumericDataAxisDescriptor(title: axisTitle, range: yDomain, gridlinePositions: []) { value in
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
                let dataPoints = segment.points
                    .sorted { $0.timestamp < $1.timestamp }
                    .map { makeDataPoint(seriesName: item.name, point: $0, origin: origin) }
                let segName = nonEmptySegments.count > 1 ? "\(baseName), segment \(segIndex + 1)" : baseName
                descriptors.append(
                    AXDataSeriesDescriptor(name: segName, isContinuous: dataPoints.count > 1, dataPoints: dataPoints)
                )
            }
        }
        if let threshold, threshold.value.isFinite {
            let thresholdUnit: ObserveChartUnit = mode == .percent ? .percent : unit
            let label = threshold.formattedLabel(unit: thresholdUnit, locale: locale)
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

    private func makeDataPoint(
        seriesName: String,
        point: ObserveStackedAreaPoint,
        origin: Date
    ) -> AXDataPoint {
        let timeText = ObserveChartTimeAxis.formatTick(
            point.timestamp,
            in: xDomain,
            timeZone: timeZone,
            locale: locale
        )
        let rawText = formatRawValue(point.rawValue)
        let label: String
        if mode == .percent {
            let share = point.sharePercent ?? (point.yEnd - point.yStart)
            let shareText = ObserveChartValueFormatter.formatValue(share, unit: .percent, locale: locale)
            if let bucketTotal = point.bucketTotal {
                let totalText = formatRawValue(bucketTotal)
                label = "\(seriesName), \(timeText): \(shareText) (\(rawText) of \(totalText))"
            } else {
                label = "\(seriesName), \(timeText): \(shareText) (\(rawText))"
            }
        } else {
            let totalText = formatRawValue(point.yEnd)
            label = "\(seriesName), \(timeText): \(rawText), cumulative \(totalText)"
        }
        return AXDataPoint(x: point.timestamp.timeIntervalSince(origin), y: point.yEnd, label: label)
    }

    private func formatRawValue(_ value: Double) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
    }

    private func formatAxisValue(_ value: Double) -> String {
        let axisUnit: ObserveChartUnit = mode == .percent ? .percent : unit
        return ObserveChartValueFormatter.formatValue(value, unit: axisUnit, locale: locale)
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
