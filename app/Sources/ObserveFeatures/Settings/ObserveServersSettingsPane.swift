// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Health status displayed in the macOS Settings ▸ Servers table (§4.4).
public enum ObserveServerConnectionStatus: Sendable, Hashable {
    case connected
    case revoked
    case unreachable

    public var label: String {
        switch self {
        case .connected:
            return "Connected"
        case .revoked:
            return "Revoked"
        case .unreachable:
            return "Unreachable"
        }
    }

    public var dotColor: Color {
        switch self {
        case .connected:
            return ObserveColors.severityHealthy
        case .revoked:
            return ObserveColors.severityCritical
        case .unreachable:
            return ObserveColors.severityWarning
        }
    }
}

/// Row model for ``ObserveServersSettingsPane`` wrapping ``ServerProfileSnapshot``.
public struct ObserveSettingsServerRow: Identifiable, Sendable, Hashable {
    public var id: String { profile.id }
    public let profile: ServerProfileSnapshot
    public let status: ObserveServerConnectionStatus
    public let isDefaultForNewWindows: Bool

    public init(
        profile: ServerProfileSnapshot,
        status: ObserveServerConnectionStatus,
        isDefaultForNewWindows: Bool
    ) {
        self.profile = profile
        self.status = status
        self.isDefaultForNewWindows = isDefaultForNewWindows
    }
}

/// Servers preferences pane for macOS Settings (`⌘,`, §4.4, F6).
///
/// Reuses ``ServerProfileStore`` and ``ObserveAppShellStore`` server removal/selection logic
/// without duplicating persistence business logic.
@MainActor
public struct ObserveServersSettingsPane: View {
    private let coordinator: ObserveMacAppCoordinator
    private let injectedRows: [ObserveSettingsServerRow]?
    private let initialRemovalAlertProfile: ServerProfileSnapshot?

    @State private var rows: [ObserveSettingsServerRow] = []
    @State private var selectedServerID: String?
    @State private var isPresentingAddServer = false
    @State private var pendingRemoval: ServerProfileSnapshot?
    @State private var errorMessage: String?

    public init(
        coordinator: ObserveMacAppCoordinator = .shared,
        previewRows: [ObserveSettingsServerRow]? = nil,
        initialRemovalAlertProfile: ServerProfileSnapshot? = nil
    ) {
        self.coordinator = coordinator
        self.injectedRows = previewRows
        self.initialRemovalAlertProfile = initialRemovalAlertProfile
        self._rows = State(initialValue: previewRows ?? [])
        self._selectedServerID = State(initialValue: previewRows?.first?.id)
        self._pendingRemoval = State(initialValue: initialRemovalAlertProfile)
    }

    private var selectedRow: ObserveSettingsServerRow? {
        rows.first { $0.id == selectedServerID }
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            serverTable
                .frame(height: 310)
                .overlay(
                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))

            buttonBar
                .padding(.top, 10)

            if let errorMessage {
                Text(errorMessage)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.severityCritical)
                    .padding(.top, 8)
            }
        }
        .padding(.horizontal, 20)
        .padding(.top, 24)
        .padding(.bottom, 16)
        .frame(width: 600, height: 420, alignment: .top)
        .onAppear {
            if injectedRows == nil {
                reloadServers()
            }
        }
        .onChange(of: coordinator.profilesRevision) { _, _ in
            if injectedRows == nil {
                reloadServers()
            }
        }
        .sheet(isPresented: $isPresentingAddServer) {
            if let enrollmentStore = try? coordinator.makeSettingsEnrollmentStore() {
                EnrollmentFlowView(
                    store: enrollmentStore,
                    onCancel: {
                        isPresentingAddServer = false
                    },
                    onComplete: { _ in
                        isPresentingAddServer = false
                        coordinator.notifyProfilesDidChange()
                        reloadServers()
                    }
                )
                .observeSheetSizing(.enrollment, showDragIndicatorOnIOS: false)
            }
        }
        .alert(item: $pendingRemoval) { profile in
            Alert(
                title: Text("Remove “\(profile.displayName)”?"),
                message: Text(
                    "This removes the server and its credentials from this \(ObserveDeviceNoun.current). "
                        + "It does not contact or modify the server."
                ),
                primaryButton: .destructive(Text("Remove")) {
                    removeServer(profile)
                },
                secondaryButton: .cancel()
            )
        }
    }

    private var serverTable: some View {
        Table(rows, selection: $selectedServerID) {
            TableColumn("Name") { row in
                HStack(spacing: 6) {
                    Text(row.profile.displayName)
                        .font(.system(size: 13))
                        .foregroundStyle(.primary)
                        .lineLimit(1)

                    if row.isDefaultForNewWindows {
                        Text("Default")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .overlay(
                                Capsule().stroke(.quaternary, lineWidth: 1)
                            )
                    }
                }
                .contentShape(Rectangle())
                .onTapGesture(count: 2) {
                    makeDefault(row.profile)
                }
            }
            .width(min: 140, ideal: 170)

            TableColumn("URL") { row in
                Text(row.profile.hostDisplay)
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            .width(min: 180, ideal: 240)

            TableColumn("Status") { row in
                HStack(spacing: 6) {
                    Circle()
                        .fill(row.status.dotColor)
                        .frame(width: 8, height: 8)
                        .accessibilityHidden(true)

                    Text(row.status.label)
                        .font(.system(size: 12))
                        .foregroundStyle(.primary)
                }
            }
            .width(min: 100, ideal: 120)
        }
        #if os(macOS)
            .onDeleteCommand {
                if let row = selectedRow {
                    pendingRemoval = row.profile
                }
            }
        #endif
    }

    private var buttonBar: some View {
        HStack(spacing: 0) {
            HStack(spacing: 1) {
                Button {
                    isPresentingAddServer = true
                } label: {
                    Image(systemName: "plus")
                        .font(.system(size: 12, weight: .medium))
                        .frame(width: 22, height: 22)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .help("Add Server…")
                .accessibilityLabel("Add server")

                Divider()
                    .frame(height: 14)

                Button {
                    if let row = selectedRow {
                        pendingRemoval = row.profile
                    }
                } label: {
                    Image(systemName: "minus")
                        .font(.system(size: 12, weight: .medium))
                        .frame(width: 22, height: 22)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .disabled(selectedRow == nil)
                .help("Remove Selected Server…")
                .accessibilityLabel("Remove selected server")
            }
            .padding(.horizontal, 2)
            .overlay(
                RoundedRectangle(cornerRadius: 5, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )

            Spacer(minLength: 0)

            Button("Make Default for New Windows") {
                if let row = selectedRow {
                    makeDefault(row.profile)
                }
            }
            .buttonStyle(.bordered)
            .disabled(selectedRow == nil || selectedRow?.isDefaultForNewWindows == true)
        }
    }

    private func reloadServers() {
        errorMessage = nil
        do {
            let profileStore = try coordinator.makeProfileStore()
            let profiles = try profileStore.fetchSnapshots()
            rows = profiles.map { profile in
                let hasCredentials = (try? profileStore.loadCredentials(forProfileID: profile.id)) != nil
                let status: ObserveServerConnectionStatus = hasCredentials ? .connected : .revoked
                return ObserveSettingsServerRow(
                    profile: profile,
                    status: status,
                    isDefaultForNewWindows: profile.isActive
                )
            }
            if let current = selectedServerID, rows.contains(where: { $0.id == current }) {
                return
            }
            selectedServerID = rows.first(where: { $0.isDefaultForNewWindows })?.id ?? rows.first?.id
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func makeDefault(_ profile: ServerProfileSnapshot) {
        if injectedRows != nil {
            rows = rows.map { row in
                ObserveSettingsServerRow(
                    profile: row.profile,
                    status: row.status,
                    isDefaultForNewWindows: row.id == profile.id
                )
            }
            return
        }
        do {
            let profileStore = try coordinator.makeProfileStore()
            try profileStore.selectActiveProfile(id: profile.id)
            coordinator.notifyProfilesDidChange()
            reloadServers()
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func removeServer(_ profile: ServerProfileSnapshot) {
        if injectedRows != nil {
            rows.removeAll { $0.id == profile.id }
            selectedServerID = rows.first?.id
            return
        }
        Task {
            do {
                if let windowStore = coordinator.activeShellStore(forServerID: profile.id) {
                    try await windowStore.removeServer(id: profile.id)
                } else {
                    let profileStore = try coordinator.makeProfileStore()
                    try profileStore.deleteProfile(id: profile.id)
                    coordinator.notifyProfilesDidChange()
                }
                reloadServers()
            } catch {
                errorMessage = error.localizedDescription
            }
        }
    }
}
