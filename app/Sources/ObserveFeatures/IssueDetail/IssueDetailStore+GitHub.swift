// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueDetailStore {
    /// Opens the File GitHub Issue confirmation sheet when no status mutation is in flight.
    public func presentFileGitHubIssueSheet() {
        guard !isMutatingStatus else {
            return
        }
        fileGitHubIssuePresentationID = UUID()
        isPresentingFileGitHubIssueSheet = true
    }

    /// Dismisses the File GitHub Issue confirmation sheet.
    public func dismissFileGitHubIssueSheet() {
        isPresentingFileGitHubIssueSheet = false
    }

    /// Creates a fresh ``FileGitHubIssueStore`` bound to the loaded issue and this store's callbacks.
    public func makeFileGitHubIssueStore() -> FileGitHubIssueStore? {
        guard let issue, let githubService, let systemService else {
            return nil
        }
        return FileGitHubIssueStore(
            issue: issue,
            issueService: issueService,
            githubService: githubService,
            systemService: systemService,
            authSessionPerformer: authSessionPerformer ?? SystemGitHubWebAuthSessionPerformer(),
            onIssueFiled: { [weak self] link in
                self?.recordFiledGitHubIssue(link)
            },
            onConflictResolved: { [weak self] refreshedDetail in
                self?.applyRefreshedDetailFromConflict(refreshedDetail)
            },
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    /// Immediately attaches a newly filed GitHub issue link to the loaded detail state so the UI
    /// updates without waiting for a secondary fetch, while preserving the server-confirmed
    /// ``lastConfirmedIssue`` baseline if an optimistic status mutation is in flight.
    public func recordFiledGitHubIssue(_ link: ObserveIssueGitHubLink) {
        guard case .loaded(let currentDetail) = state else {
            return
        }
        let updatedLinks = Self.appendingGitHubLink(link, to: currentDetail.issue.gitHubIssues)
        let updatedIssue = Self.issueWithGitHubIssues(currentDetail.issue, gitHubIssues: updatedLinks)
        if let confirmed = lastConfirmedIssue {
            let confirmedLinks = Self.appendingGitHubLink(link, to: confirmed.gitHubIssues)
            lastConfirmedIssue = Self.issueWithGitHubIssues(confirmed, gitHubIssues: confirmedLinks)
        } else if pendingMutationTargetStatus == nil {
            lastConfirmedIssue = updatedIssue
        }
        state = .loaded(IssueDetail(issue: updatedIssue, events: currentDetail.events))
        onGitHubLinksUpdated?(updatedLinks)
    }

    /// Replaces the loaded issue detail after a `409 Conflict` duplicate refresh returns
    /// server-confirmed linked GitHub issues.
    public func applyRefreshedDetailFromConflict(_ refreshedDetail: IssueDetail) {
        let previousTraceID = latestEventTraceID
        lastConfirmedIssue = refreshedDetail.issue
        let reconciledDetail: IssueDetail
        if let pendingStatus = pendingMutationTargetStatus {
            reconciledDetail = IssueDetail(
                issue: Self.issueWithStatus(refreshedDetail.issue, status: pendingStatus),
                events: refreshedDetail.events
            )
        } else {
            reconciledDetail = refreshedDetail
        }
        state = .loaded(reconciledDetail)
        eventRateSeries = IssueEventRateBuilder.build24HourSeries(
            from: reconciledDetail.events,
            level: reconciledDetail.issue.level,
            referenceDate: now(),
            calendar: calendar
        )
        if !refreshedDetail.issue.gitHubIssues.isEmpty {
            onGitHubLinksUpdated?(refreshedDetail.issue.gitHubIssues)
        }
        if latestEventTraceID != previousTraceID {
            _ = startTraceCorrelationIfNeeded(
                traceID: latestEventTraceID,
                preserveExistingForSameTrace: false
            )
        }
    }

    private static func appendingGitHubLink(
        _ link: ObserveIssueGitHubLink,
        to existingLinks: [ObserveIssueGitHubLink]
    ) -> [ObserveIssueGitHubLink] {
        var updatedLinks = existingLinks
        if !updatedLinks.contains(where: { $0.id == link.id || $0.reference == link.reference }) {
            updatedLinks.append(link)
        }
        return updatedLinks
    }

    internal static func issueWithGitHubIssues(
        _ issue: IssueGroup,
        gitHubIssues: [ObserveIssueGitHubLink]
    ) -> IssueGroup {
        IssueGroup(
            groupID: issue.groupID,
            projectID: issue.projectID,
            status: issue.status,
            level: issue.level,
            title: issue.title,
            culprit: issue.culprit,
            service: issue.service,
            firstSeen: issue.firstSeen,
            lastSeen: issue.lastSeen,
            eventCount: issue.eventCount,
            lastEventID: issue.lastEventID,
            lastRelease: issue.lastRelease,
            lastEnvironment: issue.lastEnvironment,
            gitHubIssues: gitHubIssues
        )
    }
}
