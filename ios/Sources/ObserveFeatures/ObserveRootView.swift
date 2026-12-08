// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftData
import SwiftUI

/// Namespace for feature stores and screen modules.
public enum ObserveFeaturesModule: Sendable {
    public static let name = "ObserveFeatures"
    public static let coreModuleName = ObserveKitModule.name
    public static let uiModuleName = ObserveUIModule.name
}

/// Root app view hosting the enrolment flow on first launch and the enrolled server roster
/// once one or more servers are connected.
///
/// Fails closed if durable SwiftData storage cannot be opened instead of silently falling back
/// to an ephemeral in-memory store that would lose profiles across launches and orphan Keychain
/// credentials.
@MainActor
public struct ObserveRootView: View {
    private enum StorageState {
        case ready(ServerProfileStore)
        case unavailable(String)
    }

    private let storageState: StorageState
    private let enrollmentClientFactory: any EnrollmentClientFactory
    private let cameraAuthorizationProvider: any CameraAuthorizationProviding

    @State private var enrolledProfiles: [ServerProfileSnapshot] = []
    @State private var isPresentingEnrollment: Bool = false

    /// `true` when durable SwiftData profile storage opened cleanly.
    public var isStorageAvailable: Bool {
        if case .ready = storageState {
            return true
        }
        return false
    }

    /// Human-readable error surfaced when durable SwiftData storage could not be initialized.
    public var storageErrorMessage: String? {
        if case .unavailable(let message) = storageState {
            return message
        }
        return nil
    }

    public init(
        modelContainer: ModelContainer? = nil,
        credentialStore: any CredentialStore = ObserveKeychainStore(),
        enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
        cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider(),
        persistentContainerProvider: () throws -> ModelContainer = {
            try ObserveModelContainerFactory.makeContainer(inMemory: false)
        }
    ) {
        if let modelContainer {
            self.storageState = .ready(
                ServerProfileStore(
                    modelContainer: modelContainer,
                    credentialStore: credentialStore
                )
            )
        } else {
            do {
                let persistentContainer = try persistentContainerProvider()
                self.storageState = .ready(
                    ServerProfileStore(
                        modelContainer: persistentContainer,
                        credentialStore: credentialStore
                    )
                )
            } catch {
                self.storageState = .unavailable(error.localizedDescription)
            }
        }
        self.enrollmentClientFactory = enrollmentClientFactory
        self.cameraAuthorizationProvider = cameraAuthorizationProvider
    }

    public var body: some View {
        Group {
            switch storageState {
            case .unavailable(let message):
                storageUnavailableView(message: message)
            case .ready(let profileStore):
                if enrolledProfiles.isEmpty || isPresentingEnrollment {
                    EnrollmentFlowView(
                        store: EnrollmentStore(
                            enrollmentClientFactory: enrollmentClientFactory,
                            profileStore: profileStore,
                            cameraAuthorizationProvider: cameraAuthorizationProvider
                        ),
                        onCancel: enrolledProfiles.isEmpty
                            ? nil
                            : {
                                isPresentingEnrollment = false
                            },
                        onComplete: { _ in
                            reloadProfiles(from: profileStore)
                            isPresentingEnrollment = false
                        }
                    )
                } else {
                    enrolledServersShell(profileStore: profileStore)
                }
            }
        }
        .onAppear {
            if case .ready(let profileStore) = storageState {
                reloadProfiles(from: profileStore)
            }
        }
    }

    private func storageUnavailableView(message: String) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            Spacer()

            ObserveReenrollmentBanner(
                guidance: ObserveErrorGuidance(
                    kind: .validationFailure,
                    title: "Local storage unavailable",
                    message:
                        "Observe could not open durable local storage for server profiles. "
                        + "Enrolment is disabled until storage is available so credentials are not "
                        + "lost on relaunch.",
                    detail: message,
                    primaryActionTitle: "Retry",
                    requiresReenrollment: false,
                    isRetryable: false
                )
            )

            Spacer()
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
    }

    private func enrolledServersShell(profileStore: ServerProfileStore) -> some View {
        NavigationStack {
            List {
                Section("Enrolled Servers") {
                    ForEach(enrolledProfiles) { profile in
                        Button {
                            selectProfile(profile.id, in: profileStore)
                        } label: {
                            HStack(spacing: ObserveSpacing.md) {
                                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                                    Text(profile.displayName)
                                        .font(ObserveTypography.cardTitle)
                                        .foregroundStyle(ObserveColors.textPrimary)

                                    Text(profile.baseURL.absoluteString)
                                        .font(ObserveTypography.codeCompact)
                                        .foregroundStyle(ObserveColors.textTertiary)
                                }

                                Spacer()

                                if profile.isActive {
                                    Image(systemName: "checkmark.circle.fill")
                                        .foregroundStyle(ObserveColors.severityHealthy)
                                }
                            }
                        }
                        .listRowBackground(ObserveColors.surfaceCard)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Observe")
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Add server") {
                        isPresentingEnrollment = true
                    }
                    .foregroundStyle(ObserveColors.accentText)
                }
            }
        }
    }

    private func reloadProfiles(from profileStore: ServerProfileStore) {
        enrolledProfiles = (try? profileStore.fetchSnapshots()) ?? []
    }

    private func selectProfile(_ id: String, in profileStore: ServerProfileStore) {
        try? profileStore.selectActiveProfile(id: id)
        reloadProfiles(from: profileStore)
    }
}
