// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("PieWidgetPresentationBuilder Metric Semantics & Fail-Closed Guards")
struct PieWidgetPresentationTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    static func makeGroupedMetricResult(
        groups: [(label: String, value: Double)],
        agg: MetricAggregation = .sum
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.requests",
            from: Fixtures.baseNow.addingTimeInterval(-3_600),
            to: Fixtures.baseNow,
            step: 60,
            series: groups.map { entry in
                MetricSeries(
                    name: "http.requests",
                    type: .counter,
                    labels: ["status_class": entry.label],
                    points: [MetricPoint(timestamp: Fixtures.baseNow, values: [agg.rawValue: entry.value], count: 1)],
                    summary: [agg.rawValue: entry.value]
                )
            }
        )
    }

    static func makePieWidget(
        title: String? = "HTTP status classes",
        query: String? = nil,
        formula: String? = nil,
        source: DashboardQuerySource? = nil,
        metric: String? = "http.requests",
        groupBy: [String] = ["status_class"],
        top: Int? = nil,
        aggregation: MetricAggregation? = .sum,
        unit: String? = nil,
        pieStyle: DashboardPieStyle? = nil,
        showTotal: Bool = false,
        pieLabels: DashboardPieLabels? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.pie),
            title: title,
            query: query,
            formula: formula,
            source: source,
            metric: metric,
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            unit: unit,
            pieStyle: pieStyle,
            showTotal: showTotal,
            pieLabels: pieLabels
        )
    }

    @Test("Grouping 60, 25, 10, 5 with top 2 produces 60%, 25%, Other 15%, and total 100")
    func topTwoWithOtherRollup() {
        let widget = Self.makePieWidget(
            top: 2,
            pieStyle: .donut,
            showTotal: true,
            pieLabels: .percent
        )
        let result = Self.makeGroupedMetricResult(groups: [
            ("5xx", 5),
            ("2xx", 60),
            ("4xx", 10),
            ("3xx", 25),
        ])

        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded pie presentation, got \(outcome)")
            return
        }

        #expect(model.style == .donut && model.showTotal && model.labelMode == .percent)
        #expect(model.total == 100 && model.formattedTotal == "100" && model.totalGroupCount == 4)
        #expect(model.slices.map(\.label) == ["2xx", "3xx", "Other"])
        #expect(model.slices.map(\.value) == [60, 25, 15])
        #expect(model.slices.map(\.formattedPercentage) == ["60%", "25%", "15%"])
        #expect(!model.slices[0].isOther && !model.slices[1].isOther)
        #expect(model.slices[2].id == PieWidgetPresentationBuilder.otherSliceID)
        #expect(model.slices[2].isOther && model.slices[2].groupedCount == 2)
    }

    @Test("Tie-breaking is deterministic by value DESC, label ASC, canonicalID ASC and zero slices are omitted")
    func deterministicTieBreakingAndZeroExclusion() {
        let widget = Self.makePieWidget(top: nil)
        let result = Self.makeGroupedMetricResult(groups: [
            ("gamma", 25),
            ("alpha", 25),
            ("beta", 50),
            ("zero", -0.0),
        ])
        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )

        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }
        #expect(model.slices.map(\.label) == ["beta", "alpha", "gamma"])
        #expect(model.slices.map(\.formattedPercentage) == ["50%", "25%", "25%"])
        #expect(model.total == 100)
        #expect(model.totalGroupCount == 3)
    }

    @Test("Negative slice, non-finite value, missing aggregation, and non-additive agg fail closed")
    func metricFailClosedGuards() {
        let widget = Self.makePieWidget()
        let document = Fixtures.makeDocument(widgets: [widget])

        let negative = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(
                primary: Self.makeGroupedMetricResult(groups: [("2xx", 60), ("5xx", -5)]), previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError(let title, let message) = negative {
            #expect(title == "Negative slice value" && message.contains("5xx"))
        } else {
            Issue.record("Expected .dataError for negative slice")
        }

        let nanOutcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(
                primary: Self.makeGroupedMetricResult(groups: [("2xx", 60), ("4xx", .nan)]), previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = nanOutcome {} else { Issue.record("Expected .dataError for non-finite slice") }

        let missingAgg = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: Self.makeGroupedMetricResult(groups: [("2xx", 60)], agg: .avg), previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = missingAgg {
            #expect(title == "Missing aggregation")
        } else {
            Issue.record("Expected .dataError for missing aggregation")
        }

        let p95Widget = Self.makePieWidget(aggregation: .p95)
        let nonAdditive = PieWidgetPresentationBuilder.build(
            widget: p95Widget,
            document: Fixtures.makeDocument(widgets: [p95Widget]),
            data: .metric(primary: Self.makeGroupedMetricResult(groups: [("2xx", 60)], agg: .p95), previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = nonAdditive {} else { Issue.record("Expected .dataError for non-additive aggregation") }
    }

    @Test("Zero total renders empty state instead of dividing by zero")
    func zeroTotalRendersEmpty() {
        let widget = Self.makePieWidget()
        let zeroResult = Self.makeGroupedMetricResult(groups: [("2xx", 0), ("4xx", -0.0)])
        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: zeroResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .empty = outcome {} else { Issue.record("Expected .empty for zero total, got \(outcome)") }
    }

    @Test("Server-truncated wire top fails closed with incomplete denominator error")
    func serverTruncatedWireTopFailsClosed() {
        let widget = Self.makePieWidget(top: 2)
        let window = DashboardAbsoluteWindow(
            from: Fixtures.baseNow.addingTimeInterval(-3_600),
            to: Fixtures.baseNow
        )
        let truncatedRequest = CanonicalMetricRequest(
            project: "checkout-api",
            name: "http.requests",
            window: window,
            step: 60,
            aggregations: [.sum],
            whereFilters: [],
            groupBy: ["status_class"],
            top: 2
        )
        let truncatedPlan = DashboardWidgetPlan(
            position: widget.position,
            kind: widget.kind,
            state: .executable(DashboardWidgetExecution(primaryRequest: .metric(truncatedRequest)))
        )

        let outcome = PieWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            widgetPlan: truncatedPlan,
            data: .metric(
                primary: Self.makeGroupedMetricResult(groups: [("2xx", 60), ("3xx", 25)]), previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = outcome {
            #expect(title == "Incomplete denominator")
        } else {
            Issue.record("Expected .dataError for server-truncated wire top, got \(outcome)")
        }
    }

    @Test("Floating-point summation and percentages are identical across all input permutations")
    func floatingPointSummationIsDeterministicAcrossPermutations() throws {
        let widget = Self.makePieWidget(pieStyle: .donut, showTotal: true, pieLabels: .percent)
        let document = Fixtures.makeDocument(widgets: [widget])
        let entries: [(String, Double)] = [("tiny", 0.071), ("small", 0.213), ("dominant", 70.716)]
        let permutations: [[(String, Double)]] = [
            [entries[0], entries[1], entries[2]],
            [entries[0], entries[2], entries[1]],
            [entries[1], entries[0], entries[2]],
            [entries[1], entries[2], entries[0]],
            [entries[2], entries[0], entries[1]],
            [entries[2], entries[1], entries[0]],
        ]

        var baseline: PieWidgetPresentation?
        for permutation in permutations {
            let outcome = PieWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                data: .metric(primary: Self.makeGroupedMetricResult(groups: permutation), previousWindow: nil),
                locale: Fixtures.posix
            )
            guard case .loaded(let model) = outcome else {
                Issue.record("Expected loaded presentation, got \(outcome)")
                return
            }
            if let baseline {
                #expect(model.total == baseline.total)
                #expect(model.formattedTotal == baseline.formattedTotal)
                #expect(model.slices.map(\.label) == baseline.slices.map(\.label))
                #expect(model.slices.map(\.share) == baseline.slices.map(\.share))
                #expect(model.slices.map(\.formattedPercentage) == baseline.slices.map(\.formattedPercentage))
                #expect(model.accessibilitySummary == baseline.accessibilitySummary)
            } else {
                baseline = model
            }
        }
        let resolvedBaseline = try #require(baseline)
        #expect(resolvedBaseline.slices.map(\.label) == ["dominant", "small", "tiny"])
    }
}
