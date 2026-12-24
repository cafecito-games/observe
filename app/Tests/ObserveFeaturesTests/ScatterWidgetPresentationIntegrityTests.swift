// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("ScatterWidgetPresentationBuilder — Fail-Closed Integrity")
struct ScatterWidgetPresentationIntegrityTests {
    private typealias Fixtures = ScatterPresentationTestFixtures

    @Test("Rejects duplicate (timestamp, groupKey) tuples fail-closed with dataError")
    func rejectsDuplicateTuples() {
        let (document, widget) = Fixtures.makeDocument()
        let duplicateX = Fixtures.makeResult(
            name: "x",
            series: [
                Fixtures.makeSeries(
                    name: "x",
                    labels: ["service": "checkout"],
                    agg: "avg",
                    samples: [(0, 100), (0, 120)]
                )
            ]
        )
        let validY = Fixtures.makeResult(
            name: "y",
            series: [Fixtures.makeSeries(name: "y", labels: ["service": "checkout"], agg: "p99", samples: [(0, 50)])]
        )

        let outcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: duplicateX, y: validY)
        )
        guard case .dataError(let title, _) = outcome else {
            Issue.record("Expected duplicate .dataError, got \(outcome)")
            return
        }
        #expect(title.contains("duplicate"))
    }

    @Test("Rejects mismatched response steps and mismatched response windows")
    func rejectsMismatchedStepsAndWindows() {
        let (document, widget) = Fixtures.makeDocument()
        let seriesX = [Fixtures.makeSeries(name: "x", labels: ["service": "checkout"], agg: "avg", samples: [(0, 10)])]
        let seriesY = [Fixtures.makeSeries(name: "y", labels: ["service": "checkout"], agg: "p99", samples: [(0, 20)])]

        let stepOutcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(
                x: Fixtures.makeResult(name: "x", step: 60, series: seriesX),
                y: Fixtures.makeResult(name: "y", step: 300, series: seriesY)
            )
        )
        guard case .dataError = stepOutcome else {
            Issue.record("Expected mismatched step .dataError, got \(stepOutcome)")
            return
        }

        let windowOutcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(
                x: Fixtures.makeResult(name: "x", from: Fixtures.baseStart, to: Fixtures.baseEnd, series: seriesX),
                y: Fixtures.makeResult(
                    name: "y",
                    from: Fixtures.baseStart.addingTimeInterval(60),
                    to: Fixtures.baseEnd,
                    series: seriesY
                )
            )
        )
        guard case .dataError = windowOutcome else {
            Issue.record("Expected mismatched window .dataError, got \(windowOutcome)")
            return
        }
    }

    @Test("Rejects NaN, Inf, and missing requested aggregations fail-closed")
    func rejectsNonFiniteAndMissingAggregations() {
        let (document, widget) = Fixtures.makeDocument()
        let validX = Fixtures.makeResult(
            name: "x",
            series: [Fixtures.makeSeries(name: "x", labels: ["service": "checkout"], agg: "avg", samples: [(0, 100)])]
        )

        for badValue in [Double.nan, Double.infinity, -Double.infinity] {
            let badY = Fixtures.makeResult(
                name: "y",
                series: [
                    Fixtures.makeSeries(
                        name: "y", labels: ["service": "checkout"], agg: "p99", samples: [(0, badValue)])
                ]
            )
            let outcome = ScatterWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                data: .metricPair(x: validX, y: badY)
            )
            guard case .dataError = outcome else {
                Issue.record("Expected non-finite .dataError for \(badValue), got \(outcome)")
                return
            }
        }

        let missingAggY = Fixtures.makeResult(
            name: "y",
            series: [Fixtures.makeSeries(name: "y", labels: ["service": "checkout"], agg: "avg", samples: [(0, 42)])]
        )
        let missingAggOutcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: validX, y: missingAggY)
        )
        guard case .dataError = missingAggOutcome else {
            Issue.record("Expected missing aggregation .dataError, got \(missingAggOutcome)")
            return
        }
    }

    @Test("Length-prefixed canonical group keys prevent collisions when labels contain commas or equals")
    func lengthPrefixedGroupKeysPreventCollisions() {
        let (document, widget) = Fixtures.makeDocument()
        let labelsA = ["a": "b,c=d"]
        let labelsB = ["a": "b", "c": "d"]

        let xResult = Fixtures.makeResult(
            name: "x",
            series: [
                Fixtures.makeSeries(name: "x", labels: labelsA, agg: "avg", samples: [(0, 10)]),
                Fixtures.makeSeries(name: "x", labels: labelsB, agg: "avg", samples: [(0, 20)]),
            ]
        )
        let yResult = Fixtures.makeResult(
            name: "y",
            series: [
                Fixtures.makeSeries(name: "y", labels: labelsA, agg: "p99", samples: [(0, 100)]),
                Fixtures.makeSeries(name: "y", labels: labelsB, agg: "p99", samples: [(0, 200)]),
            ]
        )

        let outcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: yResult)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected collision-free scatter model, got \(outcome)")
            return
        }
        #expect(model.chartModel.groups.count == 2)
        #expect(Set(model.chartModel.groups.map(\.id)).count == 2)
        #expect(model.chartModel.points.count == 2)
    }

    @Test("Conflicting series units fail closed regardless of input order unless an explicit axis unit override is set")
    func conflictingSeriesUnitsFailClosedOrderIndependently() {
        let (document, widget) = Fixtures.makeDocument(xUnit: nil, yUnit: nil)
        let xResult = Fixtures.makeResult(
            name: "x",
            series: [
                Fixtures.makeSeries(
                    name: "x", unit: "bytes", labels: ["service": "checkout"], agg: "avg", samples: [(0, 100)]),
                Fixtures.makeSeries(
                    name: "x", unit: "bytes", labels: ["service": "payments"], agg: "avg", samples: [(0, 200)]),
            ]
        )
        let checkoutY = Fixtures.makeSeries(
            name: "y", unit: "ms", labels: ["service": "checkout"], agg: "p99", samples: [(0, 40)]
        )
        let paymentsY = Fixtures.makeSeries(
            name: "y", unit: "s", labels: ["service": "payments"], agg: "p99", samples: [(0, 1)]
        )

        let forwardOutcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: Fixtures.makeResult(name: "y", series: [checkoutY, paymentsY]))
        )
        let reverseOutcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: Fixtures.makeResult(name: "y", series: [paymentsY, checkoutY]))
        )
        guard case .dataError = forwardOutcome, case .dataError = reverseOutcome else {
            Issue.record("Expected conflicting series units to fail closed in both orders")
            return
        }
        #expect(forwardOutcome == reverseOutcome)

        let (overrideDocument, overrideWidget) = Fixtures.makeDocument(xUnit: nil, yUnit: "ms")
        let overrideForward = ScatterWidgetPresentationBuilder.build(
            widget: overrideWidget,
            document: overrideDocument,
            data: .metricPair(x: xResult, y: Fixtures.makeResult(name: "y", series: [checkoutY, paymentsY]))
        )
        let overrideReverse = ScatterWidgetPresentationBuilder.build(
            widget: overrideWidget,
            document: overrideDocument,
            data: .metricPair(x: xResult, y: Fixtures.makeResult(name: "y", series: [paymentsY, checkoutY]))
        )
        guard case .loaded(let modelForward) = overrideForward, case .loaded(let modelReverse) = overrideReverse else {
            Issue.record("Expected explicit y_unit override to resolve cleanly")
            return
        }
        #expect(modelForward.chartModel.yUnit == .milliseconds)
        #expect(modelForward == modelReverse)
    }
}
