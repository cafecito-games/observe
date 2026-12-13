// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveDistributionHeatmapChart`` for VoiceOver and Audio Graphs.
public struct ObserveDistributionHeatmapAccessibilityModel: Sendable {  // swiftlint:disable:this type_name
    public let title: String
    public let model: ObserveDistributionHeatmapModel
    public let selectedGroupID: String?
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        model: ObserveDistributionHeatmapModel,
        selectedGroupID: String? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.model = model
        self.selectedGroupID = selectedGroupID
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting active group, observed/missing slices, value range, samples, and peak cell.
    public func makeSummary() -> String {
        guard let activeGroup = model.group(id: selectedGroupID),
            !activeGroup.slices.isEmpty,
            !model.intervals.isEmpty,
            let minBoundary = model.boundaries.first,
            let maxBoundary = model.boundaries.last
        else {
            return "\(title), no distribution heatmap data available."
        }

        let observedCount = activeGroup.observedSliceCount
        let missingCount = activeGroup.missingSliceCount
        let observedWord = observedCount == 1 ? "observed slice" : "observed slices"
        let missingWord = missingCount == 1 ? "missing slice" : "missing slices"
        let binCount = model.intervals.count
        let binWord = binCount == 1 ? "value bin" : "value bins"
        let minText = ObserveChartValueFormatter.formatValue(minBoundary, unit: model.unit, locale: locale)
        let maxText = ObserveChartValueFormatter.formatValue(maxBoundary, unit: model.unit, locale: locale)
        let totalText = ObserveDistributionHistogramGeometry.formatSampleCount(activeGroup.totalCount, locale: locale)
        let peakText = ObserveDistributionHistogramGeometry.formatSampleCount(model.maxCellCount, locale: locale)
        let sampleWord = activeGroup.totalCount == 1 ? "sample" : "samples"

        var parts: [String] = [title]
        if model.groups.count > 1 {
            parts.append("group \(activeGroup.label) of \(model.groups.count)")
        }
        parts.append("\(observedCount) \(observedWord), \(missingCount) \(missingWord)")
        parts.append("\(binCount) \(binWord) from \(minText) to \(maxText)")
        parts.append("\(totalText) \(sampleWord), peak cell \(peakText)")
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` with numeric time X-axis, unit-labeled value Y-axis,
    /// sample-count additional axis, and data points for active cells.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let origin = model.timeDomain.lowerBound
        let duration = max(model.timeDomain.upperBound.timeIntervalSince(origin), 1.0)
        let capturedDomain = model.timeDomain
        let capturedTimeZone = timeZone
        let capturedLocale = locale
        let capturedUnit = model.unit

        let xAxis = AXNumericDataAxisDescriptor(
            title: "Time",
            range: 0...duration,
            gridlinePositions: []
        ) { offset in
            ObserveChartTimeAxis.formatTick(
                origin.addingTimeInterval(offset),
                in: capturedDomain,
                timeZone: capturedTimeZone,
                locale: capturedLocale
            )
        }

        let minValue = model.boundaries.first ?? 0
        let maxValue = max(model.boundaries.last ?? 1, minValue + 1e-6)
        let yAxisTitle = capturedUnit.unitLabel.isEmpty ? "Value" : "Value (\(capturedUnit.unitLabel))"
        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: minValue...maxValue,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        let countMax = Double(max(model.maxCellCount, 1))
        let countAxis = AXNumericDataAxisDescriptor(
            title: "Samples",
            range: 0...countMax,
            gridlinePositions: []
        ) { value in
            let rounded = Int64(max(0, value.rounded()))
            let countText = ObserveDistributionHistogramGeometry.formatSampleCount(rounded, locale: capturedLocale)
            return "\(countText) \(rounded == 1 ? "sample" : "samples")"
        }

        let dataPoints = makeDataPoints(origin: origin)
        let seriesName = model.group(id: selectedGroupID)?.label ?? title
        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [countAxis],
            series: [AXDataSeriesDescriptor(name: seriesName, isContinuous: false, dataPoints: dataPoints)]
        )
    }

    private func makeDataPoints(origin: Date) -> [AXDataPoint] {
        guard let activeGroup = model.group(id: selectedGroupID) else {
            return []
        }
        let includeGroupLabel = model.groups.count > 1
        var points: [AXDataPoint] = []

        for slice in activeGroup.slices where !slice.isMissing {
            let sliceMidpoint = slice.start.addingTimeInterval(Double(model.stepSeconds) * 0.5)
            let xOffset = sliceMidpoint.timeIntervalSince(origin)
            for interval in model.intervals {
                guard let count = slice.sampleCount(atBinIndex: interval.binIndex), count > 0 else {
                    continue
                }
                let selection = model.selection(
                    groupID: activeGroup.id,
                    sliceIndex: slice.sliceIndex,
                    binIndex: interval.binIndex,
                    timeZone: timeZone,
                    locale: locale
                )
                let label = selection?.accessibilityLabel(includeGroupLabel: includeGroupLabel, locale: locale) ?? ""
                points.append(
                    AXDataPoint(
                        x: xOffset,
                        y: interval.midpoint,
                        additionalValues: [.number(Double(count))],
                        label: label
                    )
                )
            }
        }
        return points
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveDistributionHeatmapChart``.
public struct ObserveDistributionHeatmapAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveDistributionHeatmapAccessibilityModel

    public init(model: ObserveDistributionHeatmapAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
