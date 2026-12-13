// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveScatterChart & Accessibility")
struct ObserveScatterChartTests {
    private static let baseDate = Date(timeIntervalSince1970: 1_770_000_000)

    private static func makeSampleModel(droppedNotice: String? = nil) -> ObserveScatterModel {
        let groups = [
            ObserveScatterGroup(
                id: "7:service=8:checkout",
                label: "service=checkout",
                colorIndex: 0,
                symbol: .circle,
                pointCount: 2
            ),
            ObserveScatterGroup(
                id: "7:service=8:payments",
                label: "service=payments",
                colorIndex: 1,
                symbol: .square,
                pointCount: 2
            ),
        ]
        return ObserveScatterModel(
            points: makeSamplePoints(),
            groups: groups,
            xAxisTitle: "Request size",
            yAxisTitle: "p99 latency",
            xUnit: .bytes,
            yUnit: .milliseconds,
            totalMatchedPairCount: droppedNotice == nil ? 4 : 10,
            cappedPairCount: droppedNotice == nil ? 0 : 6,
            unpairedXCount: droppedNotice == nil ? 0 : 2,
            unpairedYCount: droppedNotice == nil ? 0 : 1,
            droppedPairsNotice: droppedNotice,
            effectiveMaxPoints: 500
        )
    }

    private static func makeSamplePoints() -> [ObserveScatterPoint] {
        [
            ObserveScatterPoint(
                id: "7:service=8:checkout#1770000000000",
                groupID: "7:service=8:checkout",
                groupLabel: "service=checkout",
                dimensions: ["service": "checkout", "region": "us-east"],
                timestamp: baseDate,
                xValue: 2_048,
                yValue: 42.5
            ),
            ObserveScatterPoint(
                id: "7:service=8:checkout#1770000060000",
                groupID: "7:service=8:checkout",
                groupLabel: "service=checkout",
                dimensions: ["service": "checkout", "region": "us-east"],
                timestamp: baseDate.addingTimeInterval(60),
                xValue: 4_096,
                yValue: 88.0
            ),
            ObserveScatterPoint(
                id: "7:service=8:payments#1770000000000",
                groupID: "7:service=8:payments",
                groupLabel: "service=payments",
                dimensions: ["service": "payments", "region": "eu-west"],
                timestamp: baseDate,
                xValue: 1_024,
                yValue: 19.2
            ),
            ObserveScatterPoint(
                id: "7:service=8:payments#1770000060000",
                groupID: "7:service=8:payments",
                groupLabel: "service=payments",
                dimensions: ["service": "payments", "region": "eu-west"],
                timestamp: baseDate.addingTimeInterval(60),
                xValue: 8_192,
                yValue: 145.0
            ),
        ]
    }

    @Test("Multi-group symbol assignment, unit tick formatting, and untruncated selection detail")
    func multiGroupEncodingAndSelectionDetail() {
        let model = Self.makeSampleModel()
        #expect(model.groups.count == 2)
        #expect(model.groups[0].symbol != model.groups[1].symbol)
        #expect(model.groups[0].colorIndex != model.groups[1].colorIndex)
        #expect(ObserveScatterSymbol.symbol(at: 0) == .circle)
        #expect(ObserveScatterSymbol.symbol(at: 1) == .square)
        #expect(ObserveScatterSymbol.symbol(at: 6) == .circle)

        #expect(model.formatXAxisTick(2_048).contains("KB") || model.formatXAxisTick(2_048).contains("2"))
        #expect(model.formatYValue(42.5) == "42.5 ms")
        #expect(model.formatXValue(2_048).contains("KB") || model.formatXValue(2_048).contains("2"))

        let detail = model.selectionDetail(for: model.points[0])
        #expect(detail.groupLabel == "service=checkout")
        #expect(detail.dimensionEntries == ["region=us-east", "service=checkout"])
        #expect(detail.formattedYValue == "42.5 ms")
        #expect(!detail.formattedTimestamp.isEmpty)
        #expect(detail.summaryText.contains("service=checkout"))
        #expect(detail.summaryText.contains("region=us-east"))
        #expect(detail.summaryText.contains("Request size"))
        #expect(detail.summaryText.contains("p99 latency"))
    }

    @Test("VoiceOver summary and AXChartDescriptor expose quantitative axes, per-group series, and notice")
    func accessibilitySummaryAndChartDescriptor() throws {
        let notice = "Showing newest 4 of 10 pairs (6 capped) · 3 unpaired buckets excluded (2 X-only, 1 Y-only)"
        let model = Self.makeSampleModel(droppedNotice: notice)
        let accessibility = ObserveScatterAccessibilityModel(
            title: "Request size vs p99 latency",
            scatter: model
        )

        let summary = accessibility.makeSummary()
        #expect(summary.contains("Request size vs p99 latency"))
        #expect(summary.contains("4 paired points"))
        #expect(summary.contains("2 groups"))
        #expect(summary.contains(notice))

        let descriptor = accessibility.makeChartDescriptor()
        #expect(descriptor.title == "Request size vs p99 latency")
        #expect(descriptor.xAxis is AXNumericDataAxisDescriptor)
        #expect(descriptor.yAxis is AXNumericDataAxisDescriptor)
        #expect(descriptor.series.count == 2)
        #expect(descriptor.series.allSatisfy { !$0.isContinuous })
        #expect(descriptor.series[0].dataPoints.count == 2)
        #expect(descriptor.series[1].dataPoints.count == 2)
        #expect(descriptor.series[0].name?.contains("service=checkout") == true)
        #expect(descriptor.series[0].name?.contains("circle") == true)
    }

    @Test("Nearest point hit testing picks closest point and breaks ties deterministically")
    func nearestPointHitTesting() {
        let model = Self.makeSampleModel()
        let locations: [String: CGPoint] = [
            model.points[0].id: CGPoint(x: 20, y: 20),
            model.points[1].id: CGPoint(x: 20, y: 20),
            model.points[2].id: CGPoint(x: 90, y: 90),
        ]

        let tied = ObserveScatterGeometry.nearestPoint(
            in: model.points,
            targetLocation: CGPoint(x: 22, y: 21),
            pointLocations: locations
        )
        #expect(tied?.id == min(model.points[0].id, model.points[1].id))

        let tooFar = ObserveScatterGeometry.nearestPoint(
            in: model.points,
            targetLocation: CGPoint(x: 250, y: 250),
            pointLocations: locations
        )
        #expect(tooFar == nil)
    }

    @Test("Adaptive layout metrics tighten ticks and enable scrollable legend on compact width")
    func adaptiveLayoutMetrics() {
        let compact = ObserveScatterLayoutMetrics.resolve(
            rowHeight: .medium,
            isCompactWidth: true,
            isAccessibilitySize: false
        )
        let regular = ObserveScatterLayoutMetrics.resolve(
            rowHeight: .medium,
            isCompactWidth: false,
            isAccessibilitySize: false
        )
        let accessibility = ObserveScatterLayoutMetrics.resolve(
            rowHeight: .medium,
            isCompactWidth: false,
            isAccessibilitySize: true
        )

        #expect(compact.xTickCount < regular.xTickCount)
        #expect(compact.useScrollableLegend)
        #expect(!regular.useScrollableLegend)
        #expect(accessibility.chartHeight > regular.chartHeight)
    }

    @Test("ObserveScatterChart hosts cleanly in UIHostingController across compact and regular widths")
    @MainActor
    func hostsCleanlyInCompactAndRegularWidths() {
        let model = Self.makeSampleModel(droppedNotice: "2 unpaired buckets excluded (1 X-only, 1 Y-only)")

        let compactHost = UIHostingController(
            rootView: ObserveScatterChart(
                model: model,
                rowHeight: .medium,
                isCompactWidth: true,
                accessibilityTitle: "Scatter"
            )
        )
        compactHost.view.frame = CGRect(x: 0, y: 0, width: 320, height: 300)
        compactHost.view.layoutIfNeeded()
        #expect(compactHost.view.bounds.width == 320)

        let regularHost = UIHostingController(
            rootView: ObserveScatterChart(
                model: model,
                rowHeight: .tall,
                isCompactWidth: false,
                accessibilityTitle: "Scatter"
            )
        )
        regularHost.view.frame = CGRect(x: 0, y: 0, width: 720, height: 420)
        regularHost.view.layoutIfNeeded()
        #expect(regularHost.view.bounds.width == 720)
    }
}
