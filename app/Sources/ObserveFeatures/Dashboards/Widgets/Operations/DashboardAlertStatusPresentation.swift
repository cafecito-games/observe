// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure operational formatting helpers shared across dashboard alert widgets.
internal enum DashboardAlertFormatting: Sendable {
    /// Formats a non-negative elapsed duration compactly (e.g. `"42s"`, `"12m"`, `"2h 15m"`).
    static func compactDuration(
        seconds: TimeInterval,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard seconds.isFinite else {
            return "0s"
        }
        let clamped = max(0, seconds)
        if clamped < 60 {
            return "\(Int(clamped.rounded(.down)))s"
        }
        return ObserveDurationFormatter.format(seconds: clamped, locale: locale)
    }

    /// Maps an ``AlertState`` status and severity to its visual ``ObserveSeverity`` token.
    static func observeSeverity(for status: AlertStatus, severity: AlertSeverity) -> ObserveSeverity {
        switch status {
        case .ok:
            return .healthy
        case .pending:
            return .warning
        case .firing:
            switch severity {
            case .critical:
                return .critical
            case .warning:
                return .warning
            case .info:
                return .neutral
            }
        }
    }

    static func statusBadgeLabel(for status: AlertStatus) -> String {
        switch status {
        case .firing:
            return "FIRING"
        case .pending:
            return "PENDING"
        case .ok:
            return "OK"
        }
    }

    static func statusTooltipLabel(for status: AlertStatus) -> String {
        switch status {
        case .firing:
            return "Firing"
        case .pending:
            return "Pending"
        case .ok:
            return "OK"
        }
    }

    static func statusIconName(for status: AlertStatus) -> String {
        switch status {
        case .firing:
            return "exclamationmark.triangle.fill"
        case .pending:
            return "clock.fill"
        case .ok:
            return "checkmark.circle.fill"
        }
    }

    static func severityLabel(for severity: AlertSeverity) -> String {
        switch severity {
        case .critical:
            return "CRITICAL"
        case .warning:
            return "WARNING"
        case .info:
            return "INFO"
        }
    }
}

private struct AlertStatusTally: Sendable {
    var firing = 0
    var pending = 0
    var healthy = 0
    var criticalFiring = 0
    var warningFiring = 0
    var infoFiring = 0

    var counts: NowSummaryCounts {
        NowSummaryCounts(firing: firing, pending: pending, healthy: healthy)
    }

    init(states: [AlertState]) {
        for state in states {
            switch state.status {
            case .firing:
                firing += 1
                recordFiringSeverity(state.severity)
            case .pending:
                pending += 1
            case .ok:
                healthy += 1
            }
        }
    }

    private mutating func recordFiringSeverity(_ severity: AlertSeverity) {
        switch severity {
        case .critical:
            criticalFiring += 1
        case .warning:
            warningFiring += 1
        case .info:
            infoFiring += 1
        }
    }

    func firingSeverityParts() -> [String] {
        var parts: [String] = []
        if criticalFiring > 0 {
            parts.append("\(criticalFiring) critical")
        }
        if warningFiring > 0 {
            parts.append("\(warningFiring) warning")
        }
        if infoFiring > 0 {
            parts.append("\(infoFiring) info")
        }
        return parts
    }
}

/// Pure presentation model for the `alert_status` dashboard widget.
public struct DashboardAlertStatusPresentation: Sendable, Hashable {
    public let counts: NowSummaryCounts
    public let criticalFiringCount: Int
    public let warningFiringCount: Int
    public let infoFiringCount: Int
    public let ruleset: String?
    public let cardSeverity: ObserveSeverity
    public let headerStatus: DashboardWidgetHeaderStatus
    public let subtitle: String?
    public let severitySummary: String?
    public let emptyTitle: String
    public let emptySubtitle: String
    public let accessibilityValue: String

    public var isEmpty: Bool {
        counts.total == 0
    }

    /// Deterministic firing, pending, and healthy status buckets shared across regular, compact,
    /// and stacked layouts so spoken VoiceOver labels stay identical in every mode.
    public var statusBuckets: [DashboardAlertStatusBucket] {
        [
            DashboardAlertStatusBucket(
                id: "firing",
                uppercaseLabel: "FIRING",
                titleCaseLabel: "Firing",
                systemImage: "exclamationmark.triangle.fill",
                count: counts.firing,
                accentSeverity: counts.firing > 0 ? .critical : .neutral
            ),
            DashboardAlertStatusBucket(
                id: "pending",
                uppercaseLabel: "PENDING",
                titleCaseLabel: "Pending",
                systemImage: "clock.fill",
                count: counts.pending,
                accentSeverity: counts.pending > 0 ? .warning : .neutral
            ),
            DashboardAlertStatusBucket(
                id: "healthy",
                uppercaseLabel: "HEALTHY",
                titleCaseLabel: "Healthy",
                systemImage: "checkmark.circle.fill",
                count: counts.healthy,
                accentSeverity: counts.healthy > 0 ? .healthy : .neutral
            ),
        ]
    }

    /// Builds a deterministic `alert_status` presentation from the shared board ``AlertsSnapshot``
    /// and resolved ``DashboardAlertFilter`` (exact `"<ruleset>/"` prefix when configured).
    public static func build(
        snapshot: AlertsSnapshot,
        filter: DashboardAlertFilter
    ) -> DashboardAlertStatusPresentation {
        let matching = snapshot.states.filter { filter.matches(ruleID: $0.ruleID) }
        let tally = AlertStatusTally(states: matching)
        let counts = tally.counts
        let cardSeverity = resolveCardSeverity(counts: counts, criticalFiring: tally.criticalFiring)
        let emptySubtitle =
            filter.ruleset.map { "No alert rules matched ruleset '\($0)'." }
            ?? "No alert rules are currently configured on this server."

        return DashboardAlertStatusPresentation(
            counts: counts,
            criticalFiringCount: tally.criticalFiring,
            warningFiringCount: tally.warningFiring,
            infoFiringCount: tally.infoFiring,
            ruleset: filter.ruleset,
            cardSeverity: cardSeverity,
            headerStatus: makeHeaderStatus(counts: counts, cardSeverity: cardSeverity),
            subtitle: filter.ruleset.map { "ruleset: \($0)" },
            severitySummary: makeSeveritySummary(tally: tally),
            emptyTitle: "No alert rules",
            emptySubtitle: emptySubtitle,
            accessibilityValue: makeAccessibilityValue(tally: tally, ruleset: filter.ruleset)
        )
    }

    private static func resolveCardSeverity(
        counts: NowSummaryCounts,
        criticalFiring: Int
    ) -> ObserveSeverity {
        if criticalFiring > 0 {
            return .critical
        }
        if counts.firing > 0 || counts.pending > 0 {
            return .warning
        }
        return counts.healthy > 0 ? .healthy : .neutral
    }

    private static func makeHeaderStatus(
        counts: NowSummaryCounts,
        cardSeverity: ObserveSeverity
    ) -> DashboardWidgetHeaderStatus {
        if counts.firing > 0 {
            return DashboardWidgetHeaderStatus(
                label: "\(counts.firing) FIRING",
                systemImage: "exclamationmark.triangle.fill",
                severity: cardSeverity
            )
        }
        if counts.pending > 0 {
            return DashboardWidgetHeaderStatus(
                label: "\(counts.pending) PENDING",
                systemImage: "clock.fill",
                severity: .warning
            )
        }
        if counts.healthy > 0 {
            return DashboardWidgetHeaderStatus(
                label: "HEALTHY",
                systemImage: "checkmark.circle.fill",
                severity: .healthy
            )
        }
        return DashboardWidgetHeaderStatus(
            label: "NO RULES",
            systemImage: "bell.slash",
            severity: .neutral
        )
    }

    private static func makeSeveritySummary(tally: AlertStatusTally) -> String? {
        if tally.firing > 0 {
            return "\(tally.firingSeverityParts().joined(separator: " · ")) firing"
        }
        if tally.pending > 0 {
            let ruleWord = tally.pending == 1 ? "rule" : "rules"
            return "\(tally.pending) \(ruleWord) pending evaluation"
        }
        return nil
    }

    private static func makeAccessibilityValue(
        tally: AlertStatusTally,
        ruleset: String?
    ) -> String {
        let scopePrefix = ruleset.map { "Ruleset \($0): " } ?? ""
        if tally.counts.total == 0 {
            return "\(scopePrefix)No matching alert rules"
        }
        let breakdown = tally.firingSeverityParts()
        let firingPart =
            breakdown.isEmpty
            ? "\(tally.firing) firing"
            : "\(tally.firing) firing (\(breakdown.joined(separator: ", ")))"
        return "\(scopePrefix)\(firingPart), \(tally.pending) pending, \(tally.healthy) healthy"
    }
}
