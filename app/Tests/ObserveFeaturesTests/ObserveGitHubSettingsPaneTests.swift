// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit
#endif

@Suite("ObserveGitHubSettingsPane")
@MainActor
struct ObserveGitHubSettingsPaneTests {
    @Test("Unconfigured GitHub App message renders plain setup instructions with monospaced command run")
    func unconfiguredServerMessageStylesSetupCommandWithoutTextDebugDescription() {
        let message = ObserveGitHubSettingsPane.unconfiguredServerMessage
        let plainText = String(message.characters)

        #expect(plainText == "Run observe github setup on your Observe server to enable GitHub issue filing.")
        #expect(!plainText.contains("Text(storage:"))
        #expect(!plainText.contains("SwiftUI.Text"))

        let monospacedFont = Font.system(.callout, design: .monospaced)
        let styledRuns = message.runs.compactMap { run -> String? in
            guard run.font == monospacedFont else {
                return nil
            }
            return String(message[run.range].characters)
        }
        #expect(styledRuns == ["observe github setup"])
    }

    #if os(macOS)
        @Test("Unconfigured GitHub App settings pane renders cleanly in a macOS window")
        func unconfiguredGitHubSettingsPaneRendersInMacOSWindow() async throws {
            let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
            let suiteName = "games.cafecito.observe.test.github-settings.\(UUID().uuidString)"
            let defaults = try #require(UserDefaults(suiteName: suiteName))
            defer { defaults.removePersistentDomain(forName: suiteName) }

            let coordinator = ObserveMacAppCoordinator(
                modelContainer: container,
                credentialStore: InMemoryCredentialStore(),
                serviceSessionFactory: RecordingServiceSessionFactory(),
                pushBridge: ObservePushBridge(),
                userDefaults: defaults
            )
            let profile = try makeSampleProfile()
            let gitHubStore = await makeUnconfiguredGitHubStore()

            let renderedImage = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                ObserveGitHubSettingsPane(
                    coordinator: coordinator,
                    previewProfiles: [profile],
                    previewStore: gitHubStore
                )
                .environment(\.colorScheme, .light),
                options: MacWindowRenderOptions(
                    size: CGSize(width: 600, height: 490),
                    appearanceName: .aqua,
                    windowTitle: "GitHub"
                )
            )
            #expect(renderedImage.width > 0)
            #expect(renderedImage.height > 0)
        }

        private func makeSampleProfile() throws -> ServerProfileSnapshot {
            ServerProfileSnapshot(
                id: "srv-prod",
                displayName: "prod",
                baseURL: try #require(URL(string: "https://prod.observe.example.com")),
                deviceID: "dev-prod",
                deviceDisplayName: "Mac Studio",
                tokenPrefix: "obs_dev_",
                pinnedFingerprint: nil,
                grants: [.query],
                createdAt: Date(timeIntervalSince1970: 1_700_000_000),
                expiresAt: nil,
                isActive: true
            )
        }

        private func makeUnconfiguredGitHubStore() async -> GitHubIntegrationStore {
            let fakeGitHubService = FakeGitHubIntegrationService()
            fakeGitHubService.setStatusResponse(
                .success(
                    ObserveGitHubStatus(
                        mode: .none,
                        appConfigured: false,
                        connected: false
                    )
                )
            )
            let gitHubStore = GitHubIntegrationStore(
                githubService: fakeGitHubService,
                systemService: FakeSystemService(projectsResponse: .success([])),
                authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
            )
            await gitHubStore.load()
            return gitHubStore
        }
    #endif
}
