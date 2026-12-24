// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Funnel Store Runtime")
struct DashboardFunnelStoreTests {
    private static let now = Date(timeIntervalSince1970: 1_700_003_600)

    private func makeStoreTestDocument(position: DashboardWidgetPosition) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "checkout-conversion",
            title: "Checkout conversion",
            project: "checkout-api",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "cart": DashboardNamedQuery(metric: "m.cart", whereFilters: ["env": "$env"], aggregation: .sum),
                "paid": DashboardNamedQuery(metric: "m.paid", whereFilters: ["env": "$env"], aggregation: .sum),
            ],
            sections: [
                DashboardSection(
                    id: "conversion",
                    title: "Conversion",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: position,
                                    kind: .known(.funnel),
                                    title: "Checkout funnel",
                                    steps: [
                                        DashboardFunnelStep(id: "cart", label: "Cart", query: "cart"),
                                        DashboardFunnelStep(id: "paid", label: "Paid", query: "paid"),
                                    ]
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func configureBatchHandler(
        services: FakeObserveServices,
        valuesProvider: @escaping @Sendable () -> Result<[Double?], ObserveError>
    ) {
        services.metrics.setBatchMetricsHandler { request in
            let values = try valuesProvider().get()
            let formulas: [BatchFormulaResult] = request.formulas.enumerated().compactMap { index, formula in
                guard let value = values[min(index, values.count - 1)] else { return nil }
                return BatchFormulaResult(
                    name: formula.name,
                    output: .scalar,
                    series: [BatchMetricSeries(value: value)]
                )
            }
            return BatchMetricsResult(
                from: Self.now.addingTimeInterval(-3600), to: Self.now, step: 60, formulas: formulas
            )
        }
    }

    @Test("DashboardStore retains valid funnel with refreshError and invalidates on scope change")
    @MainActor
    func storeRetainsValidFunnelWithRefreshErrorAndInvalidatesOnScopeChange() async throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeStoreTestDocument(position: position)
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.now)
        let shouldFail = LockedTestBox(false)
        configureBatchHandler(services: services) {
            shouldFail.withLock { $0 }
                ? .failure(.serverError(statusCode: 500, message: "upstream failure"))
                : .success([100, 40])
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        guard case .executable(let initialState) = store.widgetState(at: position),
            case .loaded(.funnel(let funnelData)) = initialState.loadState
        else {
            Issue.record("Expected loaded funnel data")
            return
        }
        #expect(funnelData.stages.map(\.stageID) == ["cart", "paid"] && funnelData.hasValidRuntimeTelemetry)

        shouldFail.withLock { $0 = true }
        await store.refresh()
        if case .executable(let retainedState) = store.widgetState(at: position) {
            #expect(retainedState.refreshError != nil)
            guard case .loaded(.funnel(let retained)) = retainedState.loadState else {
                Issue.record("Expected valid funnel data retained alongside refreshError")
                return
            }
            #expect(retained.hasValidRuntimeTelemetry)
        }

        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()
        if case .executable(let stagingState) = store.widgetState(at: position), case .loaded = stagingState.loadState {
            Issue.record("Expected last-good prod funnel cache to be invalidated on env=staging change")
        }
    }

    @Test("DashboardStore refuses caching invalid negative funnel telemetry into lastGood")
    @MainActor
    func storeRefusesCachingInvalidNegativeFunnelTelemetry() async throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeStoreTestDocument(position: position)
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.now)
        let shouldFail = LockedTestBox(false)
        configureBatchHandler(services: services) {
            shouldFail.withLock { $0 }
                ? .failure(.serverError(statusCode: 500, message: "upstream failure"))
                : .success([100, -5])
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        shouldFail.withLock { $0 = true }
        await store.refresh()
        if case .executable(let afterNegativeFail) = store.widgetState(at: position) {
            if case .loaded(.funnel(let retained)) = afterNegativeFail.loadState {
                #expect(
                    retained.hasValidRuntimeTelemetry,
                    "Invalid negative funnel data must never be cached as lastGood"
                )
            }
        }
    }

    @Test("DashboardStore transitions to stage-specific dataError when refresh omits a stage formula")
    @MainActor
    func storeTransitionsToDataErrorWhenBatchResponseOmitsStageFormula() async throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeStoreTestDocument(position: position)
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.now)
        let omitSecondStage = LockedTestBox(false)
        configureBatchHandler(services: services) {
            omitSecondStage.withLock { $0 } ? .success([100, nil]) : .success([100, 40])
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        guard case .executable(let initialState) = store.widgetState(at: position),
            case .loaded(.funnel(let initialData)) = initialState.loadState
        else {
            Issue.record("Expected initial loaded funnel data")
            return
        }
        #expect(initialData.hasValidRuntimeTelemetry)

        omitSecondStage.withLock { $0 = true }
        await store.refresh()

        guard case .executable(let missingState) = store.widgetState(at: position),
            case .loaded(let missingPayload) = missingState.loadState,
            case .funnel(let missingData) = missingPayload
        else {
            Issue.record("Expected loaded invalid funnel payload rather than stale cached counts")
            return
        }
        #expect(!missingData.hasValidRuntimeTelemetry)
        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: store.plan?.widgetPlan(at: position),
            data: missingPayload
        )
        guard case .dataError(_, let message) = outcome else {
            Issue.record("Expected .dataError for omitted stage formula, got \(outcome)")
            return
        }
        #expect(message.contains("Paid"))
    }
}
