// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Summary of fetched issues excluded client-side by the active ``TimeRange`` window.
public struct IssueTimeRangeExclusion: Sendable, Hashable {
    public static let empty = IssueTimeRangeExclusion(excludedCount: 0, hasMore: false, newestExcludedDate: nil)

    public let excludedCount: Int
    public let hasMore: Bool
    public let newestExcludedDate: Date?

    /// Whether zero fetched issues were excluded by the active time window.
    public var isEmpty: Bool {
        excludedCount == 0
    }

    public init(excludedCount: Int, hasMore: Bool = false, newestExcludedDate: Date? = nil) {
        let clampedCount = max(0, excludedCount)
        self.excludedCount = clampedCount
        self.hasMore = clampedCount > 0 && hasMore
        self.newestExcludedDate = clampedCount > 0 ? newestExcludedDate : nil
    }
}

/// Primary action offered on the Issues empty-state screen.
public enum IssueEmptyStateAction: Sendable, Hashable {
    case loadOlderIssues
    case widenTimeRange(TimeRange)
    case clearFilters
}

/// Structured presentation for the Issues screen's empty state, distinguishing pagination
/// skip-ahead, time-window exclusion, active non-window filter exclusion, and a genuinely empty list.
public struct IssueEmptyStatePresentation: Sendable, Hashable {
    public enum Kind: Sendable, Hashable {
        case olderPagesMayMatch
        case excludedByTimeRange(count: Int, hasMoreOutsideWindow: Bool, hasActiveFilters: Bool)
        case excludedByActiveFilters
        case genuinelyEmpty
    }

    public let kind: Kind
    public let title: String
    public let subtitle: String
    public let actionTitle: String?
    public let action: IssueEmptyStateAction?

    public init(
        kind: Kind,
        title: String,
        subtitle: String,
        actionTitle: String?,
        action: IssueEmptyStateAction?
    ) {
        self.kind = kind
        self.title = title
        self.subtitle = subtitle
        self.actionTitle = actionTitle
        self.action = action
    }

    /// Resolves the empty-state presentation for the current query, pagination, and window-exclusion state.
    public static func resolve(
        query: IssueListQuery,
        timeRangeExclusion: IssueTimeRangeExclusion,
        isLoadingMore: Bool,
        referenceDate: Date
    ) -> IssueEmptyStatePresentation {
        let statusNoun = IssuePresentation.statusNoun(for: query.status)

        if query.hasMore {
            return IssueEmptyStatePresentation(
                kind: .olderPagesMayMatch,
                title: "No \(statusNoun) issues in recent pages",
                subtitle: "Older issues may still match the selected time window.",
                actionTitle: isLoadingMore ? nil : "Load older issues",
                action: isLoadingMore ? nil : .loadOlderIssues
            )
        }

        if !timeRangeExclusion.isEmpty {
            return resolveWindowExcluded(
                query: query,
                exclusion: timeRangeExclusion,
                referenceDate: referenceDate
            )
        }

        if query.hasActiveFilters {
            return resolveFilterExcluded(query: query, statusNoun: statusNoun)
        }

        return resolveGenuinelyEmpty(query: query, statusNoun: statusNoun)
    }

    private static func resolveWindowExcluded(
        query: IssueListQuery,
        exclusion: IssueTimeRangeExclusion,
        referenceDate: Date
    ) -> IssueEmptyStatePresentation {
        let windowDescription: String
        if let durationLabel = IssuePresentation.timeRangeDurationLabel(for: query.timeRange) {
            windowDescription = "the last \(durationLabel)"
        } else {
            windowDescription = "the selected window"
        }

        let title =
            query.hasActiveFilters
            ? "No matching issues in \(windowDescription)"
            : "No issues in \(windowDescription)"

        let countText = exclusion.hasMore ? "\(exclusion.excludedCount)+" : "\(exclusion.excludedCount)"
        let isSingular = exclusion.excludedCount == 1 && !exclusion.hasMore
        let issueWord = isSingular ? "issue" : "issues"
        let verb = isSingular ? "falls" : "fall"

        let subtitle: String
        if query.hasActiveFilters {
            subtitle =
                "\(countText) matching \(issueWord) \(verb) outside this window. "
                + "Widen the window or clear active filters."
        } else {
            subtitle = "\(countText) \(issueWord) \(verb) outside this window."
        }

        let widenedRange = IssuePresentation.widenedTimeRange(
            from: query.timeRange,
            newestExcludedDate: exclusion.newestExcludedDate,
            referenceDate: referenceDate
        )

        let actionTitle: String?
        let action: IssueEmptyStateAction?
        if let widenedRange, let widenedLabel = IssuePresentation.timeRangeDurationLabel(for: widenedRange) {
            actionTitle = "Widen to \(widenedLabel)"
            action = .widenTimeRange(widenedRange)
        } else if query.hasActiveFilters {
            actionTitle = "Clear filters"
            action = .clearFilters
        } else {
            actionTitle = nil
            action = nil
        }

        return IssueEmptyStatePresentation(
            kind: .excludedByTimeRange(
                count: exclusion.excludedCount,
                hasMoreOutsideWindow: exclusion.hasMore,
                hasActiveFilters: query.hasActiveFilters
            ),
            title: title,
            subtitle: subtitle,
            actionTitle: actionTitle,
            action: action
        )
    }

    private static func resolveFilterExcluded(
        query: IssueListQuery,
        statusNoun: String
    ) -> IssueEmptyStatePresentation {
        var descriptions: [String] = []
        if let level = query.level {
            descriptions.append("level: \(level.rawValue)")
        }
        if let service = query.normalizedService {
            descriptions.append("service: \(service)")
        }
        if let search = query.normalizedSearch {
            descriptions.append("search \"\(search)\"")
        }

        let filterList = descriptions.joined(separator: ", ")
        let filterNoun = descriptions.count == 1 ? "Active filter" : "Active filters"
        let projectSuffix = query.normalizedProject.map { " in \($0)" } ?? ""

        return IssueEmptyStatePresentation(
            kind: .excludedByActiveFilters,
            title: "No matching \(statusNoun) issues",
            subtitle: "\(filterNoun) (\(filterList)) matched no \(statusNoun) issues\(projectSuffix).",
            actionTitle: "Clear filters",
            action: .clearFilters
        )
    }

    private static func resolveGenuinelyEmpty(
        query: IssueListQuery,
        statusNoun: String
    ) -> IssueEmptyStatePresentation {
        if let project = query.normalizedProject {
            return IssueEmptyStatePresentation(
                kind: .genuinelyEmpty,
                title: "No \(statusNoun) issues in \(project)",
                subtitle: "No \(statusNoun) error groups have been recorded for \(project).",
                actionTitle: nil,
                action: nil
            )
        }

        return IssueEmptyStatePresentation(
            kind: .genuinelyEmpty,
            title: "No \(statusNoun) issues",
            subtitle: "No \(statusNoun) error groups have been recorded yet.",
            actionTitle: nil,
            action: nil
        )
    }
}

extension IssuePresentation {
    private static let secondsPerDay: TimeInterval = 24 * 60 * 60
    private static let maxRepresentableSeconds: TimeInterval = Double(1 << 53)
    private static let maxSafeWideningDays: Int = Int((maxRepresentableSeconds / secondsPerDay).rounded(.down))
    private static let wideningCandidates: [TimeRange] = [
        .last24Hours,
        .last7Days,
        .relative(30 * secondsPerDay),
        .relative(90 * secondsPerDay),
        .relative(365 * secondsPerDay),
    ]

    /// Spelled-out duration label for a positive finite relative ``TimeRange`` (for example,
    /// `"15 minutes"`, `"1 hour"`, `"24 hours"`, `"7 days"`), or `nil` for `.absolute` and
    /// non-positive, non-finite, or out-of-range durations.
    public static func timeRangeDurationLabel(for timeRange: TimeRange) -> String? {
        switch timeRange {
        case .relative(let seconds):
            guard seconds.isFinite, seconds > 0, seconds <= maxRepresentableSeconds else {
                return nil
            }
            let wholeSeconds = max(1, Int(seconds.rounded()))
            if wholeSeconds > 86_400 && wholeSeconds % 86_400 == 0 {
                return "\(wholeSeconds / 86_400) days"
            }
            if wholeSeconds % 3_600 == 0 {
                let hours = wholeSeconds / 3_600
                return hours == 1 ? "1 hour" : "\(hours) hours"
            }
            if wholeSeconds % 60 == 0 {
                let minutes = wholeSeconds / 60
                return minutes == 1 ? "1 minute" : "\(minutes) minutes"
            }
            return wholeSeconds == 1 ? "1 second" : "\(wholeSeconds) seconds"
        case .absolute:
            return nil
        }
    }

    /// Selects a strictly wider relative ``TimeRange`` (at least 24 hours) that covers
    /// `newestExcludedDate` relative to `referenceDate`, or `nil` when no safely representable
    /// wider relative window exists.
    public static func widenedTimeRange(
        from currentRange: TimeRange,
        newestExcludedDate: Date?,
        referenceDate: Date
    ) -> TimeRange? {
        guard let currentDuration = normalizedCurrentDuration(for: currentRange) else {
            return nil
        }

        let requiredAge: TimeInterval
        if let newestExcludedDate {
            let rawAge = referenceDate.timeIntervalSince(newestExcludedDate)
            requiredAge = rawAge.isFinite ? max(0, rawAge) : 0
        } else {
            requiredAge = 0
        }

        for candidate in wideningCandidates {
            guard case .relative(let candidateDuration) = candidate else {
                continue
            }
            if candidateDuration > currentDuration && candidateDuration >= requiredAge {
                return candidate
            }
        }

        return wholeDayWidenedTimeRange(
            currentDuration: currentDuration,
            minimumSeconds: max(currentDuration, requiredAge)
        )
    }

    private static func normalizedCurrentDuration(for range: TimeRange) -> TimeInterval? {
        switch range {
        case .relative(let duration):
            if duration == .infinity {
                return nil
            }
            return (duration.isFinite && duration > 0) ? duration : 0
        case .absolute:
            return 0
        }
    }

    private static func wholeDayWidenedTimeRange(
        currentDuration: TimeInterval,
        minimumSeconds: TimeInterval
    ) -> TimeRange? {
        guard minimumSeconds.isFinite, minimumSeconds < maxRepresentableSeconds else {
            return nil
        }
        let requiredDaysDouble = ceil(minimumSeconds / secondsPerDay)
        guard requiredDaysDouble.isFinite, requiredDaysDouble <= Double(maxSafeWideningDays) else {
            return nil
        }
        var requiredDays = max(1, Int(requiredDaysDouble))
        if TimeInterval(requiredDays) * secondsPerDay <= currentDuration {
            guard requiredDays < maxSafeWideningDays else {
                return nil
            }
            requiredDays += 1
        }
        let widenedSeconds = TimeInterval(requiredDays) * secondsPerDay
        guard widenedSeconds.isFinite, widenedSeconds > currentDuration, widenedSeconds <= maxRepresentableSeconds
        else {
            return nil
        }
        return .relative(widenedSeconds)
    }
}
