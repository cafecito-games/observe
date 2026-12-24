// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Alert Notifications preferences pane for macOS Settings (`⌘,`, §4.4 P1).
@MainActor
public struct ObserveNotificationsSettingsPane: View {
    private let coordinator: ObserveMacAppCoordinator
    private let injectedProfiles: [ServerProfileSnapshot]?
    private let injectedPushCoordinator: PushNotificationCoordinator?

    @State private var profiles: [ServerProfileSnapshot] = []
    @State private var selectedServerID: String?

    public init(
        coordinator: ObserveMacAppCoordinator = .shared,
        previewProfiles: [ServerProfileSnapshot]? = nil,
        previewPushCoordinator: PushNotificationCoordinator? = nil
    ) {
        self.coordinator = coordinator
        self.injectedProfiles = previewProfiles
        self.injectedPushCoordinator = previewPushCoordinator
        self._profiles = State(initialValue: previewProfiles ?? [])
        self._selectedServerID = State(initialValue: previewProfiles?.first?.id)
    }

    private var activePushCoordinator: PushNotificationCoordinator? {
        if let injectedPushCoordinator {
            return injectedPushCoordinator
        }
        if let selectedServerID, let store = coordinator.activeShellStore(forServerID: selectedServerID) {
            return store.pushCoordinator
        }
        return coordinator.preferredTargetWindow()?.shellStore?.pushCoordinator
    }

    private var selectedProfile: ServerProfileSnapshot? {
        profiles.first { $0.id == selectedServerID }
    }

    public var body: some View {
        Form {
            Section {
                if profiles.isEmpty {
                    LabeledContent("Server", value: "No enrolled servers")
                } else {
                    Picker("Server", selection: $selectedServerID) {
                        ForEach(profiles) { profile in
                            Text(profile.displayName).tag(Optional(profile.id))
                        }
                    }
                }
            }

            if let pushCoordinator = activePushCoordinator {
                Section("Permission") {
                    LabeledContent("Status") {
                        Text(permissionLabel(for: pushCoordinator.authorizationStatus))
                            .foregroundStyle(permissionColor(for: pushCoordinator.authorizationStatus))
                    }

                    switch pushCoordinator.authorizationStatus {
                    case .denied:
                        Text(
                            "Notifications are disabled in System Settings. Firing alerts will not wake this Mac "
                                + "and its APNs token is cleared on the server."
                        )
                        .font(.callout)
                        .foregroundStyle(.secondary)

                        Button("Open System Settings") {
                            Task { await pushCoordinator.openSystemNotificationSettings() }
                        }
                    case .notDetermined:
                        Button("Enable Alert Notifications") {
                            Task { await pushCoordinator.requestNotificationPermission() }
                        }
                        .disabled(pushCoordinator.isRequestingPermission)
                    case .authorized,
                        .provisional,
                        .ephemeral:
                        Button("Open System Settings") {
                            Task { await pushCoordinator.openSystemNotificationSettings() }
                        }
                    }
                }

                Section("Delivery Status") {
                    if let selectedProfile {
                        LabeledContent("Server", value: selectedProfile.displayName)
                    }
                    LabeledContent("Device token") {
                        Text(registrationLabel(for: pushCoordinator))
                            .foregroundStyle(registrationColor(for: pushCoordinator))
                    }
                    LabeledContent(
                        "APNs environment",
                        value: (pushCoordinator.activeRegistrationEnvironment ?? pushCoordinator.apnsEnvironment)
                            .displayName
                    )
                    LabeledContent("Platform", value: PushPlatform.current.rawValue)

                    if let errorMessage = pushCoordinator.lastErrorMessage {
                        Text(errorMessage)
                            .font(.callout)
                            .foregroundStyle(ObserveColors.severityCritical)
                        Button("Retry Registration") {
                            Task { await pushCoordinator.retryRegistration() }
                        }
                    }
                }
            } else {
                Section("Delivery Status") {
                    Text("Connect to an Observe server to configure alert push notifications.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .observeGroupedFormStyle()
        .scenePadding()
        .frame(width: 600)
        .frame(minHeight: 460)
        .onAppear {
            if injectedProfiles == nil {
                reloadProfiles()
            }
        }
        .onChange(of: coordinator.profilesRevision) { _, _ in
            if injectedProfiles == nil {
                reloadProfiles()
            }
        }
        .task(id: selectedServerID) {
            await activePushCoordinator?.refreshAuthorizationAndSync()
        }
    }

    private func reloadProfiles() {
        let fetched = (try? coordinator.makeProfileStore().fetchSnapshots()) ?? []
        profiles = fetched
        if let current = selectedServerID, fetched.contains(where: { $0.id == current }) {
            return
        }
        selectedServerID =
            coordinator.preferredTargetWindow()?.shellStore?.activeServer?.id
            ?? fetched.first(where: { $0.isActive })?.id
            ?? fetched.first?.id
    }

    private func permissionLabel(for status: PushAuthorizationStatus) -> String {
        switch status {
        case .authorized:
            return "Allowed"
        case .provisional:
            return "Provisional"
        case .ephemeral:
            return "Temporary"
        case .denied:
            return "Denied"
        case .notDetermined:
            return "Not requested"
        }
    }

    private func permissionColor(for status: PushAuthorizationStatus) -> Color {
        switch status {
        case .authorized, .provisional, .ephemeral:
            return ObserveColors.severityHealthy
        case .denied:
            return ObserveColors.severityWarning
        case .notDetermined:
            return .secondary
        }
    }

    private func registrationLabel(for pushCoordinator: PushNotificationCoordinator) -> String {
        if !pushCoordinator.activeServerSupportsPush {
            return "Not granted on device token"
        }
        if pushCoordinator.isSyncingRegistration {
            return "Syncing…"
        }
        if pushCoordinator.isPermissionDenied {
            return "Cleared"
        }
        if pushCoordinator.isRegisteredOnActiveServer {
            return "Registered"
        }
        return pushCoordinator.authorizationStatus.isAuthorizedForAlerts ? "Pending APNs token" : "Not registered"
    }

    private func registrationColor(for pushCoordinator: PushNotificationCoordinator) -> Color {
        if !pushCoordinator.activeServerSupportsPush || pushCoordinator.isPermissionDenied {
            return ObserveColors.severityWarning
        }
        if pushCoordinator.isRegisteredOnActiveServer {
            return ObserveColors.severityHealthy
        }
        return .secondary
    }
}
