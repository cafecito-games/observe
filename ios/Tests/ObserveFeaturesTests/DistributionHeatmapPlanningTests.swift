// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Distribution Heatmap — Planning & Presentation")
struct DistributionHeatmapPlanningTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)
    private static let posix = Locale(identifier: "en_US_POSIX")

    @Test("Compiles distribution heatmaps into single deduplicated requests, separate from histograms and steps")
    func planningDeduplicationSeparationAndScopePropagation() throws {
        let pos0 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
        let pos2 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 2)
        let pos3 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 3)
        let posGroup = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 4)

        let plan = DashboardQueryPlanner.compile(
            document: makePlanningDocument(pos0: pos0, pos1: pos1, pos2: pos2, pos3: pos3, posGroup: posGroup),
            now: Self.baseNow
        )
        #expect(plan.requests.count == 4)

        let req0 = try #require(distributionRequest(from: plan, at: pos0))
        let req1 = try #require(distributionRequest(from: plan, at: pos1))
        let req2 = try #require(distributionRequest(from: plan, at: pos2))
        let reqHist = try #require(distributionRequest(from: plan, at: pos3))

        #expect(req0 == req1 && req0.step == 60 && req0.project == "checkout")
        #expect(req0.distributionQuery.whereFilters == ["env": "prod"])
        #expect(plan.dependentsByRequest[.metricDistribution(req0)] == [pos0, pos1])
        #expect(DashboardRequestKey.metricDistribution(req0).serverSupportFeature == .distributionHeatmap)
        #expect(req2.step == 300 && req2 != req0)
        #expect(reqHist.step == nil && reqHist != req0)
        #expect(DashboardRequestKey.metricDistribution(reqHist).serverSupportFeature == .histogram)

        var isLegacyMetric = false
        if case .executable(let groupExec) = plan.widgetPlan(at: posGroup)?.state {
            if case .metric = groupExec.primaryRequest {
                isLegacyMetric = true
            }
        }
        #expect(isLegacyMetric)
    }

    @Test("Planner rejects invalid heatmap_mode placement, step divisibility, formula, agg, and disallowed options")
    func plannerValidationParity() {
        let positions = (0..<7).map { DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: $0) }
        let plan = DashboardQueryPlanner.compile(
            document: makeInvalidDistributionDocument(positions: positions),
            now: Self.baseNow
        )
        #expect(plan.requests.isEmpty)
        for pos in positions {
            guard case .failed = plan.widgetPlan(at: pos)?.state else {
                Issue.record("Expected planning failure at \(pos)")
                continue
            }
        }
    }

    @Test("Presentation builder handles loaded slices, empty state, and step mismatch fail-closed")
    func presentationBuilderStates() throws {
        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = DistributionHeatmapTestFixtures.makeBoard(position: pos, step: "10s", variableDefault: "prod")
        let widget = document.sections[0].rows[0].widgets[0]
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let slicedFixture = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()

        let loadedOutcome = HeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: plan.widgetPlan(at: pos),
            data: .metricDistribution(slicedFixture),
            locale: Self.posix
        )
        guard case .loaded(let presentation) = loadedOutcome, let distModel = presentation.distributionHeatmap else {
            Issue.record("Expected loaded distribution heatmap presentation")
            return
        }
        #expect(presentation.subtitle.contains("distribution") && presentation.subtitle.contains("step 10s"))
        #expect(distModel.boundaries.count == 33 && distModel.intervals.count == 32)
        #expect(distModel.totalObservedSliceCount == 1 && distModel.totalMissingSliceCount == 1)
        #expect(distModel.maxCellCount == 1)

        let emptyOutcome = HeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: plan.widgetPlan(at: pos),
            data: .metricDistribution(try ObserveContractFixtures.emptySlicedMetricDistributionResult()),
            locale: Self.posix
        )
        #expect(
            emptyOutcome == .empty(title: "No distribution data", subtitle: "No matching samples in this time range."))

        let mismatched = MetricDistributionResult(
            name: "latency", from: slicedFixture.from, to: slicedFixture.to,
            stepSeconds: 60, boundaries: slicedFixture.boundaries, series: slicedFixture.series
        )
        let mismatchOutcome = HeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: plan.widgetPlan(at: pos),
            data: .metricDistribution(mismatched),
            locale: Self.posix
        )
        guard case .dataError(let errorTitle, _) = mismatchOutcome else {
            Issue.record("Expected dataError on step mismatch")
            return
        }
        #expect(errorTitle == "Mismatched distribution step")
    }
}

extension DistributionHeatmapPlanningTests {
    private func distributionRequest(
        from plan: DashboardQueryPlan,
        at position: DashboardWidgetPosition
    ) -> CanonicalMetricDistributionRequest? {
        guard case .executable(let execution) = plan.widgetPlan(at: position)?.state,
            case .metricDistribution(let request) = execution.primaryRequest
        else {
            return nil
        }
        return request
    }

    private func makePlanningDocument(
        pos0: DashboardWidgetPosition,
        pos1: DashboardWidgetPosition,
        pos2: DashboardWidgetPosition,
        pos3: DashboardWidgetPosition,
        posGroup: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "dist-plan",
            title: "Distribution Plan",
            project: "checkout",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "lat_q": DashboardNamedQuery(
                    metric: "http.latency",
                    whereFilters: ["env": "$env"],
                    groupBy: ["service"],
                    top: 5,
                    step: "1m"
                )
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Latency",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: pos0, kind: .known(.heatmap), query: "lat_q",
                                    heatmapMode: .distribution
                                ),
                                DashboardWidget(
                                    position: pos1, kind: .known(.heatmap), metric: "http.latency",
                                    whereFilters: ["env": "$env"], groupBy: ["service"], top: 5,
                                    heatmapMode: .distribution, step: "60s"
                                ),
                                DashboardWidget(
                                    position: pos2, kind: .known(.heatmap), query: "lat_q",
                                    heatmapMode: .distribution, step: "5m"
                                ),
                                DashboardWidget(
                                    position: pos3, kind: .known(.histogram), metric: "http.latency",
                                    whereFilters: ["env": "$env"], groupBy: ["service"], top: 5
                                ),
                                DashboardWidget(
                                    position: posGroup, kind: .known(.heatmap), metric: "http.latency",
                                    groupBy: ["service"], aggregation: .p99
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func makeInvalidDistributionDocument(positions: [DashboardWidgetPosition]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "invalid-dist",
            title: "Invalid",
            queries: [
                "agg_q": DashboardNamedQuery(metric: "http.latency", aggregation: .p99, step: "1m"),
                "no_step_q": DashboardNamedQuery(metric: "http.latency"),
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Invalid",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: positions[0], kind: .known(.timeseries), metric: "cpu",
                                    heatmapMode: .distribution
                                ),
                                DashboardWidget(
                                    position: positions[1], kind: .known(.heatmap), query: "no_step_q",
                                    heatmapMode: .distribution
                                ),
                                DashboardWidget(
                                    position: positions[2], kind: .known(.heatmap), metric: "http.latency",
                                    heatmapMode: .distribution, step: "15s"
                                ),
                                DashboardWidget(
                                    position: positions[3], kind: .known(.heatmap), metric: "http.latency",
                                    heatmapMode: .distribution, step: "10.5s"
                                ),
                                DashboardWidget(
                                    position: positions[4], kind: .known(.heatmap), formula: "a + b",
                                    heatmapMode: .distribution, step: "1m"
                                ),
                                DashboardWidget(
                                    position: positions[5], kind: .known(.heatmap), metric: "http.latency",
                                    heatmapMode: .distribution, aggregation: .p99, step: "1m"
                                ),
                                DashboardWidget(
                                    position: positions[6], kind: .known(.heatmap), query: "agg_q",
                                    heatmapMode: .distribution
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }
}

internal enum DistributionHeatmapTestFixtures {
    static func makeBoard(
        position: DashboardWidgetPosition,
        step: String,
        variableDefault: String
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "latency-board",
            title: "Latency",
            project: "checkout",
            range: "1h",
            variables: [
                DashboardVariable(name: "env", values: ["prod", "too-wide"], defaultValue: variableDefault)
            ],
            sections: [
                DashboardSection(
                    id: position.sectionID,
                    title: "Main",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: position,
                                    kind: .known(.heatmap),
                                    title: "Latency Distribution",
                                    metric: "latency",
                                    whereFilters: ["env": "$env"],
                                    heatmapMode: .distribution,
                                    step: step,
                                    unit: "ms"
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }
}
