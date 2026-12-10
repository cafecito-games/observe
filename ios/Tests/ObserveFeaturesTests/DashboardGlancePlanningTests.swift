// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("DashboardGlance — Validation, Section Filtering, and Query Plans")
@MainActor
struct DashboardGlancePlanningTests {
    @Test("DashboardLocalClockTime strictly parses 24-hour HH:MM and rejects malformed values")
    func localClockTimeParsing() {
        #expect(DashboardLocalClockTime.parse("00:00") == DashboardLocalClockTime(hour: 0, minute: 0))
        #expect(DashboardLocalClockTime.parse("09:05") == DashboardLocalClockTime(hour: 9, minute: 5))
        #expect(DashboardLocalClockTime.parse("22:00") == DashboardLocalClockTime(hour: 22, minute: 0))
        #expect(DashboardLocalClockTime.parse("23:59") == DashboardLocalClockTime(hour: 23, minute: 59))
        #expect(DashboardLocalClockTime.parse("22:00")?.formatted == "22:00")

        let invalidValues = [
            "", "9:00", "24:00", "25:99", "22:60", "22:0",
            " 22:00", "22:00 ", "22:00:00", "-1:00", "ab:cd",
        ]
        for raw in invalidValues {
            #expect(DashboardLocalClockTime.parse(raw) == nil, "Expected '\(raw)' to be rejected")
        }
    }

    @Test("Absent or empty glance config selects all sections in document order with no dim or takeover")
    func absentAndEmptyGlanceConfigDefaultsToAllSections() throws {
        let noGlanceBoard = DashboardGlanceTestFixtures.makeThreeSectionBoard(glance: nil)
        let noGlancePlan = try DashboardGlancePlan.validate(document: noGlanceBoard).get()
        #expect(noGlancePlan.orderedSectionIDs == ["overview", "throughput", "detail"])
        #expect(noGlancePlan.visibleSectionIDs == Set(["overview", "throughput", "detail"]))
        #expect(noGlancePlan.dimAfter == nil)
        #expect(noGlancePlan.alertTakeover == .none)
        #expect(!noGlancePlan.requiresAlertsEvidence)

        let emptySectionsBoard = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: [], dimAfter: nil, alertTakeover: nil)
        )
        let emptySectionsPlan = try DashboardGlancePlan.validate(document: emptySectionsBoard).get()
        #expect(emptySectionsPlan.orderedSectionIDs == ["overview", "throughput", "detail"])
    }

    @Test("Configured glance.sections selects exact IDs in canonical document order")
    func configuredSectionsPreserveDocumentOrder() throws {
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(
                sections: ["detail", "overview"],
                dimAfter: "22:30",
                alertTakeover: .critical
            )
        )
        let plan = try DashboardGlancePlan.validate(document: board).get()
        #expect(plan.orderedSectionIDs == ["overview", "detail"])
        #expect(plan.visibleSectionIDs == Set(["overview", "detail"]))
        #expect(plan.dimAfter == DashboardLocalClockTime(hour: 22, minute: 30))
        #expect(plan.alertTakeover == .critical)
        #expect(plan.requiresAlertsEvidence)
    }

    @Test("Invalid glance section IDs, dim_after, and corrupt raw alert_takeover fail closed")
    func failClosedValidationRejectsInvalidConfigs() {
        let unknownSectionDoc = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview", "ghost-section"])
        )
        #expect(
            DashboardGlancePlan.validate(document: unknownSectionDoc)
                == .failure(.unknownSectionIDs(["ghost-section"]))
        )

        let duplicateSectionDoc = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview", "overview"])
        )
        #expect(
            DashboardGlancePlan.validate(document: duplicateSectionDoc)
                == .failure(.duplicateSectionIDs(["overview"]))
        )

        let emptySectionDoc = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["  "])
        )
        #expect(DashboardGlancePlan.validate(document: emptySectionDoc) == .failure(.emptySectionID))

        let badDimDoc = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "25:99")
        )
        #expect(DashboardGlancePlan.validate(document: badDimDoc) == .failure(.invalidDimAfter("25:99")))

        let corruptTakeoverJSON = Data(
            """
            {
              "version": 1,
              "dashboard": "corrupt-board",
              "title": "Corrupt Board",
              "glance": { "sections": ["overview"], "alert_takeover": "severe" },
              "sections": [{ "id": "overview", "title": "Overview", "rows": [] }]
            }
            """.utf8
        )
        let corruptTakeoverDoc = DashboardDocument(
            dashboard: "corrupt-board",
            title: "Corrupt Board",
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: nil, alertTakeover: nil),
            sections: [DashboardSection(id: "overview", title: "Overview", rows: [])],
            rawJSON: corruptTakeoverJSON
        )
        #expect(
            DashboardGlancePlan.validate(document: corruptTakeoverDoc)
                == .failure(.invalidAlertTakeover("severe"))
        )
    }

    @Test("Controller refuses invalid glance config without touching brightness or store")
    func controllerRefusesInvalidGlanceConfig() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 12, minute: 0))
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.75)
        let badDimDoc = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "25:99")
        )

        let store = await DashboardGlanceTestFixtures.makeStore(
            document: badDimDoc,
            services: services,
            clock: clock
        )
        let controller = DashboardGlanceController(
            brightnessController: brightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )

        let entered = controller.enter(store: store, widthMode: .regular)
        #expect(!entered)
        #expect(!controller.isPresented)
        #expect(controller.phase == .inactive)
        #expect(controller.entryRefusalError == .invalidDimAfter("25:99"))
        #expect(brightness.readCount == 0)
        #expect(brightness.writeHistory.isEmpty)
        #expect(store.glanceVisibleSectionIDs == nil)
    }

    @Test("Glance applies fixed section visibility, suppresses excluded sections, and restores viewer plan")
    func fixedGlanceSectionPlanAndViewerStateRestoration() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 14, minute: 0))
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview", "throughput"]),
            collapseOverviewByDefault: true
        )
        let viewerState = DashboardViewerState(
            rangeOverride: .last6Hours,
            selectedVariables: ["env": "prod"],
            sectionExpansionOverrides: ["overview": false, "detail": true]
        )
        let store = await DashboardGlanceTestFixtures.makeStore(
            document: board,
            services: services,
            clock: clock,
            initialViewerState: viewerState
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        #expect(store.plan?.expandedSectionIDs == Set(["throughput", "detail"]))
        #expect(Set(services.metrics.recordedMetricQueries.map(\.name)) == Set(["http.errors", "db.latency"]))

        services.metrics.resetRecordedCalls()
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(initialBrightness: 0.7),
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )
        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()

        #expect(store.glanceVisibleSectionIDs == Set(["overview", "throughput"]))
        #expect(store.plan?.expandedSectionIDs == Set(["overview", "throughput"]))
        #expect(store.isSectionExpanded(board.sections[0]))
        #expect(!store.isSectionExpanded(board.sections[2]))
        #expect(Set(services.metrics.recordedMetricQueries.map(\.name)) == Set(["http.requests", "http.errors"]))
        #expect(store.viewerState == viewerState)

        services.metrics.resetRecordedCalls()
        controller.exit(reason: .userClose)
        await store.waitForActiveRefresh()

        #expect(store.glanceVisibleSectionIDs == nil)
        #expect(store.viewerState == viewerState)
        #expect(store.plan?.expandedSectionIDs == Set(["throughput", "detail"]))
        #expect(Set(services.metrics.recordedMetricQueries.map(\.name)) == Set(["http.errors", "db.latency"]))
        store.onDisappear()
    }

    @Test("Alert takeover queries shared GET /v1/alerts without alert widgets and coalesces when present")
    func sharedAlertsEvidenceRequirementAndCoalescing() async {
        let services = FakeObserveServices()
        services.alerts.setResponse(.success(AlertsSnapshot(states: [], history: [])))
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 10, minute: 0))

        let metricsOnlyBoard = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            id: "metrics-only",
            glance: DashboardGlanceConfig(sections: ["overview"], alertTakeover: .critical),
            includeAlertWidgetInOverview: false
        )
        let storeNoAlertWidget = await DashboardGlanceTestFixtures.makeStore(
            document: metricsOnlyBoard,
            services: services,
            clock: clock
        )
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(),
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )

        #expect(controller.enter(store: storeNoAlertWidget, widthMode: .regular))
        await storeNoAlertWidget.waitForActiveRefresh()
        #expect(storeNoAlertWidget.requiresAlertsEvidence)
        #expect(services.alerts.recordedHistoryLimits.count == 1)
        #expect(storeNoAlertWidget.alertsRequestState?.isLoaded == true)

        controller.exit(reason: .userClose)
        #expect(!storeNoAlertWidget.requiresAlertsEvidence)

        services.alerts.resetRecordedCalls()
        let boardWithAlertWidget = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            id: "with-alert-widget",
            glance: DashboardGlanceConfig(sections: ["overview"], alertTakeover: .critical),
            includeAlertWidgetInOverview: true
        )
        let storeWithAlertWidget = await DashboardGlanceTestFixtures.makeStore(
            document: boardWithAlertWidget,
            services: services,
            clock: clock
        )
        #expect(controller.enter(store: storeWithAlertWidget, widthMode: .regular))
        await storeWithAlertWidget.waitForActiveRefresh()
        #expect(services.alerts.recordedHistoryLimits.count == 1)
        controller.exit(reason: .userClose)
    }
}
