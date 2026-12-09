// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store owning the GitHub Settings & Project Repository Linking flow:
/// checking server GitHub status, launching `ASWebAuthenticationSession` OAuth connect/install,
/// disconnecting, searching accessible repositories, and binding Observe projects to repositories.
@MainActor
@Observable
public final class GitHubIntegrationStore {
    public internal(set) var statusState: Loadable<ObserveGitHubStatus> = .idle
    public internal(set) var projects: [ProjectSummary] = []
    public var selectedProjectID: String?
    public internal(set) var projectLink: ObserveProjectGitHubLink?
    public internal(set) var repositoriesState: Loadable<[ObserveGitHubRepository]> = .idle
    public var repositorySearchText: String = ""
    public var selectedRepositoryFullName: String?
    public var defaultLabelsText: String = ""
    public internal(set) var isConnecting: Bool = false
    public internal(set) var isDisconnecting: Bool = false
    public internal(set) var isLoadingProjectLink: Bool = false
    public internal(set) var isSavingProjectLink: Bool = false
    public internal(set) var isRemovingProjectLink: Bool = false
    public internal(set) var bannerMessage: GitHubBannerMessage?

    @ObservationIgnored
    internal var projectLinkLoadGeneration: UInt64 = 0

    @ObservationIgnored
    internal let githubService: any GitHubIntegrationService
    @ObservationIgnored
    internal let systemService: any SystemService
    @ObservationIgnored
    internal let authSessionPerformer: any GitHubWebAuthSessionPerforming
    @ObservationIgnored
    internal let initialProjectID: String?
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    internal let onConfigurationChanged: (@MainActor () -> Void)?

    public init(
        githubService: any GitHubIntegrationService,
        systemService: any SystemService,
        authSessionPerformer: any GitHubWebAuthSessionPerforming = SystemGitHubWebAuthSessionPerformer(),
        initialProjectID: String? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onConfigurationChanged: (@MainActor () -> Void)? = nil
    ) {
        self.githubService = githubService
        self.systemService = systemService
        self.authSessionPerformer = authSessionPerformer
        self.initialProjectID = initialProjectID
        self.selectedProjectID = initialProjectID
        self.onReenrollmentRequired = onReenrollmentRequired
        self.onConfigurationChanged = onConfigurationChanged
    }

    /// Current loaded GitHub integration status, if available.
    public var status: ObserveGitHubStatus? {
        statusState.value
    }

    /// Currently selected Observe project, if loaded.
    public var selectedProject: ProjectSummary? {
        guard let selectedProjectID else {
            return projects.first
        }
        return projects.first(where: { $0.id == selectedProjectID || $0.slug == selectedProjectID }) ?? projects.first
    }

    /// Filtered accessible GitHub repositories matching ``repositorySearchText``.
    public var filteredRepositories: [ObserveGitHubRepository] {
        let allRepositories = repositoriesState.value ?? []
        let query = repositorySearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else {
            return allRepositories
        }
        return allRepositories.filter { repository in
            repository.fullName.localizedCaseInsensitiveContains(query)
                || repository.owner.localizedCaseInsensitiveContains(query)
                || repository.name.localizedCaseInsensitiveContains(query)
        }
    }

    /// Selected repository model matching ``selectedRepositoryFullName``.
    public var selectedRepository: ObserveGitHubRepository? {
        guard let selectedRepositoryFullName else {
            return nil
        }
        return (repositoriesState.value ?? []).first(where: { $0.fullName == selectedRepositoryFullName })
    }

    /// Whether the Save Link button should be enabled.
    public var canSaveProjectLink: Bool {
        guard
            selectedProject != nil,
            let repo = selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines),
            !repo.isEmpty,
            !isLoadingProjectLink,
            !isSavingProjectLink,
            !isRemovingProjectLink
        else {
            return false
        }
        return true
    }

    /// Initial load when the sheet appears.
    public func loadIfNeeded() async {
        guard statusState.isIdle else {
            return
        }
        await load()
    }

    /// Loads GitHub status, configured projects, accessible repositories (when connected),
    /// and the selected project's current repository link.
    public func load() async {
        statusState = .loading
        bannerMessage = nil

        do {
            let fetchedStatus = try await githubService.fetchGitHubStatus()
            statusState = .loaded(fetchedStatus)
            await loadProjectsAndLinkedState(for: fetchedStatus)
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            guard observeError != .cancelled else {
                return
            }
            statusState = .failed(observeError)
            handleObserveErrorIfNeeded(observeError)
        }
    }

    /// Selects a repository from the repository picker.
    public func selectRepository(_ repository: ObserveGitHubRepository) {
        selectedRepositoryFullName = repository.fullName
    }

    public func dismissBanner() {
        bannerMessage = nil
    }
}
