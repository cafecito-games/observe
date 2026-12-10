// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardGlance — Dim Threshold, One-Way Semantics, Cadence, and Time Zones")
@MainActor
struct DashboardGlanceDimmingTests {
    @Test("dim_after waits on one timer, dims on crossing, and stays dimmed past midnight until exit")
    func thresholdCrossingAndOneWaySemantics() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 21, minute: 30))
        let timeZoneProvider = MutableTimeZoneProvider(DashboardGlanceTestFixtures.utcTimeZone)
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.8)
        let glanceSleep = ControlledGlanceSleep()

        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            refresh: "15s",
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: brightness,
            clock: { clock.now() },
            timeZoneProvider: { timeZoneProvider.timeZone() },
            sleep: { try await glanceSleep.sleep($0) }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()
        await glanceSleep.waitUntilScheduled(count: 1)

        #expect(controller.phase == .normal)
        #expect(store.effectiveRefreshInterval == 15)
        #expect(brightness.writeHistory.isEmpty)
        #expect(glanceSleep.durations == [.seconds(1800)])

        clock.set(DashboardGlanceTestFixtures.makeUTCDate(hour: 22, minute: 0))
        glanceSleep.resumeNext()
        await glanceSleep.waitUntilActiveCount(0)
        await Task.yield()

        #expect(controller.phase == .dimmed)
        #expect(controller.isDimmed)
        #expect(controller.isBrightnessDimmed)
        #expect(store.effectiveRefreshInterval == 60)
        #expect(brightness.brightness < 0.8)
        #expect(brightness.brightness >= DashboardGlanceBrightnessPolicy.defaultReadableFloor)

        clock.set(DashboardGlanceTestFixtures.makeUTCDate(day: 16, hour: 8, minute: 0))
        controller.handleClockOrTimeZoneChange(isTimeZoneChange: false)
        #expect(controller.phase == .dimmed)
        #expect(glanceSleep.activeWaiterCount == 0)

        controller.exit(reason: .userClose)
        #expect(brightness.brightness == 0.8)
        #expect(brightness.restoreWriteCount(matching: 0.8) == 1)
        #expect(store.effectiveRefreshInterval == 15)

        #expect(controller.enter(store: store, widthMode: .regular))
        await glanceSleep.waitUntilScheduled(count: 2)
        #expect(controller.phase == .normal)
        controller.exit(reason: .userClose)
    }

    @Test("Dimmed refresh cadence enforces max(normal * 4, 60s)")
    func dimmedCadenceFormula() {
        let policy = DashboardGlanceController.dimmedRefreshPolicy
        #expect(policy.effectiveInterval(documentInterval: 10) == 60)
        #expect(policy.effectiveInterval(documentInterval: 15) == 60)
        #expect(policy.effectiveInterval(documentInterval: 30) == 120)
        #expect(policy.effectiveInterval(documentInterval: 60) == 240)
    }

    @Test("Entering after dim_after dims immediately and never raises low entry brightness")
    func entryAfterDimAfterAndLowBrightnessFloor() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 22, minute: 15))
        let glanceSleep = ControlledGlanceSleep()
        let lowBrightness = FakeDashboardBrightnessController(initialBrightness: 0.08)
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            refresh: "30s",
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: lowBrightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone },
            sleep: { try await glanceSleep.sleep($0) }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        #expect(controller.phase == .dimmed)
        #expect(controller.isBrightnessDimmed)
        #expect(lowBrightness.brightness <= 0.08)
        #expect(lowBrightness.writeHistory.isEmpty)
        #expect(store.effectiveRefreshInterval == 120)
        #expect(glanceSleep.durations.isEmpty)

        controller.exit(reason: .userClose)
        #expect(lowBrightness.brightness == 0.08)
    }

    @Test("Time zone changes re-evaluate dim_after without duplicating timers")
    func timeZoneChangeReevaluationWithoutDuplicateTimers() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(day: 16, hour: 1, minute: 0))
        let timeZoneProvider = MutableTimeZoneProvider(DashboardGlanceTestFixtures.pdtTimeZone)
        let glanceSleep = ControlledGlanceSleep()
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(initialBrightness: 0.9),
            clock: { clock.now() },
            timeZoneProvider: { timeZoneProvider.timeZone() },
            sleep: { try await glanceSleep.sleep($0) }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await glanceSleep.waitUntilScheduled(count: 1)
        #expect(glanceSleep.durations.last == .seconds(14_400))
        #expect(glanceSleep.activeWaiterCount == 1)

        timeZoneProvider.set(DashboardGlanceTestFixtures.edtTimeZone)
        controller.handleClockOrTimeZoneChange(isTimeZoneChange: true)
        await glanceSleep.waitUntilScheduled(count: 2)
        await glanceSleep.waitUntilActiveCount(1)

        #expect(!controller.isDimmed)
        #expect(glanceSleep.durations.last == .seconds(3_600))
        #expect(glanceSleep.activeWaiterCount == 1)
        #expect(glanceSleep.totalCancelledCount == 1)

        timeZoneProvider.set(TimeZone(secondsFromGMT: -3 * 3600)!)
        controller.handleClockOrTimeZoneChange(isTimeZoneChange: true)
        await glanceSleep.waitUntilActiveCount(0)
        #expect(controller.phase == .dimmed)
        #expect(glanceSleep.activeWaiterCount == 0)

        controller.exit(reason: .userClose)
    }

    @Test("Failed brightness write continues Glance with reduced cadence without claiming dimmed brightness")
    func failedBrightnessWriteContinuesSafely() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0))
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.85)
        brightness.failWritesWith = DashboardBrightnessError.writeFailed("hardware unavailable")
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            refresh: "30s",
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00")
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: brightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        #expect(controller.isPresented)
        #expect(controller.phase == .dimmed)
        #expect(controller.isDimmed)
        #expect(!controller.isBrightnessDimmed)
        #expect(controller.brightnessWriteError != nil)
        #expect(store.effectiveRefreshInterval == 120)
        #expect(brightness.failedWriteAttempts.count == 1)

        controller.exit(reason: .userClose)
        #expect(brightness.failedWriteAttempts.count == 1)
        #expect(store.refreshPolicy == .normal)
    }
}
