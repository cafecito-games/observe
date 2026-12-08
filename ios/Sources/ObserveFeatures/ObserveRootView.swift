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
@MainActor
public struct ObserveRootView: View {
    private let profileStore: ServerProfileStore
    private let enrollmentClientFactory: any EnrollmentClientFactory
    private let cameraAuthorizationProvider: any CameraAuthorizationProviding

    @State private var enrolledProfiles: [ServerProfileSnapshot] = []
    @State private var isPresentingEnrollment: Bool = false

    public init(
        modelContainer: ModelContainer? = nil,
        credentialStore: any CredentialStore = ObserveKeychainStore(),
        enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
        cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider()
    ) {
        let resolvedContainer: ModelContainer
        if let modelContainer {
            resolvedContainer = modelContainer
        } else if let persistentContainer = try? ObserveModelContainerFactory.makeContainer(inMemory: false) {
            resolvedContainer = persistentContainer
        } else if let fallbackContainer = try? ObserveModelContainerFactory.makeContainer(inMemory: true) {
            resolvedContainer = fallbackContainer
        } else {
            preconditionFailure("Unable to initialize SwiftData ModelContainer for ServerProfile")
        }

        self.profileStore = ServerProfileStore(
            modelContainer: resolvedContainer,
            credentialStore: credentialStore
        )
        self.enrollmentClientFactory = enrollmentClientFactory
        self.cameraAuthorizationProvider = cameraAuthorizationProvider
    }

    public var body: some View {
        Group {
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
                        reloadProfiles()
                        isPresentingEnrollment = false
                    }
                )
            } else {
                enrolledServersShell
            }
        }
        .onAppear {
            reloadProfiles()
        }
    }

    private var enrolledServersShell: some View {
        NavigationStack {
            List {
                Section("Enrolled Servers") {
                    ForEach(enrolledProfiles) { profile in
                        Button {
                            selectProfile(profile.id)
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

    private func reloadProfiles() {
        enrolledProfiles = (try? profileStore.fetchSnapshots()) ?? []
    }

    private func selectProfile(_ id: String) {
        try? profileStore.selectActiveProfile(id: id)
        reloadProfiles()
    }
}
