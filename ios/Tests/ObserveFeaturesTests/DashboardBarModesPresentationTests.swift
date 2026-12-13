// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Bar Modes Presentation Builder")
struct DashboardBarModesPresentationTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let fromDate = Fixtures.baseNow.addingTimeInterval(-3_600)

    @Test("Exact 3 and 1 grouped bars across horizontal and vertical orientations")
    func exactThreeAndOneGrouped() {
        let metricData = makeThreeAndOneMetricData()
        for orientation in [DashboardBarOrientation.horizontal, .vertical] {
            let widget = makeMultiSeriesWidget(orientation: orientation, mode: .grouped)
            let outcome = BarWidgetPresentationBuilder.build(
                widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
                data: metricData, locale: Fixtures.posix
            )
            guard case .loaded(let model) = outcome else {
                Issue.record("Expected loaded grouped bar for \(orientation), got \(outcome)")
                return
            }
            #expect(model.mode == .grouped && model.series.map(\.label) == ["2xx", "5xx"])
            #expect(model.categories[0].segments.map(\.value) == [3, 1])
            #expect(model.categories[0].segments.map(\.start) == [0, 0])
            #expect(model.categories[0].segments.map(\.end) == [3, 1])
        }
    }

    @Test("Exact 3 and 1 stacked and 100% stacked bars across both orientations")
    func exactThreeAndOneStackedAndPercent() {
        let metricData = makeThreeAndOneMetricData()
        for orientation in [DashboardBarOrientation.horizontal, .vertical] {
            let stacked = makeMultiSeriesWidget(orientation: orientation, mode: .stacked)
            guard
                case .loaded(let stackedModel) = BarWidgetPresentationBuilder.build(
                    widget: stacked, document: Fixtures.makeDocument(widgets: [stacked]),
                    data: metricData, locale: Fixtures.posix
                )
            else {
                Issue.record("Expected loaded stacked bar for \(orientation)")
                return
            }
            #expect(stackedModel.categories[0].total == 4)
            #expect(stackedModel.categories[0].segments.map(\.start) == [0, 3])
            #expect(stackedModel.categories[0].segments.map(\.end) == [3, 4])

            let percent = makeMultiSeriesWidget(orientation: orientation, mode: .stackedPercent)
            guard
                case .loaded(let percentModel) = BarWidgetPresentationBuilder.build(
                    widget: percent, document: Fixtures.makeDocument(widgets: [percent]),
                    data: metricData, locale: Fixtures.posix
                )
            else {
                Issue.record("Expected loaded stacked_percent bar for \(orientation)")
                return
            }
            #expect(percentModel.categories[0].hasPercentages)
            #expect(percentModel.categories[0].segments.map(\.sharePercent) == [75, 25])
            #expect(percentModel.categories[0].segments.map(\.start) == [0, 75])
            #expect(percentModel.categories[0].segments.map(\.end) == [75, 100])
            #expect(percentModel.accessibilitySummary.contains("75% (3)"))
            #expect(percentModel.accessibilitySummary.contains("25% (1)"))
        }
    }

    @Test("Vertical ranked bar supports colour_by and descending rank ordering")
    func verticalRankedBarWithColourBy() {
        let widget = Fixtures.makeWidget(
            type: .bar, title: "p99 Latency", metric: "http.latency", groupBy: ["service"],
            aggregation: .p99, unit: "ms",
            colourBy: DashboardColourThresholds(warnAbove: 100, criticalAbove: 250),
            orientation: .vertical, barMode: .ranked
        )
        let data = DashboardWidgetData.metric(
            primary: MetricQueryResult(
                name: "http.latency", from: Self.fromDate, to: Fixtures.baseNow, step: 60,
                series: [
                    makeSeries(group: ["service": "auth"], value: 120, agg: .p99),
                    makeSeries(group: ["service": "checkout"], value: 320, agg: .p99),
                ]
            ),
            previousWindow: nil
        )
        guard
            case .loaded(let model) = BarWidgetPresentationBuilder.build(
                widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
                data: data, locale: Fixtures.posix
            )
        else {
            Issue.record("Expected loaded vertical ranked bar")
            return
        }
        #expect(model.orientation == .vertical && model.mode == .ranked)
        #expect(model.categories.map(\.label) == ["checkout", "auth"])
        #expect(model.categories.map { $0.segments[0].severity } == [.critical, .warning])
        #expect(model.severity == .critical)
        #expect(model.accessibilitySummary.contains("vertical ranked bar chart"))
    }

    @Test("Permutation invariance, stable legend order, sparse matrix, and category top slicing")
    func permutationInvarianceAndCategoryTopSlicing() {
        let forwardSeries = [
            makeSeries(group: ["service": "checkout", "status_class": "5xx"], value: 2, agg: .sum),
            makeSeries(group: ["service": "checkout", "status_class": "2xx"], value: 8, agg: .sum),
            makeSeries(group: ["service": "auth", "status_class": "4xx"], value: 4, agg: .sum),
            makeSeries(group: ["service": "auth", "status_class": "2xx"], value: 6, agg: .sum),
            makeSeries(group: ["service": "billing", "status_class": "2xx"], value: 3, agg: .sum),
        ]
        let widget = Fixtures.makeWidget(
            type: .bar, title: "Traffic by status", metric: "http.requests",
            groupBy: ["service", "status_class"], top: 2, aggregation: .sum,
            orientation: .vertical, barMode: .stacked, categoryBy: "service", seriesBy: "status_class"
        )
        let document = Fixtures.makeDocument(widgets: [widget])
        let forward = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .metric(
                primary: MetricQueryResult(
                    name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60, series: forwardSeries
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        let reversed = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .metric(
                primary: MetricQueryResult(
                    name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60,
                    series: forwardSeries.reversed()
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        #expect(forward == reversed)
        guard case .loaded(let model) = forward else {
            Issue.record("Expected loaded stacked bar")
            return
        }
        #expect(model.totalCategoryCount == 3 && model.categories.map(\.id) == ["auth", "checkout"])
        #expect(model.series.map(\.id) == ["2xx", "4xx", "5xx"] && model.series.map(\.paletteIndex) == [0, 1, 2])
        #expect(model.categories[0].segments.map(\.seriesID) == ["2xx", "4xx"])
        #expect(model.categories[1].segments.map(\.seriesID) == ["2xx", "5xx"])
    }

    @Test("Formula-backed stacked_percent bar computes exact shares")
    func formulaMultiSeriesBar() {
        let widget = Fixtures.makeWidget(
            type: .bar, title: "Formula share", formula: "a + b", aggregation: .sum,
            orientation: .horizontal, barMode: .stackedPercent,
            categoryBy: "service", seriesBy: "status_class"
        )
        let document = DashboardDocument(
            dashboard: "formula-bar", title: "Formula Bar",
            queries: [
                "a": DashboardNamedQuery(metric: "http.a", groupBy: ["service", "status_class"], aggregation: .sum),
                "b": DashboardNamedQuery(metric: "http.b", groupBy: ["status_class", "service"], aggregation: .sum),
            ],
            sections: [
                DashboardSection(
                    id: "main", title: "Main",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
        let data = DashboardWidgetData.formula(
            DashboardFormulaWidgetData(
                from: Self.fromDate, to: Fixtures.baseNow, step: 60,
                primary: BatchFormulaResult(
                    name: "formula_1", output: .scalar,
                    series: [
                        BatchMetricSeries(labels: ["service": "api", "status_class": "2xx"], value: 3),
                        BatchMetricSeries(labels: ["service": "api", "status_class": "5xx"], value: 1),
                    ]
                )
            )
        )
        guard
            case .loaded(let model) = BarWidgetPresentationBuilder.build(
                widget: widget, document: document, data: data, locale: Fixtures.posix
            )
        else {
            Issue.record("Expected loaded formula stacked_percent bar")
            return
        }
        #expect(model.categories[0].segments.map(\.sharePercent) == [75, 25])
    }

    @Test("Log-backed stacked_percent bar counts categories and series accurately")
    func logMultiSeriesBar() {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.bar), title: "Logs by level", source: .logs,
            groupBy: ["service", "level"], orientation: .vertical, barMode: .stackedPercent,
            categoryBy: "service", seriesBy: "level"
        )
        let page = LogPage(
            logs: [
                LogRecord(
                    recordID: 1, timestamp: Fixtures.baseNow, projectID: "api", level: .error, service: "api",
                    body: "e1"),
                LogRecord(
                    recordID: 2, timestamp: Fixtures.baseNow, projectID: "api", level: .warn, service: "api", body: "w1"
                ),
                LogRecord(
                    recordID: 3, timestamp: Fixtures.baseNow, projectID: "api", level: .warn, service: "api", body: "w2"
                ),
                LogRecord(
                    recordID: 4, timestamp: Fixtures.baseNow, projectID: "api", level: .warn, service: "api", body: "w3"
                ),
            ],
            hasMore: false
        )
        guard
            case .loaded(let model) = BarWidgetPresentationBuilder.build(
                widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
                data: .log(primary: page, previousWindow: nil, bucketStep: 60), locale: Fixtures.posix
            )
        else {
            Issue.record("Expected loaded log stacked_percent bar")
            return
        }
        #expect(model.series.map(\.id) == ["error", "warn"])
        #expect(model.categories[0].segments.map(\.sharePercent) == [25, 75])
    }

    private func makeMultiSeriesWidget(
        orientation: DashboardBarOrientation,
        mode: DashboardBarMode
    ) -> DashboardWidget {
        Fixtures.makeWidget(
            type: .bar, title: "Requests", metric: "http.requests",
            groupBy: ["service", "status_class"], aggregation: .sum,
            orientation: orientation, barMode: mode
        )
    }

    private func makeThreeAndOneMetricData() -> DashboardWidgetData {
        .metric(
            primary: MetricQueryResult(
                name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60,
                series: [
                    makeSeries(group: ["service": "api", "status_class": "2xx"], value: 3, agg: .sum),
                    makeSeries(group: ["service": "api", "status_class": "5xx"], value: 1, agg: .sum),
                ]
            ),
            previousWindow: nil
        )
    }

    private func makeSeries(
        group: [String: String],
        value: Double,
        agg: MetricAggregation
    ) -> MetricSeries {
        MetricSeries(
            name: "http.requests", type: .counter, labels: group,
            points: [MetricPoint(timestamp: Fixtures.baseNow, values: [agg.rawValue: value], count: 1)],
            summary: [agg.rawValue: value]
        )
    }
}

extension DashboardBarModesPresentationTests {
    @Test("Stacked category ranking is deterministic across shuffled response orders with fractional totals")
    func stackedCategoryRankingDeterministicAcrossShuffledOrder() {
        let widget = Fixtures.makeWidget(
            type: .bar, title: "Fractional stacked", metric: "http.requests",
            groupBy: ["service", "status_class"], top: 1, aggregation: .sum,
            orientation: .vertical, barMode: .stacked
        )
        let document = Fixtures.makeDocument(widgets: [widget])

        let ascendingOrder: [MetricSeries] = [
            makeSeries(group: ["service": "alpha", "status_class": "a"], value: 0.6, agg: .sum),
            makeSeries(group: ["service": "beta", "status_class": "a"], value: 0.1, agg: .sum),
            makeSeries(group: ["service": "beta", "status_class": "b"], value: 0.2, agg: .sum),
            makeSeries(group: ["service": "beta", "status_class": "c"], value: 0.3, agg: .sum),
        ]
        let reversedOrder: [MetricSeries] = [
            makeSeries(group: ["service": "beta", "status_class": "c"], value: 0.3, agg: .sum),
            makeSeries(group: ["service": "beta", "status_class": "b"], value: 0.2, agg: .sum),
            makeSeries(group: ["service": "beta", "status_class": "a"], value: 0.1, agg: .sum),
            makeSeries(group: ["service": "alpha", "status_class": "a"], value: 0.6, agg: .sum),
        ]

        let firstResult = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .metric(
                primary: MetricQueryResult(
                    name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60, series: ascendingOrder
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        let secondResult = BarWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .metric(
                primary: MetricQueryResult(
                    name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60, series: reversedOrder
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let firstModel) = firstResult, case .loaded(let secondModel) = secondResult else {
            Issue.record("Expected both shuffled stacked bar snapshots to load")
            return
        }
        #expect(firstModel.categories.map(\.id) == secondModel.categories.map(\.id))
        #expect(firstModel.categories == secondModel.categories)
    }

    @Test("Surviving series preserves stable palette index when top: 1 switches leading categories")
    func topSlicingPreservesStableSeriesPaletteIndex() {
        let widget = Fixtures.makeWidget(
            type: .bar, title: "Sparse top bar", metric: "http.requests",
            groupBy: ["service", "status_class"], top: 1, aggregation: .sum,
            orientation: .vertical, barMode: .stacked
        )
        let document = Fixtures.makeDocument(widgets: [widget])

        let apiLeads = MetricQueryResult(
            name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60,
            series: [
                makeSeries(group: ["service": "api", "status_class": "2xx"], value: 50, agg: .sum),
                makeSeries(group: ["service": "api", "status_class": "4xx"], value: 30, agg: .sum),
                makeSeries(group: ["service": "api", "status_class": "5xx"], value: 20, agg: .sum),
                makeSeries(group: ["service": "worker", "status_class": "5xx"], value: 40, agg: .sum),
            ]
        )
        let workerLeads = MetricQueryResult(
            name: "http.requests", from: Self.fromDate, to: Fixtures.baseNow, step: 60,
            series: [
                makeSeries(group: ["service": "api", "status_class": "2xx"], value: 50, agg: .sum),
                makeSeries(group: ["service": "api", "status_class": "4xx"], value: 30, agg: .sum),
                makeSeries(group: ["service": "api", "status_class": "5xx"], value: 20, agg: .sum),
                makeSeries(group: ["service": "worker", "status_class": "5xx"], value: 150, agg: .sum),
            ]
        )

        guard
            case .loaded(let firstModel) = BarWidgetPresentationBuilder.build(
                widget: widget, document: document,
                data: .metric(primary: apiLeads, previousWindow: nil), locale: Fixtures.posix
            ),
            case .loaded(let secondModel) = BarWidgetPresentationBuilder.build(
                widget: widget, document: document,
                data: .metric(primary: workerLeads, previousWindow: nil), locale: Fixtures.posix
            )
        else {
            Issue.record("Expected both sparse top: 1 snapshots to load")
            return
        }

        #expect(firstModel.categories.map(\.id) == ["api"])
        #expect(secondModel.categories.map(\.id) == ["worker"])

        let first5xxLegend = firstModel.series.first { $0.id == "5xx" }
        let second5xxLegend = secondModel.series.first { $0.id == "5xx" }
        let first5xxSegment = firstModel.categories[0].segments.first { $0.seriesID == "5xx" }
        let second5xxSegment = secondModel.categories[0].segments.first { $0.seriesID == "5xx" }

        #expect(first5xxLegend?.paletteIndex == 2)
        #expect(second5xxLegend?.paletteIndex == 2)
        #expect(first5xxSegment?.paletteIndex == 2)
        #expect(second5xxSegment?.paletteIndex == 2)
        #expect(secondModel.totalSeriesCount == 3)
    }
}
