// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension GitHubIntegrationStore {
    /// Starts the in-app `ASWebAuthenticationSession` OAuth flow against
    /// `POST /v1/integrations/github/connect` and refreshes status + repositories on completion.
    public func connectGitHub(mode: ObserveGitHubConnectMode = .install) async {
        guard !isConnecting else {
            return
        }
        isConnecting = true
        bannerMessage = nil
        defer { isConnecting = false }

        do {
            let session = try await githubService.startGitHubConnect(
                returnURI: GitHubOAuthConfiguration.callbackReturnURI,
                mode: mode
            )
            let callbackURL = try await authSessionPerformer.authenticate(
                url: session.authorizeURL,
                callbackURLScheme: GitHubOAuthConfiguration.callbackScheme
            )
            try await handleConnectCallback(callbackURL)
        } catch let webAuthError as GitHubWebAuthError {
            if case .cancelled = webAuthError {
                return
            }
            bannerMessage = GitHubBannerMessage(kind: .error, text: webAuthError.localizedDescription)
        } catch {
            surfaceActionError(error, treatForbiddenAsReenrollment: true)
        }
    }

    /// Disconnects the stored OAuth connection (`DELETE /v1/integrations/github/connection`).
    public func disconnectGitHub() async {
        guard !isDisconnecting else {
            return
        }
        isDisconnecting = true
        bannerMessage = nil
        defer { isDisconnecting = false }

        do {
            _ = try await githubService.disconnectGitHub()
            let refreshedStatus = try await githubService.fetchGitHubStatus()
            projectLinkLoadGeneration &+= 1
            isLoadingProjectLink = false
            projectLink = nil
            selectedRepositoryFullName = nil
            defaultLabelsText = ""
            statusState = .loaded(refreshedStatus)
            repositoriesState = .idle
            repositorySearchText = ""
            bannerMessage = GitHubBannerMessage(kind: .info, text: "Disconnected GitHub account.")
            onConfigurationChanged?()
        } catch {
            surfaceActionError(error, treatForbiddenAsReenrollment: true)
        }
    }

    /// Switches the active project in the repository-linking form and fetches its stored link.
    public func selectProject(_ projectID: String) async {
        guard !isSavingProjectLink, !isRemovingProjectLink else {
            return
        }
        selectedProjectID = projectID
        bannerMessage = nil
        clearProjectLinkSelection()
        await loadProjectLink(for: projectID)
    }

    /// Reloads accessible repositories from `GET /v1/integrations/github/repositories`.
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

    /// Saves the selected repository and default labels for the active Observe project.
    @discardableResult
    public func saveProjectLink() async -> ObserveProjectGitHubLink? {
        guard
            !isLoadingProjectLink,
            !isSavingProjectLink,
            !isRemovingProjectLink,
            let project = selectedProject,
            let repo = selectedRepositoryFullName?.trimmingCharacters(in: .whitespacesAndNewlines),
            !repo.isEmpty
        else {
            return nil
        }

        isSavingProjectLink = true
        bannerMessage = nil
        defer { isSavingProjectLink = false }

        let parsedLabels = GitHubLabelParser.parse(defaultLabelsText)
        let installationID = selectedRepository?.installationID ?? projectLink?.installationID ?? status?.installationID
        let update = ObserveProjectGitHubLinkUpdate(
            repo: repo,
            installationID: installationID,
            defaultLabels: parsedLabels,
            defaultAssignees: projectLink?.defaultAssignees
        )

        do {
            let saved = try await githubService.updateProjectGitHubLink(project: project.id, update: update)
            await refreshProjectsAfterMutation()
            if selectedProject?.id == project.id {
                projectLink = saved
                selectedRepositoryFullName = saved.repo
                defaultLabelsText = GitHubLabelParser.format(saved.defaultLabels)
                bannerMessage = GitHubBannerMessage(kind: .success, text: "Linked \(project.slug) to \(saved.repo).")
            }
            onConfigurationChanged?()
            return saved
        } catch {
            surfaceActionError(error, treatForbiddenAsReenrollment: true)
            return nil
        }
    }

    /// Removes the stored GitHub repository link for the active Observe project.
    public func removeProjectLink() async {
        guard
            !isLoadingProjectLink,
            !isSavingProjectLink,
            !isRemovingProjectLink,
            let project = selectedProject
        else {
            return
        }
        isRemovingProjectLink = true
        bannerMessage = nil
        defer { isRemovingProjectLink = false }

        do {
            _ = try await githubService.deleteProjectGitHubLink(project: project.id)
            await refreshProjectsAfterMutation()
            if selectedProject?.id == project.id {
                clearProjectLinkSelection()
                bannerMessage = GitHubBannerMessage(
                    kind: .info,
                    text: "Unlinked GitHub repository from \(project.slug)."
                )
            }
            onConfigurationChanged?()
        } catch {
            surfaceActionError(error, treatForbiddenAsReenrollment: true)
        }
    }

    internal func loadProjectsAndLinkedState(for status: ObserveGitHubStatus) async {
        if let fetchedProjects = try? await systemService.fetchProjects() {
            projects = fetchedProjects
            let preferredID = selectedProjectID ?? initialProjectID
            let matching = preferredID.flatMap { target in
                fetchedProjects.first { $0.id == target || $0.slug == target }
            }
            selectedProjectID = matching?.id ?? fetchedProjects.first?.id
        }

        guard status.connected else {
            repositoriesState = .idle
            return
        }

        await reloadRepositories()
        if let projectID = selectedProject?.id {
            await loadProjectLink(for: projectID)
        }
    }

    internal func handleObserveErrorIfNeeded(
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

    private func handleConnectCallback(_ callbackURL: URL) async throws {
        switch GitHubOAuthCallbackParser.parse(callbackURL) {
        case .success(let outcome):
            let refreshedStatus = try await githubService.fetchGitHubStatus()
            statusState = .loaded(refreshedStatus)
            await loadProjectsAndLinkedState(for: refreshedStatus)
            if let login = outcome.userLogin ?? refreshedStatus.userLogin {
                bannerMessage = GitHubBannerMessage(kind: .success, text: "Connected GitHub as @\(login).")
            } else {
                bannerMessage = GitHubBannerMessage(kind: .success, text: "Connected to GitHub.")
            }
            onConfigurationChanged?()
        case .failure(let callbackError):
            bannerMessage = GitHubBannerMessage(kind: .error, text: callbackError.localizedDescription)
        }
    }

    private func clearProjectLinkSelection() {
        projectLink = nil
        selectedRepositoryFullName = nil
        defaultLabelsText = ""
    }

    private func loadProjectLink(for projectID: String) async {
        projectLinkLoadGeneration &+= 1
        let generation = projectLinkLoadGeneration
        isLoadingProjectLink = true
        clearProjectLinkSelection()

        defer {
            if generation == projectLinkLoadGeneration {
                isLoadingProjectLink = false
            }
        }

        do {
            let link = try await githubService.fetchProjectGitHubLink(project: projectID)
            guard generation == projectLinkLoadGeneration, selectedProject?.id == projectID else {
                return
            }
            projectLink = link
            selectedRepositoryFullName = link.repo
            defaultLabelsText = GitHubLabelParser.format(link.defaultLabels)
        } catch {
            guard generation == projectLinkLoadGeneration, selectedProject?.id == projectID else {
                return
            }
            let observeError = GitHubErrorClassifier.classify(error)
            if case .notFound = observeError {
                applyUnlinkedProjectDefaults(for: projectID)
                return
            }
            surfaceActionError(observeError)
        }
    }

    private func applyUnlinkedProjectDefaults(for projectID: String) {
        projectLink = nil
        let projectSummary = projects.first { $0.id == projectID || $0.slug == projectID }
        selectedRepositoryFullName = projectSummary?.gitHubRepo
        defaultLabelsText = ""
    }

    private func refreshProjectsAfterMutation() async {
        await systemService.invalidateCache()
        if let refreshedProjects = try? await systemService.fetchProjects() {
            projects = refreshedProjects
        }
    }

    private func surfaceActionError(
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
}
