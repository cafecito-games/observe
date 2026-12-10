// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("DashboardGlance — Brightness Restore Paths, Duplicate Guards, and Scene Lifecycle")
@MainActor
struct DashboardGlanceRestoreAndSceneTests {
    @Test("Exit reasons, duplicate exits, and duplicate entry restore brightness exactly once")
    func explicitExitReasonsAndDuplicateEntryIdempotency() async {
        let exitReasons: [DashboardGlanceExitReason] = [
            .userClose,
            .keyboardEscape,
            .backgroundTap,
            .viewTeardown,
            .compactWidthTransition,
            .error,
        ]

        for reason in exitReasons {
            let services = FakeObserveServices()
            let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0))
            let brightness = FakeDashboardBrightnessController(initialBrightness: 0.9)
            let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
                glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
            )
            let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
            let controller = DashboardGlanceController(
                brightnessController: brightness,
                clock: { clock.now() },
                timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
            )

            #expect(controller.enter(store: store, widthMode: .regular))
            #expect(!controller.enter(store: store, widthMode: .regular))
            #expect(brightness.readCount == 1)
            #expect(brightness.brightness < 0.9)

            controller.exit(reason: reason)
            controller.exit(reason: .viewTeardown)

            #expect(brightness.brightness == 0.9)
            #expect(brightness.restoreWriteCount(matching: 0.9) == 1)
            #expect(controller.lastExitReason == reason)
        }
    }

    @Test("Board switch and server session disposal restore brightness exactly once")
    func boardSwitchAndServerSwitchRestoreBrightness() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0))
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )

        // Board switch path
        let boardBrightness = FakeDashboardBrightnessController(initialBrightness: 0.85)
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let boardController = DashboardGlanceController(
            brightnessController: boardBrightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )
        #expect(boardController.enter(store: store, widthMode: .regular))
        #expect(boardBrightness.brightness < 0.85)

        store.switchBoard(to: .builtInOnCall)
        #expect(!boardController.isPresented)
        #expect(boardController.lastExitReason == .boardSwitch)
        #expect(boardBrightness.brightness == 0.85)
        #expect(boardBrightness.restoreWriteCount(matching: 0.85) == 1)

        // Server switch / session disposal path
        let serverBrightness = FakeDashboardBrightnessController(initialBrightness: 0.75)
        let localRepo = InMemoryLocalDashboardRepository()
        _ = try? localRepo.upsertDashboard(
            serverProfileID: "server-1",
            stableID: board.dashboard,
            rawJSON: board.rawJSON,
            isBuiltInOverride: false,
            now: clock.now()
        )
        let serverController = DashboardGlanceController(
            brightnessController: serverBrightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )
        let session = DashboardSessionController(
            serverProfileID: "server-1",
            services: services.container,
            openLocalRepository: { localRepo },
            glanceController: serverController
        )
        await session.loadCatalogIfNeeded()
        let boardStore = session.boardStore(for: DashboardCatalogID(source: .local, stableID: board.dashboard))

        #expect(serverController.enter(store: boardStore, widthMode: .regular))
        #expect(serverBrightness.brightness < 0.75)

        session.dispose()
        #expect(!serverController.isPresented)
        #expect(serverController.lastExitReason == .serverSwitch)
        #expect(serverBrightness.brightness == 0.75)
        #expect(serverBrightness.restoreWriteCount(matching: 0.75) == 1)
    }

    @Test("Background cancels polling/streams and restores brightness; foreground refreshes with dim policy")
    func backgroundSuspendsAndForegroundRefreshesWithDimReevaluation() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 21, minute: 45))
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.8)
        let glanceSleep = ControlledGlanceSleep()
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            refresh: "30s",
            glance: DashboardGlanceConfig(sections: ["overview", "detail"], dimAfter: "22:00"),
            includeLogStreamInDetail: true
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        let controller = DashboardGlanceController(
            brightnessController: brightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone },
            sleep: { try await glanceSleep.sleep($0) }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()
        await glanceSleep.waitUntilScheduled(count: 1)

        // Underlying viewer disappearing underneath cover must not kill Glance polling.
        store.onDisappear()
        #expect(store.isVisible)
        #expect(store.isPollingActive)

        controller.handleScenePhaseChange(.inactive)
        controller.handleScenePhaseChange(.background)
        #expect(controller.phase == .backgrounded)
        #expect(!store.isPollingActive)
        #expect(store.activeLogStreamKeys.isEmpty)
        #expect(glanceSleep.activeWaiterCount == 0)

        services.metrics.resetRecordedCalls()
        clock.set(DashboardGlanceTestFixtures.makeUTCDate(day: 16, hour: 0, minute: 15))
        controller.handleScenePhaseChange(.active)
        await store.waitForActiveRefresh()

        #expect(controller.phase == .dimmed)
        #expect(controller.isBrightnessDimmed)
        #expect(brightness.brightness < 0.8)
        #expect(store.effectiveRefreshInterval == 120)
        #expect(store.isPollingActive)
        #expect(services.metrics.recordedMetricQueries.count == 2)

        controller.handleScenePhaseChange(.inactive)
        controller.handleScenePhaseChange(.background)
        #expect(brightness.brightness == 0.8)
        #expect(brightness.restoreWriteCount(matching: 0.8) == 1)

        controller.exit(reason: .userClose)
        #expect(brightness.restoreWriteCount(matching: 0.8) == 1)
    }

    @Test("Deallocating controller while dimmed cancels dim timer and restores entry brightness once")
    func deinitFallbackRestoresBrightnessOnce() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0))
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.82)
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)

        do {
            let controller = DashboardGlanceController(
                brightnessController: brightness,
                clock: { clock.now() },
                timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
            )
            #expect(controller.enter(store: store, widthMode: .regular))
            #expect(brightness.brightness < 0.82)
        }

        for _ in 0..<20 where brightness.brightness != 0.82 {
            await Task.yield()
        }

        #expect(brightness.brightness == 0.82)
        #expect(brightness.restoreWriteCount(matching: 0.82) == 1)
    }

    @Test("Foregrounding before dim_after resumes normal cadence, refreshes once, and reschedules one dim timer")
    func foregroundBeforeDimAfterReschedulesSingleTimer() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 21, minute: 0))
        let glanceSleep = ControlledGlanceSleep()
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            refresh: "30s",
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(initialBrightness: 0.8),
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone },
            sleep: { try await glanceSleep.sleep($0) }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()
        await glanceSleep.waitUntilScheduled(count: 1)

        controller.handleScenePhaseChange(.background)
        await glanceSleep.waitUntilActiveCount(0)
        #expect(controller.phase == .backgrounded)

        services.metrics.resetRecordedCalls()
        clock.set(DashboardGlanceTestFixtures.makeUTCDate(hour: 21, minute: 30))
        controller.handleScenePhaseChange(.active)
        await store.waitForActiveRefresh()
        await glanceSleep.waitUntilScheduled(count: 2)

        #expect(controller.phase == .normal)
        #expect(!controller.isDimmed)
        #expect(store.effectiveRefreshInterval == 30)
        #expect(services.metrics.recordedMetricQueries.count == 1)
        #expect(glanceSleep.durations.last == .seconds(1800))
        #expect(glanceSleep.activeWaiterCount == 1)

        controller.exit(reason: .userClose)
    }
}
