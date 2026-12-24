// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Explicit fail-closed reason why Glance alert takeover evidence is currently unavailable.
public enum DashboardGlanceAlertUnavailableReason: Sendable, Equatable {
    /// Alert snapshot is still loading or has not yet produced a result.
    case loading
    /// Alert fetch or refresh failed; stale snapshots are never treated as healthy.
    case failed(ObserveError)

    public var bannerTitle: String {
        switch self {
        case .loading:
            return "Alert status unavailable"
        case .failed:
            return "Alert status unavailable"
        }
    }

    public var accessibilityDescription: String {
        switch self {
        case .loading:
            return "Alert status unavailable while loading alert evidence."
        case .failed(let error):
            return "Alert status unavailable: \(error.localizedDescription)"
        }
    }
}

/// Deterministic takeover selection computed from live firing alerts meeting `glance.alert_takeover`.
public struct DashboardGlanceTakeoverSnapshot: Sendable, Equatable {
    /// Highest-priority firing alert selected by severity desc -> `since` asc -> stable ID asc.
    public let primaryAlert: AlertState
    /// All qualifying firing alerts in deterministic takeover priority order.
    public let matchingAlerts: [AlertState]
    /// Configured minimum takeover severity threshold from the dashboard document.
    public let thresholdLevel: DashboardAlertTakeoverLevel

    /// Number of additional qualifying firing alerts beyond ``primaryAlert``.
    public var additionalMatchingCount: Int {
        max(0, matchingAlerts.count - 1)
    }

    public init(
        primaryAlert: AlertState,
        matchingAlerts: [AlertState],
        thresholdLevel: DashboardAlertTakeoverLevel
    ) {
        self.primaryAlert = primaryAlert
        self.matchingAlerts = matchingAlerts
        self.thresholdLevel = thresholdLevel
    }
}

/// Honest evaluation result for Glance alert takeover evidence.
public enum DashboardGlanceAlertEvidenceStatus: Sendable, Equatable {
    /// `glance.alert_takeover` is omitted or `.none`.
    case disabled
    /// Alert evidence is loading or failed; never triggers takeover and never appears healthy.
    case unavailable(DashboardGlanceAlertUnavailableReason)
    /// Alert evidence loaded cleanly with zero firing alerts at or above the configured threshold.
    case clear
    /// One or more firing alerts meet or exceed the configured threshold; takeover is active.
    case takeover(DashboardGlanceTakeoverSnapshot)

    /// Active takeover snapshot if in `.takeover`, otherwise `nil`.
    public var takeoverSnapshot: DashboardGlanceTakeoverSnapshot? {
        if case .takeover(let snapshot) = self {
            return snapshot
        }
        return nil
    }

    /// Unavailable reason if alert status cannot be trusted, otherwise `nil`.
    public var unavailableReason: DashboardGlanceAlertUnavailableReason? {
        if case .unavailable(let reason) = self {
            return reason
        }
        return nil
    }
}

/// Pure, deterministic evaluator for Glance `alert_takeover` rules.
public enum DashboardGlanceAlertTakeoverEvaluator: Sendable {
    /// Evaluates shared alert evidence from ``DashboardStore`` against `level`.
    ///
    /// - `.none`: returns `.disabled`.
    /// - Missing/idle/loading/failed request state (including `refreshError != nil` on a stale snapshot):
    ///   returns `.unavailable(...)` so Glance never triggers takeover on broken evidence and never looks healthy.
    /// - Loaded clean snapshot: filters to `.firing` alerts meeting `level`, ordered by
    ///   `severity` descending -> `since` ascending -> stable `id` ascending.
    public static func evaluate(
        level: DashboardAlertTakeoverLevel,
        requestEntry: DashboardRequestEntryState?,
        alertsState: Loadable<AlertsSnapshot>?
    ) -> DashboardGlanceAlertEvidenceStatus {
        guard level != .none else {
            return .disabled
        }

        guard let requestEntry else {
            return .unavailable(.loading)
        }

        if let error = requestEntry.effectiveError {
            return .unavailable(.failed(error))
        }

        guard let alertsState else {
            return .unavailable(.loading)
        }

        switch alertsState {
        case .idle,
            .loading:
            return .unavailable(.loading)
        case .failed(let error):
            return .unavailable(.failed(error))
        case .loaded(let snapshot):
            let matching = sortTakeoverAlerts(
                snapshot.states.filter { alert in
                    alert.status == .firing && matchesThreshold(severity: alert.severity, level: level)
                }
            )
            guard let primary = matching.first else {
                return .clear
            }
            return .takeover(
                DashboardGlanceTakeoverSnapshot(
                    primaryAlert: primary,
                    matchingAlerts: matching,
                    thresholdLevel: level
                )
            )
        }
    }

    /// Returns `true` when `severity` meets or exceeds the configured takeover threshold `level`.
    public static func matchesThreshold(
        severity: AlertSeverity,
        level: DashboardAlertTakeoverLevel
    ) -> Bool {
        switch level {
        case .none:
            return false
        case .info:
            return true
        case .warning:
            return severity >= .warning
        case .critical:
            return severity >= .critical
        }
    }

    /// Deterministically orders qualifying firing alerts:
    /// 1. `severity` descending (`.critical` before `.warning` before `.info`)
    /// 2. `since` ascending (longest-firing alert first)
    /// 3. stable `id` ascending (`ruleID` or `ruleID:groupKey`)
    public static func sortTakeoverAlerts(_ alerts: [AlertState]) -> [AlertState] {
        alerts.sorted { lhs, rhs in
            if lhs.severity != rhs.severity {
                return lhs.severity > rhs.severity
            }
            if lhs.since != rhs.since {
                return lhs.since < rhs.since
            }
            return lhs.id < rhs.id
        }
    }
}

/// Pure presentation model for full-screen Glance alert takeover rendering and VoiceOver readout.
public struct DashboardGlanceTakeoverPresentation: Sendable, Equatable {
    public let alertInstanceID: String
    public let ruleID: String
    public let groupKey: String?
    public let severity: AlertSeverity
    public let observeSeverity: ObserveSeverity
    public let severityBadgeText: String
    public let severityIconName: String
    public let messageText: String?
    public let valueText: String?
    public let firingDurationText: String
    public let additionalAlertsText: String?
    public let accessibilitySummary: String

    private struct SeverityDisplay {
        let observeSeverity: ObserveSeverity
        let badgeText: String
        let iconName: String
    }

    public static func make(
        from snapshot: DashboardGlanceTakeoverSnapshot,
        now: Date
    ) -> DashboardGlanceTakeoverPresentation {
        let alert = snapshot.primaryAlert
        let display = severityDisplay(for: alert.severity)
        let trimmedMessage = alert.lastMessage?.trimmingCharacters(in: .whitespacesAndNewlines)
        let messageText = (trimmedMessage?.isEmpty == false) ? trimmedMessage : nil
        let valueText: String? = alert.lastValue.flatMap { value in
            value.isFinite ? ObserveMetricValueFormatter.format(value) : nil
        }

        let elapsed = max(0, now.timeIntervalSince(alert.since))
        let firingDurationText = "Firing for \(ObserveDurationFormatter.format(seconds: elapsed))"
        let additionalAlertsText = makeAdditionalAlertsText(count: snapshot.additionalMatchingCount)
        let summary = makeAccessibilitySummary(
            alert: alert,
            badgeText: display.badgeText,
            details: [messageText, valueText.map { "current value \($0)" }, firingDurationText, additionalAlertsText]
        )

        return DashboardGlanceTakeoverPresentation(
            alertInstanceID: alert.id,
            ruleID: alert.ruleID,
            groupKey: alert.groupKey,
            severity: alert.severity,
            observeSeverity: display.observeSeverity,
            severityBadgeText: display.badgeText,
            severityIconName: display.iconName,
            messageText: messageText,
            valueText: valueText,
            firingDurationText: firingDurationText,
            additionalAlertsText: additionalAlertsText,
            accessibilitySummary: summary
        )
    }

    private static func makeAdditionalAlertsText(count: Int) -> String? {
        if count == 1 {
            return "+1 other firing alert"
        }
        if count > 1 {
            return "+\(count) other firing alerts"
        }
        return nil
    }

    private static func makeAccessibilitySummary(
        alert: AlertState,
        badgeText: String,
        details: [String?]
    ) -> String {
        var parts: [String] = ["\(badgeText.lowercased()) alert takeover", alert.ruleID]
        if let groupKey = alert.groupKey, !groupKey.isEmpty {
            parts.append("group \(groupKey)")
        }
        for detail in details {
            if let detail, !detail.isEmpty {
                parts.append(detail)
            }
        }
        return parts.joined(separator: ", ")
    }

    private static func severityDisplay(for severity: AlertSeverity) -> SeverityDisplay {
        switch severity {
        case .critical:
            return SeverityDisplay(
                observeSeverity: .critical,
                badgeText: "CRITICAL ALERT",
                iconName: "exclamationmark.octagon.fill"
            )
        case .warning:
            return SeverityDisplay(
                observeSeverity: .warning,
                badgeText: "WARNING ALERT",
                iconName: "exclamationmark.triangle.fill"
            )
        case .info:
            return SeverityDisplay(
                observeSeverity: .neutral,
                badgeText: "INFO ALERT",
                iconName: "info.circle.fill"
            )
        }
    }
}
