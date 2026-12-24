// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Four-state alert status indicator for a dashboard row in the iPad sidebar and compact catalog.
///
/// Enforces the fail-closed contract:
/// - `.firing`: at least one matching alert is currently firing (red dot).
/// - `.pending`: no matching firing alerts, at least one matching pending alert (amber dot).
/// - `.healthy`: alert evidence is loaded (or the loaded board has no alert widgets) and no
///   matching alerts are firing or pending (renders no dot).
/// - `.unknown`: board document or alert evidence is loading, unavailable, failed, or depends on
///   an unresolved template variable — never renders a healthy dot.
public enum DashboardBoardAlertIndicator: Sendable, Hashable {
    case firing(count: Int)
    case pending(count: Int)
    case healthy
    case unknown

    /// Concise VoiceOver description independent of color, or `nil` when healthy/no indicator.
    public var accessibilityLabel: String? {
        switch self {
        case .firing(let count):
            return count == 1 ? "1 firing alert" : "\(count) firing alerts"
        case .pending(let count):
            return count == 1 ? "1 pending alert" : "\(count) pending alerts"
        case .healthy:
            return nil
        case .unknown:
            return "Alert status unknown"
        }
    }

    /// `true` when the indicator renders a visible status cue in the catalog row.
    public var isVisible: Bool {
        switch self {
        case .firing,
            .pending,
            .unknown:
            return true
        case .healthy:
            return false
        }
    }
}

/// Pure resolver deriving ``DashboardBoardAlertIndicator`` from a catalog entry and alert evidence.
public enum DashboardBoardAlertIndicatorResolver: Sendable {
    private struct AlertMatchKey: Hashable {
        let ruleID: String
        let groupKey: String?
    }

    private enum WidgetScope {
        case unresolved
        case resolved(ruleset: String?, allowedStates: Set<AlertStatus>?)
    }

    /// Resolves the four-state indicator for `entry` against `alertsState`.
    ///
    /// Fails closed to `.unknown` whenever the board document has not decoded or alert evidence is
    /// idle, loading, or failed for a board containing alert widgets.
    public static func resolve(
        entry: DashboardCatalogEntry,
        alertsState: Loadable<AlertsSnapshot>,
        viewerState: DashboardViewerState = DashboardViewerState(),
        metricDiscovery: DashboardMetricDiscovery = DashboardMetricDiscovery()
    ) -> DashboardBoardAlertIndicator {
        guard let document = entry.effectiveDocument else {
            return .unknown
        }
        return resolve(
            document: document,
            alertsState: alertsState,
            viewerState: viewerState,
            metricDiscovery: metricDiscovery
        )
    }

    /// Resolves the four-state indicator for a decoded `document` against `alertsState`.
    public static func resolve(
        document: DashboardDocument,
        alertsState: Loadable<AlertsSnapshot>,
        viewerState: DashboardViewerState = DashboardViewerState(),
        metricDiscovery: DashboardMetricDiscovery = DashboardMetricDiscovery()
    ) -> DashboardBoardAlertIndicator {
        let alertWidgets = collectAlertWidgets(in: document)
        guard !alertWidgets.isEmpty else {
            return .healthy
        }

        guard case .loaded(let snapshot) = alertsState else {
            return .unknown
        }

        let resolution = DashboardVariableResolver.resolve(
            document: document,
            viewerState: viewerState,
            metricDiscovery: metricDiscovery
        )

        var firingMatches: Set<AlertMatchKey> = []
        var pendingMatches: Set<AlertMatchKey> = []
        var hasUnresolvedScope = false

        for widget in alertWidgets {
            let scope = resolveScope(for: widget, resolution: resolution)
            switch scope {
            case .unresolved:
                hasUnresolvedScope = true
            case .resolved(let ruleset, let allowedStates):
                collectMatches(
                    from: snapshot.states,
                    ruleset: ruleset,
                    allowedStates: allowedStates,
                    firingMatches: &firingMatches,
                    pendingMatches: &pendingMatches
                )
            }
        }

        if !firingMatches.isEmpty {
            return .firing(count: firingMatches.count)
        }
        if !pendingMatches.isEmpty {
            return .pending(count: pendingMatches.count)
        }
        if hasUnresolvedScope {
            return .unknown
        }
        return .healthy
    }

    private static func collectAlertWidgets(in document: DashboardDocument) -> [DashboardWidget] {
        var widgets: [DashboardWidget] = []
        for section in document.sections {
            for row in section.rows {
                for widget in row.widgets {
                    switch widget.kind {
                    case .known(.alertStatus),
                        .known(.alertList):
                        widgets.append(widget)
                    default:
                        continue
                    }
                }
            }
        }
        return widgets
    }

    private static func resolveScope(
        for widget: DashboardWidget,
        resolution: DashboardVariableResolver.Resolution
    ) -> WidgetScope {
        let allowedStates: Set<AlertStatus>?
        if widget.kind == .known(.alertList), !widget.states.isEmpty {
            allowedStates = Set(widget.states)
        } else {
            allowedStates = nil
        }

        guard let rawRuleset = widget.ruleset else {
            return .resolved(ruleset: nil, allowedStates: allowedStates)
        }

        switch DashboardVariableResolver.substitute(
            rawRuleset,
            selectedValues: resolution.selectedValues,
            declaredNames: resolution.declaredNames
        ) {
        case .resolved(let substituted):
            let trimmed = substituted.trimmingCharacters(in: .whitespacesAndNewlines)
            return .resolved(
                ruleset: trimmed.isEmpty ? nil : substituted,
                allowedStates: allowedStates
            )
        case .failure:
            return .unresolved
        }
    }

    private static func collectMatches(
        from states: [AlertState],
        ruleset: String?,
        allowedStates: Set<AlertStatus>?,
        firingMatches: inout Set<AlertMatchKey>,
        pendingMatches: inout Set<AlertMatchKey>
    ) {
        let requiredPrefix = ruleset.map { "\($0)/" }
        for state in states {
            if let requiredPrefix, !state.ruleID.hasPrefix(requiredPrefix) {
                continue
            }
            if let allowedStates, !allowedStates.contains(state.status) {
                continue
            }
            let key = AlertMatchKey(ruleID: state.ruleID, groupKey: state.groupKey)
            switch state.status {
            case .firing:
                firingMatches.insert(key)
            case .pending:
                pendingMatches.insert(key)
            case .ok:
                continue
            }
        }
    }
}

/// Visual rendering of ``DashboardBoardAlertIndicator`` for sidebar and compact catalog rows.
@MainActor
public struct DashboardBoardAlertIndicatorView: View {
    public let indicator: DashboardBoardAlertIndicator

    public init(indicator: DashboardBoardAlertIndicator) {
        self.indicator = indicator
    }

    public var body: some View {
        Group {
            switch indicator {
            case .firing:
                Circle()
                    .fill(ObserveColors.severityCritical)
                    .frame(width: 7, height: 7)
            case .pending:
                Circle()
                    .fill(ObserveColors.severityWarning)
                    .frame(width: 7, height: 7)
            case .unknown:
                Circle()
                    .strokeBorder(
                        ObserveColors.textTertiary,
                        style: StrokeStyle(lineWidth: 1.25, dash: [2, 1.5])
                    )
                    .frame(width: 7, height: 7)
            case .healthy:
                Color.clear
                    .frame(width: 7, height: 7)
            }
        }
        .accessibilityHidden(true)
    }
}
