// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("TreemapWidgetPresentationBuilder Hierarchy, Per-Parent Other & Fail-Closed Guards")
struct TreemapWidgetPresentationTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    static func makeTreemapWidget(
        title: String? = "Disk usage",
        query: String? = nil,
        formula: String? = nil,
        source: DashboardQuerySource? = nil,
        metric: String? = "host.disk.used_bytes",
        groupBy: [String] = ["host", "directory"],
        top: Int? = nil,
        aggregation: MetricAggregation? = .sum,
        unit: String? = nil,
        treemapLabels: DashboardTreemapLabels? = nil,
        treemapColour: DashboardTreemapColourMode? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.treemap),
            title: title,
            query: query,
            formula: formula,
            source: source,
            metric: metric,
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            unit: unit,
            treemapLabels: treemapLabels,
            treemapColour: treemapColour
        )
    }

    static func makeMetricResult(
        rows: [(labels: [String: String], value: Double)],
        agg: MetricAggregation = .sum
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: "host.disk.used_bytes",
            from: Fixtures.baseNow.addingTimeInterval(-3_600),
            to: Fixtures.baseNow,
            step: 60,
            series: rows.map { entry in
                MetricSeries(
                    name: "host.disk.used_bytes",
                    type: .gauge,
                    labels: entry.labels,
                    points: [MetricPoint(timestamp: Fixtures.baseNow, values: [agg.rawValue: entry.value], count: 1)],
                    summary: [agg.rawValue: entry.value]
                )
            }
        )
    }

    @Test("A/{x:2, y:3} + B/{x:5} yields equal parent totals and distinct per-parent leaf identities")
    func distinctPerParentLeavesAndEqualParentTotals() throws {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"], treemapColour: .parent)
        let result = Self.makeMetricResult(rows: [
            (["host": "A", "directory": "/var/log"], 2),
            (["host": "A", "directory": "/var/data"], 3),
            (["host": "B", "directory": "/var/log"], 5),
        ])

        let outcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded treemap presentation, got \(outcome)")
            return
        }

        #expect(model.total == 10 && model.formattedTotal == "10" && model.leafCount == 3)
        #expect(model.roots.map(\.name) == ["A", "B"])
        #expect(model.roots.map(\.value) == [5, 5])
        #expect(model.roots.map(\.formattedShareOfTotal) == ["50%", "50%"])

        let parentA = model.roots[0]
        let parentB = model.roots[1]
        #expect(parentA.children.map(\.name) == ["/var/data", "/var/log"])
        #expect(parentA.children.map(\.value) == [3, 2])
        #expect(parentB.children.map(\.name) == ["/var/log"])
        #expect(parentB.children.map(\.value) == [5])

        let leafALog = try #require(parentA.children.first { $0.name == "/var/log" })
        let leafBLog = try #require(parentB.children.first { $0.name == "/var/log" })
        #expect(leafALog.id != leafBLog.id)
        #expect(leafALog.displayPath == "A / /var/log")
        #expect(leafBLog.displayPath == "B / /var/log")
        #expect(leafALog.id == "v:A\u{001F}v:/var/log")
        #expect(leafBLog.id == "v:B\u{001F}v:/var/log")
    }

    @Test("Multi-level per-parent top + Other preserves exact parent totals and keeps Other trailing")
    func perParentTopAndOtherPreservesExactTotals() {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"], top: 2)
        let result = Self.makeMetricResult(rows: [
            (["host": "host-a", "directory": "d1"], 40),
            (["host": "host-a", "directory": "d2"], 20),
            (["host": "host-a", "directory": "d3"], 15),
            (["host": "host-a", "directory": "d4"], 10),
            (["host": "host-a", "directory": "d5"], 5),
            (["host": "host-b", "directory": "b1"], 30),
            (["host": "host-b", "directory": "b2"], 10),
            (["host": "host-c", "directory": "c1"], 10),
            (["host": "host-d", "directory": "x1"], 10),
        ])

        let outcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded treemap presentation, got \(outcome)")
            return
        }

        #expect(model.total == 150)
        #expect(model.roots.map(\.name) == ["host-a", "host-b", "Other"])
        #expect(model.roots.map(\.value) == [90, 40, 20])
        #expect(model.roots[2].isOther && model.roots[2].groupedCount == 2)
        #expect(model.roots[2].id == TreemapWidgetPresentationBuilder.otherNodeToken)

        let hostA = model.roots[0]
        #expect(hostA.value == 90)
        #expect(hostA.children.map(\.name) == ["d1", "d2", "Other"])
        #expect(hostA.children.map(\.value) == [40, 20, 30])
        #expect(hostA.children[2].isOther && hostA.children[2].groupedCount == 3)
        #expect(hostA.children[2].displayPath == "host-a / Other")
        #expect(hostA.children[2].id == "v:host-a\u{001F}__observe_treemap_other__")
        #expect(hostA.children.reduce(0.0) { $0 + $1.value } == hostA.value)

        let hostB = model.roots[1]
        #expect(hostB.children.map(\.name) == ["b1", "b2"])
        #expect(hostB.children.allSatisfy { !$0.isOther })
    }

    @Test("Deterministic tie-breaking, unlabeled normalization without collision, duplicate merge, and zero drop")
    func deterministicTieBreakingUnlabeledAndZeroDrop() {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"], top: nil)
        let rowsA: [(labels: [String: String], value: Double)] = [
            (["host": "host-1", "directory": "beta"], 10),
            (["host": "host-1", "directory": "alpha"], 10),
            (["host": "host-1", "directory": "   "], 4),
            (["host": "host-1", "directory": "(unlabeled)"], 6),
            (["host": "host-1", "directory": "beta"], 5),
            (["host": "host-1", "directory": "zero-leaf"], -0.0),
        ]
        let outcomeA = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: Self.makeMetricResult(rows: rowsA), previousWindow: nil),
            locale: Fixtures.posix
        )
        let outcomeB = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: Self.makeMetricResult(rows: rowsA.reversed()), previousWindow: nil),
            locale: Fixtures.posix
        )

        guard case .loaded(let modelA) = outcomeA, case .loaded(let modelB) = outcomeB else {
            Issue.record("Expected loaded treemap presentations")
            return
        }
        #expect(modelA == modelB)
        #expect(modelA.total == 35)
        let children = modelA.roots[0].children
        #expect(children.map(\.value) == [15, 10, 6, 4])
        #expect(children.map(\.name) == ["beta", "alpha", "(unlabeled)", "(unlabeled)"])
        #expect(children[2].id == "v:host-1\u{001F}v:(unlabeled)")
        #expect(children[3].id == "v:host-1\u{001F}\u{0000}unlabeled")
    }

    @Test("Zero total renders .empty; negative and non-finite weights fail closed with .dataError")
    func zeroTotalAndInvalidWeightsFailClosed() {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"])
        let document = Fixtures.makeDocument(widgets: [widget])

        let zeroResult = Self.makeMetricResult(rows: [
            (["host": "A", "directory": "x"], 0.0),
            (["host": "B", "directory": "y"], -0.0),
        ])
        let zeroOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: zeroResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .empty = zeroOutcome {
        } else {
            Issue.record("Expected .empty for zero total, got \(zeroOutcome)")
        }

        let negResult = Self.makeMetricResult(rows: [
            (["host": "A", "directory": "x"], 10),
            (["host": "A", "directory": "y"], -1),
        ])
        let negOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: negResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = negOutcome {
        } else {
            Issue.record("Expected .dataError for negative weight, got \(negOutcome)")
        }

        let nanResult = Self.makeMetricResult(rows: [(["host": "A", "directory": "x"], .nan)])
        let nanOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: nanResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = nanOutcome {
        } else {
            Issue.record("Expected .dataError for NaN weight, got \(nanOutcome)")
        }
    }
}

extension TreemapWidgetPresentationTests {
    @Test("Missing aggregation and server-truncated wire top fail closed with .dataError")
    func missingAggregationAndServerTruncationFailClosed() {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"])
        let document = Fixtures.makeDocument(widgets: [widget])

        let wrongAggResult = Self.makeMetricResult(rows: [(["host": "A", "directory": "x"], 10)], agg: .avg)
        let missingAggOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: wrongAggResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = missingAggOutcome {
        } else {
            Issue.record("Expected .dataError for missing agg, got \(missingAggOutcome)")
        }

        let truncatedRequest = CanonicalMetricRequest(
            project: "infra",
            name: "host.disk.used_bytes",
            window: DashboardAbsoluteWindow(from: Fixtures.baseNow.addingTimeInterval(-3_600), to: Fixtures.baseNow),
            step: 60,
            aggregations: [.sum],
            whereFilters: [],
            groupBy: ["directory", "host"],
            top: 5
        )
        let truncatedPlan = DashboardWidgetPlan(
            position: widget.position,
            kind: .known(.treemap),
            state: .executable(DashboardWidgetExecution(primaryRequest: .metric(truncatedRequest)))
        )
        let validResult = Self.makeMetricResult(rows: [(["host": "A", "directory": "x"], 10)])
        let truncatedOutcome = TreemapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: truncatedPlan,
            data: .metric(primary: validResult, previousWindow: nil),
            locale: Fixtures.posix
        )
        if case .dataError = truncatedOutcome {
        } else {
            Issue.record("Expected .dataError for server-truncated wire top, got \(truncatedOutcome)")
        }
    }

    @Test("Fractional top: 1 parent ranking is deterministic across shuffled sample permutations")
    func fractionalTopOneParentRankingIsDeterministicAcrossShuffledInputs() {
        let widget = Self.makeTreemapWidget(groupBy: ["host", "directory"], top: 1)
        let document = Fixtures.makeDocument(widgets: [widget])
        let baseRows: [(labels: [String: String], value: Double)] = [
            (["host": "parent-a", "directory": "d0"], 0.6),
            (["host": "parent-b", "directory": "d1"], 0.1),
            (["host": "parent-b", "directory": "d2"], 0.2),
            (["host": "parent-b", "directory": "d3"], 0.3),
        ]
        let permutations: [[(labels: [String: String], value: Double)]] = [
            baseRows,
            baseRows.reversed(),
            [baseRows[3], baseRows[1], baseRows[0], baseRows[2]],
            [baseRows[2], baseRows[3], baseRows[1], baseRows[0]],
            [baseRows[1], baseRows[3], baseRows[2], baseRows[0]],
        ]

        var baseline: TreemapWidgetPresentation?
        for rows in permutations {
            let outcome = TreemapWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                data: .metric(primary: Self.makeMetricResult(rows: rows), previousWindow: nil),
                locale: Fixtures.posix
            )
            guard case .loaded(let model) = outcome else {
                Issue.record("Expected loaded treemap presentation, got \(outcome)")
                return
            }
            if let expected = baseline {
                #expect(model == expected)
            } else {
                baseline = model
            }
        }
        #expect(baseline?.roots.count == 2)
        #expect(baseline?.roots.last?.isOther == true)
    }
}
