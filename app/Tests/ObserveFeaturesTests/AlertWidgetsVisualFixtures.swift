// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

@testable import ObserveFeatures

/// Shared deterministic fixtures and card builders for issue #551 visual verification screens.
@MainActor
internal enum AlertWidgetsVisualFixtures {
    static let referenceNow = Date(timeIntervalSince1970: 1_765_324_800)

    struct StatFillerSpec {
        let title: String
        let subtitle: String
        let value: Double
        let formattedValue: String
        let aggregation: MetricAggregation
        let unit: ObserveChartUnit
        let severity: ObserveSeverity
        let headerStatus: DashboardWidgetHeaderStatus?
    }

    static let tickDurationStat = StatFillerSpec(
        title: "p99 Tick Duration",
        subtitle: "p99",
        value: 53,
        formattedValue: "53ms",
        aggregation: .p99,
        unit: .milliseconds,
        severity: .critical,
        headerStatus: DashboardWidgetHeaderStatus(
            label: "Critical",
            systemImage: "exclamationmark.circle.fill",
            severity: .critical
        )
    )

    static let compactTickStat = StatFillerSpec(
        title: "p99 Tick",
        subtitle: "p99",
        value: 53,
        formattedValue: "53ms",
        aggregation: .p99,
        unit: .milliseconds,
        severity: .critical,
        headerStatus: nil
    )

    static let activePlayersStat = StatFillerSpec(
        title: "Active Players",
        subtitle: "last",
        value: 139,
        formattedValue: "139",
        aggregation: .last,
        unit: .count,
        severity: .neutral,
        headerStatus: nil
    )

    static func makeStandardStatusPresentation() -> DashboardAlertStatusPresentation {
        let states: [AlertState] = [
            makeAlert(ruleID: "gameserver-tick-overrun-p99", status: .firing, severity: .critical, sinceOffset: -211),
            makeAlert(ruleID: "gameserver-new-issue", status: .firing, severity: .warning, sinceOffset: -2_300),
            makeAlert(ruleID: "gameserver-warn-log-rate", status: .firing, severity: .warning, sinceOffset: -238),
            makeAlert(ruleID: "gameserver-mem-drift", status: .firing, severity: .warning, sinceOffset: -420),
            makeAlert(ruleID: "gameserver-health-a", status: .ok, severity: .info, sinceOffset: -3_600),
            makeAlert(ruleID: "gameserver-health-b", status: .ok, severity: .info, sinceOffset: -3_600),
        ]
        return DashboardAlertStatusPresentation.build(
            snapshot: AlertsSnapshot(states: states, history: []),
            filter: DashboardAlertFilter()
        )
    }

    static func makeHighVolumeStatusPresentation() -> DashboardAlertStatusPresentation {
        var states: [AlertState] = []
        states.reserveCapacity(143)
        for index in 0..<14 {
            states.append(
                makeAlert(ruleID: "edge/crit-\(index)", status: .firing, severity: .critical, sinceOffset: -300)
            )
        }
        for index in 0..<114 {
            states.append(
                makeAlert(ruleID: "edge/warn-\(index)", status: .firing, severity: .warning, sinceOffset: -600)
            )
        }
        for index in 0..<12 {
            states.append(
                makeAlert(ruleID: "edge/pend-\(index)", status: .pending, severity: .warning, sinceOffset: -90)
            )
        }
        for index in 0..<3 {
            states.append(
                makeAlert(ruleID: "edge/ok-\(index)", status: .ok, severity: .info, sinceOffset: -3_600)
            )
        }
        return DashboardAlertStatusPresentation.build(
            snapshot: AlertsSnapshot(states: states, history: []),
            filter: DashboardAlertFilter()
        )
    }

    static func makeAlertListPresentation() -> DashboardAlertListPresentation {
        let states: [AlertState] = [
            AlertState(
                ruleID: "gameserver-tick-overrun-p99",
                groupKey: "server_id=node-1",
                status: .firing,
                severity: .critical,
                since: referenceNow.addingTimeInterval(-211),
                lastEvaluatedAt: referenceNow,
                lastValue: 62.2,
                lastMessage: "Metric game.tick.duration_ms (p99) [server_id=node-1] = 62.2 breached threshold (> 40)"
            ),
            AlertState(
                ruleID: "gameserver-new-issue",
                groupKey: "5cd470d73948cb93",
                status: .firing,
                severity: .warning,
                since: referenceNow.addingTimeInterval(-2_300),
                lastEvaluatedAt: referenceNow,
                lastValue: 6,
                lastMessage: "Unresolved issue 5cd470d73948cb93: WriteConflictError: pebble batch commit timed out"
            ),
            AlertState(
                ruleID: "gameserver-warn-log-rate",
                groupKey: nil,
                status: .firing,
                severity: .warning,
                since: referenceNow.addingTimeInterval(-238),
                lastEvaluatedAt: referenceNow,
                lastValue: 4,
                lastMessage: "Matched 4 logs in 5m0s (threshold > 1)"
            ),
            AlertState(
                ruleID: "checkout-queue-lag-spike",
                groupKey: "worker=eu-west-2",
                status: .pending,
                severity: .warning,
                since: referenceNow.addingTimeInterval(-135),
                lastEvaluatedAt: referenceNow,
                lastValue: 148,
                lastMessage: "Pending evaluation: queue lag above 100ms across 2 intervals"
            ),
        ]
        return DashboardAlertListPresentation.build(
            snapshot: AlertsSnapshot(states: states, history: []),
            filter: DashboardAlertFilter(states: [.firing, .pending]),
            now: referenceNow
        )
    }

    static func alertStatusCard(
        title: String = "Alert Status",
        presentation: DashboardAlertStatusPresentation
    ) -> some View {
        DashboardWidgetCardShell(
            title: title,
            subtitle: presentation.subtitle,
            severity: presentation.cardSeverity,
            headerStatus: presentation.headerStatus,
            accessibilityValueText: presentation.accessibilityValue
        ) {
            DashboardAlertStatusWidgetView(presentation: presentation)
        }
    }

    static func alertListCard(
        title: String = "Firing Alerts",
        presentation: DashboardAlertListPresentation
    ) -> some View {
        DashboardWidgetCardShell(
            title: title,
            subtitle: presentation.subtitle,
            severity: presentation.cardSeverity,
            headerStatus: presentation.headerStatus,
            accessibilityValueText: presentation.accessibilityValue
        ) {
            DashboardAlertListWidgetView(
                presentation: presentation,
                effectiveTimeRange: .last1Hour,
                onSelectRule: { _ in }
            )
        }
    }

    static func statFillerCard(_ spec: StatFillerSpec) -> some View {
        DashboardWidgetCardShell(
            title: spec.title,
            subtitle: spec.subtitle,
            severity: spec.severity,
            headerStatus: spec.headerStatus
        ) {
            StatWidgetView(
                title: spec.title,
                rowHeight: .medium,
                outcome: .loaded(
                    StatWidgetPresentation(
                        value: spec.value,
                        formattedValue: spec.formattedValue,
                        aggregation: spec.aggregation,
                        unit: spec.unit,
                        severity: spec.severity,
                        targetProgress: nil,
                        comparison: nil,
                        sparklineSegments: [],
                        sparklineTimeDomain: referenceNow.addingTimeInterval(-3_600)...referenceNow,
                        subtitle: spec.subtitle,
                        accessibilitySummary: spec.formattedValue
                    )
                )
            )
        }
    }

    static func sectionBanner(_ text: String) -> some View {
        Text(text)
            .font(ObserveTypography.sectionHeader)
            .tracking(ObserveTypography.sectionHeaderTracking)
            .foregroundStyle(ObserveColors.textTertiary)
    }

    static func sidebarColumn(width: CGFloat, topPadding: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("Dashboards")
                .font(ObserveTypography.sectionHeader)
                .foregroundStyle(ObserveColors.textTertiary)
            Label("On call", systemImage: "bell.badge")
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
            Label("Game Server Health", systemImage: "square.grid.2x2")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(ObserveColors.surfaceSelected)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            Spacer(minLength: 0)
        }
        .padding(.horizontal, ObserveSpacing.lg)
        .padding(.top, topPadding)
        .padding(.bottom, ObserveSpacing.lg)
        .frame(minWidth: width, maxWidth: width, maxHeight: .infinity, alignment: .topLeading)
        .background(ObserveColors.backgroundSecondary)
    }

    private static func makeAlert(
        ruleID: String,
        status: AlertStatus,
        severity: AlertSeverity,
        sinceOffset: TimeInterval
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            status: status,
            severity: severity,
            since: referenceNow.addingTimeInterval(sinceOffset),
            lastEvaluatedAt: referenceNow
        )
    }
}
