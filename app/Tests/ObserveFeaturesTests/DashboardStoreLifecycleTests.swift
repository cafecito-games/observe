// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("DashboardStore — Cadence, Visibility, Scene Phase, Generations, and Glance Hooks")
@MainActor
struct DashboardStoreLifecycleTests {
    @Test("Visibility, backgrounding, repeated appear/foreground, and periodic cadence obey single-loop contract")
    func enforcesVisibilitySceneLifecycleAndSinglePollingLoop() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, at: clock.now)
        }

        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "cadence",
            refresh: "30s",
            rows: [[DashboardWidget(position: DashboardStoreTestBoards.pos(), kind: .known(.stat), metric: "cpu")]]
        )
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            clock: clock,
            sleeper: sleeper
        )

        store.onAppear()
        store.onAppear()
        await sleeper.waitUntilSleeps(atLeast: 1)
        #expect(services.metrics.fetchMetricsCallCount == 1)
        #expect(sleeper.durations == [.seconds(30)])

        store.handleScenePhaseChange(.active)
        store.setAppActive(true)
        await Task.yield()
        #expect(services.metrics.fetchMetricsCallCount == 1)

        clock.advance(by: 30)
        sleeper.releaseNext()
        await sleeper.waitUntilSleeps(atLeast: 2)
        #expect(services.metrics.fetchMetricsCallCount == 2)

        store.handleScenePhaseChange(.background)
        #expect(!store.isPollingActive)
        sleeper.releaseAll()
        await Task.yield()
        #expect(services.metrics.fetchMetricsCallCount == 2)

        clock.advance(by: 60)
        store.handleScenePhaseChange(.active)
        await sleeper.waitUntilSleeps(atLeast: 3)
        #expect(services.metrics.fetchMetricsCallCount == 3)

        store.onDisappear()
        store.handleScenePhaseChange(.background)
        store.handleScenePhaseChange(.active)
        await Task.yield()
        #expect(!store.isPollingActive)
        #expect(services.metrics.fetchMetricsCallCount == 3)
    }

    @Test("Refresh policy hook slows cadence for Glance dim without duplicating polling loop")
    func refreshPolicyAdjustsCadenceWithoutDuplicatingLoop() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, at: clock.now)
        }

        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "glance-cadence",
            refresh: "30s",
            rows: [[DashboardWidget(position: DashboardStoreTestBoards.pos(), kind: .known(.stat), metric: "cpu")]]
        )
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            clock: clock,
            sleeper: sleeper
        )

        store.onAppear()
        await sleeper.waitUntilSleeps(atLeast: 1)
        #expect(sleeper.durations == [.seconds(30)])

        store.setRefreshPolicy(.glanceDimmed(minimumInterval: 120, multiplier: 4))
        await sleeper.waitUntilSleeps(atLeast: 2)
        #expect(store.effectiveRefreshInterval == 120)
        #expect(sleeper.durations == [.seconds(30), .seconds(120)])
        #expect(services.metrics.fetchMetricsCallCount == 1)

        clock.advance(by: 120)
        sleeper.releaseNext()
        await sleeper.waitUntilSleeps(atLeast: 3)
        #expect(services.metrics.fetchMetricsCallCount == 2)

        store.setRefreshPolicy(.manualOnly)
        #expect(!store.isPollingActive)
        #expect(store.effectiveRefreshInterval == nil)
        store.onDisappear()
    }

    @Test("Stale completions from older variable, section, or board generations are rejected")
    func rejectsStaleCompletionsAcrossControlAndBoardChanges() async {
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        let prodGate = FakeSuspensionGate()
        services.metrics.setMetricQueryHandler { query in
            if query.whereFilters["env"] == "prod" {
                try await prodGate.wait()
                return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 111)
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 222)
        }

        let pos = DashboardStoreTestBoards.pos()
        let boardA = DashboardStoreTestBoards.singleSectionBoard(
            id: "board-a",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            rows: [[DashboardWidget(position: pos, kind: .known(.stat), metric: "err", whereFilters: ["env": "$env"])]]
        )
        let boardB = DashboardStoreTestBoards.singleSectionBoard(
            id: "board-b",
            rows: [[DashboardWidget(position: pos, kind: .known(.stat), metric: "other.metric")]]
        )
        let records = [
            DashboardRuntimeTestFixtures.makePublishedRecord(document: boardA),
            DashboardRuntimeTestFixtures.makePublishedRecord(document: boardB),
        ]
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(records: records, services: services)
        let store = DashboardStoreTestBoards.makeStore(
            boardID: DashboardCatalogID(source: .published, stableID: "board-a"),
            catalog: catalog,
            services: services,
            sleeper: sleeper
        )

        store.onAppear()
        await prodGate.waitUntilArrivals(atLeast: 1)

        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()

        prodGate.releaseAll()
        await Task.yield()
        let firstValue = DashboardStoreTestBoards.metricValue(in: store, at: pos)?
            .primary.series.first?.points.first?.value(for: .avg)
        #expect(firstValue == 222)

        store.setSectionExpanded(false, for: "s1")
        await store.waitForActiveRefresh()
        #expect(store.widgetState(at: pos) == .collapsed)

        store.switchBoard(to: DashboardCatalogID(source: .published, stableID: "board-b"))
        await store.waitForActiveRefresh()
        #expect(store.activeDocument?.dashboard == "board-b")
        #expect(DashboardStoreTestBoards.metricValue(in: store, at: pos)?.primary.name == "other.metric")
        store.onDisappear()
    }

    @Test("Glance section visibility filter cancels hidden sections and restores user expansion on exit")
    func glanceSectionFilterOverridesAndRestoresExpansion() async {
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { DashboardRuntimeTestFixtures.makeMetricResult(name: $0.name) }

        let pos1 = DashboardStoreTestBoards.pos("s1", 0, 0)
        let pos2 = DashboardStoreTestBoards.pos("s2", 0, 0)
        let document = DashboardDocument(
            dashboard: "glance-sections",
            title: "Glance",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Primary",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [DashboardWidget(position: pos1, kind: .known(.stat), metric: "m.one")]
                        )
                    ]
                ),
                DashboardSection(
                    id: "s2",
                    title: "Secondary",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [DashboardWidget(position: pos2, kind: .known(.stat), metric: "m.two")]
                        )
                    ]
                ),
            ]
        )

        let store = await DashboardStoreTestBoards.makeStore(for: document, services: services, sleeper: sleeper)
        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(store.widgetState(at: pos2)?.loadState?.isLoaded == true)

        store.setGlanceVisibleSectionIDs(["s1"])
        await store.waitForActiveRefresh()
        #expect(store.widgetState(at: pos1)?.loadState?.isLoaded == true)
        #expect(store.widgetState(at: pos2) == .collapsed)

        store.setGlanceVisibleSectionIDs(nil)
        await store.waitForActiveRefresh()
        #expect(store.widgetState(at: pos2)?.loadState?.isLoaded == true)
        store.onDisappear()
    }
}
