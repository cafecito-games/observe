// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("Dashboard Formula Widget Presentation Builders (#323)")
struct DashboardFormulaWidgetsPresentationTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let t0 = Fixtures.baseNow.addingTimeInterval(-180)
    private static let t1 = Fixtures.baseNow.addingTimeInterval(-120)
    private static let t2 = Fixtures.baseNow.addingTimeInterval(-60)

    @Test("Stat formula builder renders scalar, comparison delta, sparkline gaps, unit, and colour_by severity")
    func statFormulaBuilderFullPresentation() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            title: "Error rate",
            formula: "error_rate",
            aggregation: .avg,
            unit: "%",
            compare: .previousWindow,
            sparkline: true,
            colourBy: DashboardColourThresholds(warnAbove: 2.0, criticalAbove: 5.0)
        )
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: Self.makeStatFormulaData(current: 6.0, previous: 3.0),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded stat presentation, got \(outcome)")
            return
        }
        #expect(model.value == 6.0)
        #expect(model.formattedValue == "6%")
        #expect(model.severity == .critical)
        #expect(model.sparklineSegments.count == 2)
        if case .delta(let delta) = model.comparison {
            #expect(delta.formattedPercentDelta == "+100%")
        } else {
            Issue.record("Expected comparison delta, got \(String(describing: model.comparison))")
        }
        #expect(model.accessibilitySummary.contains("6%") && model.accessibilitySummary.contains("critical"))
    }

    @Test("Stat formula builder reports unavailable prior window when previousValue is nil gap")
    func statFormulaNilPriorWindow() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            title: "Error rate",
            formula: "error_rate",
            compare: .previousWindow
        )
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: Self.makeStatFormulaData(current: 1.5, previous: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded stat presentation, got \(outcome)")
            return
        }
        #expect(model.comparison == .unavailable(label: "No prior window data"))
    }

    @Test("Meter formula builder preserves target, unit, colour_by severity, and handles all-nil gaps as empty")
    func meterFormulaPresentationAndEmptyGap() {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.meter),
            title: "Error budget",
            formula: "error_rate",
            aggregation: .sum,
            aggregationOrder: .after,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 1.5, criticalAbove: 3.0),
            of: 5.0
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let loaded = MeterWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: Self.makeScalarFormulaData(name: "error_rate", value: 2.2),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = loaded else {
            Issue.record("Expected loaded meter presentation, got \(loaded)")
            return
        }
        #expect(model.meter.value == 2.2 && model.meter.target == 5.0)
        #expect(model.severity == .warning && model.subtitle == "sum · after")
        #expect(model.meter.formattedValue == "2.2%")

        let empty = MeterWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: Self.makeScalarFormulaData(name: "error_rate", value: nil),
            locale: Fixtures.posix
        )
        if case .empty = empty {
            // Expected empty state when formula evaluates solely to nil gaps.
        } else {
            Issue.record("Expected empty meter outcome for nil gap, got \(empty)")
        }
    }

    @Test("TimeSeries and StackedArea formula builders preserve grouped labels, gaps, thresholds, and units")
    func timeSeriesAndStackedAreaFormulaBuilders() {
        let data = Self.makeGroupedSeriesFormulaData()
        let tsWidget = Fixtures.makeWidget(
            type: .timeseries,
            title: "System share",
            formula: "system_share",
            unit: "%",
            threshold: DashboardThresholdRule(op: .greaterThanOrEqual, value: 50, label: "Budget")
        )
        let tsOutcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: tsWidget,
            document: Fixtures.makeDocument(widgets: [tsWidget]),
            data: data,
            locale: Fixtures.posix
        )
        guard case .loaded(let tsModel) = tsOutcome else {
            Issue.record("Expected loaded timeseries, got \(tsOutcome)")
            return
        }
        #expect(tsModel.series.map(\.name) == ["ai", "physics"])
        #expect(tsModel.series[1].segments.count == 2)
        #expect(tsModel.threshold?.value == 50 && tsModel.unit == .percent)
        #expect(tsModel.accessibilitySummary.contains("ai") && tsModel.accessibilitySummary.contains("50%"))

        let stackWidget = Fixtures.makeWidget(
            type: .stackedArea,
            title: "Stacked share",
            formula: "system_share",
            unit: "%"
        )
        let stackOutcome = StackedAreaWidgetPresentationBuilder.build(
            widget: stackWidget,
            document: Fixtures.makeDocument(widgets: [stackWidget]),
            data: data,
            locale: Fixtures.posix
        )
        guard case .loaded(let stackModel) = stackOutcome else {
            Issue.record("Expected loaded stacked_area, got \(stackOutcome)")
            return
        }
        #expect(stackModel.series.map(\.name) == ["ai", "physics"] && stackModel.unit == .percent)
        #expect(stackModel.accessibilitySummary.contains("Stacked share"))
    }

    @Test("Bar formula builder ranks scalar groups, applies top cap, colour_by severity, and omits nil gaps")
    func barFormulaBuilder() {
        let barWidget = Fixtures.makeWidget(
            type: .bar,
            title: "Top error routes",
            formula: "route_errors",
            top: 2,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 5.0, criticalAbove: 10.0)
        )
        let barOutcome = BarWidgetPresentationBuilder.build(
            widget: barWidget,
            document: Fixtures.makeDocument(widgets: [barWidget]),
            data: Self.makeBarFormulaData(),
            locale: Fixtures.posix
        )
        guard case .loaded(let barModel) = barOutcome else {
            Issue.record("Expected loaded bar, got \(barOutcome)")
            return
        }
        #expect(barModel.items.map(\.label) == ["/checkout", "/cart"])
        #expect(barModel.items[0].severity == .critical && barModel.items[1].severity == .warning)
        #expect(barModel.severity == .critical && barModel.totalSeriesCount == 3)
        #expect(barModel.accessibilitySummary.contains("/checkout"))
    }

    @Test("Heatmap formula builder preserves nil gaps without zero fill and formats unit bounds")
    func heatmapFormulaBuilder() {
        let heatWidget = Fixtures.makeWidget(
            type: .heatmap,
            title: "Error heat",
            formula: "route_errors",
            unit: "%"
        )
        let heatOutcome = HeatmapWidgetPresentationBuilder.build(
            widget: heatWidget,
            document: Fixtures.makeDocument(widgets: [heatWidget]),
            data: Self.makeHeatmapFormulaData(),
            locale: Fixtures.posix
        )
        guard case .loaded(let heatModel) = heatOutcome else {
            Issue.record("Expected loaded heatmap, got \(heatOutcome)")
            return
        }
        #expect(heatModel.heatmap.rows == ["/checkout"] && heatModel.heatmap.cells.count == 2)
        #expect(heatModel.heatmap.formattedMinValue == "4%" && heatModel.heatmap.formattedMaxValue == "12%")
        #expect(heatModel.accessibilitySummary.contains("Error heat"))
    }
}

extension DashboardFormulaWidgetsPresentationTests {
    private static func makeStatFormulaData(current: Double?, previous: Double?) -> DashboardWidgetData {
        .formula(
            DashboardFormulaWidgetData(
                from: t0,
                to: t2,
                step: 60,
                primary: BatchFormulaResult(
                    name: "error_rate",
                    output: .scalar,
                    series: [BatchMetricSeries(value: current, previousValue: previous)],
                    previousFrom: t0.addingTimeInterval(-180),
                    previousTo: t0
                ),
                sparkline: BatchFormulaResult(
                    name: "error_rate_sparkline",
                    output: .series,
                    series: [
                        BatchMetricSeries(
                            points: [
                                BatchMetricPoint(timestamp: t0, value: 2.0),
                                BatchMetricPoint(timestamp: t1, value: nil),
                                BatchMetricPoint(timestamp: t2, value: 6.0),
                            ]
                        )
                    ]
                )
            )
        )
    }

    private static func makeScalarFormulaData(name: String, value: Double?) -> DashboardWidgetData {
        .formula(
            DashboardFormulaWidgetData(
                from: t0,
                to: t2,
                step: 60,
                primary: BatchFormulaResult(
                    name: name,
                    output: .scalar,
                    series: [BatchMetricSeries(value: value)]
                )
            )
        )
    }

    private static func makeGroupedSeriesFormulaData() -> DashboardWidgetData {
        .formula(
            DashboardFormulaWidgetData(
                from: t0,
                to: t2,
                step: 60,
                primary: BatchFormulaResult(
                    name: "system_share",
                    output: .series,
                    series: [
                        BatchMetricSeries(
                            labels: ["system": "physics"],
                            points: [
                                BatchMetricPoint(timestamp: t0, value: 40),
                                BatchMetricPoint(timestamp: t1, value: nil),
                                BatchMetricPoint(timestamp: t2, value: 60),
                            ]
                        ),
                        BatchMetricSeries(
                            labels: ["system": "ai"],
                            points: [
                                BatchMetricPoint(timestamp: t0, value: 20),
                                BatchMetricPoint(timestamp: t1, value: 25),
                                BatchMetricPoint(timestamp: t2, value: 30),
                            ]
                        ),
                    ]
                )
            )
        )
    }

    private static func makeBarFormulaData() -> DashboardWidgetData {
        .formula(
            DashboardFormulaWidgetData(
                from: t0,
                to: t2,
                step: 60,
                primary: BatchFormulaResult(
                    name: "route_errors",
                    output: .scalar,
                    series: [
                        BatchMetricSeries(labels: ["route": "/checkout"], value: 12.0),
                        BatchMetricSeries(labels: ["route": "/cart"], value: 6.0),
                        BatchMetricSeries(labels: ["route": "/health"], value: 0.5),
                        BatchMetricSeries(labels: ["route": "/empty"], value: nil),
                    ]
                )
            )
        )
    }

    private static func makeHeatmapFormulaData() -> DashboardWidgetData {
        .formula(
            DashboardFormulaWidgetData(
                from: t0,
                to: t2,
                step: 60,
                primary: BatchFormulaResult(
                    name: "route_errors",
                    output: .series,
                    series: [
                        BatchMetricSeries(
                            labels: ["route": "/checkout"],
                            points: [
                                BatchMetricPoint(timestamp: t0, value: 4.0),
                                BatchMetricPoint(timestamp: t1, value: nil),
                                BatchMetricPoint(timestamp: t2, value: 12.0),
                            ]
                        )
                    ]
                )
            )
        )
    }
}
