// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

private struct AlertListEmptyCopy: Sendable {
    let systemImage: String
    let title: String
    let subtitle: String
}

/// Single deterministic row inside an `alert_list` dashboard widget.
///
/// Uses only authoritative structured fields from ``AlertState`` (`ruleID`, `groupKey`, `status`,
/// `severity`, `since`, `lastValue`, and raw `lastMessage`); never parses message text as authority.
public struct DashboardAlertListRow: Sendable, Hashable, Identifiable {
    public let id: String
    public let ruleID: String
    public let groupKey: String?
    public let status: AlertStatus
    public let severity: AlertSeverity
    public let observeSeverity: ObserveSeverity
    public let statusBadgeLabel: String
    public let statusTooltipLabel: String
    public let statusIconName: String
    public let severityLabel: String
    public let formattedLastValue: String?
    public let rawMessage: String?
    public let durationLabel: String
    public let accessibilityLabel: String

    public static func make(
        from state: AlertState,
        now: Date,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> DashboardAlertListRow {
        let formattedValue = state.lastValue.flatMap { value in
            value.isFinite ? ObserveMetricValueFormatter.format(value, locale: locale) : nil
        }
        let trimmedGroupKey = trimmedNonEmpty(state.groupKey)
        let trimmedMessage = trimmedNonEmpty(state.lastMessage)
        let duration = DashboardAlertFormatting.compactDuration(
            seconds: max(0, now.timeIntervalSince(state.since)),
            locale: locale
        )

        return DashboardAlertListRow(
            id: state.id,
            ruleID: state.ruleID,
            groupKey: trimmedGroupKey,
            status: state.status,
            severity: state.severity,
            observeSeverity: DashboardAlertFormatting.observeSeverity(for: state.status, severity: state.severity),
            statusBadgeLabel: DashboardAlertFormatting.statusBadgeLabel(for: state.status),
            statusTooltipLabel: DashboardAlertFormatting.statusTooltipLabel(for: state.status),
            statusIconName: DashboardAlertFormatting.statusIconName(for: state.status),
            severityLabel: DashboardAlertFormatting.severityLabel(for: state.severity),
            formattedLastValue: formattedValue,
            rawMessage: trimmedMessage,
            durationLabel: duration,
            accessibilityLabel: makeSpokenLabel(
                state: state,
                groupKey: trimmedGroupKey,
                duration: duration,
                formattedValue: formattedValue,
                message: trimmedMessage
            )
        )
    }

    private static func trimmedNonEmpty(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    private static func makeSpokenLabel(
        state: AlertState,
        groupKey: String?,
        duration: String,
        formattedValue: String?,
        message: String?
    ) -> String {
        var parts: [String] = [state.ruleID]
        if let groupKey {
            parts.append(groupKey)
        }
        parts.append("\(state.severity.rawValue) severity")
        parts.append("\(state.status.rawValue) for \(duration)")
        if let formattedValue {
            parts.append("last value \(formattedValue)")
        }
        if let message {
            parts.append(message)
        }
        return parts.joined(separator: ", ")
    }
}

/// Complete pure presentation model for the `alert_list` dashboard widget.
public struct DashboardAlertListPresentation: Sendable, Hashable {
    public let rows: [DashboardAlertListRow]
    public let totalMatchingCount: Int
    public let isTruncated: Bool
    public let truncationCaption: String?
    public let ruleset: String?
    public let filteredStates: [AlertStatus]
    public let cardSeverity: ObserveSeverity
    public let headerStatus: DashboardWidgetHeaderStatus
    public let subtitle: String?
    public let emptySystemImage: String
    public let emptyTitle: String
    public let emptySubtitle: String
    public let accessibilityValue: String

    public var isEmpty: Bool {
        rows.isEmpty
    }

    /// Builds a deterministic `alert_list` presentation from the shared ``AlertsSnapshot`` and
    /// resolved ``DashboardAlertFilter``:
    /// 1. Filters by exact `"<ruleset>/"` prefix when configured and declared `states` (empty = all).
    /// 2. Orders `firing` -> `pending` -> `ok`, severity descending, `since` ascending, stable ID ascending.
    /// 3. Applies `limit` after sorting.
    public static func build(
        snapshot: AlertsSnapshot,
        filter: DashboardAlertFilter,
        now: Date,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> DashboardAlertListPresentation {
        let rulesetMatching = snapshot.states.filter { filter.matches(ruleID: $0.ruleID) }
        let allowedStates = Set(filter.states)
        let matching = rulesetMatching.filter { state in
            allowedStates.isEmpty || allowedStates.contains(state.status)
        }
        .sorted(by: DashboardAlertFilter.compareAlertStates)

        let bounded = filter.limit.map { Array(matching.prefix($0)) } ?? matching
        let isTruncated = matching.count > bounded.count
        let rows = bounded.map { DashboardAlertListRow.make(from: $0, now: now, locale: locale) }
        let healthyInScope = rulesetMatching.count { $0.status == .ok }
        let cardSeverity = resolveCardSeverity(matching: matching, healthyInScope: healthyInScope)
        let emptyCopy = makeEmptyCopy(filter: filter, healthyInScope: healthyInScope)

        return DashboardAlertListPresentation(
            rows: rows,
            totalMatchingCount: matching.count,
            isTruncated: isTruncated,
            truncationCaption: isTruncated ? "Showing \(bounded.count) of \(matching.count) matching alerts" : nil,
            ruleset: filter.ruleset,
            filteredStates: filter.states,
            cardSeverity: cardSeverity,
            headerStatus: makeHeaderStatus(
                matching: matching,
                healthyInScope: healthyInScope,
                cardSeverity: cardSeverity
            ),
            subtitle: makeSubtitle(filter: filter),
            emptySystemImage: emptyCopy.systemImage,
            emptyTitle: emptyCopy.title,
            emptySubtitle: emptyCopy.subtitle,
            accessibilityValue: makeAccessibilityValue(
                rows: rows,
                matching: matching,
                ruleset: filter.ruleset
            )
        )
    }

    private static func resolveCardSeverity(
        matching: [AlertState],
        healthyInScope: Int
    ) -> ObserveSeverity {
        if matching.contains(where: { $0.status == .firing && $0.severity == .critical }) {
            return .critical
        }
        if matching.contains(where: { $0.status == .firing || $0.status == .pending }) {
            return .warning
        }
        return healthyInScope > 0 ? .healthy : .neutral
    }

    private static func makeHeaderStatus(
        matching: [AlertState],
        healthyInScope: Int,
        cardSeverity: ObserveSeverity
    ) -> DashboardWidgetHeaderStatus {
        let firingCount = matching.count { $0.status == .firing }
        if firingCount > 0 {
            return DashboardWidgetHeaderStatus(
                label: "\(firingCount) FIRING",
                systemImage: "exclamationmark.triangle.fill",
                severity: cardSeverity
            )
        }
        let pendingCount = matching.count { $0.status == .pending }
        if pendingCount > 0 {
            return DashboardWidgetHeaderStatus(
                label: "\(pendingCount) PENDING",
                systemImage: "clock.fill",
                severity: .warning
            )
        }
        if !matching.isEmpty {
            return DashboardWidgetHeaderStatus(
                label: "\(matching.count) OK",
                systemImage: "checkmark.circle.fill",
                severity: .healthy
            )
        }
        if healthyInScope > 0 {
            return DashboardWidgetHeaderStatus(
                label: "ALL OK",
                systemImage: "checkmark.shield.fill",
                severity: .healthy
            )
        }
        return DashboardWidgetHeaderStatus(
            label: "NONE",
            systemImage: "bell.slash",
            severity: .neutral
        )
    }

    private static func makeSubtitle(filter: DashboardAlertFilter) -> String? {
        var parts: [String] = []
        if let ruleset = filter.ruleset {
            parts.append("ruleset: \(ruleset)")
        }
        if !filter.states.isEmpty {
            parts.append(filter.states.map(\.rawValue).joined(separator: ", "))
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private static func makeEmptyCopy(
        filter: DashboardAlertFilter,
        healthyInScope: Int
    ) -> AlertListEmptyCopy {
        let filtersActiveOnly = !filter.states.isEmpty && !filter.states.contains(.ok)
        if filtersActiveOnly && healthyInScope > 0 {
            let ruleWord = healthyInScope == 1 ? "rule is" : "rules are"
            let scopeText = filter.ruleset.map { " in ruleset '\($0)'" } ?? ""
            return AlertListEmptyCopy(
                systemImage: "checkmark.shield",
                title: "No active alerts",
                subtitle: "All \(healthyInScope) matching \(ruleWord)\(scopeText) healthy."
            )
        }
        if let ruleset = filter.ruleset {
            return AlertListEmptyCopy(
                systemImage: "bell.slash",
                title: "No matching alerts",
                subtitle: "No alert rules matched ruleset '\(ruleset)'."
            )
        }
        return AlertListEmptyCopy(
            systemImage: "bell.slash",
            title: "No matching alerts",
            subtitle: "No alert rules matched the configured filter."
        )
    }

    private static func makeAccessibilityValue(
        rows: [DashboardAlertListRow],
        matching: [AlertState],
        ruleset: String?
    ) -> String {
        let scopePrefix = ruleset.map { "Ruleset \($0): " } ?? ""
        if rows.isEmpty {
            return "\(scopePrefix)No matching alerts"
        }

        let firingCount = matching.count { $0.status == .firing }
        let pendingCount = matching.count { $0.status == .pending }
        let okCount = matching.count { $0.status == .ok }

        var stateCounts: [String] = []
        if firingCount > 0 {
            stateCounts.append("\(firingCount) firing")
        }
        if pendingCount > 0 {
            stateCounts.append("\(pendingCount) pending")
        }
        if okCount > 0 {
            stateCounts.append("\(okCount) healthy")
        }

        let prefix =
            matching.count > rows.count
            ? "Showing \(rows.count) of \(matching.count) matching alerts"
            : "\(rows.count) \(rows.count == 1 ? "alert" : "alerts")"
        return "\(scopePrefix)\(prefix): \(stateCounts.joined(separator: ", "))"
    }
}
