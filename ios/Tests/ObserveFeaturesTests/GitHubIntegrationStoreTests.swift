// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@MainActor
internal final class FakeGitHubWebAuthSessionPerformer: GitHubWebAuthSessionPerforming {
    struct Call: Sendable, Hashable {
        let url: URL
        let callbackURLScheme: String
    }

    var recordedCalls: [Call] = []
    var nextResult: Result<URL, any Error>

    init(
        nextResult: Result<URL, any Error> = .success(
            URL(string: "observe://github/callback?status=ok&user_login=octocat&installation_id=9001")!
        )
    ) {
        self.nextResult = nextResult
    }

    func authenticate(url: URL, callbackURLScheme: String) async throws -> URL {
        recordedCalls.append(Call(url: url, callbackURLScheme: callbackURLScheme))
        return try nextResult.get()
    }
}

@Suite("GitHub OAuth Callback Parsing, Labels & GitHubIntegrationStore")
struct GitHubIntegrationStoreTests {
    @Test("Parses observe://github/callback success, error, and invalid-scheme redirects accurately")
    func parsesOAuthCallbacks() throws {
        let okURLString =
            "observe://github/callback?status=ok&user_login=octocat"
            + "&installation_id=9001&account_login=cafecito-games"
        let okURL = try #require(URL(string: okURLString))
        let okResult = GitHubOAuthCallbackParser.parse(okURL)
        guard case .success(let outcome) = okResult else {
            Issue.record("Expected callback success")
            return
        }
        #expect(outcome.userLogin == "octocat")
        #expect(outcome.installationID == 9001)
        #expect(outcome.accountLogin == "cafecito-games")

        let errorURL = try #require(URL(string: "observe://github/callback?status=error&error=no_installation"))
        let errorResult = GitHubOAuthCallbackParser.parse(errorURL)
        guard case .failure(let error) = errorResult else {
            Issue.record("Expected callback error")
            return
        }
        #expect(error.localizedDescription.contains("Install the Observe GitHub App"))

        let deniedURL = try #require(URL(string: "observe://github/callback?error=access_denied"))
        let deniedResult = GitHubOAuthCallbackParser.parse(deniedURL)
        guard case .failure(let deniedError) = deniedResult else {
            Issue.record("Expected access_denied error")
            return
        }
        #expect(deniedError.localizedDescription.contains("denied"))

        let wrongScheme = try #require(URL(string: "https://example.com/callback?status=ok"))
        if case .success = GitHubOAuthCallbackParser.parse(wrongScheme) {
            Issue.record("Expected invalid scheme failure")
        }
    }

    @Test("GitHubLabelParser splits, trims, and deduplicates labels case-insensitively")
    func parsesAndFormatsLabels() {
        let parsed = GitHubLabelParser.parse(" bug, production , BUG, on-call\n, ")
        #expect(parsed == ["bug", "production", "on-call"])
        #expect(GitHubLabelParser.format(parsed) == "bug, production, on-call")
    }

    @Test("Unconfigured Observe server surfaces guidance state without fetching repositories")
    @MainActor
    func unconfiguredServerSkipsRepositoryFetch() async throws {
        let githubService = FakeGitHubIntegrationService.unconfigured()
        let systemService = try FakeSystemService.populated()
        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: systemService,
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
        )

        await store.load()

        #expect(store.status?.isAvailableForFiling == false)
        #expect(store.status?.mode == ObserveGitHubMode.none)
        #expect(githubService.listRepositoriesCallCount == 0)
        #expect(store.bannerMessage == nil)
    }

    @Test("OAuth connect succeeds via observe:// callback, loads repositories, and links project")
    @MainActor
    func oauthConnectAndProjectLinkingFlow() async throws {
        let githubService = Self.makeUnconnectedAppService()
        let systemService = try FakeSystemService.populated()
        let authPerformer = FakeGitHubWebAuthSessionPerformer()
        var changeCount = 0

        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: systemService,
            authSessionPerformer: authPerformer,
            onConfigurationChanged: { changeCount += 1 }
        )

        await store.load()
        #expect(store.status?.connected == false)
        #expect(store.status?.canConnectViaOAuth == true)

        githubService.setStatusResponse(.success(ObserveContractFixtures.sampleGitHubStatus()))
        await store.connectGitHub(mode: .install)

        #expect(githubService.recordedConnectRequests.first?.returnURI == GitHubOAuthConfiguration.callbackReturnURI)
        #expect(authPerformer.recordedCalls.first?.callbackURLScheme == GitHubOAuthConfiguration.callbackScheme)
        #expect(store.status?.connected == true)
        #expect(store.bannerMessage?.kind == .success)
        #expect(store.repositoriesState.value?.count == 2)
        #expect(changeCount == 1)

        store.repositorySearchText = "client"
        let chosenRepo = try #require(store.filteredRepositories.first)
        #expect(chosenRepo.fullName == "cafecito-games/game-client")
        store.selectRepository(chosenRepo)
        store.defaultLabelsText = "bug, ios, BUG"

        let savedLink = await store.saveProjectLink()
        #expect(savedLink?.repo == "cafecito-games/game-client")
        #expect(savedLink?.defaultLabels == ["bug", "ios"])
        #expect(systemService.invalidateCacheCallCount == 1)
        #expect(changeCount == 2)

        await store.removeProjectLink()
        #expect(store.projectLink == nil)
        #expect(githubService.deleteProjectLinkCallCount == 1)
        #expect(systemService.invalidateCacheCallCount == 2)
    }

    private static func makeUnconnectedAppService() -> FakeGitHubIntegrationService {
        let service = FakeGitHubIntegrationService(
            statusResponse: .success(
                ObserveContractFixtures.sampleGitHubStatus(mode: .app, appConfigured: true, connected: false)
            ),
            repositoriesResponse: .success(ObserveContractFixtures.sampleGitHubRepositories()),
            fetchProjectLinkResponse: .failure(.notFound(message: "Project link not found."))
        )
        service.setUpdateProjectLinkHandler { request in
            ObserveProjectGitHubLink(
                projectID: request.project,
                repo: request.update.repo,
                installationID: request.update.installationID,
                defaultLabels: request.update.defaultLabels ?? [],
                defaultAssignees: request.update.defaultAssignees ?? [],
                updatedAt: Date(timeIntervalSince1970: 1_765_109_000)
            )
        }
        return service
    }

    @Test("OAuth cancellation stays silent and callback error surfaces clear message")
    @MainActor
    func oauthCancellationAndCallbackErrorHandling() async throws {
        let githubService = FakeGitHubIntegrationService(
            statusResponse: .success(
                ObserveContractFixtures.sampleGitHubStatus(mode: .app, appConfigured: true, connected: false)
            )
        )
        let systemService = try FakeSystemService.populated()
        let authPerformer = FakeGitHubWebAuthSessionPerformer(nextResult: .failure(GitHubWebAuthError.cancelled))
        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: systemService,
            authSessionPerformer: authPerformer
        )

        await store.load()
        await store.connectGitHub()

        #expect(!store.isConnecting)
        #expect(store.bannerMessage == nil)

        authPerformer.nextResult = .success(
            URL(string: "observe://github/callback?status=error&error=installation_forbidden")!
        )
        await store.connectGitHub()

        #expect(store.bannerMessage?.kind == .error)
        #expect(store.bannerMessage?.text.contains("installation is not accessible") == true)
    }

    @Test("Disconnect clears repositories and 403 does not trigger device reenrollment while 401 does")
    @MainActor
    func disconnectAndReenrollmentBoundary() async throws {
        let githubService = FakeGitHubIntegrationService.populated()
        let systemService = try FakeSystemService.populated()
        var reenrollmentErrors: [ObserveError] = []

        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: systemService,
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer(),
            onReenrollmentRequired: { reenrollmentErrors.append($0) }
        )

        await store.load()
        #expect(store.repositoriesState.value?.count == 2)

        githubService.setStatusResponse(
            .success(ObserveContractFixtures.sampleGitHubStatus(mode: .app, appConfigured: true, connected: false))
        )
        await store.disconnectGitHub()
        #expect(store.status?.connected == false)
        #expect(store.repositoriesState.isIdle)

        // 403 forbidden must not trigger device re-enrollment.
        githubService.setStatusResponse(.failure(.unauthorized(statusCode: 403, message: "Missing scope")))
        await store.load()
        #expect(reenrollmentErrors.isEmpty)

        // 401 unauthorized must trigger device re-enrollment.
        githubService.setStatusResponse(.failure(.unauthorized(statusCode: 401, message: "Token revoked")))
        await store.load()
        #expect(reenrollmentErrors.count == 1)
    }

    @Test("Switching projects clears stale link state on failure and ignores out-of-order responses")
    @MainActor
    func projectSwitchClearsStaleStateAndGuardsOutOfOrderResponses() async throws {
        let projectALink = ObserveContractFixtures.sampleProjectGitHubLink(
            projectID: "1",
            repo: "cafecito-games/game-server"
        )
        let projectBLink = ObserveProjectGitHubLink(
            projectID: "2",
            repo: "cafecito-games/game-client",
            installationID: 9001,
            defaultLabels: ["client"],
            defaultAssignees: [],
            updatedAt: Date(timeIntervalSince1970: 1_765_109_000)
        )
        let gate = FakeSuspensionGate()
        let githubService = FakeGitHubIntegrationService.populated()
        githubService.setFetchProjectLinkHandler { project in
            if project == "1" { return projectALink }
            throw ObserveError.serverError(statusCode: 500, message: "Database temporarily unavailable")
        }

        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: try FakeSystemService.populated(),
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
        )
        await store.load()
        #expect(store.selectedRepositoryFullName == "cafecito-games/game-server")

        await store.selectProject("2")
        #expect(store.projectLink == nil)
        #expect(store.selectedRepositoryFullName == nil)
        #expect(store.defaultLabelsText.isEmpty)
        #expect(!store.canSaveProjectLink)
        #expect(await store.saveProjectLink() == nil)

        githubService.setFetchProjectLinkHandler { project in
            if project == "1" {
                try await gate.wait()
                return projectALink
            }
            return projectBLink
        }
        let slowProjectATask = Task { await store.selectProject("1") }
        await gate.waitUntilArrivals(atLeast: 1)
        #expect(store.isLoadingProjectLink)
        #expect(!store.canSaveProjectLink)

        await store.selectProject("2")
        gate.releaseAll()
        await slowProjectATask.value

        #expect(store.selectedProject?.id == "2")
        #expect(store.projectLink?.repo == "cafecito-games/game-client")
        #expect(store.selectedRepositoryFullName == "cafecito-games/game-client")
        #expect(store.defaultLabelsText == "client")
        #expect(!store.isLoadingProjectLink)
    }
}

extension GitHubIntegrationStoreTests {
    @Test("Project switching is blocked while saving a project link so mutations cannot overwrite another project")
    @MainActor
    func projectSwitchBlockedDuringSaveMutation() async throws {
        let saveGate = FakeSuspensionGate()
        let githubService = FakeGitHubIntegrationService.populated()
        githubService.setUpdateProjectLinkHandler { request in
            try await saveGate.wait()
            return ObserveProjectGitHubLink(
                projectID: request.project,
                repo: request.update.repo,
                installationID: request.update.installationID,
                defaultLabels: request.update.defaultLabels ?? [],
                defaultAssignees: [],
                updatedAt: Date(timeIntervalSince1970: 1_765_109_000)
            )
        }

        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: try FakeSystemService.populated(),
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
        )
        await store.load()
        #expect(store.selectedProject?.id == "1")

        let saveTask = Task { await store.saveProjectLink() }
        await saveGate.waitUntilArrivals(atLeast: 1)
        #expect(store.isSavingProjectLink)

        await store.selectProject("2")
        #expect(store.selectedProject?.id == "1")

        saveGate.releaseAll()
        let saved = await saveTask.value
        #expect(saved?.projectID == "1")
        #expect(store.selectedProject?.id == "1")
        #expect(store.projectLink?.projectID == "1")
    }

    @Test("403 on DeviceGrantGitHub write endpoints triggers re-enrollment so upgraded devices can obtain the grant")
    @MainActor
    func forbiddenOnGitHubWriteEndpointsRequestsReenrollment() async throws {
        let githubService = FakeGitHubIntegrationService.populated()
        githubService.setConnectResponse(
            .failure(.unauthorized(statusCode: 403, message: "device lacks github grant"))
        )
        githubService.setUpdateProjectLinkResponse(
            .failure(.unauthorized(statusCode: 403, message: "device lacks github grant"))
        )
        githubService.setUpdateProjectLinkHandler(nil)

        var reenrollmentErrors: [ObserveError] = []
        let store = GitHubIntegrationStore(
            githubService: githubService,
            systemService: try FakeSystemService.populated(),
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer(),
            onReenrollmentRequired: { reenrollmentErrors.append($0) }
        )

        await store.load()
        await store.connectGitHub()
        #expect(reenrollmentErrors.count == 1)

        _ = await store.saveProjectLink()
        #expect(reenrollmentErrors.count == 2)
    }
}
