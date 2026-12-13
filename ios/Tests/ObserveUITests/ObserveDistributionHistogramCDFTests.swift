// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveUI Distribution Histogram Chart — CDF Mode")
struct ObserveDistributionHistogramCDFTests {
    private static let posix = Locale(identifier: "en_US_POSIX")

    @Test("CDF polyline emits 20/50/100 vertices, gap plateaus, degenerate point, and independent group curves")
    func cdfGeometryPolylineAndFormatting() {
        let contiguous = makeContiguousCDFModel()
        #expect(ObserveDistributionHistogramGeometry.yDomain(for: contiguous) == 0.0...100.0)
        let vertices = ObserveDistributionHistogramGeometry.cdfPolylineVertices(for: contiguous)
        #expect(vertices.map(\.x) == [0, 10, 20, 30])
        #expect(vertices.map(\.y) == [0, 20, 50, 100])
        #expect(vertices.allSatisfy { !$0.isPointMarker })

        let gapVertices = ObserveDistributionHistogramGeometry.cdfPolylineVertices(for: makeGapCDFModel())
        #expect(gapVertices.map(\.x) == [0, 10, 20, 30])
        #expect(gapVertices.map(\.y) == [0, 20, 20, 100])

        let degenerateVertices = ObserveDistributionHistogramGeometry.cdfPolylineVertices(
            for: makeDegenerateCDFModel()
        )
        #expect(degenerateVertices.map(\.x) == [9, 9])
        #expect(degenerateVertices.map(\.y) == [0, 100])
        #expect(degenerateVertices.map(\.isPointMarker) == [false, true])

        let multiVertices = ObserveDistributionHistogramGeometry.cdfPolylineVertices(for: makeMultiSeriesCDFModel())
        #expect(multiVertices.filter { $0.seriesID == "api" }.map(\.y) == [0, 50, 100])
        #expect(multiVertices.filter { $0.seriesID == "worker" }.map(\.y) == [0, 25, 100])

        #expect(ObserveDistributionHistogramGeometry.formatCumulativePercent(20.0, locale: Self.posix) == "20%")
        #expect(ObserveDistributionHistogramGeometry.formatCumulativePercent(99.5, locale: Self.posix) == "99.5%")
        #expect(ObserveDistributionHistogramGeometry.formatCumulativePercent(100.0, locale: Self.posix) == "100%")
    }

    @Test("CDF inspection snapshot resolves contiguous bins, gap plateaus, and multi-series tooltip entries")
    func cdfInspectionSnapshotLookup() {
        let contiguous = makeContiguousCDFModel()
        let midSnapshot = ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(
            at: 15, in: contiguous, locale: Self.posix
        )
        #expect(midSnapshot?.entries.count == 1)
        #expect(midSnapshot?.entries[0].binRange == "10 ms – 20 ms")
        #expect(midSnapshot?.entries[0].binCount == 3)
        #expect(midSnapshot?.entries[0].cumulativeCount == 5)
        #expect(midSnapshot?.entries[0].formattedCumulativePercent == "50%")

        let gapSnapshot = ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(
            at: 15, in: makeGapCDFModel(), locale: Self.posix
        )
        #expect(gapSnapshot?.entries[0].binRange == "0 ms – 10 ms")
        #expect(gapSnapshot?.entries[0].binCount == 2)
        #expect(gapSnapshot?.entries[0].cumulativeCount == 2)
        #expect(gapSnapshot?.entries[0].formattedCumulativePercent == "20%")

        let multiSnapshot = ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(
            at: 5, in: makeMultiSeriesCDFModel(), locale: Self.posix
        )
        #expect(multiSnapshot?.entries.count == 2)
        #expect(multiSnapshot?.entries[0].formattedCumulativePercent == "50%")
        #expect(multiSnapshot?.entries[1].formattedCumulativePercent == "25%")
    }

    @Test("CDF chart exposes Cumulative share (%) AXChartDescriptor and hosts cleanly in compact and regular layouts")
    @MainActor
    func cdfAccessibilityAndCompactRegularHosting() throws {
        let cdfModel = makeMultiSeriesCDFModel()
        let regularChart = ObserveDistributionHistogramChart(
            model: cdfModel,
            showSummaryStats: true,
            accessibilityTitle: "API Latency CDF",
            height: 152
        )
        let descriptor = regularChart.makeAccessibilityDescriptor(locale: Self.posix)

        #expect(descriptor.title == "API Latency CDF")
        #expect(descriptor.summary?.contains("cumulative distribution") == true)
        #expect(descriptor.summary?.contains("2 groups") == true)
        let yAxis = try #require(descriptor.yAxis)
        #expect(yAxis.title == "Cumulative share (%)")
        #expect(yAxis.range.lowerBound == 0.0)
        #expect(yAxis.range.upperBound == 100.0)
        #expect(yAxis.valueDescriptionProvider(50.0) == "50%")
        #expect(descriptor.series.count == 2 && descriptor.series[0].isContinuous)
        #expect(descriptor.series[0].dataPoints[0].xValue.__number == 10.0)
        #expect(descriptor.series[0].dataPoints[0].yValue?.__number == 50.0)
        #expect(descriptor.series[0].dataPoints[0].label?.contains("50%") == true)

        let compactChart = ObserveDistributionHistogramChart(
            model: cdfModel,
            showSummaryStats: false,
            accessibilityTitle: "Compact CDF",
            height: 92
        )
        let compactHost = UIHostingController(rootView: compactChart)
        compactHost.view.frame = CGRect(x: 0, y: 0, width: 320, height: 140)
        compactHost.view.layoutIfNeeded()
        #expect(compactHost.view.bounds.width == 320)

        let regularHost = UIHostingController(rootView: regularChart)
        regularHost.view.frame = CGRect(x: 0, y: 0, width: 520, height: 280)
        regularHost.view.layoutIfNeeded()
        #expect(regularHost.view.bounds.width == 520)

        let ax5Host = UIHostingController(rootView: regularChart.environment(\.dynamicTypeSize, .accessibility5))
        ax5Host.view.frame = CGRect(x: 0, y: 0, width: 340, height: 420)
        ax5Host.view.layoutIfNeeded()
        #expect(ax5Host.view.bounds.width == 340)
    }

    @Test("CDF tooltip exposes all grouped series without truncating in compact (3+ groups) and regular (5+ groups)")
    @MainActor
    func cdfTooltipPreservesAllGroupsInScrollableContainer() throws {
        let fiveGroupModel = makeFiveGroupCDFModel()
        let snapshot = try #require(
            ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(at: 15, in: fiveGroupModel, locale: Self.posix)
        )
        #expect(snapshot.entries.count == 5)
        #expect(snapshot.entries.map(\.seriesName) == ["group-1", "group-2", "group-3", "group-4", "group-5"])

        let regularChart = ObserveDistributionHistogramChart(
            model: fiveGroupModel,
            showSummaryStats: true,
            accessibilityTitle: "Five-Group Regular CDF",
            height: 152
        )
        #expect(regularChart.cdfTooltipEntries(for: snapshot).count == 5)
        #expect(regularChart.cdfTooltipRequiresScrolling(for: snapshot))

        let regularTooltipHost = UIHostingController(rootView: regularChart.cdfTooltipView(snapshot: snapshot))
        regularTooltipHost.view.frame = CGRect(x: 0, y: 0, width: 260, height: 150)
        regularTooltipHost.view.layoutIfNeeded()
        #expect(regularTooltipHost.view.bounds.height == 150)

        let threeGroupModel = ObserveDistributionHistogramModel(
            series: Array(fiveGroupModel.series.prefix(3)),
            unit: fiveGroupModel.unit,
            valueDomain: fiveGroupModel.valueDomain,
            summary: fiveGroupModel.summary,
            displayMode: .cdf
        )
        let compactSnapshot = try #require(
            ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(at: 15, in: threeGroupModel, locale: Self.posix)
        )
        let compactChart = ObserveDistributionHistogramChart(
            model: threeGroupModel,
            showSummaryStats: false,
            accessibilityTitle: "Three-Group Compact CDF",
            height: 92
        )
        #expect(compactChart.cdfTooltipEntries(for: compactSnapshot).count == 3)
        #expect(compactChart.cdfTooltipRequiresScrolling(for: compactSnapshot))

        let compactTooltipHost = UIHostingController(rootView: compactChart.cdfTooltipView(snapshot: compactSnapshot))
        compactTooltipHost.view.frame = CGRect(x: 0, y: 0, width: 240, height: 92)
        compactTooltipHost.view.layoutIfNeeded()
        #expect(compactTooltipHost.view.bounds.height == 92)

        let twoGroupSnapshot = try #require(
            ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(
                at: 5, in: makeMultiSeriesCDFModel(), locale: Self.posix
            )
        )
        #expect(!compactChart.cdfTooltipRequiresScrolling(for: twoGroupSnapshot))
        #expect(!regularChart.cdfTooltipRequiresScrolling(for: twoGroupSnapshot))
    }
}

extension ObserveDistributionHistogramCDFTests {
    private func makeContiguousCDFModel() -> ObserveDistributionHistogramModel {
        let bins = [
            ObserveDistributionHistogramBin(
                id: "b-0", lower: 0, upper: 10, count: 2,
                formattedRange: "0 ms – 10 ms", formattedCount: "2",
                cumulativeCount: 2, cumulativePercent: 20.0
            ),
            ObserveDistributionHistogramBin(
                id: "b-1", lower: 10, upper: 20, count: 3,
                formattedRange: "10 ms – 20 ms", formattedCount: "3",
                cumulativeCount: 5, cumulativePercent: 50.0
            ),
            ObserveDistributionHistogramBin(
                id: "b-2", lower: 20, upper: 30, count: 5,
                formattedRange: "20 ms – 30 ms", formattedCount: "5",
                cumulativeCount: 10, cumulativePercent: 100.0
            ),
        ]
        return ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "default", name: "api.latency_ms", totalCount: 10, minValue: 0, maxValue: 30, bins: bins
                )
            ],
            unit: .milliseconds,
            valueDomain: 0...30,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 10, formattedTotalCount: "10", minValue: 0, maxValue: 30,
                formattedMin: "0 ms", formattedMax: "30 ms"
            ),
            displayMode: .cdf
        )
    }

    private func makeGapCDFModel() -> ObserveDistributionHistogramModel {
        ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "gap", name: "gap", totalCount: 10, minValue: 0, maxValue: 30,
                    bins: [
                        ObserveDistributionHistogramBin(
                            id: "g-0", lower: 0, upper: 10, count: 2,
                            formattedRange: "0 ms – 10 ms", formattedCount: "2",
                            cumulativeCount: 2, cumulativePercent: 20.0
                        ),
                        ObserveDistributionHistogramBin(
                            id: "g-1", lower: 20, upper: 30, count: 8,
                            formattedRange: "20 ms – 30 ms", formattedCount: "8",
                            cumulativeCount: 10, cumulativePercent: 100.0
                        ),
                    ]
                )
            ],
            unit: .milliseconds,
            valueDomain: 0...30,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 10, formattedTotalCount: "10", minValue: 0, maxValue: 30,
                formattedMin: "0 ms", formattedMax: "30 ms"
            ),
            displayMode: .cdf
        )
    }

    private func makeDegenerateCDFModel() -> ObserveDistributionHistogramModel {
        ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "only", name: "tick", totalCount: 4, minValue: 9, maxValue: 9,
                    bins: [
                        ObserveDistributionHistogramBin(
                            id: "d-0", lower: 9, upper: 9, count: 4,
                            formattedRange: "9 ms", formattedCount: "4",
                            cumulativeCount: 4, cumulativePercent: 100.0
                        )
                    ]
                )
            ],
            unit: .milliseconds,
            valueDomain: 9...9,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 4, formattedTotalCount: "4", minValue: 9, maxValue: 9,
                formattedMin: "9 ms", formattedMax: "9 ms"
            ),
            displayMode: .cdf
        )
    }

    private func makeMultiSeriesCDFModel() -> ObserveDistributionHistogramModel {
        let apiBins = [
            ObserveDistributionHistogramBin(
                id: "api-0", lower: 0, upper: 10, count: 5,
                formattedRange: "0 ms – 10 ms", formattedCount: "5",
                cumulativeCount: 5, cumulativePercent: 50.0
            ),
            ObserveDistributionHistogramBin(
                id: "api-1", lower: 10, upper: 20, count: 5,
                formattedRange: "10 ms – 20 ms", formattedCount: "5",
                cumulativeCount: 10, cumulativePercent: 100.0
            ),
        ]
        let workerBins = [
            ObserveDistributionHistogramBin(
                id: "worker-0", lower: 0, upper: 10, count: 1,
                formattedRange: "0 ms – 10 ms", formattedCount: "1",
                cumulativeCount: 1, cumulativePercent: 25.0
            ),
            ObserveDistributionHistogramBin(
                id: "worker-1", lower: 10, upper: 20, count: 3,
                formattedRange: "10 ms – 20 ms", formattedCount: "3",
                cumulativeCount: 4, cumulativePercent: 100.0
            ),
        ]
        return ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "api", name: "api", totalCount: 10, minValue: 0, maxValue: 20, bins: apiBins
                ),
                ObserveDistributionHistogramSeries(
                    id: "worker", name: "worker", totalCount: 4, minValue: 0, maxValue: 20, bins: workerBins
                ),
            ],
            unit: .milliseconds,
            valueDomain: 0...20,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 14, formattedTotalCount: "14", minValue: 0, maxValue: 20,
                formattedMin: "0 ms", formattedMax: "20 ms",
                p50: 11, p90: 18, p99: 19.8,
                formattedP50: "11 ms", formattedP90: "18 ms", formattedP99: "19.8 ms"
            ),
            threshold: ObserveChartThresholdRule(op: .greaterThan, value: 15, label: "SLO 15 ms"),
            displayMode: .cdf
        )
    }

    private func makeFiveGroupCDFModel() -> ObserveDistributionHistogramModel {
        let series = (1...5).map { groupNumber in
            let firstCount = Int64(groupNumber)
            let secondCount = Int64(10 - groupNumber)
            let firstPercent = Double(firstCount) * 10.0
            let bins = [
                ObserveDistributionHistogramBin(
                    id: "g\(groupNumber)-0", lower: 0, upper: 10, count: firstCount,
                    formattedRange: "0 ms – 10 ms", formattedCount: "\(firstCount)",
                    cumulativeCount: firstCount, cumulativePercent: firstPercent
                ),
                ObserveDistributionHistogramBin(
                    id: "g\(groupNumber)-1", lower: 10, upper: 20, count: secondCount,
                    formattedRange: "10 ms – 20 ms", formattedCount: "\(secondCount)",
                    cumulativeCount: 10, cumulativePercent: 100.0
                ),
            ]
            return ObserveDistributionHistogramSeries(
                id: "group-\(groupNumber)",
                name: "group-\(groupNumber)",
                totalCount: 10,
                minValue: 0,
                maxValue: 20,
                bins: bins
            )
        }
        return ObserveDistributionHistogramModel(
            series: series,
            unit: .milliseconds,
            valueDomain: 0...20,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 50, formattedTotalCount: "50", minValue: 0, maxValue: 20,
                formattedMin: "0 ms", formattedMax: "20 ms"
            ),
            displayMode: .cdf
        )
    }
}
