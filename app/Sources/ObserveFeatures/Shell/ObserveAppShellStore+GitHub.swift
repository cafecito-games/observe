// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveAppShellStore {
    /// Opens the GitHub integration and repository linking sheet from the server switcher menu.
    public func presentGitHubSettings() {
        isPresentingAddServerSheet = false
        pushCoordinator.dismissNotificationSettings()
        gitHubSettingsPresentationID = UUID()
        isPresentingGitHubSettings = true
    }

    /// Dismisses the GitHub integration and repository linking sheet.
    public func dismissGitHubSettings() {
        isPresentingGitHubSettings = false
    }

    /// Broadcasts newly filed or server-confirmed GitHub issue links for `groupID` so the live
    /// Issues list updates its row badge immediately without waiting for a manual refresh.
    public func recordGitHubIssueLinks(_ links: [ObserveIssueGitHubLink], forGroupID groupID: String) {
        guard !links.isEmpty else {
            return
        }
        filedGitHubLinksByGroupID[groupID] = links
        issueGitHubLinksRevision = UUID()
    }

    /// Creates a fresh ``GitHubIntegrationStore`` bound to the active server's services.
    public func makeGitHubIntegrationStore(initialProjectID: String? = nil) -> GitHubIntegrationStore? {
        guard let activeServer, let services = activeServices else {
            return nil
        }
        return GitHubIntegrationStore(
            githubService: services.github,
            systemService: services.system,
            authSessionPerformer: gitHubWebAuthSessionPerformer,
            initialProjectID: initialProjectID,
            onReenrollmentRequired: { [weak self] error in
                guard let self else {
                    return
                }
                Task {
                    await self.handleReenrollmentRequired(for: activeServer.id, error: error)
                }
            }
        )
    }
}
