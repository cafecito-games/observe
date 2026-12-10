// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import SwiftUI
import Testing

@Suite("Dashboard Shell — Four-State Board Alert Indicator")
struct DashboardBoardAlertIndicatorTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_788_027_000)

    @Test("Alert indicator fails closed to unknown while alert evidence or board document is unavailable")
    @MainActor
    func failsClosedToUnknownWhenEvidenceOrDocumentUnavailable() throws {
        let onCallDocument = try BuiltInDashboards.decodeOnCall()
        let onCallEntry = DashboardCatalogEntry(
            id: .builtInOnCall,
            dashboardName: BuiltInDashboards.onCallID,
            title: BuiltInDashboards.onCallTitle,
            documentState: .loaded(onCallDocument)
        )

        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(entry: onCallEntry, alertsState: .idle) == .unknown
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(entry: onCallEntry, alertsState: .loading) == .unknown
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: onCallEntry,
                alertsState: .failed(.unreachable(message: "offline"))
            ) == .unknown
        )
        #expect(DashboardBoardAlertIndicator.unknown.isVisible)
        #expect(DashboardBoardAlertIndicator.unknown.accessibilityLabel == "Alert status unknown")

        let hydratingEntry = DashboardCatalogEntry(
            id: DashboardCatalogID(source: .published, stableID: "pending-hydration"),
            dashboardName: "pending-hydration",
            title: "Hydrating",
            documentState: .loading
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: hydratingEntry,
                alertsState: .loaded(AlertsSnapshot(states: [], history: []))
            ) == .unknown
        )
    }

    @Test("Alert indicator distinguishes firing, pending-only, and healthy states with deduplicated counts")
    @MainActor
    func distinguishesFiringPendingAndHealthyStates() throws {
        let onCallDocument = try BuiltInDashboards.decodeOnCall()
        let onCallEntry = DashboardCatalogEntry(
            id: .builtInOnCall,
            dashboardName: BuiltInDashboards.onCallID,
            title: BuiltInDashboards.onCallTitle,
            documentState: .loaded(onCallDocument)
        )

        let firing = Self.makeAlertState(ruleID: "payments/high-errors", groupKey: "region=lhr", status: .firing)
        let pending = Self.makeAlertState(ruleID: "payments-v2/high-latency", status: .pending)
        let healthy = Self.makeAlertState(ruleID: "payments/ok-rule", status: .ok)

        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: onCallEntry,
                alertsState: .loaded(AlertsSnapshot(states: [firing, pending, healthy], history: []))
            ) == .firing(count: 1)
        )
        #expect(DashboardBoardAlertIndicator.firing(count: 1).accessibilityLabel == "1 firing alert")

        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: onCallEntry,
                alertsState: .loaded(AlertsSnapshot(states: [pending, healthy], history: []))
            ) == .pending(count: 1)
        )
        #expect(DashboardBoardAlertIndicator.pending(count: 1).accessibilityLabel == "1 pending alert")

        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: onCallEntry,
                alertsState: .loaded(AlertsSnapshot(states: [healthy], history: []))
            ) == .healthy
        )
        #expect(!DashboardBoardAlertIndicator.healthy.isVisible)
        #expect(DashboardBoardAlertIndicator.healthy.accessibilityLabel == nil)
    }

    @Test("Ruleset filter matches exact prefix boundaries and fails closed on unresolved template variables")
    @MainActor
    func enforcesRulesetBoundariesAndVariableFailClosed() throws {
        let paymentsEntry = try Self.makeEntry(
            dashboard: "payments",
            widgetsJSON: """
                { "type": "alert_status", "title": "Payments alerts", "ruleset": "payments" }
                """
        )

        let exactMatch = Self.makeAlertState(ruleID: "payments/high-errors", status: .firing)
        let siblingPrefix = Self.makeAlertState(ruleID: "payments-v2/high-latency", status: .pending)
        let unqualified = Self.makeAlertState(ruleID: "disk-full", status: .firing)
        let okRule = Self.makeAlertState(ruleID: "payments/ok-rule", status: .ok)

        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: paymentsEntry,
                alertsState: .loaded(AlertsSnapshot(states: [siblingPrefix, unqualified, okRule], history: []))
            ) == .healthy
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: paymentsEntry,
                alertsState: .loaded(AlertsSnapshot(states: [exactMatch, siblingPrefix], history: []))
            ) == .firing(count: 1)
        )

        let variableEntry = try Self.makeEntry(
            dashboard: "dynamic-alerts",
            variablesJSON: """
                [{ "name": "ruleset", "from": "dimension" }]
                """,
            widgetsJSON: """
                { "type": "alert_status", "title": "Scoped alerts", "ruleset": "$ruleset" }
                """
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: variableEntry,
                alertsState: .loaded(AlertsSnapshot(states: [okRule], history: []))
            ) == .unknown
        )
    }

    @Test("Boards without alert widgets render no indicator and indicator view builds across all four states")
    @MainActor
    func boardsWithoutAlertWidgetsAndIndicatorViewBuild() throws {
        let notesOnlyEntry = try Self.makeEntry(
            dashboard: "notes-only",
            widgetsJSON: """
                { "type": "note", "title": "Runbook", "markdown": "Hello" }
                """
        )
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(entry: notesOnlyEntry, alertsState: .loading) == .healthy
        )

        let firingOnlyListEntry = try Self.makeEntry(
            dashboard: "firing-only",
            widgetsJSON: """
                { "type": "alert_list", "title": "Firing only", "states": ["firing"] }
                """
        )
        let pending = Self.makeAlertState(ruleID: "payments/pending", status: .pending)
        #expect(
            DashboardBoardAlertIndicatorResolver.resolve(
                entry: firingOnlyListEntry,
                alertsState: .loaded(AlertsSnapshot(states: [pending], history: []))
            ) == .healthy
        )

        _ = DashboardBoardAlertIndicatorView(indicator: .firing(count: 2)).body
        _ = DashboardBoardAlertIndicatorView(indicator: .pending(count: 1)).body
        _ = DashboardBoardAlertIndicatorView(indicator: .healthy).body
        _ = DashboardBoardAlertIndicatorView(indicator: .unknown).body
    }

    private static func makeAlertState(
        ruleID: String,
        groupKey: String? = nil,
        status: AlertStatus
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            groupKey: groupKey,
            status: status,
            severity: status == .firing ? .critical : .warning,
            since: referenceDate.addingTimeInterval(-120),
            lastEvaluatedAt: referenceDate
        )
    }

    private static func makeEntry(
        dashboard: String,
        variablesJSON: String? = nil,
        widgetsJSON: String
    ) throws -> DashboardCatalogEntry {
        let variablesSection = variablesJSON.map { "\"variables\": \($0)," } ?? ""
        let json = """
            {
              "version": 1,
              "dashboard": "\(dashboard)",
              "title": "\(dashboard)",
              "range": "1h",
              "refresh": "30s",
              \(variablesSection)
              "sections": [
                {
                  "id": "main",
                  "title": "Main",
                  "rows": [
                    {
                      "height": "compact",
                      "widgets": [\(widgetsJSON)]
                    }
                  ]
                }
              ]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
        return DashboardCatalogEntry(
            id: DashboardCatalogID(source: .published, stableID: dashboard),
            dashboardName: dashboard,
            title: dashboard,
            documentState: .loaded(document)
        )
    }
}
