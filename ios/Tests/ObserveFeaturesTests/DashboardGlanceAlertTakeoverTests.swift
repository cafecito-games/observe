// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardGlance — Alert Takeover Thresholds, Ordering, Clearance, and Errors")
@MainActor
struct DashboardGlanceAlertTakeoverTests {
    @Test("alert_takeover none/absent disables takeover even with firing critical alerts")
    func disabledTakeoverIgnoresFiringAlerts() {
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 15, minute: 0)
        let critical = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "payments/outage",
            severity: .critical,
            since: now.addingTimeInterval(-120),
            lastEvaluatedAt: now
        )
        let snapshot = AlertsSnapshot(states: [critical], history: [])
        let entry = DashboardRequestEntryState(loadState: .loaded(.alerts(snapshot)))
        let status = DashboardGlanceAlertTakeoverEvaluator.evaluate(
            level: .none,
            requestEntry: entry,
            alertsState: .loaded(snapshot)
        )
        #expect(status == .disabled)
    }

    @Test("Takeover respects severity thresholds and ignores pending and ok alerts")
    func takeoverThresholdsFilterSeverityAndStatus() {
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 15, minute: 0)
        let makeAlert = DashboardGlanceTestFixtures.makeAlert
        let snapshot = AlertsSnapshot(
            states: [
                makeAlert("ops/info", nil, .firing, .info, now.addingTimeInterval(-300), now, nil, nil),
                makeAlert("ops/warn", nil, .firing, .warning, now.addingTimeInterval(-200), now, nil, nil),
                makeAlert("ops/crit-pending", nil, .pending, .critical, now.addingTimeInterval(-600), now, nil, nil),
                makeAlert("ops/crit-ok", nil, .ok, .critical, now.addingTimeInterval(-600), now, nil, nil),
            ],
            history: []
        )
        let entry = DashboardRequestEntryState(loadState: .loaded(.alerts(snapshot)))
        let crit = DashboardGlanceAlertTakeoverEvaluator.evaluate(
            level: .critical,
            requestEntry: entry,
            alertsState: .loaded(snapshot)
        )
        let warn = DashboardGlanceAlertTakeoverEvaluator.evaluate(
            level: .warning,
            requestEntry: entry,
            alertsState: .loaded(snapshot)
        )
        let info = DashboardGlanceAlertTakeoverEvaluator.evaluate(
            level: .info,
            requestEntry: entry,
            alertsState: .loaded(snapshot)
        )

        #expect(crit == .clear)
        #expect(warn.takeoverSnapshot?.primaryAlert.ruleID == "ops/warn")
        #expect(info.takeoverSnapshot?.matchingAlerts.map(\.ruleID) == ["ops/warn", "ops/info"])
    }

    @Test("Multiple matching alerts break ties deterministically: severity desc, since asc, ID asc")
    func deterministicTieBreaking() {
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 16, minute: 0)
        let alerts = [
            DashboardGlanceTestFixtures.makeAlert(
                ruleID: "a/warn",
                severity: .warning,
                since: now.addingTimeInterval(-900),
                lastEvaluatedAt: now
            ),
            DashboardGlanceTestFixtures.makeAlert(
                ruleID: "a/crit-newer",
                severity: .critical,
                since: now.addingTimeInterval(-60),
                lastEvaluatedAt: now
            ),
            DashboardGlanceTestFixtures.makeAlert(
                ruleID: "z/crit",
                groupKey: "region=us",
                severity: .critical,
                since: now.addingTimeInterval(-300),
                lastEvaluatedAt: now
            ),
            DashboardGlanceTestFixtures.makeAlert(
                ruleID: "a/crit",
                groupKey: "region=eu",
                severity: .critical,
                since: now.addingTimeInterval(-300),
                lastEvaluatedAt: now
            ),
        ]

        let ordered = DashboardGlanceAlertTakeoverEvaluator.sortTakeoverAlerts(alerts)
        #expect(ordered.map(\.id) == ["a/crit:region=eu", "z/crit:region=us", "a/crit-newer", "a/warn"])

        let snapshot = DashboardGlanceTakeoverSnapshot(
            primaryAlert: ordered[0],
            matchingAlerts: ordered,
            thresholdLevel: .warning
        )
        let presentation = DashboardGlanceTakeoverPresentation.make(from: snapshot, now: now)
        #expect(presentation.alertInstanceID == "a/crit:region=eu")
        #expect(presentation.severityBadgeText == "CRITICAL ALERT")
        #expect(presentation.firingDurationText == "Firing for 5m")
        #expect(presentation.additionalAlertsText == "+3 other firing alerts")
        #expect(presentation.accessibilitySummary.contains("a/crit"))
    }

    @Test("Loading, failed, and stale-error alert evidence never triggers takeover or looks healthy")
    func unavailableAlertEvidenceNeverTriggersTakeover() {
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 16, minute: 0)
        let firing = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "payments/down",
            severity: .critical,
            since: now.addingTimeInterval(-60),
            lastEvaluatedAt: now
        )
        let snapshot = AlertsSnapshot(states: [firing], history: [])
        let error = ObserveError.unreachable(message: "alerts endpoint down")

        #expect(
            DashboardGlanceAlertTakeoverEvaluator.evaluate(level: .critical, requestEntry: nil, alertsState: nil)
                == .unavailable(.loading)
        )
        #expect(
            DashboardGlanceAlertTakeoverEvaluator.evaluate(
                level: .critical,
                requestEntry: DashboardRequestEntryState(loadState: .loading, isRefreshing: true),
                alertsState: .loading
            ) == .unavailable(.loading)
        )
        #expect(
            DashboardGlanceAlertTakeoverEvaluator.evaluate(
                level: .critical,
                requestEntry: DashboardRequestEntryState(loadState: .failed(error)),
                alertsState: .failed(error)
            ) == .unavailable(.failed(error))
        )

        let staleErrorEntry = DashboardRequestEntryState(
            loadState: .loaded(.alerts(snapshot)),
            isRefreshing: false,
            refreshError: error
        )
        #expect(
            DashboardGlanceAlertTakeoverEvaluator.evaluate(
                level: .critical,
                requestEntry: staleErrorEntry,
                alertsState: .loaded(snapshot)
            ) == .unavailable(.failed(error))
        )
    }

    @Test("Takeover clears cleanly back to dimmed board without losing viewer state")
    func takeoverClearancePreservesViewerState() async {
        let services = FakeObserveServices()
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0)
        let clock = MutableGlanceClock(now)
        let firing = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "checkout/latency-p99",
            groupKey: "service=api",
            severity: .critical,
            since: now.addingTimeInterval(-240),
            lastEvaluatedAt: now,
            lastValue: 1850,
            lastMessage: "p99 latency exceeded 1500ms"
        )
        services.alerts.setResponse(.success(AlertsSnapshot(states: [firing], history: [])))

        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00", alertTakeover: .critical)
        )
        let viewerState = DashboardViewerState(
            rangeOverride: .last24Hours,
            selectedVariables: ["region": "us-east"],
            sectionExpansionOverrides: ["detail": false]
        )
        let store = await DashboardGlanceTestFixtures.makeStore(
            document: board,
            services: services,
            clock: clock,
            initialViewerState: viewerState
        )
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(initialBrightness: 0.85),
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()
        controller.syncWithStoreState()
        #expect(controller.alertEvidenceStatus.takeoverSnapshot?.primaryAlert.id == "checkout/latency-p99:service=api")

        let resolved = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "checkout/latency-p99",
            groupKey: "service=api",
            status: .ok,
            since: now.addingTimeInterval(-240),
            lastEvaluatedAt: now.addingTimeInterval(30)
        )
        services.alerts.setResponse(.success(AlertsSnapshot(states: [resolved], history: [])))
        await store.refresh()
        controller.syncWithStoreState()

        #expect(controller.phase == .dimmed)
        #expect(controller.alertEvidenceStatus == .clear)
        #expect(store.viewerState == viewerState)
        controller.exit(reason: .userClose)
    }
}
