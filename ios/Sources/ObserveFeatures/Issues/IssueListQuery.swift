// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Active query and pagination state for the Issues list screen.
public struct IssueListQuery: Sendable, Hashable {
    public static let defaultPageSize: Int = 25

    public var project: String?
    public var status: IssueStatus
    public var search: String
    public var level: EventLevel?
    public var service: String?
    public var timeRange: TimeRange
    public var offset: Int
    public var limit: Int
    public var hasMore: Bool

    public init(
        project: String? = nil,
        status: IssueStatus = .unresolved,
        search: String = "",
        level: EventLevel? = nil,
        service: String? = nil,
        timeRange: TimeRange = .last24Hours,
        offset: Int = 0,
        limit: Int = IssueListQuery.defaultPageSize,
        hasMore: Bool = false
    ) {
        self.project = project
        self.status = status
        self.search = search
        self.level = level
        self.service = service
        self.timeRange = timeRange
        self.offset = max(0, offset)
        self.limit = max(1, limit)
        self.hasMore = hasMore
    }

    /// Trimmed project filter, or `nil` when unset or blank.
    public var normalizedProject: String? {
        guard let project else {
            return nil
        }
        let trimmed = project.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Trimmed search query text, or `nil` when blank.
    public var normalizedSearch: String? {
        let trimmed = search.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Trimmed service filter, or `nil` when unset or blank.
    public var normalizedService: String? {
        guard let service else {
            return nil
        }
        let trimmed = service.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Whether any narrowing filter (search, level, or service) is currently active.
    public var hasActiveFilters: Bool {
        normalizedSearch != nil || level != nil || normalizedService != nil
    }

    /// Total number of rows targeted across all loaded pages up to the current offset.
    public var targetItemCount: Int {
        offset + limit
    }

    /// Converts this UI query state into a Query API ``IssueQuery``, requesting one lookahead item
    /// beyond ``targetItemCount`` so pagination can detect remaining pages without an extra request.
    public func toIssueQuery() -> IssueQuery {
        IssueQuery(
            project: normalizedProject,
            status: status,
            level: level,
            service: normalizedService,
            search: normalizedSearch,
            limit: targetItemCount + 1
        )
    }

    /// Evaluates whether an issue's `lastSeen` timestamp falls within ``timeRange`` relative to `now`.
    public func matchesTimeRange(_ issue: IssueGroup, now: Date) -> Bool {
        let window = timeRange.queryParameters(now: now)
        switch timeRange {
        case .relative:
            return issue.lastSeen >= window.from
        case .absolute:
            return issue.lastSeen >= window.from && issue.lastSeen <= window.to
        }
    }
}

/// Pure presentation helpers formatting ``IssueGroup`` metadata for rows and headers.
public enum IssuePresentation: Sendable {
    /// Maps an ``EventLevel`` to its semantic ``ObserveSeverity`` token.
    public static func severity(for level: EventLevel) -> ObserveSeverity {
        switch level {
        case .fatal,
            .error:
            return .critical
        case .warning:
            return .warning
        case .info,
            .debug:
            return .neutral
        }
    }

    /// Display label for an ``IssueStatus`` segment.
    public static func statusTitle(for status: IssueStatus) -> String {
        switch status {
        case .unresolved:
            return "Unresolved"
        case .resolved:
            return "Resolved"
        case .ignored:
            return "Ignored"
        }
    }

    /// Lowercase status noun for header summaries.
    public static func statusNoun(for status: IssueStatus) -> String {
        status.rawValue
    }

    /// Monospaced service and culprit subtitle (`"checkout-api · pg.query"`), or `nil` when both are absent.
    public static func serviceAndCulpritSubtitle(for issue: IssueGroup) -> String? {
        let parts = [issue.service, issue.culprit]
            .compactMap { value -> String? in
                guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
                    return nil
                }
                return trimmed
            }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// Formatted event count string (for example, `"1 event"`, `"412 events"`, `"1,204 events"`).
    public static func formattedEventCount(
        _ count: Int64,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let formattedNumber = ObserveMetricValueFormatter.format(Double(count), locale: locale)
        return count == 1 ? "\(formattedNumber) event" : "\(formattedNumber) events"
    }

    /// Combined row metadata line (`"412 events · 3h ago · v2.18.0"`).
    public static func metadataSummary(
        for issue: IssueGroup,
        relativeTo now: Date,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        var components: [String] = [
            formattedEventCount(issue.eventCount, locale: locale),
            ObserveRelativeTimestampFormatter.format(issue.lastSeen, relativeTo: now, locale: locale),
        ]
        if let release = issue.lastRelease?.trimmingCharacters(in: .whitespacesAndNewlines), !release.isEmpty {
            components.append(release)
        }
        return components.joined(separator: " · ")
    }

    /// Header summary line matching the Issues screen design (`"41 unresolved · 7 new in 24h"`).
    public static func headerSummary(
        issues: [IssueGroup],
        status: IssueStatus,
        hasMore: Bool,
        relativeTo now: Date
    ) -> String {
        let countLabel = hasMore ? "\(issues.count)+" : "\(issues.count)"
        let cutoff = now.addingTimeInterval(-24 * 60 * 60)
        let recentCount = issues.count { $0.firstSeen >= cutoff }
        return "\(countLabel) \(statusNoun(for: status)) · \(recentCount) new in 24h"
    }

    /// Compact GitHub link badge text (for example `"#123"` or `"#123 +1"`), or `nil` when unlinked.
    public static func gitHubBadgeText(for issue: IssueGroup) -> String? {
        guard let firstLink = issue.gitHubIssues.first else {
            return nil
        }
        let extraCount = issue.gitHubIssues.count - 1
        if extraCount > 0 {
            return "\(firstLink.shortNumberLabel) +\(extraCount)"
        }
        return firstLink.shortNumberLabel
    }

    /// Chip display label for the selected ``TimeRange``.
    public static func timeRangeChipLabel(for timeRange: TimeRange) -> String {
        switch timeRange {
        case .relative:
            return "last \(timeRange.shortLabel)"
        case .absolute:
            return timeRange.shortLabel
        }
    }
}
