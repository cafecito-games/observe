// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueStore {
    /// Patches the matching loaded issue group in place with newly filed or confirmed GitHub issue
    /// links so ``IssueRowView`` badges update immediately upon returning from Issue detail.
    public func applyGitHubLinks(_ links: [ObserveIssueGitHubLink], forGroupID groupID: String) {
        guard !links.isEmpty, case .loaded(var loadedIssues) = state else {
            return
        }
        guard let index = loadedIssues.firstIndex(where: { $0.groupID == groupID }) else {
            return
        }
        let existing = loadedIssues[index]
        guard existing.gitHubIssues != links else {
            return
        }
        loadedIssues[index] = IssueGroup(
            groupID: existing.groupID,
            projectID: existing.projectID,
            status: existing.status,
            level: existing.level,
            title: existing.title,
            culprit: existing.culprit,
            service: existing.service,
            firstSeen: existing.firstSeen,
            lastSeen: existing.lastSeen,
            eventCount: existing.eventCount,
            lastEventID: existing.lastEventID,
            lastRelease: existing.lastRelease,
            lastEnvironment: existing.lastEnvironment,
            gitHubIssues: links
        )
        state = .loaded(loadedIssues)
    }
}
