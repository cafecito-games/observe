// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

@Suite("ObserveUI Box Plot Chart")
struct ObserveBoxPlotChartTests {
    private static let posix = Locale(identifier: "en_US_POSIX")

    @Test("Geometry pads skewed, singleton, and all-zero domains and enforces minimum visual box width")
    func geometryDomainPaddingAndMinimumVisualBoxWidth() {
        let skewedModel = makeMultiGroupSkewedModel()
        #expect(!ObserveBoxPlotGeometry.isDegenerate(skewedModel))
        #expect(ObserveBoxPlotGeometry.isNonNegative(skewedModel))

        let skewedDomain = ObserveBoxPlotGeometry.xDomain(for: skewedModel)
        #expect(skewedDomain.lowerBound == 0 && skewedDomain.upperBound > 500)
        #expect(abs(skewedDomain.upperBound - 520) < 1e-6)

        let skewedGroup = skewedModel.groups[0]
        let zeroGroup = skewedModel.groups[1]
        let singletonGroup = skewedModel.groups[2]

        #expect(!skewedGroup.isCollapsedBox && !skewedGroup.isCollapsedWhisker)
        #expect(zeroGroup.isCollapsedBox && zeroGroup.isCollapsedWhisker)
        #expect(singletonGroup.isCollapsedBox && singletonGroup.isCollapsedWhisker)

        let domainSpan = skewedDomain.upperBound - skewedDomain.lowerBound
        let expectedMinWidth = domainSpan * 0.018

        for group in [skewedGroup, zeroGroup, singletonGroup] {
            let bounds = ObserveBoxPlotGeometry.visualBoxBounds(for: group, in: skewedDomain)
            #expect((bounds.upperBound - bounds.lowerBound) >= expectedMinWidth - 1e-6)
            #expect(bounds.lowerBound >= skewedDomain.lowerBound)
            #expect(bounds.upperBound <= skewedDomain.upperBound)
            #expect(group.p50 >= bounds.lowerBound && group.p50 <= bounds.upperBound)
        }

        let singletonBounds = ObserveBoxPlotGeometry.visualBoxBounds(for: singletonGroup, in: skewedDomain)
        #expect(abs((singletonBounds.lowerBound + singletonBounds.upperBound) * 0.5 - singletonGroup.p50) < 1e-6)

        let ticks = ObserveBoxPlotGeometry.xTicks(for: skewedModel, maxTicks: 4)
        #expect(ticks.count == 4)
        #expect(ticks.first == 0 && ticks.last == skewedDomain.upperBound)
        let formattedTick = ObserveDistributionHistogramGeometry.formatValueAxisTick(
            500,
            unit: .milliseconds,
            locale: Self.posix
        )
        #expect(formattedTick == "500 ms")
    }

    @Test("Degenerate singleton and all-zero models expand cleanly with non-negative floor and single exact tick")
    func degenerateSingletonAndAllZeroGeometry() {
        let singletonModel = makeSingleGroupModel(id: "v3", label: "v3", value: 5, formatted: "5 ms", count: 1)
        #expect(ObserveBoxPlotGeometry.isDegenerate(singletonModel))
        let singletonDomain = ObserveBoxPlotGeometry.xDomain(for: singletonModel)
        #expect(singletonDomain.lowerBound == 3.75 && singletonDomain.upperBound == 6.25)
        #expect(ObserveBoxPlotGeometry.xTicks(for: singletonModel) == [5])

        let singletonBounds = ObserveBoxPlotGeometry.visualBoxBounds(
            for: singletonModel.groups[0],
            in: singletonDomain
        )
        #expect(singletonBounds.lowerBound < 5 && singletonBounds.upperBound > 5)

        let smallPositiveModel = makeSingleGroupModel(
            id: "v4", label: "v4", value: 0.2, formatted: "0.2 ms", count: 2
        )
        let smallPositiveDomain = ObserveBoxPlotGeometry.xDomain(for: smallPositiveModel)
        #expect(smallPositiveDomain.lowerBound == 0 && abs(smallPositiveDomain.upperBound - 0.7) < 1e-6)
        #expect(ObserveBoxPlotGeometry.xTicks(for: smallPositiveModel) == [0.2])

        let allZeroModel = makeSingleGroupModel(id: "v2", label: "v2", value: 0, formatted: "0 ms", count: 3)
        #expect(ObserveBoxPlotGeometry.isDegenerate(allZeroModel))
        let zeroDomain = ObserveBoxPlotGeometry.xDomain(for: allZeroModel)
        #expect(zeroDomain.lowerBound == 0 && zeroDomain.upperBound == 1)
        #expect(ObserveBoxPlotGeometry.xTicks(for: allZeroModel) == [0])

        let zeroBounds = ObserveBoxPlotGeometry.visualBoxBounds(for: allZeroModel.groups[0], in: zeroDomain)
        #expect(zeroBounds.lowerBound == 0 && zeroBounds.upperBound > 0)
    }

    @Test("Accessibility model and AXChartDescriptor expose categorical groups, numeric axis, and quartile summaries")
    @MainActor
    func accessibilitySummaryAndChartDescriptor() throws {
        let model = makeMultiGroupSkewedModel()
        let chart = ObserveBoxPlotChart(model: model, accessibilityTitle: "API Latency by Release")
        let summary = chart.accessibilityModel(locale: Self.posix).makeSummary()

        #expect(summary.contains("API Latency by Release"))
        #expect(summary.contains("3 groups"))
        #expect(summary.contains("9 samples"))
        #expect(summary.contains("approximate quartiles"))
        #expect(summary.contains("DDSketch ±1%"))
        #expect(summary.contains("release=v1"))
        #expect(summary.contains("observed min 1 ms"))
        #expect(summary.contains("approximate median 2.97 ms"))
        #expect(summary.contains("observed max 500 ms"))
        #expect(summary.contains("release=v2"))
        #expect(summary.contains("release=v3"))

        let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)
        #expect(descriptor.title == "API Latency by Release")
        #expect(descriptor.summary == summary)

        let categoricalAxis = try #require(descriptor.xAxis as? AXCategoricalDataAxisDescriptor)
        #expect(categoricalAxis.categoryOrder == ["release=v1", "release=v2", "release=v3"])

        let numericAxis = try #require(descriptor.yAxis)
        #expect(numericAxis.title == "Value (ms)")
        #expect(numericAxis.valueDescriptionProvider(500) == "500 ms")

        let series = try #require(descriptor.series.first)
        #expect(!series.isContinuous)
        #expect(series.dataPoints.count == 3)
        #expect(series.dataPoints[0].label?.contains("release=v1") == true)
        #expect(series.dataPoints[0].label?.contains("5 samples") == true)
        #expect(series.dataPoints[1].label?.contains("release=v2") == true)
        #expect(series.dataPoints[2].label?.contains("1 sample") == true)
    }

    @Test("Hosted layout smoke tests compact 390pt, regular 1024pt, and AX5 Dynamic Type layouts")
    @MainActor
    func hostingLayoutSmokeTests() {
        let model = makeMultiGroupSkewedModel()

        for rowHeight in [DashboardRowHeight.compact, .medium, .tall] {
            let compactChart = ObserveBoxPlotChart(
                model: model,
                rowHeight: rowHeight,
                isCompactWidth: true,
                accessibilityTitle: "Compact Latency"
            )
            let compactBounds = ObserveUITestHost.layout(compactChart, size: CGSize(width: 390, height: 320))
            #expect(compactBounds.width == 390)

            let regularChart = ObserveBoxPlotChart(
                model: model,
                rowHeight: rowHeight,
                isCompactWidth: false,
                accessibilityTitle: "Regular Latency"
            )
            let regularBounds = ObserveUITestHost.layout(regularChart, size: CGSize(width: 1_024, height: 360))
            #expect(regularBounds.width == 1_024)
        }

        let axChart = ObserveBoxPlotChart(
            model: model,
            rowHeight: .medium,
            isCompactWidth: true,
            accessibilityTitle: "AX Latency"
        )
        .environment(\.dynamicTypeSize, .accessibility5)
        let axBounds = ObserveUITestHost.layout(axChart, size: CGSize(width: 390, height: 480))
        #expect(axBounds.width == 390)
    }

    @Test("Multi-dimensional group labels preserve separate sample counts and expand row height across layouts")
    @MainActor
    func multiDimensionalLabelsPreserveSampleCountAndExpandHeight() {
        let shortModel = makeSingleGroupModel(id: "v1", label: "v1", value: 12, formatted: "12 ms", count: 1)
        let longModel = makeMultiDimensionalLabelModel()
        let longGroup = longModel.groups[0]
        let secondGroup = longModel.groups[1]

        #expect(ObserveBoxPlotGeometry.sampleCountCaption(for: longGroup) == "1,250 samples")
        #expect(ObserveBoxPlotGeometry.sampleCountCaption(for: secondGroup) == "1 sample")

        let shortRow = ObserveBoxPlotGeometry.perGroupRowHeight(
            for: shortModel.groups, rowHeight: .medium, labelMaxWidth: 156, dynamicTypeSize: .large
        )
        let longRegularRow = ObserveBoxPlotGeometry.perGroupRowHeight(
            for: [longGroup], rowHeight: .medium, labelMaxWidth: 156, dynamicTypeSize: .large
        )
        let longCompactRow = ObserveBoxPlotGeometry.perGroupRowHeight(
            for: [longGroup], rowHeight: .medium, labelMaxWidth: 112, dynamicTypeSize: .large
        )
        let longAX5Row = ObserveBoxPlotGeometry.perGroupRowHeight(
            for: [longGroup], rowHeight: .medium, labelMaxWidth: 116, dynamicTypeSize: .accessibility5
        )
        let independentAX5Stack = independentMeasuredStackHeight(
            label: longGroup.label,
            caption: ObserveBoxPlotGeometry.sampleCountCaption(for: longGroup),
            maxWidth: 116,
            dynamicTypeSize: .accessibility5
        )
        #expect(longRegularRow > shortRow && longCompactRow > longRegularRow && longAX5Row >= independentAX5Stack)
        #if os(iOS)
            #expect(longAX5Row > longCompactRow && independentAX5Stack > 200)
        #else
            #expect(longAX5Row >= longCompactRow)
        #endif

        let longRegularChart = ObserveBoxPlotChart(model: longModel, rowHeight: .medium, isCompactWidth: false)
        let longCompactChart = ObserveBoxPlotChart(model: longModel, rowHeight: .medium, isCompactWidth: true)
        let longRegularHeight = longRegularChart.resolvedChartHeight(for: .large)
        let longCompactHeight = longCompactChart.resolvedChartHeight(for: .large)
        let longAXHeight = longCompactChart.resolvedChartHeight(for: .accessibility5)
        #expect(longCompactHeight > longRegularHeight && longAXHeight >= CGFloat(longModel.groups.count) * longAX5Row)
        #if os(iOS)
            #expect(longAXHeight > longCompactHeight)
        #else
            #expect(longAXHeight >= longCompactHeight)
        #endif

        assertMultiDimensionalHosting(
            compactChart: longCompactChart,
            regularChart: longRegularChart,
            compactHeight: longCompactHeight,
            regularHeight: longRegularHeight,
            axHeight: longAXHeight
        )
    }

    @MainActor
    private func assertMultiDimensionalHosting(
        compactChart: ObserveBoxPlotChart,
        regularChart: ObserveBoxPlotChart,
        compactHeight: CGFloat,
        regularHeight: CGFloat,
        axHeight: CGFloat
    ) {
        let compactBounds = ObserveUITestHost.layout(
            compactChart,
            size: CGSize(width: 390, height: compactHeight + 48)
        )
        #expect(compactBounds.width == 390)

        let regularBounds = ObserveUITestHost.layout(
            regularChart,
            size: CGSize(width: 1_024, height: regularHeight + 48)
        )
        #expect(regularBounds.width == 1_024)

        let axBounds = ObserveUITestHost.layout(
            compactChart.environment(\.dynamicTypeSize, .accessibility5),
            size: CGSize(width: 390, height: axHeight + 64)
        )
        #expect(axBounds.width == 390)
    }
}

extension ObserveBoxPlotChartTests {
    private func independentMeasuredStackHeight(
        label: String,
        caption: String,
        maxWidth: CGFloat,
        dynamicTypeSize: DynamicTypeSize
    ) -> CGFloat {
        let constraint = CGSize(width: maxWidth, height: .greatestFiniteMagnitude)

        #if canImport(UIKit)
            let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
            let baseFont = UIFont.preferredFont(forTextStyle: .caption2, compatibleWith: traits)
            let labelFont = UIFont.monospacedSystemFont(ofSize: baseFont.pointSize, weight: .regular)
            let captionFont = UIFont.systemFont(ofSize: baseFont.pointSize, weight: .semibold)
        #elseif canImport(AppKit)
            _ = dynamicTypeSize
            let baseFont = NSFont.preferredFont(forTextStyle: .caption1, options: [:])
            let labelFont = NSFont.monospacedSystemFont(ofSize: baseFont.pointSize, weight: .regular)
            let captionFont = NSFont.systemFont(ofSize: baseFont.pointSize, weight: .semibold)
        #endif

        let labelRect = NSAttributedString(string: label, attributes: [.font: labelFont])
            .boundingRect(with: constraint, options: [.usesLineFragmentOrigin, .usesFontLeading], context: nil)
        let captionRect = NSAttributedString(string: caption, attributes: [.font: captionFont])
            .boundingRect(with: constraint, options: [.usesLineFragmentOrigin, .usesFontLeading], context: nil)
        return ceil(labelRect.height) + ObserveBoxPlotGeometry.groupLabelStackSpacing + ceil(captionRect.height)
    }

    private func makeMultiDimensionalLabelModel() -> ObserveBoxPlotModel {
        let longLabel = "service=checkout-api, release=2026.12.12"
        let longGroup = ObserveBoxPlotGroup(
            id: longLabel, label: longLabel, sampleCount: 1_250, formattedSampleCount: "1,250",
            minValue: 1, p25: 12, p50: 28, p75: 64, maxValue: 500,
            formattedMin: "1 ms", formattedP25: "12 ms", formattedP50: "28 ms",
            formattedP75: "64 ms", formattedMax: "500 ms"
        )
        let secondGroup = makeCollapsedGroup(
            id: "service=payments-api, release=2026.12.12", value: 5, formatted: "5 ms", count: 1
        )
        return ObserveBoxPlotModel(
            groups: [longGroup, secondGroup],
            unit: .milliseconds,
            valueDomain: 1...500,
            totalSampleCount: 1_251,
            formattedTotalSampleCount: "1,251",
            approximationLabel: "Approx. quartiles (DDSketch ±1%)"
        )
    }

    private func makeMultiGroupSkewedModel() -> ObserveBoxPlotModel {
        ObserveBoxPlotModel(
            groups: [
                ObserveBoxPlotGroup(
                    id: "release=v1", label: "release=v1", sampleCount: 5, formattedSampleCount: "5",
                    minValue: 1, p25: 1.99, p50: 2.97, p75: 4.01, maxValue: 500,
                    formattedMin: "1 ms", formattedP25: "1.99 ms", formattedP50: "2.97 ms",
                    formattedP75: "4.01 ms", formattedMax: "500 ms"
                ),
                makeCollapsedGroup(id: "release=v2", value: 0, formatted: "0 ms", count: 3),
                makeCollapsedGroup(id: "release=v3", value: 5, formatted: "5 ms", count: 1),
            ],
            unit: .milliseconds,
            valueDomain: 0...500,
            totalSampleCount: 9,
            formattedTotalSampleCount: "9",
            approximationLabel: "Approx. quartiles (DDSketch ±1%)"
        )
    }

    private func makeCollapsedGroup(
        id: String,
        value: Double,
        formatted: String,
        count: Int64
    ) -> ObserveBoxPlotGroup {
        ObserveBoxPlotGroup(
            id: id, label: id, sampleCount: count, formattedSampleCount: "\(count)",
            minValue: value, p25: value, p50: value, p75: value, maxValue: value,
            formattedMin: formatted, formattedP25: formatted, formattedP50: formatted,
            formattedP75: formatted, formattedMax: formatted
        )
    }

    private func makeSingleGroupModel(
        id: String,
        label: String,
        value: Double,
        formatted: String,
        count: Int64
    ) -> ObserveBoxPlotModel {
        ObserveBoxPlotModel(
            groups: [
                ObserveBoxPlotGroup(
                    id: id,
                    label: label,
                    sampleCount: count,
                    formattedSampleCount: "\(count)",
                    minValue: value,
                    p25: value,
                    p50: value,
                    p75: value,
                    maxValue: value,
                    formattedMin: formatted,
                    formattedP25: formatted,
                    formattedP50: formatted,
                    formattedP75: formatted,
                    formattedMax: formatted
                )
            ],
            unit: .milliseconds,
            valueDomain: value...value,
            totalSampleCount: count,
            formattedTotalSampleCount: "\(count)",
            approximationLabel: "Approx. quartiles (DDSketch ±1%)"
        )
    }
}
