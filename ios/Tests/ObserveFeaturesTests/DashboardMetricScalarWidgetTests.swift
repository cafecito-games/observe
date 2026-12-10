// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("Dashboard Metric Stat & Meter Widget Builders")
struct DashboardMetricScalarWidgetTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    @Test("Stat uses server summary, widget unit override, and gap-preserving sparkline")
    func statSummaryAndSparklineGaps() {
        let t0 = Fixtures.baseNow.addingTimeInterval(-300)
        let t1 = Fixtures.baseNow.addingTimeInterval(-240)
        let t2 = Fixtures.baseNow.addingTimeInterval(-180)
        let t3 = Fixtures.baseNow.addingTimeInterval(-120)
        let result = MetricQueryResult(
            name: "api.latency",
            from: t0,
            to: Fixtures.baseNow,
            step: 60,
            series: [
                MetricSeries(
                    name: "api.latency",
                    type: .distribution,
                    unit: "s",
                    points: [
                        MetricPoint(timestamp: t0, values: ["p99": 400], count: 10),
                        MetricPoint(timestamp: t1, values: ["p99": .nan], count: 10),
                        MetricPoint(timestamp: t2, values: ["avg": 120], count: 10),
                        MetricPoint(timestamp: t3, values: ["p99": 800], count: 10),
                    ],
                    summary: ["p99": 800, "avg": 200]
                )
            ]
        )
        let thresholds = DashboardColourThresholds(warnAbove: 500, criticalAbove: 800)
        let widget = Fixtures.makeWidget(
            type: .stat,
            metric: "api.latency",
            aggregation: .p99,
            unit: "ms",
            sparkline: true,
            colourBy: thresholds
        )
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded stat outcome, got \(outcome)")
            return
        }
        #expect(model.value == 800 && model.formattedValue == "800ms" && model.severity == .critical)
        #expect(model.sparklineSegments.count == 2)
        #expect(model.sparklineSegments[0].points.map(\.value) == [400])
        #expect(model.sparklineSegments[1].points.map(\.value) == [800])
    }

    @Test("colour_by thresholds enforce inclusive boundaries for above and below rules")
    func colourByInclusiveBoundaries() {
        let thresholds = DashboardColourThresholds(
            warnAbove: 500,
            criticalAbove: 800,
            warnBelow: 50,
            criticalBelow: 10
        )
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(800, thresholds: thresholds) == .critical)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(500, thresholds: thresholds) == .warning)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(499.9, thresholds: thresholds) == .healthy)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(50, thresholds: thresholds) == .warning)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(10, thresholds: thresholds) == .critical)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(.nan, thresholds: thresholds) == .neutral)
        #expect(MetricWidgetResolvedConfig.evaluateSeverity(100, thresholds: nil) == .neutral)
    }

    @Test("Stat previous_window computes positive and negative signed deltas")
    func statPreviousWindowSignedDeltas() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            metric: "http.errors",
            aggregation: .sum,
            compare: .previousWindow
        )
        let doc = Fixtures.makeDocument(widgets: [widget])

        let positive = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 125),
                previousWindow: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 100)
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = positive, case .delta(let delta) = model.comparison {
            #expect(delta.direction == .up && delta.formattedAbsoluteDelta == "+25")
            #expect(delta.formattedPercentDelta == "+25%" && !delta.isZeroBaseline)
        } else {
            Issue.record("Expected positive delta comparison")
        }

        let negative = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 75),
                previousWindow: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 100)
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = negative, case .delta(let delta) = model.comparison {
            #expect(delta.direction == .down && delta.formattedAbsoluteDelta == "−25")
            #expect(delta.formattedPercentDelta == "−25%")
        } else {
            Issue.record("Expected negative delta comparison")
        }
    }

    @Test("Stat previous_window handles zero baseline without NaN/Inf")
    func statPreviousWindowZeroBaseline() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            metric: "http.errors",
            aggregation: .sum,
            compare: .previousWindow
        )
        let doc = Fixtures.makeDocument(widgets: [widget])

        let zeroBaseline = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 42),
                previousWindow: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 0)
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = zeroBaseline, case .delta(let delta) = model.comparison {
            #expect(delta.isZeroBaseline && delta.percentDelta == nil && delta.formattedPercentDelta == nil)
            #expect(delta.displayText == "+42 (from 0)")
        } else {
            Issue.record("Expected zero-baseline delta comparison")
        }

        let zeroToZero = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 0),
                previousWindow: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 0)
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = zeroToZero, case .delta(let delta) = model.comparison {
            #expect(delta.direction == .unchanged && delta.formattedPercentDelta == "0%")
        } else {
            Issue.record("Expected unchanged 0-to-0 delta")
        }
    }

    @Test("Stat previous_window marks empty prior window as unavailable")
    func statPreviousWindowUnavailable() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            metric: "http.errors",
            aggregation: .sum,
            compare: .previousWindow
        )
        let emptyPrior = MetricQueryResult(
            name: "http.errors",
            from: Fixtures.baseNow.addingTimeInterval(-7_200),
            to: Fixtures.baseNow.addingTimeInterval(-3_600),
            step: 60,
            series: []
        )
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.errors", agg: .sum, value: 42),
                previousWindow: emptyPrior
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = outcome, case .unavailable = model.comparison {
        } else {
            Issue.record("Expected unavailable comparison when prior window is empty")
        }
    }

    @Test("Missing required aggregation fails closed while empty series produces empty state")
    func missingRequiredAggregationVsEmpty() {
        let widget = Fixtures.makeWidget(type: .stat, metric: "api.latency", aggregation: .p99)
        let doc = Fixtures.makeDocument(widgets: [widget])
        let onlyAvgResult = Fixtures.makeScalarResult(name: "api.latency", agg: .avg, value: 55)

        let missingOutcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: onlyAvgResult, previousWindow: nil)
        )
        if case .dataError(let title, let message) = missingOutcome {
            #expect(title.contains("Missing") && message.contains("p99"))
        } else {
            Issue.record("Expected dataError when requested aggregation p99 is absent, got \(missingOutcome)")
        }

        let emptyResult = MetricQueryResult(
            name: "api.latency",
            from: Fixtures.baseNow.addingTimeInterval(-3_600),
            to: Fixtures.baseNow,
            step: 60,
            series: []
        )
        let emptyOutcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: emptyResult, previousWindow: nil)
        )
        if case .empty = emptyOutcome {
        } else {
            Issue.record("Expected empty state for empty series")
        }
    }

    @Test("Meter renders raw value, target, and un-clamped >100% textual ratio with visual cap")
    func meterOverflowAndValidation() {
        let widget = Fixtures.makeWidget(type: .meter, metric: "db.connections", aggregation: .max, of: 100)
        let doc = Fixtures.makeDocument(widgets: [widget])

        let outcome = MeterWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "db.connections", agg: .max, value: 145),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded meter presentation, got \(outcome)")
            return
        }
        #expect(model.meter.formattedValue == "145" && model.meter.formattedTarget == "100")
        #expect(model.meter.formattedRatio == "145%" && model.meter.fillFraction == 1.0)
        #expect(model.meter.isOverflowing && model.severity == .warning)

        let invalidMeter = Fixtures.makeWidget(type: .meter, metric: "db.connections", aggregation: .max, of: 0)
        let invalidOutcome = MeterWidgetPresentationBuilder.build(
            widget: invalidMeter,
            document: doc,
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "db.connections", agg: .max, value: 10),
                previousWindow: nil
            )
        )
        if case .dataError = invalidOutcome {
        } else {
            Issue.record("Expected dataError for non-positive meter target")
        }
    }
}
