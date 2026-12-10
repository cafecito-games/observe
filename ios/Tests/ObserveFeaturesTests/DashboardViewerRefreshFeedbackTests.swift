// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("DashboardViewer Stable Refresh Feedback (#326)")
@MainActor
struct DashboardViewerRefreshFeedbackTests {
    @Test("Automatic polling keeps loaded and empty headers pill-free while board header shows refresh")
    func automaticPollingUsesBoardHeaderFeedback() async {
        let env = await DashboardRefreshTestHarness.makePollingEnvironment()
        let firstGate = FakeSuspensionGate()
        env.activeGate.value = firstGate

        env.store.onAppear()
        await firstGate.waitUntilArrivals(atLeast: 2)

        let initialLoaded = DashboardRefreshTestHarness.presentation(env.loadedWidget, in: env.store)
        #expect(initialLoaded.phase == .loading && initialLoaded.isRefreshing)
        #expect(initialLoaded.headerStatus == nil && initialLoaded.accessibilityValue == "Loading")

        env.activeGate.value = nil
        firstGate.releaseAll()
        await env.store.waitForActiveRefresh()

        let idleHeader = DashboardRefreshTestHarness.header(for: env)
        #expect(!idleHeader.isRefreshing && idleHeader.refreshAccessibilityValue.isEmpty)
        #expect(idleHeader.refreshStatusText.hasPrefix("Updated"))

        let pollRequestGate = FakeSuspensionGate()
        env.activeGate.value = pollRequestGate
        env.metricValue.value = 84
        env.clock.advance(by: 15)
        await env.pollGate.waitUntilArrivals(atLeast: 1)
        env.pollGate.releaseNext()
        await pollRequestGate.waitUntilArrivals(atLeast: 2)

        DashboardRefreshTestHarness.assertInFlight(env: env, expectedLastGood: 42)

        env.activeGate.value = nil
        pollRequestGate.releaseAll()
        await env.store.waitForActiveRefresh()

        let postPollHeader = DashboardRefreshTestHarness.header(for: env)
        #expect(!postPollHeader.isRefreshing && postPollHeader.refreshAccessibilityValue.isEmpty)
        #expect(DashboardRefreshTestHarness.presentation(env.loadedWidget, in: env.store).headerStatus == nil)
        env.store.onDisappear()
    }

    @Test("Manual refresh keeps last-good data and pill-free headers while board header shows refresh")
    func manualRefreshUsesBoardHeaderFeedback() async {
        let env = await DashboardRefreshTestHarness.makePollingEnvironment()
        env.store.onAppear()
        await env.store.waitForActiveRefresh()

        let manualGate = FakeSuspensionGate()
        env.activeGate.value = manualGate
        env.metricValue.value = 128
        env.clock.advance(by: 5)
        let manualTask = Task { await env.store.manualRefresh() }
        await manualGate.waitUntilArrivals(atLeast: 2)

        DashboardRefreshTestHarness.assertInFlight(env: env, expectedLastGood: 42)

        env.activeGate.value = nil
        manualGate.releaseAll()
        await manualTask.value

        let afterManual = DashboardRefreshTestHarness.header(for: env)
        #expect(!afterManual.isRefreshing && afterManual.refreshAccessibilityValue.isEmpty)
        let loaded = DashboardRefreshTestHarness.presentation(env.loadedWidget, in: env.store)
        #expect(loaded.headerStatus == nil && !loaded.isRefreshing)
        env.store.onDisappear()
    }

    @Test("Time-range override and variable replan never emit per-widget Refreshing pills")
    func timeRangeAndVariableReplanAvoidRefreshingPills() async {
        let env = await DashboardRefreshTestHarness.makeReplanEnvironment()
        env.store.onAppear()
        await env.store.waitForActiveRefresh()

        let rangeGate = FakeSuspensionGate()
        env.activeGate.value = rangeGate
        env.store.setRangeOverride(.last6Hours)
        await rangeGate.waitUntilArrivals(atLeast: 2)
        DashboardRefreshTestHarness.assertReplanInFlight(env: env)

        env.activeGate.value = nil
        rangeGate.releaseAll()
        await env.store.waitForActiveRefresh()

        let variableGate = FakeSuspensionGate()
        env.activeGate.value = variableGate
        env.store.setSelectedVariable("staging", for: "env")
        await variableGate.waitUntilArrivals(atLeast: 2)
        DashboardRefreshTestHarness.assertReplanInFlight(env: env)

        env.activeGate.value = nil
        variableGate.releaseAll()
        await env.store.waitForActiveRefresh()
        let finalHeader = DashboardRefreshTestHarness.header(store: env.store, document: env.document, clock: env.clock)
        #expect(!finalHeader.isRefreshing && finalHeader.refreshAccessibilityValue.isEmpty)
    }

    @Test("Stale refresh failure and re-enrollment preserve durable Stale status and non-destructive actions")
    func staleFailureAndReenrollmentPreserveDurableStatus() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let nextError = LockedTestBox<ObserveError?>(nil)
        services.metrics.setMetricQueryHandler { request in
            if let error = nextError.value {
                throw error
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 42, at: clock.now)
        }

        let document = DashboardViewerTestSupport.singleStatBoard()
        let widget = document.sections[0].rows[0].widgets[0]
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        nextError.value = .unreachable(message: "Gateway timeout")
        await store.manualRefresh()
        let staleWarning = DashboardRefreshTestHarness.presentation(widget, in: store, hasConcreteRenderer: true)
        if case .staleRefresh(_, let error) = staleWarning.phase {
            #expect(error == .unreachable(message: "Gateway timeout"))
        } else {
            Issue.record("Expected staleRefresh phase after transient refresh failure")
        }
        #expect(staleWarning.headerStatus?.label == "Stale" && staleWarning.headerStatus?.severity == .warning)
        #expect(staleWarning.headerStatus?.showsSpinner == false && staleWarning.canRetry)
        #expect(staleWarning.accessibilityValue.contains("Showing last loaded data"))

        nextError.value = .unauthorized(statusCode: 401, message: "Token revoked")
        await store.manualRefresh()
        let staleCritical = DashboardRefreshTestHarness.presentation(widget, in: store, hasConcreteRenderer: true)
        #expect(staleCritical.headerStatus?.label == "Stale" && staleCritical.headerStatus?.severity == .critical)
        #expect(!staleCritical.canRetry)
    }

    @Test("Overlapping refresh generations never let a superseded generation clear a newer Stale warning")
    func overlappingRefreshGenerationsPreserveNewerWarning() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let olderGate = FakeSuspensionGate()
        let newerGate = FakeSuspensionGate()
        let callIndex = LockedTestBox<Int>(0)

        services.metrics.setMetricQueryHandler { request in
            let currentCall = callIndex.value
            callIndex.value = currentCall + 1
            if currentCall == 1 {
                try await olderGate.wait()
            } else if currentCall == 2 {
                try await newerGate.wait()
                throw ObserveError.serverError(statusCode: 503, message: "Backend unavailable")
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 42, at: clock.now)
        }

        let document = DashboardViewerTestSupport.singleStatBoard()
        let widget = document.sections[0].rows[0].widgets[0]
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        let olderRefresh = Task { await store.manualRefresh() }
        await olderGate.waitUntilArrivals(atLeast: 1)

        let newerRefresh = Task { await store.manualRefresh() }
        await newerGate.waitUntilArrivals(atLeast: 1)

        newerGate.releaseAll()
        await newerRefresh.value
        olderGate.releaseAll()
        await olderRefresh.value

        let afterOverlap = DashboardRefreshTestHarness.presentation(widget, in: store, hasConcreteRenderer: true)
        #expect(afterOverlap.headerStatus?.label == "Stale")
        #expect(afterOverlap.headerStatus?.severity == .warning && afterOverlap.canRetry)
    }
}

@MainActor
internal enum DashboardRefreshTestHarness {
    struct PollingEnvironment {
        let store: DashboardStore
        let document: DashboardDocument
        let loadedWidget: DashboardWidget
        let emptyWidget: DashboardWidget
        let clock: DashboardTestClock
        let pollGate: FakeSuspensionGate
        let activeGate: LockedTestBox<FakeSuspensionGate?>
        let metricValue: LockedTestBox<Double>
    }

    struct ReplanEnvironment {
        let store: DashboardStore
        let document: DashboardDocument
        let metricWidget: DashboardWidget
        let alertWidget: DashboardWidget
        let clock: DashboardTestClock
        let activeGate: LockedTestBox<FakeSuspensionGate?>
    }

    static func makePollingEnvironment() async -> PollingEnvironment {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let pollGate = FakeSuspensionGate()
        let activeGate = LockedTestBox<FakeSuspensionGate?>(nil)
        let metricValue = LockedTestBox<Double>(42)
        configurePollingMetricHandler(services: services, clock: clock, activeGate: activeGate, value: metricValue)

        let loaded = DashboardViewerTestSupport.statWidget(
            section: "overview", row: 0, index: 0, title: "p99 checkout", metric: "api.latency"
        )
        let empty = DashboardViewerTestSupport.statWidget(
            section: "overview", row: 0, index: 1, title: "Empty metric", metric: "empty.metric"
        )
        let board = makeBoard(id: "polling-board", title: "Polling board", variables: [], widgets: [loaded, empty])
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: board, updatedAt: clock.now)
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(
            records: [record], services: services, now: clock.now
        )
        let store = DashboardStore(
            boardID: DashboardCatalogID(source: .published, stableID: board.dashboard),
            catalogStore: catalog,
            services: services.container,
            refreshPolicy: .normal,
            now: { clock.now },
            sleep: { _ in try await pollGate.wait() }
        )
        return PollingEnvironment(
            store: store, document: board, loadedWidget: loaded, emptyWidget: empty,
            clock: clock, pollGate: pollGate, activeGate: activeGate, metricValue: metricValue
        )
    }

    static func makeReplanEnvironment() async -> ReplanEnvironment {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let activeGate = LockedTestBox<FakeSuspensionGate?>(nil)
        configureReplanHandlers(services: services, clock: clock, activeGate: activeGate)

        let metricWidget = DashboardViewerTestSupport.statWidget(
            section: "overview", row: 0, index: 0, title: "Checkout latency", metric: "api.latency",
            whereFilters: ["env": "$env"]
        )
        let alertWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1),
            kind: .known(.alertList),
            title: "Active alerts"
        )
        let board = makeBoard(
            id: "replan-board",
            title: "Replan board",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            widgets: [metricWidget, alertWidget]
        )
        let store = await DashboardViewerTestSupport.makeStore(document: board, services: services, clock: clock)
        return ReplanEnvironment(
            store: store, document: board, metricWidget: metricWidget, alertWidget: alertWidget,
            clock: clock, activeGate: activeGate
        )
    }

    static func assertInFlight(env: PollingEnvironment, expectedLastGood: Double) {
        let headerPres = header(for: env)
        #expect(headerPres.isRefreshing && headerPres.refreshStatusText == "Refreshing…")
        #expect(headerPres.refreshAccessibilityValue == "Refreshing")

        let loadedPres = presentation(env.loadedWidget, in: env.store)
        #expect(loadedPres.isRefreshing && loadedPres.headerStatus == nil)
        #expect(loadedPres.accessibilityValue == "Loaded, refreshing")
        if case .loaded(.metric(let primary, _)) = loadedPres.phase {
            #expect(primary.series.first?.points.last?.value(for: .avg) == expectedLastGood)
        } else {
            Issue.record("Expected loaded last-good metric payload to remain visible during refresh")
        }

        let emptyPres = presentation(env.emptyWidget, in: env.store)
        #expect(emptyPres.isRefreshing && emptyPres.headerStatus == nil)
        #expect(emptyPres.accessibilityValue == "No data, refreshing")
        if case .empty = emptyPres.phase {
        } else {
            Issue.record("Expected empty payload to remain visible during refresh")
        }
    }

    static func assertReplanInFlight(env: ReplanEnvironment) {
        let headerPres = header(store: env.store, document: env.document, clock: env.clock)
        #expect(headerPres.isRefreshing && headerPres.refreshAccessibilityValue == "Refreshing")
        #expect(presentation(env.metricWidget, in: env.store).headerStatus == nil)

        let alertPres = presentation(env.alertWidget, in: env.store, hasConcreteRenderer: true)
        #expect(alertPres.isRefreshing && alertPres.headerStatus == nil)
        if case .loaded = alertPres.phase {
        } else {
            Issue.record("Expected alert widget to preserve last-good data during replan")
        }
    }

    static func header(for env: PollingEnvironment) -> DashboardHeaderPresentation {
        header(store: env.store, document: env.document, clock: env.clock)
    }

    static func header(
        store: DashboardStore,
        document: DashboardDocument,
        clock: DashboardTestClock
    ) -> DashboardHeaderPresentation {
        DashboardHeaderPresentation.make(
            store: store, document: document, widthMode: .regular, hasGlanceAction: true, referenceDate: clock.now
        )
    }

    static func presentation(
        _ widget: DashboardWidget,
        in store: DashboardStore,
        hasConcreteRenderer: Bool = false
    ) -> DashboardWidgetCardPresentation {
        DashboardWidgetCardPresentation.make(
            widget: widget, runtimeState: store.widgetState(at: widget.position),
            hasConcreteRenderer: hasConcreteRenderer
        )
    }

    private static func makeBoard(
        id: String, title: String, variables: [DashboardVariable], widgets: [DashboardWidget]
    ) -> DashboardDocument {
        let section = DashboardSection(
            id: "overview", title: "Overview", rows: [DashboardRow(height: .compact, widgets: widgets)]
        )
        return DashboardDocument(
            dashboard: id, title: title, range: "1h", refresh: "15s", variables: variables, sections: [section]
        )
    }

    private static func configurePollingMetricHandler(
        services: FakeObserveServices, clock: DashboardTestClock,
        activeGate: LockedTestBox<FakeSuspensionGate?>, value: LockedTestBox<Double>
    ) {
        services.metrics.setMetricQueryHandler { request in
            if let gate = activeGate.value { try await gate.wait() }
            if request.name == "empty.metric" {
                return MetricQueryResult(
                    name: request.name, from: clock.now.addingTimeInterval(-3_600), to: clock.now, step: 60, series: []
                )
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: value.value, at: clock.now)
        }
    }

    private static func configureReplanHandlers(
        services: FakeObserveServices, clock: DashboardTestClock, activeGate: LockedTestBox<FakeSuspensionGate?>
    ) {
        services.metrics.setMetricQueryHandler { request in
            if let gate = activeGate.value { try await gate.wait() }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 55, at: clock.now)
        }
        services.alerts.setHandler { _ in
            if let gate = activeGate.value { try await gate.wait() }
            let alert = AlertState(
                ruleID: "checkout/latency", status: .firing, severity: .critical,
                since: clock.now, lastEvaluatedAt: clock.now, lastValue: 99, lastMessage: "High latency"
            )
            return AlertsSnapshot(states: [alert], history: [])
        }
    }
}
