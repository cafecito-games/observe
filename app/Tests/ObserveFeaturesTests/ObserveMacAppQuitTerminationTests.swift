// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Issue #511 — macOS Quit (.terminateLater) Coordination")
@MainActor
struct ObserveMacAppQuitTerminationTests {
    @Test("Disposing a dirty edit session mid-quit drains completion and replies to termination")
    func disposingDirtyEditSessionMidQuitRepliesToTermination() async throws {
        let harness = try makeQuitHarness()
        defer { harness.cleanup() }

        let (windowAID, windowA) = try await harness.openDirtyWindow(serverID: "srv-prod", titleChange: "Edited A")
        defer { harness.coordinator.unregisterWindow(id: windowAID) }

        var replies: [Bool] = []
        harness.coordinator.terminationReplyHandler = { replies.append($0) }

        #expect(harness.coordinator.beginApplicationTermination() == false)
        #expect(harness.coordinator.isTerminationInProgress)
        #expect(replies.isEmpty)

        // Simulate removing the server in Settings while the dirty-draft quit sheet is open.
        try harness.profileStore.deleteProfile(id: "srv-prod")
        harness.coordinator.notifyProfilesDidChange()
        await harness.coordinator.lastProfileSyncTask?.value

        #expect(replies == [true])
        #expect(!harness.coordinator.isTerminationInProgress)
        #expect(windowA.dashboardSession?.editSceneController.pendingWindowCloseCompletion == nil)
    }

    @Test("Tearing down an edit session directly mid-quit advances to next dirty window then terminates")
    func tearingDownFirstDirtySessionAdvancesToSecondWindow() async throws {
        let harness = try makeQuitHarness()
        defer { harness.cleanup() }

        let (windowAID, windowA) = try await harness.openDirtyWindow(serverID: "srv-prod", titleChange: "Edited A")
        let (windowBID, windowB) = try await harness.openDirtyWindow(serverID: "srv-staging", titleChange: "Edited B")
        defer {
            harness.coordinator.unregisterWindow(id: windowAID)
            harness.coordinator.unregisterWindow(id: windowBID)
        }
        harness.coordinator.noteWindowBecameKey(id: windowAID)

        var replies: [Bool] = []
        harness.coordinator.terminationReplyHandler = { replies.append($0) }

        #expect(harness.coordinator.beginApplicationTermination() == false)
        #expect(replies.isEmpty)

        let firstID = try #require(harness.coordinator.activeQuitPromptWindowID)
        let firstStore = firstID == windowAID ? windowA : windowB
        let secondStore = firstID == windowAID ? windowB : windowA

        firstStore.dashboardSession?.editSceneController.teardownActiveSession(restoreShellState: false)
        #expect(replies.isEmpty)
        #expect(harness.coordinator.isTerminationInProgress)
        #expect(secondStore.dashboardSession?.editSceneController.pendingExitDecision != nil)

        secondStore.dashboardSession?.editSceneController.chooseDiscardAndExit()
        #expect(replies == [true])
        #expect(!harness.coordinator.isTerminationInProgress)
    }

    @Test("Unregistering the currently prompted dirty window mid-quit replies to termination")
    func unregisteringPromptedDirtyWindowMidQuitRepliesToTermination() async throws {
        let harness = try makeQuitHarness()
        defer { harness.cleanup() }

        let (windowAID, windowA) = try await harness.openDirtyWindow(serverID: "srv-prod", titleChange: "Edited A")
        var replies: [Bool] = []
        harness.coordinator.terminationReplyHandler = { replies.append($0) }

        #expect(harness.coordinator.beginApplicationTermination() == false)
        #expect(harness.coordinator.activeQuitPromptWindowID == windowAID)
        #expect(replies.isEmpty)

        harness.coordinator.unregisterWindow(id: windowAID)
        #expect(replies == [true])
        #expect(!harness.coordinator.isTerminationInProgress)

        // Late callbacks from the unregistered window's controller cannot double-reply.
        windowA.dashboardSession?.editSceneController.chooseKeepEditing()
        #expect(replies == [true])
    }

    @Test("Unregistering a clean window mid-quit does not disturb the active dirty quit prompt")
    func unregisteringCleanWindowDoesNotDisturbActiveQuitPrompt() async throws {
        let harness = try makeQuitHarness()
        defer { harness.cleanup() }

        let (dirtyID, dirtyStore) = try await harness.openDirtyWindow(serverID: "srv-prod", titleChange: "Edited A")
        let cleanID = UUID()
        let cleanStore = try harness.coordinator.makeWindowShellStore(
            windowID: cleanID,
            route: ObserveWindowRoute(serverID: "srv-staging", destination: .dashboard(.builtInOnCall))
        )
        defer {
            harness.coordinator.unregisterWindow(id: dirtyID)
            harness.coordinator.unregisterWindow(id: cleanID)
            _ = cleanStore
        }

        var replies: [Bool] = []
        harness.coordinator.terminationReplyHandler = { replies.append($0) }

        #expect(harness.coordinator.beginApplicationTermination() == false)
        #expect(harness.coordinator.activeQuitPromptWindowID == dirtyID)

        harness.coordinator.unregisterWindow(id: cleanID)
        #expect(replies.isEmpty)
        #expect(harness.coordinator.isTerminationInProgress)
        #expect(harness.coordinator.activeQuitPromptWindowID == dirtyID)

        dirtyStore.dashboardSession?.editSceneController.chooseKeepEditing()
        #expect(replies == [false])
        #expect(!harness.coordinator.isTerminationInProgress)
    }

    @Test("Save and Discard exit handlers drain pendingWindowCloseCompletion even if activeContext is nil")
    func saveAndDiscardDrainCloseCompletionWhenActiveContextNil() async throws {
        let harness = try makeQuitHarness()
        defer { harness.cleanup() }

        let (windowAID, windowA) = try await harness.openDirtyWindow(serverID: "srv-prod", titleChange: "Edited A")
        defer { harness.coordinator.unregisterWindow(id: windowAID) }
        let controller = try #require(windowA.dashboardSession?.editSceneController)

        var saveOutcomes: [DashboardEditWindowCloseOutcome] = []
        controller.pendingWindowCloseCompletion = { saveOutcomes.append($0) }
        controller.activeContext = nil
        controller.chooseSaveLocalAndExit()
        #expect(saveOutcomes == [.proceedClose])
        #expect(controller.pendingWindowCloseCompletion == nil)

        var discardOutcomes: [DashboardEditWindowCloseOutcome] = []
        controller.pendingWindowCloseCompletion = { discardOutcomes.append($0) }
        controller.activeContext = nil
        controller.chooseDiscardAndExit()
        #expect(discardOutcomes == [.proceedClose])
        #expect(controller.pendingWindowCloseCompletion == nil)
    }

    private func makeQuitHarness() throws -> QuitTestHarness {
        let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        let credentials = InMemoryCredentialStore()
        let profileStore = ServerProfileStore(modelContainer: container, credentialStore: credentials)
        let sessionFactory = RecordingServiceSessionFactory()
        let pushBridge = ObservePushBridge()
        let suiteName = "games.cafecito.observe.test.quit.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let coordinator = ObserveMacAppCoordinator(
            modelContainer: container,
            credentialStore: credentials,
            serviceSessionFactory: sessionFactory,
            pushBridge: pushBridge,
            userDefaults: defaults
        )
        let harness = QuitTestHarness(
            profileStore: profileStore,
            coordinator: coordinator,
            defaults: defaults,
            suiteName: suiteName
        )
        try harness.enrollServer(id: "srv-prod", name: "prod", urlString: "https://prod.observe.example.com")
        try harness.enrollServer(id: "srv-staging", name: "staging", urlString: "https://staging.observe.example.com")
        return harness
    }
}

@MainActor
private struct QuitTestHarness {
    let profileStore: ServerProfileStore
    let coordinator: ObserveMacAppCoordinator
    let defaults: UserDefaults
    let suiteName: String

    func enrollServer(id: String, name: String, urlString: String) throws {
        try profileStore.saveEnrolledServer(
            EnrolledServerRegistration(
                profileID: id,
                displayName: name,
                serverURL: URL(string: urlString)!,
                deviceID: "dev-\(name)",
                deviceDisplayName: "Mac Studio",
                token: "obs_dev_\(name)_token_1234567890",
                pinnedFingerprint: nil,
                grants: [.query, .alertPush],
                createdAt: Date(timeIntervalSince1970: 1_700_000_000),
                activate: id == "srv-prod"
            )
        )
    }

    func openDirtyWindow(
        serverID: String,
        titleChange: String
    ) async throws -> (UUID, ObserveAppShellStore) {
        let windowID = UUID()
        let store = try coordinator.makeWindowShellStore(
            windowID: windowID,
            route: ObserveWindowRoute(serverID: serverID, destination: .dashboard(.builtInOnCall))
        )
        let session = try #require(store.dashboardSession)
        await session.catalogStore.load()
        let entry = try #require(session.catalogStore.builtInOnCallEntry)
        #expect(
            session.editSceneController.enterEditMode(
                entry: entry,
                widthMode: .regular,
                router: store.router
            )
        )
        let editContext = try #require(session.editSceneController.activeContext)
        try editContext.session.setTitle(titleChange)
        #expect(session.editSceneController.isEditingDirty)
        return (windowID, store)
    }

    func cleanup() {
        defaults.removePersistentDomain(forName: suiteName)
    }
}
