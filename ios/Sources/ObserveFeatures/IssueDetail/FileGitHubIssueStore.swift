// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// Explicit state machine for the Issue Detail GitHub filing sheet, guiding the operator smoothly
/// through inline OAuth connect and project repository linking when needed.
public enum FileGitHubIssuePhase: Sendable, Hashable {
    case loading
    case serverNotConfigured
    case needsConnection
    case needsRepoLink
    case readyToFile
    case filed(ObserveIssueGitHubLink)
    case alreadyLinked([ObserveIssueGitHubLink])
    case failed(ObserveError)
}

/// `@MainActor @Observable` store driving the "File GitHub Issue" confirmation sheet from
/// ``IssueDetailView``.
@MainActor
@Observable
public final class FileGitHubIssueStore {
    public let issue: IssueGroup

    public internal(set) var phase: FileGitHubIssuePhase = .loading
    public internal(set) var gitHubStatus: ObserveGitHubStatus?
    public internal(set) var projectLink: ObserveProjectGitHubLink?
    public internal(set) var repositoriesState: Loadable<[ObserveGitHubRepository]> = .idle
    public var repositorySearchText: String = ""
    public var selectedRepositoryFullName: String?
    public var defaultLabelsText: String = ""
    public internal(set) var preview: ObserveDiagnosticBundlePreview?
    public var titleText: String = ""
    public var labelsText: String = ""
    public var additionalNotes: String = ""
    public internal(set) var isConnecting: Bool = false
    public internal(set) var isLinkingRepository: Bool = false
    public internal(set) var isSubmitting: Bool = false
    public internal(set) var bannerMessage: GitHubBannerMessage?

    @ObservationIgnored
    internal let issueService: any IssueService
    @ObservationIgnored
    internal let githubService: any GitHubIntegrationService
    @ObservationIgnored
    internal let systemService: any SystemService
    @ObservationIgnored
    internal let authSessionPerformer: any GitHubWebAuthSessionPerforming
    @ObservationIgnored
    internal let onIssueFiled: (@MainActor (ObserveIssueGitHubLink) -> Void)?
    @ObservationIgnored
    internal let onConflictResolved: (@MainActor (IssueDetail) -> Void)?
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    public init(
        issue: IssueGroup,
        issueService: any IssueService,
        githubService: any GitHubIntegrationService,
        systemService: any SystemService,
        authSessionPerformer: any GitHubWebAuthSessionPerforming = SystemGitHubWebAuthSessionPerformer(),
        onIssueFiled: (@MainActor (ObserveIssueGitHubLink) -> Void)? = nil,
        onConflictResolved: (@MainActor (IssueDetail) -> Void)? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.issue = issue
        self.issueService = issueService
        self.githubService = githubService
        self.systemService = systemService
        self.authSessionPerformer = authSessionPerformer
        self.onIssueFiled = onIssueFiled
        self.onConflictResolved = onConflictResolved
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    /// Repositories granted to the connected GitHub integration, if loaded.
    public var repositories: [ObserveGitHubRepository] {
        repositoriesState.value ?? []
    }

    /// Filtered repositories matching ``repositorySearchText``.
    public var filteredRepositories: [ObserveGitHubRepository] {
        let query = repositorySearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else {
            return repositories
        }
        return repositories.filter { repository in
            repository.fullName.localizedCaseInsensitiveContains(query)
                || repository.owner.localizedCaseInsensitiveContains(query)
                || repository.name.localizedCaseInsensitiveContains(query)
        }
    }

    /// Parsed unique labels derived from ``labelsText``.
    public var parsedLabels: [String] {
        GitHubLabelParser.parse(labelsText)
    }

    /// Available repository choices for the target repo override picker, always including the linked repo.
    public var targetRepositoryOptions: [String] {
        var seen: Set<String> = []
        var options: [String] = []
        if let linkedRepo = projectLink?.repo, seen.insert(linkedRepo).inserted {
            options.append(linkedRepo)
        }
        for repository in repositories where seen.insert(repository.fullName).inserted {
            options.append(repository.fullName)
        }
        if let selected = selectedRepositoryFullName, !selected.isEmpty, seen.insert(selected).inserted {
            options.append(selected)
        }
        return options
    }

    /// Whether the Link & Continue action is enabled during `.needsRepoLink`.
    public var canLinkRepository: Bool {
        guard
            let repo = selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines),
            !repo.isEmpty,
            !isLinkingRepository
        else {
            return false
        }
        return true
    }

    /// Whether the File GitHub Issue submit button is enabled during `.readyToFile`.
    public var canSubmit: Bool {
        guard case .readyToFile = phase, !isSubmitting else {
            return false
        }
        let trimmedRepo = selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let trimmedTitle = titleText.trimmingCharacters(in: .whitespacesAndNewlines)
        return !trimmedRepo.isEmpty && !trimmedTitle.isEmpty
    }

    /// Selects a repository from the inline picker or target repository menu.
    public func selectRepository(_ repository: ObserveGitHubRepository) {
        selectedRepositoryFullName = repository.fullName
    }

    public func dismissBanner() {
        bannerMessage = nil
    }
}
