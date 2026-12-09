// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension FileGitHubIssueStore {
    /// Loads GitHub status, project link, repositories, and diagnostic bundle preview.
    public func load() async {
        phase = .loading
        bannerMessage = nil

        if !issue.gitHubIssues.isEmpty {
            phase = .alreadyLinked(issue.gitHubIssues)
            return
        }

        do {
            let status = try await githubService.fetchGitHubStatus()
            gitHubStatus = status

            guard status.isAvailableForFiling else {
                phase = .serverNotConfigured
                return
            }
            guard status.connected else {
                phase = .needsConnection
                return
            }

            try await loadLinkedStateAndPreview()
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            guard observeError != .cancelled else {
                return
            }
            phase = .failed(observeError)
            handleObserveErrorIfNeeded(observeError)
        }
    }

    /// Runs the inline `ASWebAuthenticationSession` OAuth connect flow and immediately advances to
    /// repo linking or the filing preview form.
    public func connectGitHub() async {
        guard !isConnecting else {
            return
        }
        isConnecting = true
        bannerMessage = nil
        defer { isConnecting = false }

        do {
            let session = try await githubService.startGitHubConnect(
                returnURI: GitHubOAuthConfiguration.callbackReturnURI,
                mode: .install
            )
            let callbackURL = try await authSessionPerformer.authenticate(
                url: session.authorizeURL,
                callbackURLScheme: GitHubOAuthConfiguration.callbackScheme
            )

            switch GitHubOAuthCallbackParser.parse(callbackURL) {
            case .success:
                await load()
            case .failure(let callbackError):
                bannerMessage = GitHubBannerMessage(kind: .error, text: callbackError.localizedDescription)
            }
        } catch let webAuthError as GitHubWebAuthError {
            if case .cancelled = webAuthError {
                return
            }
            bannerMessage = GitHubBannerMessage(kind: .error, text: webAuthError.localizedDescription)
        } catch {
            surfaceInlineError(error, treatForbiddenAsReenrollment: true)
        }
    }

    /// Reloads accessible repositories during inline repo linking.
    public func reloadRepositories() async {
        repositoriesState = .loading
        do {
            let repos = try await githubService.listGitHubRepositories()
            repositoriesState = .loaded(repos)
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            guard observeError != .cancelled else {
                return
            }
            repositoriesState = .failed(observeError)
            handleObserveErrorIfNeeded(observeError)
        }
    }

    /// Saves the selected repository binding for `issue.projectID` and loads the diagnostic preview.
    public func linkSelectedRepositoryAndContinue() async {
        guard
            let repo = selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines),
            !repo.isEmpty,
            !isLinkingRepository
        else {
            return
        }

        isLinkingRepository = true
        bannerMessage = nil
        defer { isLinkingRepository = false }

        let matchingRepo = repositories.first { $0.fullName == repo }
        let update = ObserveProjectGitHubLinkUpdate(
            repo: repo,
            installationID: matchingRepo?.installationID ?? gitHubStatus?.installationID,
            defaultLabels: GitHubLabelParser.parse(defaultLabelsText),
            defaultAssignees: nil
        )

        do {
            let savedLink = try await githubService.updateProjectGitHubLink(project: issue.projectID, update: update)
            projectLink = savedLink
            selectedRepositoryFullName = savedLink.repo
            labelsText = GitHubLabelParser.format(savedLink.defaultLabels)
            await systemService.invalidateCache()
            await loadDiagnosticPreview()
        } catch {
            surfaceInlineError(error, treatForbiddenAsReenrollment: true)
        }
    }

    /// Submits `POST /v1/issues/{group_id}/github-issue`, updating ``IssueDetailStore`` on `201 Created`
    /// and recovering cleanly on `409 Conflict` by refreshing issue detail to surface any existing link.
    @discardableResult
    public func submit() async -> ObserveCreateGitHubIssueResult? {
        guard canSubmit else {
            return nil
        }

        isSubmitting = true
        bannerMessage = nil
        defer { isSubmitting = false }

        let trimmedTitle = titleText.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedNotes = additionalNotes.trimmingCharacters(in: .whitespacesAndNewlines)
        let request = ObserveCreateGitHubIssueRequest(
            repo: selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines),
            title: trimmedTitle.isEmpty ? nil : trimmedTitle,
            labels: parsedLabels,
            assignees: projectLink?.defaultAssignees,
            additionalNotes: trimmedNotes.isEmpty ? nil : trimmedNotes,
            allowDuplicate: false
        )

        do {
            let result = try await issueService.createGitHubIssue(groupID: issue.groupID, request: request)
            onIssueFiled?(result.link)
            phase = .filed(result.link)
            return result
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            guard observeError != .cancelled else {
                return nil
            }
            if observeError.isConflict {
                await recoverFromConflict(observeError)
                return nil
            }
            surfaceInlineError(observeError)
            return nil
        }
    }

    private func loadLinkedStateAndPreview() async throws {
        let fetchedLink = try await fetchProjectLinkIgnoringNotFound()
        projectLink = fetchedLink

        await reloadRepositories()

        guard let fetchedLink else {
            phase = .needsRepoLink
            return
        }

        selectedRepositoryFullName = fetchedLink.repo
        labelsText = GitHubLabelParser.format(fetchedLink.defaultLabels)
        await loadDiagnosticPreview()
    }

    private func fetchProjectLinkIgnoringNotFound() async throws -> ObserveProjectGitHubLink? {
        do {
            return try await githubService.fetchProjectGitHubLink(project: issue.projectID)
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            if case .notFound = observeError {
                return nil
            }
            throw observeError
        }
    }

    private func loadDiagnosticPreview() async {
        phase = .loading
        do {
            let fetchedPreview = try await issueService.fetchDiagnosticBundle(
                groupID: issue.groupID,
                additionalNotes: nil
            )
            preview = fetchedPreview
            if titleText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                titleText = fetchedPreview.suggestedTitle
            }
            phase = .readyToFile
        } catch {
            let observeError = GitHubErrorClassifier.classify(error)
            guard observeError != .cancelled else {
                return
            }
            phase = .failed(observeError)
            handleObserveErrorIfNeeded(observeError)
        }
    }

    private func recoverFromConflict(_ conflictError: ObserveError) async {
        await issueService.invalidateCache()
        let refreshedDetail = try? await issueService.fetchIssueDetail(groupID: issue.groupID, eventLimit: nil)
        if let refreshedDetail, !refreshedDetail.issue.gitHubIssues.isEmpty {
            onConflictResolved?(refreshedDetail)
            phase = .alreadyLinked(refreshedDetail.issue.gitHubIssues)
            return
        }

        bannerMessage = GitHubBannerMessage(
            kind: .error,
            text: GitHubErrorClassifier.displayMessage(for: conflictError)
        )
    }

    private func surfaceInlineError(
        _ error: any Error,
        treatForbiddenAsReenrollment: Bool = false
    ) {
        let observeError = GitHubErrorClassifier.classify(error)
        guard observeError != .cancelled else {
            return
        }
        bannerMessage = GitHubBannerMessage(
            kind: .error,
            text: GitHubErrorClassifier.displayMessage(for: observeError)
        )
        handleObserveErrorIfNeeded(
            observeError,
            treatForbiddenAsReenrollment: treatForbiddenAsReenrollment
        )
    }

    private func handleObserveErrorIfNeeded(
        _ error: ObserveError,
        treatForbiddenAsReenrollment: Bool = false
    ) {
        if GitHubErrorClassifier.shouldTriggerReenrollment(
            error,
            treatForbiddenAsReenrollment: treatForbiddenAsReenrollment
        ) {
            onReenrollmentRequired?(error)
        }
    }
}
