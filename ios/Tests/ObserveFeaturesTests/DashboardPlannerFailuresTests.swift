// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Planner — Placeholders & Fail-Closed Malformed Documents")
struct DashboardPlannerFailuresTests {
    @Test("Formula, histogram, opaque unknown widget, and note emit expected non-executable states")
    func placeholdersAndNoRequestStates() throws {
        let now = DashboardPlannerTestFixtures.referenceNow
        let formulaStat = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.stat),
            formula: "errors / total * 100",
            aggregation: .sum,
            aggregationOrder: .before
        )
        let histogramWidget = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.histogram),
            metric: "api.latency"
        )
        let unknownWidget = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 2),
            kind: .unsupported(type: "sankey_flow", rawObject: ["type": .string("sankey_flow")])
        )
        let noteWidget = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 3),
            kind: .known(.note),
            markdown: "## Runbook"
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            widgets: [formulaStat, histogramWidget, unknownWidget, noteWidget]
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 1)
        let formulaState = plan.widgetPlan(at: formulaStat.position)?.state
        if case .failed(.invalidFormula) = formulaState {
        } else {
            Issue.record("Expected invalidFormula failure, got \(String(describing: formulaState))")
        }
        let histName: String? =
            switch plan.widgetPlan(at: histogramWidget.position)?.state {
            case .executable(let exec):
                if case .metricDistribution(let req) = exec.primaryRequest { req.name } else { nil }
            default:
                nil
            }
        #expect(histName == "api.latency")
        #expect(
            plan.widgetPlan(at: unknownWidget.position)?.state == .placeholder(.unsupportedWidgetType("sankey_flow")))
        #expect(plan.widgetPlan(at: noteWidget.position)?.state == .noRequest)

        let unknownRecord = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let unknownFixturePlan = DashboardQueryPlanner.compile(document: unknownRecord.document, now: now)
        #expect(
            unknownFixturePlan.allWidgets.contains {
                if case .placeholder(.unsupportedWidgetType) = $0.state { return true }
                return false
            })
    }

    @Test("Malformed widgets fail closed individually without erasing valid sibling widgets")
    func perWidgetErrorIsolationTable() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let validSibling = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            metric: "api.requests",
            aggregation: .sum
        )

        for failureCase in Self.queryAndNumericFailureCases + Self.aggregationAndFilterFailureCases {
            let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
                formulas: ["error_rate": "errors / total"],
                widgets: [failureCase.widget, validSibling]
            )
            let plan = DashboardQueryPlanner.compile(document: document, now: now)
            #expect(
                plan.widgetPlan(at: failureCase.widget.position)?.state == .failed(failureCase.expectedError),
                "Expected \(failureCase.expectedError) for case: \(failureCase.label)"
            )
            #expect(plan.widgetPlan(at: failureCase.widget.position)?.requestKeys.isEmpty == true)
            #expect(DashboardPlannerTestFixtures.metricRequest(from: plan, at: validSibling.position) != nil)
            #expect(plan.requests.count == 1)
        }
    }

    @Test("Corrupt board range and invalid viewer range override fail closed without clamping")
    func invalidBoardAndViewerRangeFailClosed() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let inheriting = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency"
        )
        let explicitRange = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            range: "15m",
            metric: "api.requests"
        )
        let alertWidget = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 2),
            kind: .known(.alertStatus)
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "bad-range",
            refresh: "0s",
            widgets: [inheriting, explicitRange, alertWidget]
        )

        let badBoardPlan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(badBoardPlan.resolvedRange == nil)
        #expect(badBoardPlan.rangeError == .invalidDuration(field: "range", rawValue: "bad-range"))
        #expect(badBoardPlan.refreshInterval == nil)
        #expect(badBoardPlan.refreshError == .invalidDuration(field: "refresh", rawValue: "0s"))
        #expect(
            badBoardPlan.widgetPlan(at: inheriting.position)?.state
                == .failed(.invalidDuration(field: "range", rawValue: "bad-range"))
        )
        #expect(DashboardPlannerTestFixtures.metricRequest(from: badBoardPlan, at: explicitRange.position) != nil)
        #expect(badBoardPlan.requests.contains(.alerts(CanonicalAlertRequest())))

        let validDoc = DashboardPlannerTestFixtures.makeSingleSectionDocument(widgets: [inheriting])
        let reversedPlan = DashboardQueryPlanner.compile(
            document: validDoc,
            viewerState: DashboardViewerState(
                rangeOverride: .absolute(from: now, to: now.addingTimeInterval(-60))
            ),
            now: now
        )
        #expect(reversedPlan.resolvedRange == nil)
        #expect(reversedPlan.requests.isEmpty)
    }

    @Test("Corrupt local document with more than two visible log_stream widgets caps streams at two")
    func logStreamOverflowFailsClosed() {
        let stream1 = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.logStream),
            search: "one"
        )
        let stream2 = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.logStream),
            search: "two"
        )
        let stream3 = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 2),
            kind: .known(.logStream),
            search: "three"
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            widgets: [stream1, stream2, stream3]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.streamRequests.count == 2)
        #expect(
            plan.widgetPlan(at: stream3.position)?.state
                == .failed(.logStreamLimitExceeded(maximum: DashboardQueryPlanner.maxLogStreamWidgets))
        )
    }
}

extension DashboardPlannerFailuresTests {
    private static let pos0 = DashboardPlannerTestFixtures.position(widget: 0)

    private static var queryAndNumericFailureCases: [DashboardPlannerTestFixtures.FailureCase] {
        [
            .init(
                label: "missing named query",
                widget: DashboardWidget(position: pos0, kind: .known(.stat), query: "does_not_exist"),
                expectedError: .missingNamedQuery(name: "does_not_exist")
            ),
            .init(
                label: "query referencing formula",
                widget: DashboardWidget(position: pos0, kind: .known(.stat), query: "error_rate"),
                expectedError: .namedQueryIsFormula(name: "error_rate")
            ),
            .init(
                label: "negative range",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    position: pos0,
                    range: "-10m",
                    metric: "api.latency"
                ),
                expectedError: .invalidDuration(field: "range", rawValue: "-10m")
            ),
            .init(
                label: "zero step",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .timeseries,
                    position: pos0,
                    metric: "api.latency",
                    step: "0s"
                ),
                expectedError: .invalidDuration(field: "step", rawValue: "0s")
            ),
            .init(
                label: "negative top",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .bar,
                    position: pos0,
                    metric: "api.latency",
                    top: -1
                ),
                expectedError: .invalidNumericField(field: "top", reason: "top must be non-negative")
            ),
            .init(
                label: "negative limit",
                widget: DashboardWidget(position: pos0, kind: .known(.issueList), limit: -5),
                expectedError: .invalidNumericField(field: "limit", reason: "limit must be non-negative")
            ),
            .init(
                label: "meter missing denominator",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .meter,
                    position: pos0,
                    metric: "api.latency",
                    of: nil
                ),
                expectedError: .invalidNumericField(
                    field: "of",
                    reason: "meter widget requires a positive denominator in of"
                )
            ),
            .init(
                label: "meter non-finite denominator",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .meter,
                    position: pos0,
                    metric: "api.latency",
                    of: .infinity
                ),
                expectedError: .invalidNumericField(field: "of", reason: "of must be a finite positive number")
            ),
            .init(
                label: "transactions NaN min_ms",
                widget: DashboardWidget(
                    position: pos0,
                    kind: .known(.transactions),
                    minimumDurationMilliseconds: .nan
                ),
                expectedError: .invalidNumericField(
                    field: "min_ms",
                    reason: "min_ms must be a finite non-negative number"
                )
            ),
        ]
    }

    private static var aggregationAndFilterFailureCases: [DashboardPlannerTestFixtures.FailureCase] {
        [
            .init(
                label: "stacked_area percentile agg",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .stackedArea,
                    position: pos0,
                    metric: "api.latency",
                    aggregation: .p99
                ),
                expectedError: .invalidAggregation(
                    reason: "stacked_area does not allow non-additive aggregation 'p99'"
                )
            ),
            .init(
                label: "quantile_band single percentile",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .quantileBand,
                    position: pos0,
                    metric: "api.latency",
                    aggregations: [.p99]
                ),
                expectedError: .invalidAggregation(
                    reason: "quantile_band aggs must include at least two distinct percentiles"
                )
            ),
            .init(
                label: "undeclared variable",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    position: pos0,
                    metric: "api.latency",
                    whereFilters: ["service": "$ghost"]
                ),
                expectedError: .undeclaredVariables(["ghost"])
            ),
            .init(
                label: "conflicting env and environment",
                widget: DashboardWidget(
                    position: pos0,
                    kind: .known(.logVolume),
                    whereFilters: ["env": "prod", "environment": "staging"]
                ),
                expectedError: .invalidFilter(
                    reason: "conflicting 'env' and 'environment' filters: 'prod' and 'staging'"
                )
            ),
            .init(
                label: "blank note markdown",
                widget: DashboardWidget(position: pos0, kind: .known(.note), markdown: "   \n  "),
                expectedError: .invalidWidgetConfiguration(reason: "note widget requires non-empty markdown")
            ),
            .init(
                label: "empty filter key",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    position: pos0,
                    metric: "api.latency",
                    whereFilters: ["   ": "prod"]
                ),
                expectedError: .invalidFilter(reason: "filter key must not be empty")
            ),
            .init(
                label: "duplicate group_by",
                widget: DashboardPlannerTestFixtures.makeMetricWidget(
                    .timeseries,
                    position: pos0,
                    metric: "api.latency",
                    groupBy: ["service", "service"]
                ),
                expectedError: .invalidGroupBy(reason: "duplicate group_by dimension 'service'")
            ),
            .init(
                label: "style on non-meter stat widget",
                widget: DashboardWidget(position: pos0, kind: .known(.stat), metric: "api.latency", style: .radial),
                expectedError: .invalidWidgetConfiguration(reason: "style is only supported on meter widgets")
            ),
            .init(
                label: "stack_mode on timeseries",
                widget: DashboardWidget(
                    position: pos0, kind: .known(.timeseries), metric: "http.requests",
                    aggregation: .rate, stackMode: .percent
                ),
                expectedError: .invalidWidgetConfiguration(
                    reason: "stack_mode is only supported on stacked_area widgets")
            ),
            .init(
                label: "stack_mode on bar",
                widget: DashboardWidget(
                    position: pos0, kind: .known(.bar), metric: "http.requests",
                    aggregation: .sum, stackMode: .percent
                ),
                expectedError: .invalidWidgetConfiguration(
                    reason: "stack_mode is only supported on stacked_area widgets")
            ),
            .init(
                label: "stack_mode percent threshold below 0",
                widget: DashboardWidget(
                    position: pos0, kind: .known(.stackedArea), metric: "http.requests", aggregation: .rate,
                    stackMode: .percent, threshold: DashboardThresholdRule(op: .greaterThanOrEqual, value: -1)
                ),
                expectedError: .invalidNumericField(
                    field: "threshold.value",
                    reason: "threshold value must be between 0 and 100 when stack_mode is percent"
                )
            ),
            .init(
                label: "stack_mode percent threshold above 100",
                widget: DashboardWidget(
                    position: pos0, kind: .known(.stackedArea), metric: "http.requests", aggregation: .rate,
                    stackMode: .percent, threshold: DashboardThresholdRule(op: .lessThanOrEqual, value: 101)
                ),
                expectedError: .invalidNumericField(
                    field: "threshold.value",
                    reason: "threshold value must be between 0 and 100 when stack_mode is percent"
                )
            ),
        ]
    }
}
