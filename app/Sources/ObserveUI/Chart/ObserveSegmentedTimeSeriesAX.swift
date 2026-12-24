// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveSegmentedTimeSeriesChart``.
public struct ObserveSegmentedChartAXModel: Sendable {
    public let title: String
    public let series: [ObserveSegmentedChartSeries]
    public let baselineSeries: [ObserveBaselineChartSeries]
    public let comparisonLabel: String?
    public let baselineWarning: String?
    public let unit: ObserveChartUnit
    public let xDomain: ClosedRange<Date>
    public let yDomain: ClosedRange<Double>
    public let threshold: ObserveChartThresholdRule?
    public let annotations: [ObserveChartAnnotationCluster]
    public let unavailableAnnotationLabels: [String]
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        series: [ObserveSegmentedChartSeries],
        baselineSeries: [ObserveBaselineChartSeries] = [],
        comparisonLabel: String? = nil,
        baselineWarning: String? = nil,
        unit: ObserveChartUnit,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>,
        threshold: ObserveChartThresholdRule? = nil,
        annotations: [ObserveChartAnnotationCluster] = [],
        unavailableAnnotationLabels: [String] = [],
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.series = series
        self.baselineSeries = baselineSeries
        self.comparisonLabel = comparisonLabel
        self.baselineWarning = baselineWarning
        self.unit = unit
        self.xDomain = xDomain
        self.yDomain = yDomain
        self.threshold = threshold
        self.annotations = annotations
        self.unavailableAnnotationLabels = unavailableAnnotationLabels
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Builds a spoken VoiceOver summary of series, optional baseline comparison, threshold, and annotations.
    public func makeSummary() -> String {
        let nonEmpty = series.filter { !$0.allPoints.isEmpty }
        let baseSummary: String
        if nonEmpty.isEmpty {
            baseSummary = "\(title), no data available."
        } else {
            var parts: [String]
            if nonEmpty.count == 1, let single = nonEmpty.first {
                parts = makeSingleSeriesParts(single)
            } else {
                let names = nonEmpty.map(\.name).joined(separator: ", ")
                parts = ["\(nonEmpty.count) series: \(names)"]
                if let threshold {
                    let thresholdText = formatValue(threshold.value)
                    parts.append("threshold \(threshold.op.accessibilityDescription) \(thresholdText)")
                }
            }
            if let effectiveComparison = comparisonLabel ?? baselineSeries.first?.comparisonLabel {
                if !baselineSeries.isEmpty {
                    parts.append("compared to \(effectiveComparison) dashed baseline")
                } else if baselineWarning == nil {
                    parts.append("comparison \(effectiveComparison)")
                }
            }
            if let baselineWarning, !baselineWarning.isEmpty {
                parts.append(baselineWarning)
            }
            baseSummary = parts.joined(separator: ", ") + "."
        }
        guard let annotationSuffix = makeAnnotationSummarySuffix() else {
            return baseSummary
        }
        return "\(baseSummary) \(annotationSuffix)"
    }

    /// Generates an `AXChartDescriptor` exposing axes, current and baseline series, and threshold rule.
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

    private func makeSingleSeriesParts(_ single: ObserveSegmentedChartSeries) -> [String] {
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
        return parts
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
        var descriptors = makePrimarySeriesDescriptors(origin: origin)
        descriptors.append(contentsOf: makeBaselineSeriesDescriptors(origin: origin))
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
        if let annotationDescriptor = makeAnnotationSeriesDescriptor(origin: origin, duration: duration) {
            descriptors.append(annotationDescriptor)
        }
        return descriptors
    }

    private func makePrimarySeriesDescriptors(origin: Date) -> [AXDataSeriesDescriptor] {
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
        return descriptors
    }

    private func makeBaselineSeriesDescriptors(origin: Date) -> [AXDataSeriesDescriptor] {
        var descriptors: [AXDataSeriesDescriptor] = []
        for baseline in baselineSeries {
            let baseTitle = "\(baseline.name) (\(baseline.comparisonLabel), dashed line)"
            let nonEmptySegments = baseline.segments.filter { !$0.points.isEmpty }
            for (segIndex, segment) in nonEmptySegments.enumerated() {
                let points = segment.points.sorted { $0.timestamp < $1.timestamp }.map { point in
                    let offset = point.timestamp.timeIntervalSince(origin)
                    let originalDate = point.originalTimestamp ?? point.timestamp
                    let timeText = ObserveChartTimeAxis.formatHistoricalTimestamp(
                        originalDate,
                        comparedTo: point.timestamp,
                        in: xDomain,
                        timeZone: timeZone,
                        locale: locale
                    )
                    return AXDataPoint(
                        x: offset,
                        y: point.value,
                        label: "\(baseline.name) \(baseline.comparisonLabel), \(timeText): \(formatValue(point.value))"
                    )
                }
                let segTitle = nonEmptySegments.count > 1 ? "\(baseTitle), segment \(segIndex + 1)" : baseTitle
                descriptors.append(
                    AXDataSeriesDescriptor(name: segTitle, isContinuous: points.count > 1, dataPoints: points)
                )
            }
        }
        return descriptors
    }

    private func makeAnnotationSeriesDescriptor(
        origin: Date,
        duration: TimeInterval
    ) -> AXDataSeriesDescriptor? {
        guard !annotations.isEmpty else {
            return nil
        }
        let annotationPoints = annotations.map { cluster in
            let offset = max(0, min(duration, cluster.anchorTimestamp.timeIntervalSince(origin)))
            let description = cluster.accessibilityDescription(
                in: xDomain,
                timeZone: timeZone,
                locale: locale
            )
            return AXDataPoint(x: offset, y: yDomain.upperBound, label: description)
        }
        return AXDataSeriesDescriptor(name: "Annotations", isContinuous: false, dataPoints: annotationPoints)
    }

    private func makeAnnotationSummarySuffix() -> String? {
        var clauses: [String] = []
        let deploymentTotal = annotations.reduce(0) { $0 + $1.deploymentCount }
        let incidentTotal = annotations.reduce(0) { $0 + $1.incidentCount }

        var countParts: [String] = []
        if deploymentTotal > 0 {
            countParts.append(deploymentTotal == 1 ? "1 deployment" : "\(deploymentTotal) deployments")
        }
        if incidentTotal > 0 {
            countParts.append(incidentTotal == 1 ? "1 incident" : "\(incidentTotal) incidents")
        }
        if !countParts.isEmpty {
            clauses.append("Annotations: \(countParts.joined(separator: ", "))")
        }
        if !unavailableAnnotationLabels.isEmpty {
            let unavailableText = unavailableAnnotationLabels.map { "\($0) unavailable" }.joined(separator: ", ")
            clauses.append(unavailableText)
        }
        guard !clauses.isEmpty else {
            return nil
        }
        return clauses.joined(separator: "; ") + "."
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
