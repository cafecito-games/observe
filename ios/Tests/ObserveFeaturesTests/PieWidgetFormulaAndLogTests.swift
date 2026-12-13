// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("PieWidgetPresentationBuilder Formula, Log & View Hosting")
struct PieWidgetFormulaAndLogTests {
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

    @Test("Formula-backed pie computes shares and rolls up Other cleanly")
    func formulaBackedPieRollup() {
        let widget = PieWidgetPresentationTests.makePieWidget(
            formula: "ok_requests + retry_requests",
            metric: nil,
            groupBy: ["status_class"],
            top: 2,
            aggregation: .sum,
            pieStyle: .donut,
            showTotal: true
        )
        let data = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["status_class": "2xx"], value: 60),
            BatchMetricSeries(labels: ["status_class": "3xx"], value: 25),
            BatchMetricSeries(labels: ["status_class": "4xx"], value: 10),
            BatchMetricSeries(labels: ["status_class": "5xx"], value: 5),
        ])

        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .formula(data),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded formula pie, got \(outcome)")
            return
        }
        #expect(model.slices.map(\.label) == ["2xx", "3xx", "Other"])
        #expect(model.slices.map(\.formattedPercentage) == ["60%", "25%", "15%"])
        #expect(model.total == 100)
    }

    @Test("Formula-backed pie fails closed on partial gaps and shows empty on all-nil gaps")
    func formulaGapHandling() {
        let widget = PieWidgetPresentationTests.makePieWidget(
            formula: "ok_requests + retry_requests",
            metric: nil,
            groupBy: ["status_class"],
            top: 2,
            aggregation: .sum
        )
        let document = Fixtures.makeDocument(widgets: [widget])

        let partialGap = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["status_class": "2xx"], value: 60),
            BatchMetricSeries(labels: ["status_class": "5xx"], value: nil),
        ])
        if case .dataError(let title, _) = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(partialGap),
            locale: Fixtures.posix
        ) {
            #expect(title == "Incomplete denominator")
        } else {
            Issue.record("Expected .dataError for partial formula gap")
        }

        let allGaps = Self.makeFormulaData(series: [
            BatchMetricSeries(labels: ["status_class": "2xx"], value: nil),
            BatchMetricSeries(labels: ["status_class": "5xx"], value: nil),
        ])
        if case .empty = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(allGaps),
            locale: Fixtures.posix
        ) {
            // Expected empty state.
        } else {
            Issue.record("Expected .empty when all formula series are gaps")
        }
    }

    @Test("Log-backed pie groups counts cleanly and fails closed when hasMore is true")
    func logBackedPieAndTruncatedPageGuard() {
        let widget = PieWidgetPresentationTests.makePieWidget(
            source: .logs,
            metric: nil,
            groupBy: ["level"],
            top: 2,
            aggregation: nil
        )
        let document = Fixtures.makeDocument(widgets: [widget])
        let logs: [LogRecord] = [
            LogRecord(recordID: 1, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .error, body: "e1"),
            LogRecord(recordID: 2, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .error, body: "e2"),
            LogRecord(recordID: 3, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .error, body: "e3"),
            LogRecord(recordID: 4, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .warn, body: "w1"),
            LogRecord(recordID: 5, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .info, body: "i1"),
        ]

        let completePage = LogPage(logs: logs, nextCursor: nil, hasMore: false)
        let loaded = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .log(primary: completePage, previousWindow: nil, bucketStep: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = loaded else {
            Issue.record("Expected loaded log pie, got \(loaded)")
            return
        }
        #expect(model.total == 5)
        #expect(model.slices.map(\.label) == ["error", "info", "Other"])
        #expect(model.slices[0].formattedPercentage == "60%")

        let truncatedPage = LogPage(logs: logs, nextCursor: "cursor-2", hasMore: true)
        if case .dataError(let title, _) = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .log(primary: truncatedPage, previousWindow: nil, bucketStep: nil),
            locale: Fixtures.posix
        ) {
            #expect(title == "Incomplete denominator")
        } else {
            Issue.record("Expected .dataError when log page hasMore == true")
        }
    }

    @Test("Log-backed pie fails closed when called directly with a non-additive aggregation")
    func logBackedPieRejectsNonAdditiveAggregation() {
        let nonAdditiveLogWidget = PieWidgetPresentationTests.makePieWidget(
            source: .logs,
            metric: nil,
            groupBy: ["level"],
            aggregation: .p95
        )
        let page = LogPage(
            logs: [
                LogRecord(
                    recordID: 1, timestamp: Fixtures.baseNow, projectID: "checkout-api", level: .error, body: "e1")
            ],
            nextCursor: nil,
            hasMore: false
        )
        if case .dataError(let title, let message) = PieWidgetPresentationBuilder.build(
            widget: nonAdditiveLogWidget,
            document: Fixtures.makeDocument(widgets: [nonAdditiveLogWidget]),
            data: .log(primary: page, previousWindow: nil, bucketStep: nil),
            locale: Fixtures.posix
        ) {
            #expect(title == "Invalid pie aggregation" && message.contains("p95"))
        } else {
            Issue.record("Expected .dataError when log-backed pie has non-additive aggregation")
        }
    }

    @Test("PieWidgetView hosts cleanly in compact and regular size classes")
    @MainActor
    func pieWidgetViewHostsCleanly() {
        let widget = PieWidgetPresentationTests.makePieWidget(
            top: 2,
            pieStyle: .donut,
            showTotal: true,
            pieLabels: .percent
        )
        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: PieWidgetPresentationTests.makeGroupedMetricResult(
                    groups: [("2xx", 60), ("3xx", 25), ("4xx", 10), ("5xx", 5)]
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )

        for sizeClass in [UserInterfaceSizeClass.compact, UserInterfaceSizeClass.regular] {
            let width: CGFloat = sizeClass == .regular ? 520 : 320
            let controller = UIHostingController(
                rootView: PieWidgetView(title: "HTTP status classes", outcome: outcome)
                    .environment(\.horizontalSizeClass, sizeClass)
            )
            controller.view.frame = CGRect(x: 0, y: 0, width: width, height: 340)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let size = controller.sizeThatFits(in: CGSize(width: width, height: 1_000))
            #expect(size.height > 0)
        }
    }
}
