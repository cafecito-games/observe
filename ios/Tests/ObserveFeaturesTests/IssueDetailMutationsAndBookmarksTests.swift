// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import Testing

@Suite("IssueDetailStore Status Mutations & SwiftData Bookmarks")
struct IssueDetailMutationsAndBookmarksTests {
    private static let serverURL = URL(string: "https://observe.example.com:8081")!
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    @Test("Optimistic resolve transitions immediately and reconciles on server success")
    @MainActor
    func optimisticResolveAndUndo() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let gate = IssueTestSignal()
        let enteredPatch = IssueTestSignal()

        fakeService.setUpdateStatusHandler { request in
            enteredPatch.signal()
            await gate.wait()
            return Self.copyIssue(fixture.issue, status: request.status)
        }

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            serverURL: Self.serverURL
        )

        await store.load()
        let resolveTask = Task { await store.resolve() }
        await enteredPatch.wait()

        #expect(store.issue?.status == .resolved)
        #expect(store.isMutatingStatus)
        // Undo stays hidden and unavailable until the server confirms the mutation.
        #expect(store.undoBanner == nil)
        #expect(await store.undoLastStatusChange() == nil)

        gate.signal()
        let resolveResult = await resolveTask.value
        #expect((try? resolveResult.get().status) == .resolved)
        #expect(!store.isMutatingStatus)
        #expect(store.mutationErrorBanner == nil)
        #expect(store.undoBanner?.appliedStatus == .resolved)
        #expect(store.undoBanner?.previousStatus == .unresolved)

        let undoResult = await store.undoLastStatusChange()
        #expect((try? undoResult?.get().status) == .unresolved)
        #expect(store.issue?.status == .unresolved)
        #expect(store.undoBanner == nil)
    }

    @Test("Ignore and reopen execute through ServiceIssueStatusMutator")
    @MainActor
    func ignoreAndReopenTransitions() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            serverURL: Self.serverURL
        )

        await store.load()
        _ = await store.ignore()
        #expect(store.issue?.status == .ignored)

        _ = await store.reopen()
        #expect(store.issue?.status == .unresolved)
        #expect(fakeService.recordedStatusUpdates.map(\.status) == [.ignored, .unresolved])
    }

    @Test("Failed status mutation rolls back to exact prior status and surfaces rollback error message")
    @MainActor
    func failedStatusMutationRollsBackWithMessage() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let spyMutator = RecordingIssueStatusMutator(
            result: .failure(.serverError(statusCode: 503, message: "database unavailable"))
        )

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            statusMutator: spyMutator,
            serverURL: Self.serverURL
        )

        await store.load()
        #expect(store.issue?.status == .unresolved)

        let result = await store.ignore()
        if case .failure(let error) = result {
            #expect(error == .serverError(statusCode: 503, message: "database unavailable"))
        } else {
            Issue.record("Expected ignore to fail")
        }

        #expect(spyMutator.recordedCalls.count == 1)
        #expect(spyMutator.recordedCalls.first?.targetStatus == .ignored)
        #expect(store.issue?.status == .unresolved)
        #expect(store.undoBanner == nil)
        #expect(store.mutationErrorBanner?.title == "Could not ignore issue")
        #expect(store.rollbackErrorMessage?.contains(fixture.issue.title) == true)

        store.dismissMutationErrorBanner()
        #expect(store.mutationErrorBanner == nil)
        #expect(store.rollbackErrorMessage == nil)
    }

    @Test("Overlapping refresh started before a status mutation cannot overwrite the committed status")
    @MainActor
    func overlappingRefreshDoesNotOverwriteCommittedStatus() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let refreshEntered = IssueTestSignal()
        let releaseRefresh = IssueTestSignal()

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            serverURL: Self.serverURL
        )

        await store.load()
        #expect(store.issue?.status == .unresolved)

        fakeService.setDetailHandler { _ in
            refreshEntered.signal()
            await releaseRefresh.wait()
            return fixture
        }

        let refreshTask = Task { await store.refresh() }
        await refreshEntered.wait()

        let resolveResult = await store.resolve()
        #expect((try? resolveResult.get().status) == .resolved)
        #expect(store.issue?.status == .resolved)

        releaseRefresh.signal()
        await refreshTask.value

        #expect(store.issue?.status == .resolved)
        #expect(!store.isRefreshing)
    }

    @Test("Undo failure after a confirmed mutation restores the server-confirmed status and surfaces error")
    @MainActor
    func undoFailureRestoresServerConfirmedStatus() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            serverURL: Self.serverURL
        )

        await store.load()
        _ = await store.resolve()
        #expect(store.issue?.status == .resolved)
        #expect(store.undoBanner != nil)

        fakeService.setUpdateStatusHandler { _ in
            throw ObserveError.unreachable(message: "offline")
        }

        let undoResult = await store.undoLastStatusChange()
        if case .failure(let error) = undoResult {
            #expect(error == .unreachable(message: "offline"))
        } else {
            Issue.record("Expected undo to fail")
        }

        #expect(store.issue?.status == .resolved)
        #expect(store.mutationErrorBanner?.title == "Could not undo status change")
    }

    @Test("SwiftData bookmark persists across store relaunch and stays isolated per server and group")
    @MainActor
    func swiftDataBookmarkPersistsAcrossRelaunch() async throws {
        let container = try IssueBookmarkModelContainerFactory.makeContainer(inMemory: true)
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()

        let firstLaunchStore = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv:prod",
            issueService: fakeService,
            bookmarkStore: SwiftDataIssueBookmarkStore(modelContainer: container),
            now: { Self.referenceDate }
        )

        await firstLaunchStore.load()
        #expect(!firstLaunchStore.isBookmarked)

        firstLaunchStore.toggleBookmark()
        #expect(firstLaunchStore.isBookmarked)
        #expect(firstLaunchStore.bookmarkErrorMessage == nil)

        let relaunchedBookmarkStore = SwiftDataIssueBookmarkStore(modelContainer: container)
        let relaunchedStore = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv:prod",
            issueService: fakeService,
            bookmarkStore: relaunchedBookmarkStore,
            now: { Self.referenceDate.addingTimeInterval(60) }
        )
        #expect(relaunchedStore.isBookmarked)

        let savedBookmarks = try relaunchedBookmarkStore.fetchBookmarks(serverID: "srv:prod")
        #expect(savedBookmarks.count == 1)
        #expect(savedBookmarks.first?.groupID == fixture.issue.groupID)
        #expect(savedBookmarks.first?.title == fixture.issue.title)

        let otherServerStore = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv:staging",
            issueService: fakeService,
            bookmarkStore: relaunchedBookmarkStore
        )
        #expect(!otherServerStore.isBookmarked)

        relaunchedStore.toggleBookmark()
        #expect(!relaunchedStore.isBookmarked)

        let thirdLaunchStore = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv:prod",
            issueService: fakeService,
            bookmarkStore: SwiftDataIssueBookmarkStore(modelContainer: container)
        )
        #expect(!thirdLaunchStore.isBookmarked)
    }

    @Test("SwiftData bookmark persists on disk across completely new ModelContainer instances")
    @MainActor
    func swiftDataBookmarkPersistsAcrossDiskReopen() throws {
        let tempDirectory = FileManager.default.temporaryDirectory
            .appendingPathComponent("observe-bookmarks-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDirectory, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDirectory) }

        let storeURL = tempDirectory.appendingPathComponent("IssueBookmarks.store")

        do {
            let firstContainer = try IssueBookmarkModelContainerFactory.makeContainer(url: storeURL)
            let firstStore = SwiftDataIssueBookmarkStore(modelContainer: firstContainer)
            _ = try firstStore.bookmark(
                serverID: "srv-1",
                groupID: "grp-100",
                title: "TimeoutError",
                bookmarkedAt: Self.referenceDate
            )
            #expect(try firstStore.isBookmarked(serverID: "srv-1", groupID: "grp-100"))
        }

        let reopenedContainer = try IssueBookmarkModelContainerFactory.makeContainer(url: storeURL)
        let reopenedStore = SwiftDataIssueBookmarkStore(modelContainer: reopenedContainer)
        #expect(try reopenedStore.isBookmarked(serverID: "srv-1", groupID: "grp-100"))
        let saved = try reopenedStore.fetchBookmarks(serverID: "srv-1")
        #expect(saved.count == 1)
        #expect(saved.first?.title == "TimeoutError")
    }

    private static func copyIssue(_ issue: IssueGroup, status: IssueStatus) -> IssueGroup {
        IssueGroup(
            groupID: issue.groupID,
            projectID: issue.projectID,
            status: status,
            level: issue.level,
            title: issue.title,
            culprit: issue.culprit,
            service: issue.service,
            firstSeen: issue.firstSeen,
            lastSeen: issue.lastSeen,
            eventCount: issue.eventCount,
            lastEventID: issue.lastEventID,
            lastRelease: issue.lastRelease,
            lastEnvironment: issue.lastEnvironment
        )
    }
}

@MainActor
private final class RecordingIssueStatusMutator: IssueStatusMutator {
    struct Call {
        let issue: IssueGroup
        let targetStatus: IssueStatus
    }

    private(set) var recordedCalls: [Call] = []
    private let result: Result<IssueGroup, ObserveError>

    init(result: Result<IssueGroup, ObserveError>) {
        self.result = result
    }

    func updateStatus(
        of issue: IssueGroup,
        to newStatus: IssueStatus
    ) async -> Result<IssueGroup, ObserveError> {
        recordedCalls.append(Call(issue: issue, targetStatus: newStatus))
        return result
    }
}
