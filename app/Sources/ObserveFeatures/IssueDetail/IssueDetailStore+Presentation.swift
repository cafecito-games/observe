// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueDetailStore {
    /// Reference timestamp from the store's injectable clock.
    public var currentDate: Date {
        now()
    }

    /// Loaded ``IssueDetail`` payload when ``state`` is `.loaded`.
    public var detail: IssueDetail? {
        state.value
    }

    /// Loaded ``IssueGroup`` when ``state`` is `.loaded`.
    public var issue: IssueGroup? {
        state.value?.issue
    }

    /// GitHub issues currently linked to the loaded Observe issue group.
    public var linkedGitHubIssues: [ObserveIssueGitHubLink] {
        issue?.gitHubIssues ?? []
    }

    /// Derived UI state for the GitHub section on ``IssueDetailView``.
    public var gitHubActionState: IssueGitHubActionState {
        let links = linkedGitHubIssues
        if !links.isEmpty {
            return .linked(links)
        }
        guard githubService != nil, systemService != nil else {
            return .unavailable
        }
        if let gitHubStatus, !gitHubStatus.isAvailableForFiling {
            return .serverNotConfigured
        }
        return .canFile
    }

    /// Most recent ``EventRecord`` in the loaded detail payload, if any.
    public var latestEvent: EventRecord? {
        guard let detail = state.value else {
            return nil
        }
        return IssueDetailPresentation.latestEvent(in: detail)
    }

    /// Non-empty trimmed trace identifier for ``latestEvent``, or `nil` when absent.
    public var latestEventTraceID: String? {
        IssueDetailPresentation.normalizedTraceID(for: latestEvent)
    }

    /// `true` when the latest event's trace resolved to at least one drill-down destination.
    public var hasTraceLinks: Bool {
        traceLinkDestination != nil
    }

    /// Typed drill-down destinations for the trace and logs-for-trace links, or `nil` when absent,
    /// unresolved, empty, or unavailable.
    public var traceLinkDestination: IssueDetailTraceLinks? {
        guard
            let traceID = latestEventTraceID,
            case .resolved(let summary) = traceCorrelation,
            summary.traceID == traceID
        else {
            return nil
        }
        return IssueDetailPresentation.traceLinks(
            from: summary,
            timeRange: timeRange,
            groupID: groupID
        )
    }

    /// Header display values derived from the loaded issue and latest event.
    public var headerModel: IssueDetailHeaderModel? {
        guard let issue else {
            return nil
        }
        return IssueDetailPresentation.header(for: issue, latestEvent: latestEvent)
    }

    /// Formatted total event count, first-seen, and last-seen values derived via ``ObserveFormatters``.
    public var counts: IssueDetailCounts? {
        guard let issue else {
            return nil
        }
        return IssueDetailPresentation.counts(
            for: issue,
            relativeTo: now(),
            calendar: calendar,
            timeZone: timeZone,
            locale: locale
        )
    }

    /// Deterministic tag chips rendered for ``latestEvent``.
    public var latestEventTags: [IssueEventTagChip] {
        guard let latestEvent else {
            return []
        }
        return IssueDetailPresentation.tagChips(for: latestEvent)
    }

    /// Non-truncating exception and stack-frame display models for ``latestEvent``.
    public var latestEventExceptions: [IssueExceptionDisplayModel] {
        guard let latestEvent else {
            return []
        }
        return IssueDetailPresentation.exceptions(for: latestEvent)
    }

    /// Formatted relative timestamp label for ``latestEvent``, or `nil` when no event is loaded.
    public var latestEventRelativeTimestamp: String? {
        guard let latestEvent else {
            return nil
        }
        return ObserveRelativeTimestampFormatter.format(
            latestEvent.timestamp,
            relativeTo: now(),
            calendar: calendar,
            timeZone: timeZone,
            locale: locale
        )
    }

    /// Convenience accessor for the active status-mutation rollback error copy, if any.
    public var rollbackErrorMessage: String? {
        mutationErrorBanner?.message
    }

    /// Plain-text share summary for the loaded issue, or `nil` while unloaded.
    public var shareSummary: String? {
        guard let issue else {
            return nil
        }
        return IssueDetailPresentation.shareSummary(
            for: issue,
            latestEvent: latestEvent,
            serverURL: serverURL
        )
    }
}
