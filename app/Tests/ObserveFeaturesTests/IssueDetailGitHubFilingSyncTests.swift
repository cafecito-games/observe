// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Issue Detail GitHub Sync, Badges & Mutation Isolation")
struct IssueDetailGitHubFilingSyncTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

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

    @Test("Filing sheet is blocked during optimistic status mutation and link updates preserve rollback baseline")
    @MainActor
    func statusMutationBlocksFilingSheetAndPreservesRollbackBaseline() async throws {
        let fixtureDetail = try ObserveContractFixtures.populatedIssueDetail()
        let patchGate = FakeSuspensionGate()
        let issueService = try FakeIssueService.populated()
        issueService.setUpdateStatusHandler { _ in
            try await patchGate.wait()
            throw ObserveError.serverError(statusCode: 500, message: "PATCH failed")
        }

        let detailStore = IssueDetailStore(
            groupID: fixtureDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-1",
            issueService: issueService,
            githubService: FakeGitHubIntegrationService.populated(),
            systemService: try FakeSystemService.populated()
        )
        await detailStore.load()
        #expect(detailStore.issue?.status == .unresolved)

        let resolveTask = Task { await detailStore.resolve() }
        await patchGate.waitUntilArrivals(atLeast: 1)
        #expect(detailStore.isMutatingStatus)
        #expect(detailStore.issue?.status == .resolved)

        detailStore.presentFileGitHubIssueSheet()
        #expect(!detailStore.isPresentingFileGitHubIssueSheet)

        let filedLink = ObserveContractFixtures.sampleGitHubIssueLink(
            groupID: fixtureDetail.issue.groupID,
            issueNumber: 512
        )
        detailStore.recordFiledGitHubIssue(filedLink)

        patchGate.releaseAll()
        _ = await resolveTask.value

        #expect(detailStore.issue?.status == .unresolved)
        #expect(detailStore.linkedGitHubIssues == [filedLink])
    }
}
