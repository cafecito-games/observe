// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("TreemapWidgetPresentationBuilder Formula & Log Backends")
struct TreemapWidgetFormulaAndLogTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    private static func makeFormulaData(series: [BatchMetricSeries]) -> DashboardFormulaWidgetData {
        DashboardFormulaWidgetData(
            from: Fixtures.baseNow.addingTimeInterval(-3_600),
            to: Fixtures.baseNow,
            step: 60,
            primary: BatchFormulaResult(name: "formula_1", output: .scalar, series: series),
            sparkline: nil
        )
    }

    private static func makeFormulaFixture() -> (widget: DashboardWidget, document: DashboardDocument) {
        let widget = TreemapWidgetPresentationTests.makeTreemapWidget(
            formula: "disk_used * 2",
            metric: nil,
            groupBy: [],
            top: 2
        )
        let document = DashboardDocument(
            dashboard: "formula-treemap",
            title: "Formula Treemap",
            queries: [
                "disk_used": DashboardNamedQuery(
                    metric: "host.disk.used_bytes",
                    groupBy: ["host", "directory"],
                    aggregation: .sum
                )
            ],
            sections: [
                DashboardSection(id: "main", title: "Main", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
        return (widget, document)
    }

    @Test("Formula-backed treemap builds hierarchy and rejects partial gaps")
    func formulaBackedTreemapAndPartialGapGuard() {
        let (widget, document) = Self.makeFormulaFixture()
        let window = DashboardAbsoluteWindow(from: Fixtures.baseNow.addingTimeInterval(-3_600), to: Fixtures.baseNow)

        let populated = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["host": "A", "directory": "x"], value: 4),
            BatchMetricSeries(labels: ["host": "B", "directory": "y"], value: 6),
        ])
        let loadedOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(populated),
            resolvedWindow: window,
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = loadedOutcome else {
            Issue.record("Expected loaded formula treemap, got \(loadedOutcome)")
            return
        }
        #expect(model.total == 10 && model.roots.map(\.name) == ["B", "A"])

        let partialGap = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["host": "A", "directory": "x"], value: 4),
            BatchMetricSeries(labels: ["host": "B", "directory": "y"], value: nil),
        ])
        let partialOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(partialGap),
            resolvedWindow: window,
            locale: Fixtures.posix
        )
        if case .dataError = partialOutcome {
        } else {
            Issue.record("Expected .dataError for partial formula gap, got \(partialOutcome)")
        }
    }

    @Test("Formula-backed treemap maps all-gap results to .empty")
    func formulaAllGapsMapsToEmpty() {
        let (widget, document) = Self.makeFormulaFixture()
        let window = DashboardAbsoluteWindow(from: Fixtures.baseNow.addingTimeInterval(-3_600), to: Fixtures.baseNow)
        let allGap = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["host": "A", "directory": "x"], value: nil)
        ])
        let outcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(allGap),
            resolvedWindow: window,
            locale: Fixtures.posix
        )
        if case .empty = outcome {
        } else {
            Issue.record("Expected .empty when all formula series are gaps, got \(outcome)")
        }
    }

    private static func makeLog(id: Int64, level: LogLevel, service: String, body: String) -> LogRecord {
        LogRecord(
            recordID: id, timestamp: Fixtures.baseNow, projectID: "infra", level: level, service: service, body: body
        )
    }

    @Test("Log-backed treemap groups by ordered dimensions and fails closed when hasMore == true")
    func logBackedTreemapAndTruncatedPageGuard() {
        let widget = TreemapWidgetPresentationTests.makeTreemapWidget(
            source: .logs,
            metric: nil,
            groupBy: ["service", "level"],
            aggregation: nil
        )
        let document = Fixtures.makeDocument(widgets: [widget])

        let logs: [LogRecord] = [
            Self.makeLog(id: 1, level: .error, service: "api", body: "e1"),
            Self.makeLog(id: 2, level: .error, service: "api", body: "e2"),
            Self.makeLog(id: 3, level: .warn, service: "api", body: "w1"),
            Self.makeLog(id: 4, level: .error, service: "worker", body: "e3"),
        ]
        let page = LogPage(logs: logs, nextCursor: nil, hasMore: false)
        let outcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .log(primary: page, previousWindow: nil, bucketStep: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded log treemap, got \(outcome)")
            return
        }
        #expect(model.total == 4)
        #expect(model.roots.map(\.name) == ["api", "worker"])
        #expect(model.roots[0].value == 3)
        #expect(model.roots[0].children.map(\.name) == ["error", "warn"])
        #expect(model.roots[0].children.map(\.value) == [2, 1])

        let truncatedPage = LogPage(logs: logs, nextCursor: "next", hasMore: true)
        let truncatedOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .log(primary: truncatedPage, previousWindow: nil, bucketStep: nil),
            locale: Fixtures.posix
        )
        if case .dataError = truncatedOutcome {
        } else {
            Issue.record("Expected .dataError when log page hasMore == true, got \(truncatedOutcome)")
        }
    }
}
