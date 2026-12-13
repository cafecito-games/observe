// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Stat Target & Historical Offset Planning and Store Runtime")
struct DashboardStatTargetAndTrendPlanningTests {
    private typealias Fixtures = DashboardPlannerTestFixtures

    @Test("Plans shifted baseline requests for metric stats and deduplicates identical baselines")
    func plansShiftedMetricBaselines() {
        let posMetric1 = Fixtures.position(row: 0, widget: 0)
        let posMetric2 = Fixtures.position(row: 0, widget: 1)

        let doc = Fixtures.makeSingleSectionDocument(
            project: "checkout-api",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod"], defaultValue: "prod")],
            widgets: [
                Fixtures.makeMetricWidget(
                    .stat,
                    position: posMetric1,
                    metric: "users.signups",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum,
                    compareOffset: "24h",
                    compareDisplay: .both,
                    trendPolarity: .higherIsBetter,
                    target: 100
                ),
                Fixtures.makeMetricWidget(
                    .stat,
                    position: posMetric2,
                    metric: "users.signups",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum,
                    compareOffset: "24h"
                ),
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: doc,
            viewerState: DashboardViewerState(selectedVariables: ["env": "prod"]),
            now: Fixtures.referenceNow
        )

        guard case .executable(let exec1) = plan.widgetPlan(at: posMetric1)?.state,
            case .executable(let exec2) = plan.widgetPlan(at: posMetric2)?.state,
            case .metric(let primaryMetric) = exec1.primaryRequest,
            case .metric(let baselineMetric) = exec1.previousWindowRequest
        else {
            Issue.record("Expected executable metric stat plans with shifted baseline")
            return
        }
        #expect(
            exec1.primaryRequest == exec2.primaryRequest && exec1.previousWindowRequest == exec2.previousWindowRequest)
        #expect(baselineMetric.window == primaryMetric.window.shifted(by: -86_400))
        #expect(
            baselineMetric.project == primaryMetric.project && baselineMetric.whereFilters == primaryMetric.whereFilters
        )
        #expect(baselineMetric.aggregations == primaryMetric.aggregations && baselineMetric.step == primaryMetric.step)
        #expect(plan.requests.filter { $0 == DashboardRequestKey.metric(baselineMetric) }.count == 1)
    }

    @Test("Plans shifted baseline requests for log-backed stat widgets")
    func plansShiftedLogBaseline() {
        let posLog = Fixtures.position(row: 0, widget: 0)
        let doc = Fixtures.makeSingleSectionDocument(
            project: "checkout-api",
            range: "1h",
            queries: ["app_logs": DashboardNamedQuery(source: .logs, levels: [.error])],
            widgets: [
                DashboardWidget(position: posLog, kind: .known(.stat), query: "app_logs", compareOffset: "168h")
            ]
        )
        let plan = DashboardQueryPlanner.compile(document: doc, now: Fixtures.referenceNow)
        guard case .executable(let logExec) = plan.widgetPlan(at: posLog)?.state,
            case .log(let primaryLog) = logExec.primaryRequest,
            case .log(let baselineLog) = logExec.previousWindowRequest
        else {
            Issue.record("Expected executable log stat plan with 168h shifted baseline")
            return
        }
        #expect(baselineLog.window == primaryLog.window.shifted(by: -604_800))
        #expect(baselineLog.levels == primaryLog.levels && baselineLog.project == primaryLog.project)
    }

    @Test("Plans shifted scalar baseline batch for coalesced formula stat widgets")
    func plansShiftedFormulaBaselineWithCoalescedPrimaryBatch() {
        let posFormula1 = Fixtures.position(row: 0, widget: 0)
        let posFormula2 = Fixtures.position(row: 0, widget: 1)
        let doc = Fixtures.makeSingleSectionDocument(
            project: "checkout-api",
            range: "1h",
            queries: [
                "errors": DashboardNamedQuery(source: .metrics, metric: "http.errors", aggregation: .sum),
                "total": DashboardNamedQuery(source: .metrics, metric: "http.requests", aggregation: .sum),
            ],
            widgets: [
                DashboardWidget(
                    position: posFormula1,
                    kind: .known(.stat),
                    formula: "errors / total * 100",
                    aggregation: .avg,
                    compareOffset: "24h",
                    sparkline: true
                ),
                DashboardWidget(
                    position: posFormula2,
                    kind: .known(.stat),
                    formula: "errors / total",
                    aggregation: .avg
                ),
            ]
        )
        let plan = DashboardQueryPlanner.compile(document: doc, now: Fixtures.referenceNow)
        guard case .executable(let exec1) = plan.widgetPlan(at: posFormula1)?.state,
            case .executable(let exec2) = plan.widgetPlan(at: posFormula2)?.state,
            case .metricBatch(let coalescedPrimary) = exec1.primaryRequest,
            case .metricBatch(let shiftedBaseline) = exec1.previousWindowRequest,
            let comparisonName = exec1.formulaTarget?.comparisonFormulaName
        else {
            Issue.record("Expected coalesced formula primary batch and shifted comparison batch")
            return
        }
        #expect(exec1.primaryRequest == exec2.primaryRequest)
        #expect(shiftedBaseline.window == coalescedPrimary.window.shifted(by: -86_400))
        #expect(shiftedBaseline.formulas.count == 1)
        #expect(shiftedBaseline.formulas[0].name == comparisonName)
        #expect(shiftedBaseline.formulas[0].output == .scalar && shiftedBaseline.formulas[0].compare == nil)
    }

    @Test("Planner fails closed on invalid stat options, non-stat usage, and underflowing historical offsets")
    func plannerValidationAndUnderflowFailures() {
        let invalidWidgets: [DashboardWidget] = [
            Fixtures.makeMetricWidget(.stat, compare: .previousWindow, compareOffset: "24h"),
            Fixtures.makeMetricWidget(.stat, compareOffset: "1d"),
            Fixtures.makeMetricWidget(.stat, compareOffset: "0s"),
            Fixtures.makeMetricWidget(.stat, compareOffset: "-1h"),
            Fixtures.makeMetricWidget(.stat, compareDisplay: .relative),
            Fixtures.makeMetricWidget(.stat, trendPolarity: .lowerIsBetter),
            Fixtures.makeMetricWidget(.stat, target: 0),
            Fixtures.makeMetricWidget(.stat, target: -10),
            Fixtures.makeMetricWidget(.bar, compare: .previousWindow),
            Fixtures.makeMetricWidget(.timeseries, compareOffset: "24h"),
            Fixtures.makeMetricWidget(.bar, compareOffset: "24h"),
            Fixtures.makeMetricWidget(.meter, target: 50, of: 100),
        ]
        for widget in invalidWidgets {
            let plan = DashboardQueryPlanner.compile(
                document: Fixtures.makeSingleSectionDocument(widgets: [widget]),
                now: Fixtures.referenceNow
            )
            if case .failed = plan.widgetPlan(at: widget.position)?.state {
            } else {
                Issue.record("Expected planning failure for widget \(widget.rawType)")
            }
        }

        let underflowWidget = Fixtures.makeMetricWidget(.stat, compareOffset: "24h")
        let underflowPlan = DashboardQueryPlanner.compile(
            document: Fixtures.makeSingleSectionDocument(range: "1h", widgets: [underflowWidget]),
            now: Date(timeIntervalSince1970: 7_200)
        )
        if case .failed(.invalidTimeRange) = underflowPlan.widgetPlan(at: underflowWidget.position)?.state {
        } else {
            Issue.record("Expected invalidTimeRange for underflowing compare_offset")
        }
    }

    @MainActor
    @Test("DashboardStore projects shifted formula baselines and invalidates lastGoodWidgets on offset change")
    func storeFormulaProjectionAndCacheInvalidation() async {
        let baseNow = DashboardRuntimeTestFixtures.baseNow
        let services = makeComparisonFakeServices(baseNow: baseNow)
        let metricPos = DashboardStoreTestBoards.pos("s1", 0, 0)
        let formulaPos = DashboardStoreTestBoards.pos("s1", 0, 1)
        let board24h = makeComparisonBoard(offset: "24h", compare: nil, metricPos: metricPos, formulaPos: formulaPos)
        let board168h = makeComparisonBoard(offset: "168h", compare: nil, metricPos: metricPos, formulaPos: formulaPos)

        let sleeper = DashboardSleepController()
        let store = await DashboardStoreTestBoards.makeStore(for: board24h, services: services, sleeper: sleeper)
        await store.refresh()

        if case .loaded(.formula(let formulaData)) = store.widgetState(at: formulaPos)?.loadState {
            #expect(formulaData.primary.series.first?.value == 1.0)
            #expect(formulaData.comparisonBaseline?.series.first?.value == 2.5)
        } else {
            Issue.record("Expected loaded formula widget data with shifted comparisonBaseline")
        }

        let offlineError = ObserveError.serverError(statusCode: 503, message: "offline")
        services.metrics.setMetricQueryHandler { _ in throw offlineError }
        services.metrics.setBatchMetricsHandler { _ in throw offlineError }
        let summaryV2 = DashboardStoreTestBoards.makeRevisionSummary(
            name: "cmp-board", title: "Comparison Board", revision: 2
        )
        let recordV2 = DashboardRuntimeTestFixtures.makePublishedRecord(
            document: board168h, revision: 2, updatedAt: baseNow.addingTimeInterval(60)
        )
        services.dashboards.setListResponse(.success([summaryV2]))
        services.dashboards.setRecordHandler { _ in recordV2 }
        await store.refreshCatalogAndSync()
        await store.refresh()
        if case .failed = store.widgetState(at: metricPos)?.loadState {
        } else {
            Issue.record("Expected lastGoodWidgets invalidation when compare_offset changes from 24h to 168h")
        }
    }

    @MainActor
    @Test("Semantic signatures distinguish historical offsets and previous_window in relative and absolute modes")
    func semanticSignaturesDistinguishOffsets() async {
        let baseNow = DashboardRuntimeTestFixtures.baseNow
        let metricPos = DashboardStoreTestBoards.pos("s1", 0, 0)
        let formulaPos = DashboardStoreTestBoards.pos("s1", 0, 1)
        let board24h = makeComparisonBoard(offset: "24h", compare: nil, metricPos: metricPos, formulaPos: formulaPos)
        let board168h = makeComparisonBoard(offset: "168h", compare: nil, metricPos: metricPos, formulaPos: formulaPos)
        let boardPrev = makeComparisonBoard(
            offset: nil,
            compare: .previousWindow,
            metricPos: metricPos,
            formulaPos: formulaPos
        )
        let store = await DashboardStoreTestBoards.makeStore(for: board24h, services: FakeObserveServices())

        let sig24 = extractSignature(
            store: store, board: board24h, pos: metricPos, state: DashboardViewerState(), now: baseNow
        )
        let sig168 = extractSignature(
            store: store, board: board168h, pos: metricPos, state: DashboardViewerState(), now: baseNow
        )
        let sigPrev = extractSignature(
            store: store, board: boardPrev, pos: metricPos, state: DashboardViewerState(), now: baseNow
        )
        #expect(sig24 != nil && sig168 != nil && sigPrev != nil)
        #expect(sig24 != sig168 && sig24 != sigPrev && sig168 != sigPrev)

        let absState = DashboardViewerState(
            rangeOverride: .absolute(from: baseNow.addingTimeInterval(-3_600), to: baseNow)
        )
        let absSig24 = extractSignature(store: store, board: board24h, pos: metricPos, state: absState, now: baseNow)
        let absSig168 = extractSignature(store: store, board: board168h, pos: metricPos, state: absState, now: baseNow)
        #expect(absSig24 != nil && absSig168 != nil && absSig24 != absSig168)
    }
}

extension DashboardStatTargetAndTrendPlanningTests {
    @MainActor
    private func extractSignature(
        store: DashboardStore,
        board: DashboardDocument,
        pos: DashboardWidgetPosition,
        state: DashboardViewerState,
        now: Date
    ) -> DashboardStore.WidgetSemanticSignature? {
        let plan = DashboardQueryPlanner.compile(document: board, viewerState: state, now: now)
        guard let widgetPlan = plan.widgetPlan(at: pos), case .executable(let exec) = widgetPlan.state else {
            return nil
        }
        return store.makeWidgetSignature(widgetPlan: widgetPlan, execution: exec, in: plan)
    }

    private func makeComparisonFakeServices(baseNow: Date) -> FakeObserveServices {
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            let params = query.timeRange.queryParameters(now: baseNow)
            let isBaseline = params.to < baseNow.addingTimeInterval(-60)
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: isBaseline ? 60 : 80)
        }
        services.metrics.setBatchMetricsHandler { request in
            let params = request.timeRange.queryParameters(now: baseNow)
            let isBaseline = params.to < baseNow.addingTimeInterval(-60)
            let formulaName = request.formulas.first?.name ?? "formula_1"
            return BatchMetricsResult(
                from: params.from,
                to: params.to,
                step: request.step ?? 60,
                formulas: [
                    BatchFormulaResult(
                        name: formulaName,
                        output: .scalar,
                        series: [BatchMetricSeries(labels: [:], value: isBaseline ? 2.5 : 1.0)]
                    )
                ]
            )
        }
        return services
    }

    private func makeComparisonBoard(
        offset: String?,
        compare: DashboardCompareMode?,
        metricPos: DashboardWidgetPosition,
        formulaPos: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "cmp-board",
            title: "Comparison Board",
            project: "checkout-api",
            range: "1h",
            queries: [
                "errors": DashboardNamedQuery(source: .metrics, metric: "http.errors", aggregation: .sum),
                "total": DashboardNamedQuery(source: .metrics, metric: "http.requests", aggregation: .sum),
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "S1",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: metricPos,
                                    kind: .known(.stat),
                                    metric: "users.signups",
                                    aggregation: .sum,
                                    compare: compare,
                                    compareOffset: offset,
                                    target: 100
                                ),
                                DashboardWidget(
                                    position: formulaPos,
                                    kind: .known(.stat),
                                    formula: "errors / total * 100",
                                    aggregation: .avg,
                                    compare: compare,
                                    compareOffset: offset
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }
}
