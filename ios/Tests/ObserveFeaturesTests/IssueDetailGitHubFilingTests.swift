// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Issue Detail GitHub Filing, Conflict Recovery & Badges")
struct IssueDetailGitHubFilingTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    @Test("IssueDetailStore derives GitHub action states and preserves linked issues across status mutations")
    @MainActor
    func issueDetailStoreGitHubActionStatesAndStatusMutationPreservation() async throws {
        let issueService = try FakeIssueService.populated()
        let githubService = FakeGitHubIntegrationService.populated()
        let systemService = try FakeSystemService.populated()

        let store = IssueDetailStore(
            groupID: "grp_1",
            timeRange: .last24Hours,
            serverID: "srv-1",
            issueService: issueService,
            githubService: githubService,
            systemService: systemService
        )

        await store.load()
        #expect(store.gitHubActionState == .canFile)
        #expect(store.linkedGitHubIssues.isEmpty)

        // Unconfigured server hides filing cleanly.
        githubService.setStatusResponse(
            .success(ObserveContractFixtures.sampleGitHubStatus(mode: .none, appConfigured: false, connected: false))
        )
        await store.load()
        #expect(store.gitHubActionState == .serverNotConfigured)

        // Recording a newly filed issue updates loaded state immediately and survives status mutations.
        let link = ObserveContractFixtures.sampleGitHubIssueLink(
            groupID: store.issue?.groupID ?? "grp_1", issueNumber: 88)
        store.recordFiledGitHubIssue(link)
        #expect(store.gitHubActionState == .linked([link]))

        let loadedIssue = try #require(store.issue)
        issueService.setUpdateStatusHandler { request in
            IssueGroup(
                groupID: loadedIssue.groupID,
                projectID: loadedIssue.projectID,
                status: request.status,
                level: loadedIssue.level,
                title: loadedIssue.title,
                firstSeen: loadedIssue.firstSeen,
                lastSeen: loadedIssue.lastSeen,
                eventCount: loadedIssue.eventCount,
                lastEventID: loadedIssue.lastEventID,
                gitHubIssues: [link]
            )
        }
        _ = await store.resolve()
        #expect(store.issue?.status == .resolved)
        #expect(store.linkedGitHubIssues == [link])
    }

    @Test("FileGitHubIssueStore guides inline OAuth connect -> repo link -> diagnostic preview -> filing")
    @MainActor
    func inlineConnectLinkAndFileFlow() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let issueService = try FakeIssueService.populated()
        let githubService = Self.makeOnboardingGitHubService()
        let detailStore = IssueDetailStore(
            groupID: fixtureDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-1",
            issueService: issueService,
            githubService: githubService,
            systemService: try FakeSystemService.populated(),
            authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
        )
        await detailStore.load()

        let fileStore = try #require(detailStore.makeFileGitHubIssueStore())
        await fileStore.load()
        #expect(fileStore.phase == .needsConnection)

        githubService.setStatusResponse(.success(ObserveContractFixtures.sampleGitHubStatus()))
        await fileStore.connectGitHub()
        #expect(fileStore.phase == .needsRepoLink)

        let repo = try #require(fileStore.repositories.first)
        fileStore.selectRepository(repo)
        fileStore.defaultLabelsText = "bug, on-call"
        await fileStore.linkSelectedRepositoryAndContinue()

        #expect(fileStore.phase == .readyToFile)
        #expect(fileStore.parsedLabels == ["bug", "on-call"])
        #expect(fileStore.preview?.sections.isEmpty == false)

        fileStore.selectedRepositoryFullName = "cafecito-games/game-client"
        fileStore.titleText = "Custom On-Call Title"
        fileStore.labelsText = "p0, crash"
        fileStore.additionalNotes = "Started after release 1.4.2"

        #expect(await fileStore.submit() != nil)
        let recorded = try #require(issueService.recordedCreateGitHubIssueRequests.last)
        #expect(recorded.request.repo == "cafecito-games/game-client")
        #expect(recorded.request.title == "Custom On-Call Title")
        #expect(recorded.request.labels == ["p0", "crash"])
        #expect(recorded.request.additionalNotes == "Started after release 1.4.2")
        guard case .filed(let filedLink) = fileStore.phase else {
            Issue.record("Expected .filed phase")
            return
        }
        #expect(detailStore.gitHubActionState == .linked([filedLink]))
    }

    private static func makeOnboardingGitHubService() -> FakeGitHubIntegrationService {
        let service = FakeGitHubIntegrationService(
            statusResponse: .success(
                ObserveContractFixtures.sampleGitHubStatus(mode: .app, appConfigured: true, connected: false)
            ),
            repositoriesResponse: .success(ObserveContractFixtures.sampleGitHubRepositories()),
            fetchProjectLinkResponse: .failure(.notFound(message: "Unlinked"))
        )
        service.setUpdateProjectLinkHandler { request in
            ObserveProjectGitHubLink(
                projectID: request.project,
                repo: request.update.repo,
                installationID: request.update.installationID,
                defaultLabels: request.update.defaultLabels ?? [],
                defaultAssignees: [],
                updatedAt: Self.referenceDate
            )
        }
        return service
    }

    @Test("409 Conflict refreshes issue detail and surfaces existing GitHub link cleanly")
    @MainActor
    func conflictRecoverySurfacesExistingLinkedIssue() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let existingLink = ObserveContractFixtures.sampleGitHubIssueLink(
            id: 202,
            groupID: fixtureDetail.issue.groupID,
            repo: "cafecito-games/game-server",
            issueNumber: 314,
            title: "Existing linked issue"
        )
        let refreshedIssue = IssueGroup(
            groupID: fixtureDetail.issue.groupID,
            projectID: fixtureDetail.issue.projectID,
            status: fixtureDetail.issue.status,
            level: fixtureDetail.issue.level,
            title: fixtureDetail.issue.title,
            firstSeen: fixtureDetail.issue.firstSeen,
            lastSeen: fixtureDetail.issue.lastSeen,
            eventCount: fixtureDetail.issue.eventCount,
            lastEventID: fixtureDetail.issue.lastEventID,
            gitHubIssues: [existingLink]
        )
        let refreshedDetail = IssueDetail(issue: refreshedIssue, events: fixtureDetail.events)

        let issueService = try FakeIssueService.populated()
        issueService.setCreateGitHubIssueResponse(
            .failure(.badRequest(statusCode: 409, message: "GitHub issue already linked."))
        )
        let githubService = FakeGitHubIntegrationService.populated()
        let systemService = try FakeSystemService.populated()

        let detailStore = IssueDetailStore(
            groupID: fixtureDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-1",
            issueService: issueService,
            githubService: githubService,
            systemService: systemService
        )
        await detailStore.load()

        let fileStore = try #require(detailStore.makeFileGitHubIssueStore())
        await fileStore.load()
        #expect(fileStore.phase == .readyToFile)

        // When 409 triggers refresh, server returns the existing link.
        issueService.setDetailResponse(.success(refreshedDetail))
        let result = await fileStore.submit()

        #expect(result == nil)
        #expect(issueService.invalidateCacheCallCount >= 1)
        #expect(fileStore.phase == .alreadyLinked([existingLink]))
        #expect(fileStore.bannerMessage == nil)
        #expect(detailStore.linkedGitHubIssues == [existingLink])
        #expect(detailStore.gitHubActionState == .linked([existingLink]))
    }

    @Test("409 Conflict without existing link surfaces inline error banner instead of false duplicate state")
    @MainActor
    func conflictWithoutExistingLinkShowsErrorBanner() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let issueService = try FakeIssueService.populated()
        issueService.setCreateGitHubIssueResponse(
            .failure(.badRequest(statusCode: 409, message: "GitHub OAuth connection expired; reconnect required."))
        )
        let githubService = FakeGitHubIntegrationService.populated()
        let systemService = try FakeSystemService.populated()

        let fileStore = FileGitHubIssueStore(
            issue: fixtureDetail.issue,
            issueService: issueService,
            githubService: githubService,
            systemService: systemService
        )
        await fileStore.load()
        #expect(fileStore.phase == .readyToFile)

        _ = await fileStore.submit()

        #expect(fileStore.phase == .readyToFile)
        #expect(fileStore.bannerMessage?.kind == .error)
        #expect(fileStore.bannerMessage?.text.contains("expired") == true)
    }

    @Test("Non-404 project-link fetch failure enters .failed instead of .needsRepoLink")
    @MainActor
    func projectLinkServerErrorTransitionsToFailedInsteadOfRepoLink() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let issueService = try FakeIssueService.populated()
        let githubService = FakeGitHubIntegrationService.populated()
        githubService.setFetchProjectLinkResponse(
            .failure(.serverError(statusCode: 500, message: "meta.db temporarily unavailable"))
        )

        let fileStore = FileGitHubIssueStore(
            issue: fixtureDetail.issue,
            issueService: issueService,
            githubService: githubService,
            systemService: try FakeSystemService.populated()
        )

        await fileStore.load()

        guard case .failed(let error) = fileStore.phase else {
            Issue.record("Expected .failed phase, got \(fileStore.phase)")
            return
        }
        guard case .serverError(let statusCode, _) = error else {
            Issue.record("Expected 500 serverError, got \(error)")
            return
        }
        #expect(statusCode == 500)
        #expect(githubService.updateProjectLinkCallCount == 0)
    }
}

extension IssueDetailGitHubFilingTests {
    @Test("IssuePresentation.gitHubBadgeText formats unlinked, single, and multiple GitHub links")
    func formatsIssueRowGitHubBadge() {
        let baseIssue = IssueGroup(
            groupID: "grp_1",
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: "Crash",
            firstSeen: Self.referenceDate,
            lastSeen: Self.referenceDate,
            eventCount: 1,
            lastEventID: "evt_1"
        )
        #expect(IssuePresentation.gitHubBadgeText(for: baseIssue) == nil)

        let link1 = ObserveContractFixtures.sampleGitHubIssueLink(id: 1, issueNumber: 123)
        let oneLinkIssue = IssueGroup(
            groupID: "grp_1",
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: "Crash",
            firstSeen: Self.referenceDate,
            lastSeen: Self.referenceDate,
            eventCount: 1,
            lastEventID: "evt_1",
            gitHubIssues: [link1]
        )
        #expect(IssuePresentation.gitHubBadgeText(for: oneLinkIssue) == "#123")

        let link2 = ObserveContractFixtures.sampleGitHubIssueLink(id: 2, issueNumber: 456)
        let multiLinkIssue = IssueGroup(
            groupID: "grp_1",
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: "Crash",
            firstSeen: Self.referenceDate,
            lastSeen: Self.referenceDate,
            eventCount: 1,
            lastEventID: "evt_1",
            gitHubIssues: [link1, link2]
        )
        #expect(IssuePresentation.gitHubBadgeText(for: multiLinkIssue) == "#123 +1")
    }

    @Test("Filing an issue notifies onGitHubLinksUpdated and updates loaded IssueStore row badge immediately")
    @MainActor
    func filingUpdatesLoadedIssueStoreRowBadge() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let issueService = try FakeIssueService.populated()
        let githubService = FakeGitHubIntegrationService.populated()
        let systemService = try FakeSystemService.populated()

        let listStore = IssueStore(
            issueService: issueService,
            initialQuery: IssueListQuery(timeRange: .last24Hours),
            now: { fixtureDetail.issue.lastSeen.addingTimeInterval(60) }
        )
        await listStore.loadIfNeeded()
        #expect(listStore.issues.first?.gitHubIssues.isEmpty == true)

        let detailStore = IssueDetailStore(
            groupID: fixtureDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-1",
            issueService: issueService,
            githubService: githubService,
            systemService: systemService,
            onGitHubLinksUpdated: { links in
                listStore.applyGitHubLinks(links, forGroupID: fixtureDetail.issue.groupID)
            }
        )
        await detailStore.load()

        let fileStore = try #require(detailStore.makeFileGitHubIssueStore())
        await fileStore.load()
        let filed = try #require(await fileStore.submit())

        let updatedRow = try #require(listStore.issues.first { $0.groupID == fixtureDetail.issue.groupID })
        #expect(updatedRow.gitHubIssues == [filed.link])
        #expect(IssuePresentation.gitHubBadgeText(for: updatedRow) == "#\(filed.link.issueNumber)")
    }

    @Test("403 from GitHub during issue filing stays an inline action error without forcing device re-enrollment")
    @MainActor
    func forbiddenDuringIssueFilingDoesNotTriggerReenrollment() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let issueService = try FakeIssueService.populated()
        issueService.setCreateGitHubIssueResponse(
            .failure(.unauthorized(statusCode: 403, message: "GitHub rejected issue creation for this repository."))
        )
        var reenrollmentErrors: [ObserveError] = []

        let fileStore = FileGitHubIssueStore(
            issue: fixtureDetail.issue,
            issueService: issueService,
            githubService: FakeGitHubIntegrationService.populated(),
            systemService: try FakeSystemService.populated(),
            onReenrollmentRequired: { reenrollmentErrors.append($0) }
        )
        await fileStore.load()
        #expect(await fileStore.submit() == nil)
        #expect(reenrollmentErrors.isEmpty)
        #expect(fileStore.bannerMessage?.kind == .error)
    }
}
