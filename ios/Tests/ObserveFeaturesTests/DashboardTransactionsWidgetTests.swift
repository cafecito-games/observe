// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

private enum TransactionTestFactory {
    static let referenceNow = Date(timeIntervalSince1970: 1_765_000_000)

    static func makeTransaction(
        eventID: String,
        traceID: String,
        name: String,
        operation: String? = "http.server",
        durationMilliseconds: Double,
        status: SpanStatus? = .ok,
        secondsAgo: TimeInterval = 30
    ) -> TransactionRecord {
        TransactionRecord(
            eventID: eventID,
            traceID: traceID,
            spanID: "span-\(eventID)",
            timestamp: referenceNow.addingTimeInterval(-secondsAgo),
            projectID: "proj-1",
            name: name,
            operation: operation,
            status: status,
            durationMilliseconds: durationMilliseconds,
            service: "checkout-api",
            spanCount: 4
        )
    }
    @MainActor
    static func makeTransactionsContext(
        records: [TransactionRecord],
        navigation: DashboardNavigationActions
    ) -> DashboardWidgetRenderContext {
        let position = DashboardWidgetPosition(sectionID: "perf", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.transactions),
            title: "Slowest endpoints",
            range: "15m",
            limit: 5
        )
        let document = DashboardDocument(
            dashboard: "perf-board",
            title: "Performance",
            range: "1h",
            sections: [
                DashboardSection(
                    id: "perf",
                    title: "Performance",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricDiscovery: DashboardMetricDiscovery(),
            now: referenceNow
        )
        return DashboardWidgetRenderContext(
            widget: widget,
            position: position,
            rowHeight: .medium,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan.widgetPlan(at: position),
            data: .transactions(records),
            isRefreshing: false,
            lastSucceededAt: referenceNow,
            effectiveTimeRange: .last1Hour,
            resolvedWindow: plan.resolvedBoardWindow,
            issueSparkline: { _ in nil },
            navigation: navigation,
            now: { referenceNow }
        )
    }
}

@Suite("Dashboard Transactions Widget Aggregation")
struct DashboardTransactionsWidgetTests {
    @Test("nearest-rank p99 index satisfies exact mathematical boundaries without float drift")
    func nearestRankP99Boundaries() {
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 1) == 0)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 2) == 1)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 99) == 98)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 100) == 98)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 101) == 99)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 200) == 197)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 201) == 198)
        #expect(DashboardTransactionsBuilder.nearestRankP99Index(count: 300) == 296)
    }

    @Test("aggregates 100 samples with nearest-rank p99 picking 99th smallest, not max")
    func nearestRankP99Over100Samples() throws {
        let records = (1...100).map { index in
            TransactionTestFactory.makeTransaction(
                eventID: "evt-\(index)",
                traceID: "trace-\(index)",
                name: "POST /checkout",
                durationMilliseconds: Double(index * 10),
                status: index <= 5 ? .internalError : .ok
            )
        }
        let presentation = DashboardTransactionsBuilder.build(
            records: records.reversed(),
            windowDurationSeconds: 100,
            limit: nil
        )

        #expect(presentation.rows.count == 1)
        let row = try #require(presentation.rows.first)
        #expect(row.sampleCount == 100)
        #expect(row.p99DurationMilliseconds == 990)
        #expect(row.representativeTraceID == "trace-99")
        #expect(row.throughputPerSecond == 1.0)
        #expect(row.formattedThroughput == "1/s")
        #expect(row.errorCount == 5)
        #expect(row.errorRate == 0.05)
        #expect(row.formattedErrorRate == "5%")
        #expect(row.errorSeverity == .critical)
        #expect(presentation.sampleCaption.contains("100 returned records"))
    }

    @Test("groups by name and operation, sorts p99 descending then name ascending, and honors limit")
    func sortingTieBreakingAndLimits() {
        let records = [
            TransactionTestFactory.makeTransaction(
                eventID: "e1",
                traceID: "t1",
                name: "GET /orders",
                operation: "http.server",
                durationMilliseconds: 250
            ),
            TransactionTestFactory.makeTransaction(
                eventID: "e2",
                traceID: "t2",
                name: "GET /cart",
                operation: "http.server",
                durationMilliseconds: 250
            ),
            TransactionTestFactory.makeTransaction(
                eventID: "e3",
                traceID: "t3",
                name: "GET /cart",
                operation: "db.query",
                durationMilliseconds: 250
            ),
            TransactionTestFactory.makeTransaction(
                eventID: "e4",
                traceID: "t4",
                name: "POST /checkout",
                operation: "http.server",
                durationMilliseconds: 800
            ),
        ]

        let unlimited = DashboardTransactionsBuilder.build(records: records, windowDurationSeconds: 60)
        #expect(
            unlimited.rows.map { "\($0.name)|\($0.operation ?? "")" } == [
                "POST /checkout|http.server",
                "GET /cart|db.query",
                "GET /cart|http.server",
                "GET /orders|http.server",
            ]
        )

        let limited = DashboardTransactionsBuilder.build(records: records, windowDurationSeconds: 60, limit: 2)
        #expect(limited.rows.count == 2)
        #expect(limited.totalGroupCount == 4)
        #expect(limited.isSampleLimited == true)
        #expect(limited.sampleCaption.contains("Top 2 of 4 groups"))
        #expect(limited.sampleCaption.contains("limit 2 reached"))
        #expect(limited.sampleCaption.contains("not global totals"))
    }

    @Test("handles zero, negative, and non-finite windows without emitting Inf or NaN throughput")
    func zeroAndInvalidWindowsProduceNilThroughput() throws {
        let records = [
            TransactionTestFactory.makeTransaction(
                eventID: "e1",
                traceID: "t1",
                name: "GET /health",
                durationMilliseconds: 12
            )
        ]

        for badWindow: TimeInterval? in [nil, 0, -60, .nan, .infinity, -.infinity] {
            let presentation = DashboardTransactionsBuilder.build(records: records, windowDurationSeconds: badWindow)
            let row = try #require(presentation.rows.first)
            #expect(row.throughputPerSecond == nil)
            #expect(row.formattedThroughput == "—")
            #expect(row.accessibilityLabel.contains("throughput unavailable"))
        }
    }

    @Test("computes error rate strictly from TransactionRecord.isError across all span statuses")
    func errorRateRespectsSpanStatusSemantics() throws {
        let statuses: [SpanStatus?] = [
            .ok, .unknown, .other("unset"), nil,
            .deadlineExceeded, .cancelled, .other("custom_failure"), .internalError,
        ]
        let records = statuses.enumerated().map { index, status in
            TransactionTestFactory.makeTransaction(
                eventID: "\(index)",
                traceID: "t\(index)",
                name: "op",
                durationMilliseconds: Double((index + 1) * 10),
                status: status
            )
        }

        let presentation = DashboardTransactionsBuilder.build(records: records, windowDurationSeconds: 60)
        let row = try #require(presentation.rows.first)
        #expect(row.sampleCount == 8)
        #expect(row.errorCount == 4)
        #expect(row.errorRate == 0.5)
        #expect(row.formattedErrorRate == "50%")
        #expect(row.errorSeverity == .critical)
    }

    @Test("rejects negative and non-finite durations without NaN, Inf, or healthy fallback")
    func rejectsNegativeAndNonFiniteDurations() throws {
        let invalidRecords = [
            TransactionTestFactory.makeTransaction(
                eventID: "b1", traceID: "t1", name: "GET /a", durationMilliseconds: -5),
            TransactionTestFactory.makeTransaction(
                eventID: "b2",
                traceID: "t2",
                name: "GET /a",
                durationMilliseconds: .nan
            ),
            TransactionTestFactory.makeTransaction(
                eventID: "b3",
                traceID: "t3",
                name: "GET /a",
                durationMilliseconds: .infinity
            ),
        ]

        let allInvalid = DashboardTransactionsBuilder.build(records: invalidRecords, windowDurationSeconds: 60)
        #expect(allInvalid.hasOnlyInvalidRecords == true)
        #expect(allInvalid.isEmpty == false)
        #expect(allInvalid.accessibilitySummary.contains("unavailable"))

        let valid = TransactionTestFactory.makeTransaction(
            eventID: "ok1",
            traceID: "t-ok",
            name: "GET /a",
            durationMilliseconds: 42
        )
        let mixed = DashboardTransactionsBuilder.build(records: invalidRecords + [valid], windowDurationSeconds: 60)
        let row = try #require(mixed.rows.first)
        #expect(row.p99DurationMilliseconds == 42)
        #expect(row.representativeTraceID == "t-ok")
        #expect(mixed.sampleCaption.contains("3 invalid skipped"))
    }
}

@Suite("Dashboard Transactions Widget Navigation")
struct DashboardTransactionsNavigationTests {
    @Test("empty transactions produce honest empty state and accessibility copy")
    func emptyTransactionsPresentation() {
        let presentation = DashboardTransactionsBuilder.build(records: [], windowDurationSeconds: 3_600)
        #expect(presentation.isEmpty == true)
        #expect(presentation.hasOnlyInvalidRecords == false)
        #expect(presentation.accessibilitySummary.contains("No transactions"))
    }

    @Test("registry registers transactions widget with sample subtitle and trace navigation range")
    @MainActor
    func transactionsRegistryChromeAndTraceNavigation() throws {
        var openedTrace: (String, TimeRange)?
        let navigation = DashboardNavigationActions(openTrace: { openedTrace = ($0, $1) })
        let record = TransactionTestFactory.makeTransaction(
            eventID: "tx-1",
            traceID: "trace-abc-999",
            name: "POST /checkout",
            durationMilliseconds: 640,
            status: .internalError
        )
        let context = TransactionTestFactory.makeTransactionsContext(records: [record], navigation: navigation)

        let registration = try #require(
            DashboardWidgetRendererRegistry.telemetryWidgets().registration(for: .known(.transactions))
        )
        let chrome = try #require(registration.chrome?(context))
        #expect(chrome.onTap == nil)
        #expect(chrome.subtitle?.contains("1 returned record") == true)
        #expect(chrome.accessibilityValue?.contains("POST /checkout") == true)

        let effectiveRange = DashboardTelemetryNavigation.effectiveTimeRange(for: context)
        #expect(effectiveRange == .relative(900))
        navigation.openTrace?("trace-abc-999", effectiveRange)
        #expect(openedTrace?.0 == "trace-abc-999")
        #expect(openedTrace?.1 == .relative(900))
    }
}
