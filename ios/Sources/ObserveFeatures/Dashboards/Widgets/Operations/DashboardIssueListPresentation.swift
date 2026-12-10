// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Resolved display state for one issue row's 24-hour event-rate sparkline inside an `issue_list` widget.
///
/// Row-local sparkline failures map to ``omitted`` so a failed detail fetch removes only that
/// sparkline without affecting the issue row or sibling rows.
public enum DashboardIssueRowSparkline: Sendable, Equatable {
    case loading
    case loaded(points: [ObserveChartPoint], timeRange: ClosedRange<Date>, totalEventsIn24Hours: Int)
    case omitted

    public static func make(from state: IssueSparklineState?) -> DashboardIssueRowSparkline {
        guard let state else {
            return .omitted
        }
        switch state {
        case .loading:
            return .loading
        case .failed:
            return .omitted
        case .loaded(let series):
            let finitePoints = series.points.filter { $0.value.isFinite }
            guard !finitePoints.isEmpty else {
                return .omitted
            }
            return .loaded(
                points: finitePoints,
                timeRange: series.timeRange,
                totalEventsIn24Hours: max(0, series.totalEventsIn24Hours)
            )
        }
    }
}

/// Pure presentation model for one read-only issue row inside an `issue_list` dashboard widget.
public struct DashboardIssueListRow: Sendable, Equatable, Identifiable {
    public var id: String {
        groupID
    }

    public let groupID: String
    public let title: String
    public let level: EventLevel
    public let status: IssueStatus
    public let severity: ObserveSeverity
    public let levelBadgeLabel: String
    public let statusBadgeLabel: String
    public let serviceAndCulprit: String?
    public let eventCountText: String
    public let metadataSummary: String
    public let firstSeenSummary: String?
    public let gitHubBadgeText: String?
    public let sparkline: DashboardIssueRowSparkline
    public let accessibilityLabel: String

    public static func make(
        from issue: IssueGroup,
        orderBy: DashboardIssueOrderBy,
        sparklineState: IssueSparklineState?,
        now: Date,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> DashboardIssueListRow {
        let serviceAndCulprit = IssuePresentation.serviceAndCulpritSubtitle(for: issue)
        let metadataSummary = IssuePresentation.metadataSummary(for: issue, relativeTo: now, locale: locale)
        let firstSeenSummary: String? =
            orderBy == .firstSeen
            ? "First seen \(ObserveRelativeTimestampFormatter.format(issue.firstSeen, relativeTo: now, locale: locale))"
            : nil
        let sparkline = DashboardIssueRowSparkline.make(from: sparklineState)

        return DashboardIssueListRow(
            groupID: issue.groupID,
            title: issue.title,
            level: issue.level,
            status: issue.status,
            severity: IssuePresentation.severity(for: issue.level),
            levelBadgeLabel: issue.level.rawValue.uppercased(),
            statusBadgeLabel: IssuePresentation.statusTitle(for: issue.status),
            serviceAndCulprit: serviceAndCulprit,
            eventCountText: IssuePresentation.formattedEventCount(issue.eventCount, locale: locale),
            metadataSummary: metadataSummary,
            firstSeenSummary: firstSeenSummary,
            gitHubBadgeText: IssuePresentation.gitHubBadgeText(for: issue),
            sparkline: sparkline,
            accessibilityLabel: makeSpokenLabel(
                issue: issue,
                serviceAndCulprit: serviceAndCulprit,
                metadataSummary: metadataSummary,
                firstSeenSummary: firstSeenSummary,
                sparkline: sparkline
            )
        )
    }

    private static func makeSpokenLabel(
        issue: IssueGroup,
        serviceAndCulprit: String?,
        metadataSummary: String,
        firstSeenSummary: String?,
        sparkline: DashboardIssueRowSparkline
    ) -> String {
        var parts: [String] = [
            "\(issue.level.rawValue) severity",
            "\(issue.status.rawValue) issue",
            issue.title,
        ]
        if let serviceAndCulprit {
            parts.append(serviceAndCulprit)
        }
        parts.append(metadataSummary)
        if let firstSeenSummary {
            parts.append(firstSeenSummary)
        }
        if let firstLink = issue.gitHubIssues.first {
            parts.append("linked to GitHub \(firstLink.reference)")
        }
        if case .loaded(_, _, let totalIn24Hours) = sparkline {
            let eventWord = totalIn24Hours == 1 ? "event" : "events"
            parts.append("\(totalIn24Hours) \(eventWord) in last 24 hours")
        }
        return parts.joined(separator: ", ")
    }
}

/// Resolved filter metadata attached to an `issue_list` widget for local defensive filtering and
/// clear subtitle/empty copy.
public struct DashboardIssueListFilterSummary: Sendable, Hashable {
    public let status: IssueStatus?
    public let level: EventLevel?
    public let service: String?
    public let search: String?

    public init(
        status: IssueStatus? = nil,
        level: EventLevel? = nil,
        service: String? = nil,
        search: String? = nil
    ) {
        self.status = status
        self.level = level
        self.service = Self.normalizedFilterString(service)
        self.search = Self.normalizedFilterString(search)
    }

    /// Extracts resolved filter values from the compiled ``CanonicalIssueRequest`` when available,
    /// falling back to literal (non-variable) widget fields.
    public static func resolve(
        widget: DashboardWidget,
        widgetPlan: DashboardWidgetPlan?
    ) -> DashboardIssueListFilterSummary {
        if let request = issueRequest(from: widgetPlan) {
            return DashboardIssueListFilterSummary(
                status: request.status,
                level: request.level,
                service: request.service,
                search: request.search
            )
        }
        return DashboardIssueListFilterSummary(
            status: widget.status,
            level: widget.level,
            service: literalOnly(widget.service),
            search: literalOnly(widget.search)
        )
    }

    private static func issueRequest(from widgetPlan: DashboardWidgetPlan?) -> CanonicalIssueRequest? {
        guard case .executable(let execution) = widgetPlan?.state else {
            return nil
        }
        guard case .issues(let request) = execution.primaryRequest else {
            return nil
        }
        return request
    }

    private static func literalOnly(_ raw: String?) -> String? {
        guard let normalized = normalizedFilterString(raw), !normalized.contains("$") else {
            return nil
        }
        return normalized
    }

    private static func normalizedFilterString(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}

/// Complete pure presentation model for the `issue_list` dashboard widget.
public struct DashboardIssueListPresentation: Sendable, Equatable {
    public let rows: [DashboardIssueListRow]
    public let orderBy: DashboardIssueOrderBy
    public let totalReturnedMatchingCount: Int
    public let boundedOrderCaption: String?
    public let cardSeverity: ObserveSeverity
    public let headerStatus: DashboardWidgetHeaderStatus
    public let subtitle: String?
    public let emptyTitle: String
    public let emptySubtitle: String
    public let accessibilityValue: String

    public var isEmpty: Bool {
        rows.isEmpty
    }

    /// Builds a deterministic `issue_list` presentation applying exact local schema filters
    /// (`status`, `level`, `service`), local ``DashboardIssueProjection`` ordering (`events` desc,
    /// `last_seen` desc, `first_seen` asc with `groupID` tie-break), `limit`, and per-row
    /// 24-hour sparkline states.
    public static func build(
        issues: [IssueGroup],
        projection: DashboardIssueProjection,
        filters: DashboardIssueListFilterSummary = DashboardIssueListFilterSummary(),
        sparklineState: (String) -> IssueSparklineState? = { _ in nil },
        now: Date,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> DashboardIssueListPresentation {
        let filtered = issues.filter { issue in
            (filters.status == nil || issue.status == filters.status)
                && (filters.level == nil || issue.level == filters.level)
                && (filters.service == nil || issue.service == filters.service)
        }

        let rows = projection.project(filtered).map { issue in
            DashboardIssueListRow.make(
                from: issue,
                orderBy: projection.orderBy,
                sparklineState: sparklineState(issue.groupID),
                now: now,
                locale: locale
            )
        }

        let cardSeverity = resolveCardSeverity(rows: rows)
        let emptyCopy = makeEmptyCopy(filters: filters)

        return DashboardIssueListPresentation(
            rows: rows,
            orderBy: projection.orderBy,
            totalReturnedMatchingCount: filtered.count,
            boundedOrderCaption: makeBoundedOrderCaption(
                displayedCount: rows.count,
                totalReturnedCount: filtered.count,
                orderBy: projection.orderBy
            ),
            cardSeverity: cardSeverity,
            headerStatus: makeHeaderStatus(count: rows.count, severity: cardSeverity),
            subtitle: makeSubtitle(filters: filters, orderBy: projection.orderBy),
            emptyTitle: emptyCopy.title,
            emptySubtitle: emptyCopy.subtitle,
            accessibilityValue: makeAccessibilityValue(rows: rows, orderBy: projection.orderBy)
        )
    }

    private static func resolveCardSeverity(rows: [DashboardIssueListRow]) -> ObserveSeverity {
        if rows.contains(where: { $0.severity == .critical }) {
            return .critical
        }
        return rows.contains(where: { $0.severity == .warning }) ? .warning : .neutral
    }

    private static func makeHeaderStatus(
        count: Int,
        severity: ObserveSeverity
    ) -> DashboardWidgetHeaderStatus {
        if count == 0 {
            return DashboardWidgetHeaderStatus(
                label: "0 ISSUES",
                systemImage: "checkmark.circle.fill",
                severity: .healthy
            )
        }
        let icon: String =
            switch severity {
            case .critical: "exclamationmark.octagon.fill"
            case .warning: "exclamationmark.triangle.fill"
            case .healthy, .neutral: "ladybug.fill"
            }
        return DashboardWidgetHeaderStatus(
            label: "\(count) \(count == 1 ? "ISSUE" : "ISSUES")",
            systemImage: icon,
            severity: severity
        )
    }

    private static func makeSubtitle(
        filters: DashboardIssueListFilterSummary,
        orderBy: DashboardIssueOrderBy
    ) -> String {
        var parts: [String] = []
        if let status = filters.status {
            parts.append(status.rawValue)
        }
        if let level = filters.level {
            parts.append(level.rawValue)
        }
        if let service = filters.service {
            parts.append(service)
        }
        parts.append("by \(orderByLabel(orderBy))")
        return parts.joined(separator: " · ")
    }

    private static func makeBoundedOrderCaption(
        displayedCount: Int,
        totalReturnedCount: Int,
        orderBy: DashboardIssueOrderBy
    ) -> String? {
        guard displayedCount > 0 else {
            return nil
        }
        switch orderBy {
        case .events:
            return totalReturnedCount > displayedCount
                ? "Showing \(displayedCount) of \(totalReturnedCount) returned issues · ranked by events"
                : "Ranked by events within returned issues"
        case .firstSeen:
            return totalReturnedCount > displayedCount
                ? "Showing \(displayedCount) of \(totalReturnedCount) returned issues · oldest first seen"
                : "Ordered by earliest first seen within returned issues"
        case .lastSeen:
            return totalReturnedCount > displayedCount
                ? "Showing \(displayedCount) of \(totalReturnedCount) returned issues"
                : nil
        }
    }

    private static func makeEmptyCopy(
        filters: DashboardIssueListFilterSummary
    ) -> (title: String, subtitle: String) {
        var activeFilters: [String] = []
        if let status = filters.status {
            activeFilters.append(status.rawValue)
        }
        if let level = filters.level {
            activeFilters.append(level.rawValue)
        }
        if let service = filters.service {
            activeFilters.append("service '\(service)'")
        }
        if let search = filters.search {
            activeFilters.append("query '\(search)'")
        }
        if activeFilters.isEmpty {
            return ("No issues", "No issue groups were returned for this board.")
        }
        return ("No matching issues", "No issue groups matched \(activeFilters.joined(separator: ", ")).")
    }

    private static func makeAccessibilityValue(
        rows: [DashboardIssueListRow],
        orderBy: DashboardIssueOrderBy
    ) -> String {
        if rows.isEmpty {
            return "No matching issues"
        }
        let criticalCount = rows.count { $0.severity == .critical }
        let warningCount = rows.count { $0.severity == .warning }
        let otherCount = rows.count - criticalCount - warningCount

        var breakdown: [String] = []
        if criticalCount > 0 {
            breakdown.append("\(criticalCount) critical or error")
        }
        if warningCount > 0 {
            breakdown.append("\(warningCount) warning")
        }
        if otherCount > 0 {
            breakdown.append("\(otherCount) info or debug")
        }
        let issueWord = rows.count == 1 ? "issue" : "issues"
        return "\(rows.count) \(issueWord) (\(breakdown.joined(separator: ", "))), ordered by \(orderByLabel(orderBy))"
    }

    private static func orderByLabel(_ orderBy: DashboardIssueOrderBy) -> String {
        switch orderBy {
        case .events: return "events"
        case .lastSeen: return "last seen"
        case .firstSeen: return "first seen"
        }
    }
}
