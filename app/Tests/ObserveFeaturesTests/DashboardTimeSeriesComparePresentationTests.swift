// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Time Series Compare — Alignment & Group Pairing")
struct TimeSeriesComparePresentationTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let t1400 = Date(timeIntervalSince1970: 1_778_421_600)
    private static let t1500 = t1400.addingTimeInterval(3_600)
    private static let t1300 = t1400.addingTimeInterval(-3_600)
    private static let weekSeconds: TimeInterval = 168 * 3_600

    @Test("Consecutive hour windows exclude shared 14:00Z boundary and shift baseline by +1h")
    func consecutiveHourWindowsExcludeSharedBoundaryAndShift() throws {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            title: "Latency",
            metric: "http.latency",
            aggregation: .p95,
            unit: "ms",
            compare: .previousWindow
        )
        let primary = Self.makeP95Result(
            from: Self.t1400, to: Self.t1500, points: [(0, 110), (300, 120)], summary: 115)
        let previous = Self.makeP95Result(
            from: Self.t1300,
            to: Self.t1400,
            points: [(0, 90), (300, 95), (3_600, 999)],
            summary: 92
        )

        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: primary, previousWindow: previous),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }
        #expect(model.comparisonLabel == "Previous window" && model.baselineWarning == nil)
        let points = try #require(model.baselineSeries.first?.allPoints)
        #expect(points.count == 2)
        #expect(points[0].timestamp == Self.t1400 && points[0].originalTimestamp == Self.t1300 && points[0].value == 90)
        #expect(points[1].originalTimestamp == Self.t1300.addingTimeInterval(300) && points[1].value == 95)
        #expect(!points.contains { $0.value == 999 })
    }

    @Test("168h week offset pairs shuffled groups, preserves gaps, and excludes baseline-only groups")
    func weekOffsetShuffledGroupsGapPreservationAndExclusions() throws {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            title: "Requests by Service",
            metric: "http.requests",
            groupBy: ["service", "env"],
            aggregation: .rate,
            compare: .offset("168h")
        )
        let weekFrom = Self.t1400.addingTimeInterval(-Self.weekSeconds)
        let primary = Self.makeGroupedMetricResult(
            from: Self.t1400,
            to: Self.t1500,
            entries: [
                (["service": "checkout", "env": "prod"], [(0, 50)]),
                (["service": "auth", "env": "prod"], [(0, 20)]),
                (["service": "billing", "env": "prod"], [(0, 10)]),
            ]
        )
        let baseline = Self.makeGroupedMetricResult(
            from: weekFrom,
            to: Self.t1500.addingTimeInterval(-Self.weekSeconds),
            entries: [
                (["env": "prod", "service": "legacy"], [(0, 999)]),
                (["env": "prod", "service": "auth"], [(0, 15), (180, 18)]),
                (["env": "prod", "service": "checkout"], [(0, 40)]),
            ]
        )

        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: primary, previousWindow: baseline),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation")
            return
        }
        #expect(model.comparisonLabel == "−168h" && model.baselineWarning == nil)
        #expect(model.series.count == 3 && model.baselineSeries.count == 2)
        #expect(!model.baselineSeries.contains { $0.name.contains("legacy") })

        let authCurrent = try #require(model.series.first { $0.name.contains("auth") })
        let authBase = try #require(model.baselineSeries.first { $0.pairedSeriesID == authCurrent.id })
        #expect(authBase.color == authCurrent.color && authBase.segments.count == 2)
        #expect(authBase.allPoints[0].timestamp == Self.t1400 && authBase.allPoints[0].originalTimestamp == weekFrom)

        let checkoutCurrent = try #require(model.series.first { $0.name.contains("checkout") })
        let checkoutBase = try #require(model.baselineSeries.first { $0.pairedSeriesID == checkoutCurrent.id })
        #expect(checkoutBase.color == checkoutCurrent.color && checkoutBase.allPoints.first?.value == 40)
    }

    @Test("Formula-backed timeseries pairs shuffled groups and breaks segments on nil baseline gaps")
    func formulaBackedOverlayPairingAndGaps() throws {
        let weekFrom = Self.t1400.addingTimeInterval(-Self.weekSeconds)
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            formula: "errors / total",
            groupBy: ["service"],
            compare: .offset("168h")
        )
        let formulaData = Self.makeWeekFormulaData(weekFrom: weekFrom)

        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .formula(formulaData),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded formula presentation")
            return
        }
        #expect(model.baselineSeries.count == 2)
        let authBase = try #require(model.baselineSeries.first { $0.name == "auth" })
        #expect(authBase.segments.count == 2)
        #expect(authBase.allPoints.first?.timestamp == Self.t1400)
        #expect(authBase.allPoints.first?.originalTimestamp == weekFrom)
    }

    @Test("Log-backed timeseries excludes adjacent boundary sample and shifts baseline by +1h")
    func logBackedOverlayAndBoundaryExclusion() {
        let widget = Fixtures.makeWidget(type: .timeseries, groupBy: ["service"], compare: .previousWindow)
        let curLogs = LogPage(
            logs: [
                LogRecord(timestamp: Self.t1400, projectID: "api", level: .error, service: "api", body: "e")
            ],
            hasMore: false
        )
        let prevLogs = LogPage(
            logs: [
                LogRecord(timestamp: Self.t1300, projectID: "api", level: .error, service: "api", body: "e"),
                LogRecord(timestamp: Self.t1400, projectID: "api", level: .error, service: "api", body: "e"),
            ],
            hasMore: false
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .log(primary: curLogs, previousWindow: prevLogs, bucketStep: 60),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded log presentation")
            return
        }
        #expect(model.baselineSeries.count == 1)
        #expect(model.baselineSeries[0].allPoints.count == 1)
        #expect(model.baselineSeries[0].allPoints[0].originalTimestamp == Self.t1300)
    }

    @Test("Distinct label sets with commas and equals never collide in series IDs or tooltip selection")
    func distinctAmbiguousLabelSetsPairBaselinesAndInspectTooltip() throws {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            metric: "http.requests",
            groupBy: ["a", "b"],
            aggregation: .rate,
            compare: .previousWindow
        )
        let labelsOne = ["a": "x,b=y", "b": "z"]
        let labelsTwo = ["a": "x", "b": "y,b=z"]
        let primary = Self.makeGroupedMetricResult(
            from: Self.t1400,
            to: Self.t1500,
            entries: [(labelsOne, [(0, 100)]), (labelsTwo, [(0, 200)])]
        )
        let previous = Self.makeGroupedMetricResult(
            from: Self.t1300,
            to: Self.t1400,
            entries: [(labelsTwo, [(0, 150)]), (labelsOne, [(0, 80)])]
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: primary, previousWindow: previous),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }
        #expect(model.series.count == 2 && model.baselineSeries.count == 2)
        #expect(Set(model.series.map(\.id)).count == 2)
        #expect(Set(model.baselineSeries.map(\.pairedSeriesID)).count == 2)

        let snapshot = try #require(
            ObserveSegmentedTimeSeriesInspection.tooltipSnapshot(
                for: ObserveSegmentedTimeSeriesInspection.Query(
                    selectedDate: Self.t1400,
                    series: model.series,
                    baselineSeries: model.baselineSeries,
                    comparisonLabel: model.comparisonLabel,
                    unit: model.unit,
                    xDomain: model.timeDomain,
                    step: 60
                )
            )
        )
        #expect(snapshot.entries.count == 2)
        let entryOne = try #require(snapshot.entries.first { $0.currentValue == 100 })
        let entryTwo = try #require(snapshot.entries.first { $0.currentValue == 200 })
        #expect(entryOne.baselineValue == 80 && entryTwo.baselineValue == 150)
    }

    @Test("Log-backed widget range override uses planned widget window instead of board window")
    func logBackedRangeOverrideUsesPlannedWidgetWindow() throws {
        let t1100 = Self.t1400.addingTimeInterval(-3 * 3_600)
        let position = DashboardPlannerTestFixtures.position(row: 0, widget: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.timeseries),
            range: "2h",
            source: .logs,
            compare: .previousWindow
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(range: "1h", widgets: [widget])
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.t1500)
        let widgetPlan = try #require(plan.widgetPlan(at: widget.position))

        let curLogs = LogPage(
            logs: [
                LogRecord(timestamp: Self.t1300.addingTimeInterval(600), projectID: "api", level: .error, body: "a")
            ],
            hasMore: false
        )
        let prevLogs = LogPage(
            logs: [LogRecord(timestamp: t1100.addingTimeInterval(600), projectID: "api", level: .error, body: "b")],
            hasMore: false
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            data: .log(primary: curLogs, previousWindow: prevLogs, bucketStep: 60),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded log presentation")
            return
        }
        #expect(model.timeDomain == Self.t1300...Self.t1500)
        let point = try #require(model.baselineSeries.first?.allPoints.first)
        #expect(point.originalTimestamp == t1100.addingTimeInterval(600))
        #expect(point.timestamp == Self.t1300.addingTimeInterval(600))
    }
}

extension TimeSeriesComparePresentationTests {
    fileprivate static func makeP95Result(
        from: Date,
        to: Date,
        points: [(TimeInterval, Double)],
        summary: Double
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.latency",
            from: from,
            to: to,
            step: 300,
            series: [
                MetricSeries(
                    name: "http.latency",
                    type: .distribution,
                    points: points.map {
                        MetricPoint(timestamp: from.addingTimeInterval($0.0), values: ["p95": $0.1], count: 1)
                    },
                    summary: ["p95": summary]
                )
            ]
        )
    }

    fileprivate static func makeWeekFormulaData(weekFrom: Date) -> DashboardFormulaWidgetData {
        DashboardFormulaWidgetData(
            from: t1400,
            to: t1500,
            step: 60,
            primary: BatchFormulaResult(
                name: "err_rate",
                output: .series,
                series: [
                    BatchMetricSeries(
                        labels: ["service": "checkout"],
                        points: [BatchMetricPoint(timestamp: t1400, value: 0.05)]
                    ),
                    BatchMetricSeries(
                        labels: ["service": "auth"],
                        points: [BatchMetricPoint(timestamp: t1400, value: 0.01)]
                    ),
                ]
            ),
            baseline: BatchFormulaResult(
                name: "err_rate",
                output: .series,
                series: [
                    BatchMetricSeries(
                        labels: ["service": "auth"],
                        points: [
                            BatchMetricPoint(timestamp: weekFrom, value: 0.02),
                            BatchMetricPoint(timestamp: weekFrom.addingTimeInterval(60), value: nil),
                            BatchMetricPoint(timestamp: weekFrom.addingTimeInterval(120), value: 0.03),
                        ]
                    ),
                    BatchMetricSeries(
                        labels: ["service": "checkout"],
                        points: [BatchMetricPoint(timestamp: weekFrom, value: 0.04)]
                    ),
                ]
            ),
            baselineFrom: weekFrom,
            baselineTo: t1500.addingTimeInterval(-weekSeconds)
        )
    }

    fileprivate static func makeGroupedMetricResult(
        from: Date,
        to: Date,
        entries: [([String: String], [(TimeInterval, Double)])]
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.requests",
            from: from,
            to: to,
            step: 60,
            series: entries.map { labels, pts in
                MetricSeries(
                    name: "http.requests",
                    type: .counter,
                    labels: labels,
                    points: pts.map {
                        MetricPoint(timestamp: from.addingTimeInterval($0.0), values: ["rate": $0.1], count: 1)
                    }
                )
            }
        )
    }
}
