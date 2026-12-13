// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Bar Modes Runtime Failures & Zero Totals")
struct DashboardBarModesFailureTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let fromDate = Fixtures.baseNow.addingTimeInterval(-3_600)

    @Test("Rejects strictly negative values in stacked and stacked_percent bars")
    func rejectsNegativeStackedValues() {
        for mode in [DashboardBarMode.stacked, .stackedPercent] {
            let widget = makeStackedWidget(mode: mode)
            let outcome = BarWidgetPresentationBuilder.build(
                widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
                data: makeData([
                    makeSeries(category: "api", series: "2xx", value: 3),
                    makeSeries(category: "api", series: "5xx", value: -1),
                ]),
                locale: Fixtures.posix
            )
            if case .dataError(let title, _) = outcome {
                #expect(title == "Negative stacked value")
            } else {
                Issue.record("Expected negative stacked value error for \(mode), got \(outcome)")
            }
        }
    }

    @Test("Rejects non-additive aggregations on stacked bars")
    func rejectsNonAdditiveStackedAggregation() {
        let widget = Fixtures.makeWidget(
            type: .bar, metric: "http.latency", groupBy: ["service", "status_class"],
            aggregation: .p99, barMode: .stacked
        )
        let outcome = BarWidgetPresentationBuilder.build(
            widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
            data: makeData([makeSeries(category: "api", series: "2xx", value: 10, agg: .p99)]),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = outcome {
            #expect(title == "Non-additive aggregation")
        } else {
            Issue.record("Expected Non-additive aggregation error, got \(outcome)")
        }
    }

    @Test("Rejects missing/blank labels and duplicate (category, series) collisions")
    func rejectsMissingLabelsAndDuplicateCollisions() {
        let widget = makeStackedWidget(mode: .stackedPercent)
        let document = Fixtures.makeDocument(widgets: [widget])

        let blankOutcome = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: makeData([makeSeries(category: "api", series: "   ", value: 5)]),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = blankOutcome {
            #expect(title == "Ambiguous bar series")
        } else {
            Issue.record("Expected Ambiguous bar series error for blank label, got \(blankOutcome)")
        }

        let dupOutcome = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: makeData([
                makeSeries(category: "api", series: "2xx", value: 2),
                makeSeries(category: "api", series: "2xx", value: 3),
            ]),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = dupOutcome {
            #expect(title == "Ambiguous bar series")
        } else {
            Issue.record("Expected Ambiguous bar series error for duplicate collision, got \(dupOutcome)")
        }
    }

    @Test("All-zero category in stacked_percent produces no percentages and normalizes -0.0")
    func zeroTotalStackedPercentHasNoPercentages() {
        let widget = makeStackedWidget(mode: .stackedPercent)
        let outcome = BarWidgetPresentationBuilder.build(
            widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
            data: makeData([
                makeSeries(category: "idle", series: "2xx", value: -0.0),
                makeSeries(category: "idle", series: "5xx", value: 0),
            ]),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded zero-total stacked_percent model, got \(outcome)")
            return
        }
        #expect(model.categories.count == 1)
        #expect(!model.categories[0].hasPercentages)
        #expect(model.categories[0].segments.isEmpty)
        #expect(model.accessibilitySummary.contains("total 0 (no percentages)"))
    }

    @Test("Multi-series log bar fails closed on missing or blank dimensions instead of merging into 'unknown'")
    func multiSeriesLogBarFailsClosedOnMissingOrBlankDimensions() {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.bar), title: "Logs by status", source: .logs,
            groupBy: ["service", "status_class"], orientation: .vertical, barMode: .stacked,
            categoryBy: "service", seriesBy: "status_class"
        )
        let document = Fixtures.makeDocument(widgets: [widget])
        let legitimateUnknown = LogRecord(
            recordID: 1, timestamp: Fixtures.baseNow, projectID: "api", level: .error, service: "api",
            body: "real unknown", attributes: ["status_class": .string("unknown")]
        )
        let missingAttribute = LogRecord(
            recordID: 2, timestamp: Fixtures.baseNow, projectID: "api", level: .error, service: "api",
            body: "missing status_class"
        )
        let blankAttribute = LogRecord(
            recordID: 3, timestamp: Fixtures.baseNow, projectID: "api", level: .error, service: "api",
            body: "blank status_class", attributes: ["status_class": .string("   ")]
        )

        for badRecord in [missingAttribute, blankAttribute] {
            let page = LogPage(logs: [legitimateUnknown, badRecord], hasMore: false)
            let outcome = BarWidgetPresentationBuilder.build(
                widget: widget, document: document,
                data: .log(primary: page, previousWindow: nil, bucketStep: 60), locale: Fixtures.posix
            )
            if case .dataError(let title, let message) = outcome {
                #expect(title == "Ambiguous bar series data")
                #expect(message.contains("status_class"))
            } else {
                Issue.record("Expected Ambiguous bar series data error, got \(outcome)")
            }
        }

        let validPage = LogPage(logs: [legitimateUnknown], hasMore: false)
        guard
            case .loaded(let model) = BarWidgetPresentationBuilder.build(
                widget: widget, document: document,
                data: .log(primary: validPage, previousWindow: nil, bucketStep: 60), locale: Fixtures.posix
            )
        else {
            Issue.record("Expected legitimate 'unknown' log dimension to load cleanly")
            return
        }
        #expect(model.series.map(\.id) == ["unknown"])

        let singleSeriesCounts = MetricWidgetDataExtractor.logGroupCounts(
            from: LogPage(logs: [missingAttribute], hasMore: false),
            groupBy: ["status_class"]
        )
        #expect(singleSeriesCounts.first?.label == "unknown")
    }

    private func makeStackedWidget(mode: DashboardBarMode) -> DashboardWidget {
        Fixtures.makeWidget(
            type: .bar, title: "Stacked", metric: "http.requests",
            groupBy: ["service", "status_class"], aggregation: .sum,
            orientation: .vertical, barMode: mode
        )
    }

    private func makeData(_ series: [MetricSeries]) -> DashboardWidgetData {
        .metric(
            primary: MetricQueryResult(
                name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60, series: series
            ),
            previousWindow: nil
        )
    }

    private func makeSeries(
        category: String,
        series: String,
        value: Double,
        agg: MetricAggregation = .sum
    ) -> MetricSeries {
        MetricSeries(
            name: "http.requests", type: .counter,
            labels: ["service": category, "status_class": series],
            points: [MetricPoint(timestamp: Fixtures.baseNow, values: [agg.rawValue: value], count: 1)],
            summary: [agg.rawValue: value]
        )
    }
}
