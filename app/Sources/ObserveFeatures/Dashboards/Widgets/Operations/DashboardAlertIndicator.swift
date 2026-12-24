// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Four-state alert status indicator contract fed from operational alert evaluation into
/// dashboard catalog and sidebar rows.
///
/// Explicitly distinguishes unavailable/loading/failed alert evidence (``unknown``) from
/// verified healthy alert rules (``healthy``) so boards never show a false-healthy cue before
/// alert data loads or when alert fetches fail.
public enum DashboardAlertIndicatorState: String, Sendable, Hashable, CaseIterable {
    /// At least one matching alert rule is currently firing (red indicator).
    case firing
    /// Zero matching firing rules and at least one matching rule is pending (amber indicator).
    case pending
    /// Alert evidence loaded and zero matching rules are firing or pending (no indicator dot).
    case healthy
    /// Alert evidence is loading, failed, idle, or otherwise unavailable (explicit unknown state).
    case unknown

    /// Whether a colored active-alert status dot should be rendered.
    public var showsActiveDot: Bool {
        self == .firing || self == .pending
    }

    /// Whether an explicit non-healthy unknown/loading cue should be rendered.
    public var showsUnknownCue: Bool {
        self == .unknown
    }

    /// Semantic severity tint for active alert states, or `nil` when healthy or unknown.
    public var severity: ObserveSeverity? {
        switch self {
        case .firing:
            return .critical
        case .pending:
            return .warning
        case .healthy, .unknown:
            return nil
        }
    }

    /// Concise non-color accessibility label for this indicator state.
    public var defaultAccessibilityLabel: String {
        switch self {
        case .firing:
            return "Firing alerts"
        case .pending:
            return "Pending alerts"
        case .healthy:
            return "Healthy alerts"
        case .unknown:
            return "Alert status unknown"
        }
    }
}

/// Complete board-level alert indicator summary derived from shared alert evidence and
/// optional ruleset scopes.
public struct DashboardAlertIndicator: Sendable, Hashable {
    public let state: DashboardAlertIndicatorState
    public let firingCount: Int
    public let pendingCount: Int
    public let healthyCount: Int
    public let accessibilityLabel: String

    /// `true` when derived from a loaded ``AlertsSnapshot`` rather than unavailable/loading state.
    public var hasAvailableEvidence: Bool {
        state != .unknown
    }

    public init(
        state: DashboardAlertIndicatorState,
        firingCount: Int = 0,
        pendingCount: Int = 0,
        healthyCount: Int = 0,
        accessibilityLabel: String? = nil
    ) {
        self.state = state
        self.firingCount = max(0, firingCount)
        self.pendingCount = max(0, pendingCount)
        self.healthyCount = max(0, healthyCount)
        self.accessibilityLabel =
            accessibilityLabel
            ?? Self.makeAccessibilityLabel(
                state: state,
                firingCount: max(0, firingCount),
                pendingCount: max(0, pendingCount),
                healthyCount: max(0, healthyCount)
            )
    }

    /// Explicit unknown indicator used when alert evidence is loading, failed, or unavailable.
    public static func unknown(reason: String = "Alert status unknown") -> DashboardAlertIndicator {
        DashboardAlertIndicator(
            state: .unknown,
            firingCount: 0,
            pendingCount: 0,
            healthyCount: 0,
            accessibilityLabel: reason
        )
    }

    /// Derives a board alert indicator from a shared ``Loadable`` alert snapshot and an optional
    /// single ruleset filter (`nil` matches every rule in the snapshot).
    public static func derive(
        from snapshotState: Loadable<AlertsSnapshot>?,
        ruleset: String? = nil
    ) -> DashboardAlertIndicator {
        let filters = [DashboardAlertFilter(ruleset: ruleset)]
        return derive(from: snapshotState, matchingAnyOf: filters)
    }

    /// Derives a board alert indicator from a shared ``Loadable`` alert snapshot scoped to the
    /// union of `filters` (an empty filter list or any unscoped filter matches every rule).
    public static func derive(
        from snapshotState: Loadable<AlertsSnapshot>?,
        matchingAnyOf filters: [DashboardAlertFilter]
    ) -> DashboardAlertIndicator {
        guard let snapshotState else {
            return .unknown(reason: "Alert status unavailable")
        }

        switch snapshotState {
        case .idle, .loading:
            return .unknown(reason: "Loading alert status")
        case .failed:
            return .unknown(reason: "Alert status unavailable")
        case .loaded(let snapshot):
            return derive(from: snapshot, matchingAnyOf: filters)
        }
    }

    /// Derives a board alert indicator from a loaded ``AlertsSnapshot`` scoped to the union of
    /// `filters` (an empty filter list or any filter with `ruleset == nil` matches every rule).
    public static func derive(
        from snapshot: AlertsSnapshot,
        matchingAnyOf filters: [DashboardAlertFilter] = []
    ) -> DashboardAlertIndicator {
        let matchingStates: [AlertState]
        if filters.isEmpty || filters.contains(where: { $0.ruleset == nil }) {
            matchingStates = snapshot.states
        } else {
            matchingStates = snapshot.states.filter { alertState in
                filters.contains { $0.matches(ruleID: alertState.ruleID) }
            }
        }

        var firingCount = 0
        var pendingCount = 0
        var healthyCount = 0
        for alertState in matchingStates {
            switch alertState.status {
            case .firing:
                firingCount += 1
            case .pending:
                pendingCount += 1
            case .ok:
                healthyCount += 1
            }
        }

        let resolvedState: DashboardAlertIndicatorState
        if firingCount > 0 {
            resolvedState = .firing
        } else if pendingCount > 0 {
            resolvedState = .pending
        } else {
            resolvedState = .healthy
        }

        return DashboardAlertIndicator(
            state: resolvedState,
            firingCount: firingCount,
            pendingCount: pendingCount,
            healthyCount: healthyCount
        )
    }

    /// Derives the board-level alert indicator from an active ``DashboardStore``, respecting the
    /// resolved ruleset scopes of the board's planned alert widgets.
    ///
    /// Returns ``DashboardAlertIndicatorState/unknown`` whenever alert evidence has failed or
    /// encountered a refresh error, even if a stale last-good snapshot is retained on the store.
    @MainActor
    public static func derive(from store: DashboardStore) -> DashboardAlertIndicator {
        let alertsKey = DashboardRequestKey.alerts(CanonicalAlertRequest())
        guard let requestEntry = store.requestState(for: alertsKey) else {
            return .unknown(reason: "Alert status unavailable")
        }
        if requestEntry.effectiveError != nil {
            return .unknown(reason: "Alert status unavailable")
        }
        guard let alertsState = store.alertsRequestState else {
            return .unknown(reason: "Alert status unavailable")
        }

        let alertFilters: [DashboardAlertFilter] =
            store.plan?.allWidgets.compactMap { widgetPlan in
                guard case .executable(let execution) = widgetPlan.state,
                    case .alerts = execution.primaryRequest
                else {
                    return nil
                }
                return execution.alertFilter ?? DashboardAlertFilter()
            } ?? []

        return derive(from: alertsState, matchingAnyOf: alertFilters)
    }

    private static func makeAccessibilityLabel(
        state: DashboardAlertIndicatorState,
        firingCount: Int,
        pendingCount: Int,
        healthyCount: Int
    ) -> String {
        switch state {
        case .firing:
            let firingText = firingCount == 1 ? "1 firing alert" : "\(firingCount) firing alerts"
            if pendingCount > 0 {
                return "\(firingText), \(pendingCount) pending"
            }
            return firingText
        case .pending:
            return pendingCount == 1 ? "1 pending alert" : "\(pendingCount) pending alerts"
        case .healthy:
            if healthyCount == 0 {
                return "No active alerts"
            }
            let ruleWord = healthyCount == 1 ? "alert rule" : "alert rules"
            return "All \(healthyCount) \(ruleWord) healthy"
        case .unknown:
            return state.defaultAccessibilityLabel
        }
    }
}

/// Compact visual badge rendering ``DashboardAlertIndicator`` for catalog and sidebar rows.
///
/// Renders red for firing, amber for pending-only, nothing for verified healthy, and an explicit
/// neutral unknown/loading cue (never a healthy dot) when alert evidence is unavailable.
@MainActor
public struct DashboardAlertIndicatorBadge: View {
    public let indicator: DashboardAlertIndicator

    public init(indicator: DashboardAlertIndicator) {
        self.indicator = indicator
    }

    public var body: some View {
        switch indicator.state {
        case .firing:
            Circle()
                .fill(ObserveColors.severityCritical)
                .frame(width: 8, height: 8)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(indicator.accessibilityLabel)
        case .pending:
            Circle()
                .fill(ObserveColors.severityWarning)
                .frame(width: 8, height: 8)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(indicator.accessibilityLabel)
        case .healthy:
            EmptyView()
        case .unknown:
            Circle()
                .strokeBorder(
                    ObserveColors.textTertiary,
                    style: StrokeStyle(lineWidth: 1.5, dash: [2, 2])
                )
                .frame(width: 8, height: 8)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(indicator.accessibilityLabel)
        }
    }
}
