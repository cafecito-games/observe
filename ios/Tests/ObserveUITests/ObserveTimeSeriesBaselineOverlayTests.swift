// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveSegmentedTimeSeriesChart Baseline Overlays, Tooltips & Accessibility")
struct ObserveTimeSeriesBaselineOverlayTests {
    private static let utc = TimeZone(secondsFromGMT: 0) ?? .current
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let t1400 = Date(timeIntervalSince1970: 1_778_421_600)

    private struct HostingSizeCase {
        let width: CGFloat
        let height: CGFloat
        let chartHeight: CGFloat
    }

    @Test("Combined Y-domain covers baseline excursions and default legend is shown for single series with baseline")
    @MainActor
    func yDomainCoversBaselineExcursionsAndLegendVisibility() {
        let current = Self.makeSeries(id: "latency", name: "p95 latency", points: [(0, 100), (600, 120)])
        let baseline = Self.makeBaseline(
            id: "latency",
            name: "p95 latency",
            label: "Previous window",
            shift: 3_600,
            segments: [[(0, 350), (600, 20)]]
        )

        let plainChart = ObserveSegmentedTimeSeriesChart(series: [current], unit: .milliseconds)
        #expect(plainChart.legendStyle == .hidden)

        let overlayChart = ObserveSegmentedTimeSeriesChart(
            series: [current],
            baselineSeries: [baseline],
            comparisonLabel: "Previous window",
            unit: .milliseconds,
            timeRange: Self.t1400...Self.t1400.addingTimeInterval(3_600)
        )
        #expect(overlayChart.legendStyle == .compact)
        #expect(overlayChart.resolvedYDomain.upperBound >= 350)
        #expect(overlayChart.resolvedYDomain.lowerBound <= 20)
    }

    @Test("tooltipSnapshot returns original baseline timestamps for 1h shift and truthful gaps")
    @MainActor
    func tooltipSnapshotHourShiftAndTruthfulGaps() throws {
        let current = Self.makeSeries(
            id: "checkout",
            name: "checkout",
            points: [(0, 110), (60, 120), (120, 130), (180, 140)]
        )
        let baseline = Self.makeBaseline(
            id: "checkout",
            name: "checkout",
            label: "Previous window",
            shift: 3_600,
            segments: [[(0, 90), (60, 95)], [(180, 105)]]
        )
        let chart = ObserveSegmentedTimeSeriesChart(
            series: [current],
            baselineSeries: [baseline],
            comparisonLabel: "Previous window",
            bucketStep: 60,
            unit: .milliseconds,
            timeRange: Self.t1400...Self.t1400.addingTimeInterval(3_600)
        )

        let t1 = Self.t1400.addingTimeInterval(60)
        let hit = try #require(
            chart.tooltipSnapshot(at: t1.addingTimeInterval(10), step: 60, timeZone: Self.utc, locale: Self.posix)
        )
        let hitEntry = try #require(hit.entries.first)
        #expect(hitEntry.currentTimestamp == t1)
        #expect(hitEntry.formattedCurrentTimestamp == "14:01")
        #expect(hitEntry.currentValue == 120)
        #expect(hitEntry.baselineOriginalTimestamp == t1.addingTimeInterval(-3_600))
        #expect(hitEntry.formattedBaselineOriginalTimestamp == "13:01")
        #expect(hitEntry.baselineValue == 95)
        #expect(!hitEntry.isBaselineGap)

        let t2 = Self.t1400.addingTimeInterval(120)
        let gap = try #require(chart.tooltipSnapshot(at: t2, step: 60, timeZone: Self.utc, locale: Self.posix))
        let gapEntry = try #require(gap.entries.first)
        #expect(gapEntry.currentValue == 130)
        #expect(gapEntry.baselineValue == nil)
        #expect(gapEntry.baselineOriginalTimestamp == nil)
        #expect(gapEntry.isBaselineGap)
    }

    @Test("tooltipSnapshot formats cross-day 168h original timestamps with date and time")
    @MainActor
    func tooltipSnapshotWeekShiftFormatting() throws {
        let weekShift: TimeInterval = 168 * 3_600
        let current = Self.makeSeries(id: "checkout", name: "checkout", points: [(60, 120)])
        let weekBaseline = Self.makeBaseline(
            id: "checkout",
            name: "checkout",
            label: "−168h",
            shift: weekShift,
            segments: [[(60, 80)]]
        )
        let weekChart = ObserveSegmentedTimeSeriesChart(
            series: [current],
            baselineSeries: [weekBaseline],
            comparisonLabel: "−168h",
            bucketStep: 60,
            unit: .milliseconds,
            timeRange: Self.t1400...Self.t1400.addingTimeInterval(3_600)
        )
        let t1 = Self.t1400.addingTimeInterval(60)
        let snapshot = try #require(weekChart.tooltipSnapshot(at: t1, step: 60, timeZone: Self.utc, locale: Self.posix))
        let entry = try #require(snapshot.entries.first)
        #expect(entry.baselineOriginalTimestamp == t1.addingTimeInterval(-weekShift))
        #expect(entry.formattedBaselineOriginalTimestamp == "May 3, 14:01")
        #expect(entry.formattedCurrentTimestamp == "14:01")
    }

    @Test("AXChartDescriptor exposes baseline series citing original timestamps and VoiceOver warning summary")
    @MainActor
    func accessibilityDescriptorIncludesBaselineAndWarning() throws {
        let current = Self.makeSeries(id: "api", name: "api", points: [(0, 100), (300, 150)])
        let baseline = Self.makeBaseline(
            id: "api",
            name: "api",
            label: "Previous window",
            shift: 3_600,
            segments: [[(0, 80), (300, 90)]]
        )
        let domain = Self.t1400...Self.t1400.addingTimeInterval(3_600)
        let chart = ObserveSegmentedTimeSeriesChart(
            series: [current],
            baselineSeries: [baseline],
            comparisonLabel: "Previous window",
            unit: .milliseconds,
            timeRange: domain,
            accessibilityTitle: "API Latency"
        )
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.series.count == 2)
        #expect(descriptor.summary?.contains("Previous window") == true)
        let baselineDescriptor = try #require(descriptor.series.last)
        #expect(baselineDescriptor.name?.contains("Previous window") == true)
        #expect(baselineDescriptor.dataPoints.first?.label?.contains("13:00") == true)
        #expect(baselineDescriptor.dataPoints.last?.label?.contains("13:05") == true)

        let warningModel = ObserveSegmentedChartAXModel(
            title: "API Latency",
            series: [current],
            baselineSeries: [],
            comparisonLabel: "−168h",
            baselineWarning: "Baseline unavailable: server error",
            unit: .milliseconds,
            xDomain: domain,
            yDomain: 0...200,
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(warningModel.makeSummary().contains("Baseline unavailable"))
    }

    @Test("UIHostingController smoke test renders compact and regular sizes with dashed baseline")
    @MainActor
    func hostingControllerSmokeTestsCompactAndRegular() {
        let current = Self.makeSeries(id: "req", name: "requests", points: [(0, 42), (600, 58)])
        let baseline = Self.makeBaseline(
            id: "req",
            name: "requests",
            label: "−168h",
            shift: 168 * 3_600,
            segments: [[(0, 35), (600, 44)]]
        )
        let cases = [
            HostingSizeCase(width: 220, height: 110, chartHeight: 96),
            HostingSizeCase(width: 320, height: 200, chartHeight: 148),
        ]
        for sizeCase in cases {
            let chart = ObserveSegmentedTimeSeriesChart(
                series: [current],
                baselineSeries: [baseline],
                comparisonLabel: "−168h",
                unit: .perSecond,
                timeRange: Self.t1400...Self.t1400.addingTimeInterval(3_600),
                height: sizeCase.chartHeight
            )
            let controller = UIHostingController(rootView: chart)
            controller.view.frame = CGRect(x: 0, y: 0, width: sizeCase.width, height: sizeCase.height)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let measured = controller.sizeThatFits(in: CGSize(width: sizeCase.width, height: sizeCase.height))
            #expect(measured.height > 0)
        }
    }

    @Test("Interactive tooltip exposes all 4+ grouped series without truncation in a bounded scroll container")
    @MainActor
    func tooltipExposesAllGroupedSeriesWithoutTruncation() throws {
        let names = ["auth", "billing", "checkout", "inventory", "search"]
        let currentSeries = names.enumerated().map { index, name in
            Self.makeSeries(id: name, name: name, points: [(0, Double((index + 1) * 10))])
        }
        let baselines = names.enumerated().map { index, name in
            Self.makeBaseline(
                id: name,
                name: name,
                label: "Previous window",
                shift: 3_600,
                segments: [[(0, Double((index + 1) * 8))]]
            )
        }
        let chart = ObserveSegmentedTimeSeriesChart(
            series: currentSeries,
            baselineSeries: baselines,
            comparisonLabel: "Previous window",
            bucketStep: 60,
            unit: .milliseconds,
            timeRange: Self.t1400...Self.t1400.addingTimeInterval(3_600)
        )
        let snapshot = try #require(
            chart.tooltipSnapshot(at: Self.t1400, step: 60, timeZone: Self.utc, locale: Self.posix)
        )
        let displayed = chart.tooltipDisplayEntries(for: snapshot)
        #expect(displayed.map(\.seriesName) == names)
        #expect(chart.shouldScrollTooltip(for: snapshot))

        let smallSnapshot = ObserveTimeSeriesTooltipSnapshot(
            selectedTimestamp: snapshot.selectedTimestamp,
            formattedSelectedTimestamp: snapshot.formattedSelectedTimestamp,
            comparisonLabel: snapshot.comparisonLabel,
            entries: Array(snapshot.entries.prefix(3))
        )
        #expect(!chart.shouldScrollTooltip(for: smallSnapshot))

        for width in [CGFloat(220), CGFloat(320)] {
            let controller = UIHostingController(rootView: chart.tooltipBanner(snapshot))
            controller.view.frame = CGRect(x: 0, y: 0, width: width, height: 140)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let measured = controller.sizeThatFits(in: CGSize(width: width, height: 140))
            #expect(measured.height > 0 && measured.height <= 140)
        }
    }
}

extension ObserveTimeSeriesBaselineOverlayTests {
    fileprivate static func makeSeries(
        id: String,
        name: String,
        points: [(TimeInterval, Double)]
    ) -> ObserveSegmentedChartSeries {
        ObserveSegmentedChartSeries(
            id: id,
            name: name,
            segments: [
                ObserveChartLineSegment(
                    id: "\(id)-0",
                    points: points.map { ObserveChartPoint(timestamp: t1400.addingTimeInterval($0.0), value: $0.1) }
                )
            ],
            color: ObserveColors.chartSeries(at: 0)
        )
    }

    fileprivate static func makeBaseline(
        id: String,
        name: String,
        label: String,
        shift: TimeInterval,
        segments: [[(TimeInterval, Double)]]
    ) -> ObserveBaselineChartSeries {
        ObserveBaselineChartSeries(
            id: "baseline::\(id)",
            pairedSeriesID: id,
            name: name,
            comparisonLabel: label,
            segments: segments.enumerated().map { index, pts in
                ObserveChartLineSegment(
                    id: "b-\(id)-\(index)",
                    points: pts.map { offset, value in
                        let aligned = t1400.addingTimeInterval(offset)
                        return ObserveChartPoint(
                            timestamp: aligned,
                            value: value,
                            originalTimestamp: aligned.addingTimeInterval(-shift)
                        )
                    }
                )
            },
            color: ObserveColors.chartSeries(at: 0)
        )
    }
}
