// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Dashboard Operational Widgets — Board Alert Indicator Contract")
struct DashboardOperationalAlertIndicatorTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_324_800)

    @Test("Board alert indicator distinguishes firing, pending-only, and healthy scoped snapshots")
    func indicatorActiveAndHealthyStates() {
        let firingSnapshot = AlertsSnapshot(
            states: [
                makeAlert(ruleID: "checkout/p99", status: .firing, severity: .critical),
                makeAlert(ruleID: "checkout/lag", status: .pending, severity: .warning),
            ],
            history: []
        )
        let firing = DashboardAlertIndicator.derive(from: .loaded(firingSnapshot), ruleset: "checkout")
        #expect(firing.state == .firing && firing.state.showsActiveDot && !firing.state.showsUnknownCue)
        #expect(firing.state.severity == .critical && firing.hasAvailableEvidence)
        #expect(firing.accessibilityLabel == "1 firing alert, 1 pending")

        let pendingSnapshot = AlertsSnapshot(
            states: [
                makeAlert(ruleID: "checkout/lag", status: .pending, severity: .warning),
                makeAlert(ruleID: "payments/p99", status: .firing, severity: .critical),
            ],
            history: []
        )
        let pendingOnly = DashboardAlertIndicator.derive(from: .loaded(pendingSnapshot), ruleset: "checkout")
        #expect(pendingOnly.state == .pending && pendingOnly.state.showsActiveDot)
        #expect(pendingOnly.state.severity == .warning && pendingOnly.accessibilityLabel == "1 pending alert")

        let healthySnapshot = AlertsSnapshot(
            states: [
                makeAlert(ruleID: "checkout/ok", status: .ok, severity: .info),
                makeAlert(ruleID: "payments/p99", status: .firing, severity: .critical),
            ],
            history: []
        )
        let healthy = DashboardAlertIndicator.derive(from: .loaded(healthySnapshot), ruleset: "checkout")
        #expect(healthy.state == .healthy && !healthy.state.showsActiveDot && !healthy.state.showsUnknownCue)
        #expect(healthy.state.severity == nil && healthy.hasAvailableEvidence)
    }

    @Test("Board alert indicator reports unknown and never healthy when alert evidence is unavailable")
    func indicatorUnknownStatesWhenUnavailable() {
        let unavailableCases: [Loadable<AlertsSnapshot>?] = [
            nil,
            .idle,
            .loading,
            .failed(.unreachable(message: "Offline")),
        ]
        for loadable in unavailableCases {
            let indicator = DashboardAlertIndicator.derive(from: loadable, ruleset: "checkout")
            #expect(indicator.state == .unknown)
            #expect(!indicator.state.showsActiveDot)
            #expect(indicator.state.showsUnknownCue)
            #expect(indicator.state.severity == nil)
            #expect(!indicator.hasAvailableEvidence)
        }
    }

    @Test("DashboardAlertIndicator derives live state from DashboardStore across failure and recovery")
    @MainActor
    func indicatorFromDashboardStoreLifecycle() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        services.alerts.setResponse(.failure(.unreachable(message: "Offline")))

        let store = await DashboardViewerTestSupport.makeStore(
            document: makeCheckoutAlertBoard(),
            services: services,
            clock: clock
        )
        #expect(DashboardAlertIndicator.derive(from: store).state == .unknown)

        await store.refresh()
        #expect(DashboardAlertIndicator.derive(from: store).state == .unknown)

        services.alerts.setResponse(
            .success(
                AlertsSnapshot(
                    states: [
                        makeAlert(ruleID: "checkout/ok", status: .ok, severity: .info),
                        makeAlert(ruleID: "other/fire", status: .firing, severity: .critical),
                    ],
                    history: []
                )
            )
        )
        await store.refresh()
        #expect(DashboardAlertIndicator.derive(from: store).state == .healthy)

        // A subsequent refresh failure must report `.unknown` rather than stale `.healthy`.
        services.alerts.setResponse(.failure(.serverError(statusCode: 503, message: "Alerts unavailable")))
        await store.refresh()
        #expect(store.alertsRequestState?.isLoaded == true)
        #expect(DashboardAlertIndicator.derive(from: store).state == .unknown)

        services.alerts.setResponse(
            .success(
                AlertsSnapshot(
                    states: [makeAlert(ruleID: "checkout/fire", status: .firing, severity: .critical)],
                    history: []
                )
            )
        )
        await store.refresh()
        #expect(DashboardAlertIndicator.derive(from: store).state == .firing)
    }

    private func makeCheckoutAlertBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "checkout-board",
            title: "Checkout",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Alerts",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.alertStatus),
                                    ruleset: "checkout"
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func makeAlert(
        ruleID: String,
        status: AlertStatus,
        severity: AlertSeverity
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            status: status,
            severity: severity,
            since: Self.baseNow.addingTimeInterval(-60),
            lastEvaluatedAt: Self.baseNow
        )
    }
}
