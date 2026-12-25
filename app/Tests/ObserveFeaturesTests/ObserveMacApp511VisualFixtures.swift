// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftData
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    @MainActor
    internal struct LiveServer511Config {
        let baseURL: URL
        let fingerprint: CertificateFingerprint
        let token: String
        let requestLogPath: String?

        static func fromEnvironment() -> LiveServer511Config? {
            let env = ProcessInfo.processInfo.environment
            guard let rawURL = env["OBSERVE_MACOS_511_LIVE_URL"],
                let url = URL(string: rawURL),
                let rawFP = env["OBSERVE_MACOS_511_LIVE_FP"],
                let fp = CertificateFingerprint(rawValue: rawFP),
                let token = env["OBSERVE_MACOS_511_LIVE_TOKEN"],
                !token.isEmpty
            else {
                return nil
            }
            return LiveServer511Config(
                baseURL: url,
                fingerprint: fp,
                token: token,
                requestLogPath: env["OBSERVE_MACOS_511_REQUEST_LOG"]
            )
        }
    }

    @MainActor
    internal struct Observe511ShellFixture {
        let container: ModelContainer
        let credentials: InMemoryCredentialStore
        let profileStore: ServerProfileStore
        let localRepository: InMemoryLocalDashboardRepository
        let coordinator: ObserveMacAppCoordinator
        let defaults: UserDefaults
        let suiteName: String
        let primaryWindowID: UUID
        let primaryShellStore: ObserveAppShellStore
        let secondaryWindowID: UUID
        let secondaryShellStore: ObserveAppShellStore

        func cleanup() {
            coordinator.unregisterWindow(id: primaryWindowID)
            coordinator.unregisterWindow(id: secondaryWindowID)
            defaults.removePersistentDomain(forName: suiteName)
        }
    }

    @MainActor
    internal enum ObserveMacApp511VisualFixtures {
        static let localBoardStableID = "local-oncall-scratch"

        private struct WindowStoreDependencies {
            let coordinator: ObserveMacAppCoordinator
            let profileStore: ServerProfileStore
            let sessionFactory: any ObserveServiceSessionFactory
            let localRepo: InMemoryLocalDashboardRepository
            let pushBridge: ObservePushBridge
            let defaults: UserDefaults
        }

        static func makePopulatedFixture(
            liveConfig: LiveServer511Config? = LiveServer511Config.fromEnvironment()
        ) async throws -> Observe511ShellFixture {
            let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
            let credentials = InMemoryCredentialStore()
            let profileStore = ServerProfileStore(modelContainer: container, credentialStore: credentials)
            let localRepo = InMemoryLocalDashboardRepository()
            let suiteName = "games.cafecito.observe.visual511.\(UUID().uuidString)"
            let defaults = UserDefaults(suiteName: suiteName)!

            try seedServerProfiles(in: profileStore, liveConfig: liveConfig)
            try seedLocalScratchBoard(in: localRepo, serverProfileID: "srv-prod")

            let sessionFactory = try makeSessionFactory(liveConfig: liveConfig)
            let pushBridge = ObservePushBridge()
            let coordinator = ObserveMacAppCoordinator(
                modelContainer: container,
                credentialStore: credentials,
                serviceSessionFactory: sessionFactory,
                pushBridge: pushBridge,
                userDefaults: defaults
            )
            coordinator.connectedServerVersionOverride = "0.14.2"

            let deps = WindowStoreDependencies(
                coordinator: coordinator,
                profileStore: profileStore,
                sessionFactory: sessionFactory,
                localRepo: localRepo,
                pushBridge: pushBridge,
                defaults: defaults
            )

            let secondaryBoardID = DashboardCatalogID(
                source: .published,
                stableID: liveConfig != nil ? "gameserver-health" : "checkout-health"
            )
            let pair = await makeHydratedWindowPair(deps: deps, secondaryBoardID: secondaryBoardID)
            return Observe511ShellFixture(
                container: container,
                credentials: credentials,
                profileStore: profileStore,
                localRepository: localRepo,
                coordinator: coordinator,
                defaults: defaults,
                suiteName: suiteName,
                primaryWindowID: pair.primaryID,
                primaryShellStore: pair.primaryStore,
                secondaryWindowID: pair.secondaryID,
                secondaryShellStore: pair.secondaryStore
            )
        }

        private struct HydratedWindowPair {
            let primaryID: UUID
            let primaryStore: ObserveAppShellStore
            let secondaryID: UUID
            let secondaryStore: ObserveAppShellStore
        }

        private static func makeHydratedWindowPair(
            deps: WindowStoreDependencies,
            secondaryBoardID: DashboardCatalogID
        ) async -> HydratedWindowPair {
            let primaryID = UUID()
            let primaryStore = makeShellStore(
                deps: deps,
                windowID: primaryID,
                route: ObserveWindowRoute(serverID: "srv-prod", destination: .dashboard(.builtInOnCall))
            )
            let secondaryID = UUID()
            let secondaryStore = makeShellStore(
                deps: deps,
                windowID: secondaryID,
                route: ObserveWindowRoute(serverID: "srv-staging", destination: .dashboard(secondaryBoardID))
            )
            secondaryStore.setSelectedTimeRange(.last15Minutes)
            await hydrateWindow(primaryStore, boardID: .builtInOnCall)
            await hydrateWindow(secondaryStore, boardID: secondaryBoardID)
            return HydratedWindowPair(
                primaryID: primaryID,
                primaryStore: primaryStore,
                secondaryID: secondaryID,
                secondaryStore: secondaryStore
            )
        }

        private static func seedServerProfiles(
            in profileStore: ServerProfileStore,
            liveConfig: LiveServer511Config?
        ) throws {
            let prodURL = liveConfig?.baseURL ?? ShellTestHarness.prodURL
            let prodFP =
                liveConfig?.fingerprint
                ?? CertificateFingerprint(rawValue: EnrollmentTestFixtures.prodFingerprintHex)!
            let prodToken = liveConfig?.token ?? "obs_dev_prod_visual_token_123456"

            try profileStore.saveEnrolledServer(
                EnrolledServerRegistration(
                    profileID: "srv-prod",
                    displayName: "prod",
                    serverURL: prodURL,
                    deviceID: "dev-mac-prod",
                    deviceDisplayName: "Christian's Mac",
                    token: prodToken,
                    pinnedFingerprint: prodFP,
                    grants: [.query, .issueStatus, .alertPush, .alertRules],
                    createdAt: Date(timeIntervalSince1970: 1_765_200_000),
                    activate: true
                )
            )
            try profileStore.saveEnrolledServer(
                EnrolledServerRegistration(
                    profileID: "srv-staging",
                    displayName: "staging",
                    serverURL: prodURL,
                    deviceID: "dev-mac-staging",
                    deviceDisplayName: "Christian's Mac",
                    token: prodToken,
                    pinnedFingerprint: prodFP,
                    grants: [.query, .issueStatus, .alertPush],
                    createdAt: Date(timeIntervalSince1970: 1_765_200_100),
                    activate: false
                )
            )
        }

        private static func makeSessionFactory(
            liveConfig: LiveServer511Config?
        ) throws -> any ObserveServiceSessionFactory {
            if liveConfig != nil {
                return LiveObserveServiceSessionFactory()
            }
            let recording = RecordingServiceSessionFactory()
            try configureFallbackFakes(on: recording)
            return recording
        }

        private static func makeShellStore(
            deps: WindowStoreDependencies,
            windowID: UUID,
            route: ObserveWindowRoute
        ) -> ObserveAppShellStore {
            let store = ObserveAppShellStore(
                profileStore: deps.profileStore,
                serviceSessionFactory: deps.sessionFactory,
                localDashboardRepositoryProvider: { deps.localRepo },
                pushBridge: deps.pushBridge,
                userDefaults: deps.defaults,
                initialServerID: route.serverID,
                initialDestination: route.destination,
                isWindowScoped: true,
                attachesToPushBridge: false,
                onDidModifyProfiles: { [weak coordinator = deps.coordinator] in
                    coordinator?.notifyProfilesDidChange(sourceWindowID: windowID)
                }
            )
            deps.coordinator.registerWindow(id: windowID, shellStore: store)
            return store
        }

        private static func hydrateWindow(
            _ store: ObserveAppShellStore,
            boardID: DashboardCatalogID
        ) async {
            guard let session = store.dashboardSession else { return }
            await session.refreshCatalog()
            store.router.selectDashboard(boardID)
            let boardStore = session.boardStore(for: boardID)
            boardStore.onAppear()
            await boardStore.waitForActiveRefresh()
            await boardStore.refresh()
        }

        private static func seedLocalScratchBoard(
            in repo: InMemoryLocalDashboardRepository,
            serverProfileID: String
        ) throws {
            let json = """
                {
                  "version": 1,
                  "dashboard": "local-oncall-scratch",
                  "title": "Incident Scratchpad",
                  "range": "1h",
                  "refresh": "30s",
                  "sections": [
                    {
                      "id": "notes",
                      "title": "Triage Notes",
                      "rows": [
                        {
                          "height": "medium",
                          "widgets": [
                            {
                              "type": "note",
                              "title": "Handoff Runbook",
                              "markdown": "Check **tick overrun** on `node-1` before scaling workers."
                            }
                          ]
                        }
                      ]
                    }
                  ]
                }
                """
            _ = try repo.upsertDashboard(
                serverProfileID: serverProfileID,
                stableID: localBoardStableID,
                rawJSON: Data(json.utf8),
                isBuiltInOverride: false,
                now: Date(timeIntervalSince1970: 1_765_200_000)
            )
        }

        private static func configureFallbackFakes(on factory: RecordingServiceSessionFactory) throws {
            let alerts = try ObserveContractFixtures.populatedAlerts()
            let issues = try ObserveContractFixtures.populatedIssues()
            let metrics = try ObserveContractFixtures.populatedMetricQueryResult()
            let batch = try ObserveContractFixtures.populatedBatchMetricsResult()
            let summaries = try ObserveContractFixtures.populatedDashboardSummaries()
            let record = try ObserveContractFixtures.populatedDashboardRecord()
            factory.setSessionConfigurator { _, fakes in
                fakes.dashboards.setListResponse(.success(summaries))
                fakes.dashboards.setRecordResponse(.success(record))
                fakes.alerts.setResponse(.success(alerts))
                fakes.issues.setIssuesResponse(.success(issues))
                fakes.metrics.setMetricQueryHandler { _ in metrics }
                fakes.metrics.setBatchMetricsHandler { _ in batch }
            }
        }
    }
#endif
