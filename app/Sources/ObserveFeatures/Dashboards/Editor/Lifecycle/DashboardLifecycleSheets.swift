// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Modal sheet collecting a validated display title and immutable storage name for creating a new
/// local dashboard or duplicating an existing built-in, local, or published dashboard (`#247`).
@MainActor
public struct DashboardIdentityFormSheet: View {
    public enum Mode: Sendable {
        case createNew
        case duplicate(sourceEntry: DashboardCatalogEntry)
    }

    private let mode: Mode
    private let catalogEntries: [DashboardCatalogEntry]
    private let onCancel: () -> Void
    private let onSubmit: (String, String, Bool) throws -> Void

    @State private var title: String
    @State private var storageName: String
    @State private var hasEditedStorageNameManually: Bool
    @State private var acknowledgedPublishedCollision: Bool = false
    @State private var submitErrorMessage: String?

    public init(
        mode: Mode,
        catalogEntries: [DashboardCatalogEntry],
        onCancel: @escaping () -> Void,
        onSubmit: @escaping (String, String, Bool) throws -> Void
    ) {
        self.mode = mode
        self.catalogEntries = catalogEntries
        self.onCancel = onCancel
        self.onSubmit = onSubmit

        switch mode {
        case .createNew:
            _title = State(initialValue: "")
            _storageName = State(initialValue: "")
            _hasEditedStorageNameManually = State(initialValue: false)
        case .duplicate(let sourceEntry):
            let suggestedTitle = "\(sourceEntry.title) Copy"
            let suggestedName = DashboardLifecycleValidation.suggestUniqueLocalStorageName(
                fromBase: sourceEntry.dashboardName,
                existingEntries: catalogEntries,
                preferCopySuffix: true
            )
            _title = State(initialValue: suggestedTitle)
            _storageName = State(initialValue: suggestedName)
            _hasEditedStorageNameManually = State(initialValue: false)
        }
    }

    private var validation: DashboardBoardIdentityValidation {
        DashboardLifecycleValidation.validateBoardIdentity(
            title: title,
            storageName: storageName,
            catalogEntries: catalogEntries
        )
    }

    public var body: some View {
        NavigationStack {
            Form {
                if case .duplicate(let sourceEntry) = mode {
                    Section("Source Dashboard") {
                        HStack(spacing: ObserveSpacing.sm) {
                            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                                Text(sourceEntry.title)
                                    .font(ObserveTypography.bodySemibold)
                                Text(sourceEntry.dashboardName)
                                    .font(ObserveTypography.codeCompact)
                                    .foregroundStyle(ObserveColors.textSecondary)
                            }
                            Spacer(minLength: 0)
                            DashboardSourceBadge(source: sourceEntry.source)
                        }
                        Text("Creates an unpublished local copy preserving all sections, widgets, and fields.")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                    }
                }

                Section("Identity") {
                    TextField("Board title (e.g. Checkout health)", text: $title)
                        .accessibilityLabel("Board title")
                        .onChange(of: title) { _, newTitle in
                            submitErrorMessage = nil
                            if !hasEditedStorageNameManually {
                                let slug = DashboardLifecycleValidation.suggestStorageName(from: newTitle)
                                storageName = slug
                                acknowledgedPublishedCollision = false
                            }
                        }

                    if let titleError = validation.titleError, !title.isEmpty {
                        Text(titleError)
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.severityCritical)
                    }

                    TextField("Storage name (e.g. checkout-health)", text: $storageName)
                        .font(ObserveTypography.code)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .accessibilityLabel("Storage name")
                        .onChange(of: storageName) { _, newName in
                            submitErrorMessage = nil
                            acknowledgedPublishedCollision = false
                            let autoSlug = DashboardLifecycleValidation.suggestStorageName(from: title)
                            if !newName.isEmpty, newName != autoSlug {
                                hasEditedStorageNameManually = true
                            }
                        }

                    Text("Storage name becomes immutable after creation. Title remains editable.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)

                    let showNameError = !storageName.isEmpty || !title.isEmpty
                    if let storageNameError = validation.storageNameError, showNameError {
                        Text(storageNameError)
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.severityCritical)
                    }
                }

                if let warning = validation.publishedCollisionWarning {
                    Section("Published Name Collision") {
                        Label(warning, systemImage: "exclamationmark.triangle.fill")
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.severityWarning)

                        Toggle(
                            "I understand this local board shares a name with a published board",
                            isOn: $acknowledgedPublishedCollision
                        )
                        .font(ObserveTypography.bodySecondary)
                    }
                }

                if let submitErrorMessage {
                    Section {
                        Text(submitErrorMessage)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.severityCritical)
                    }
                }
            }
            .navigationTitle(navigationTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: onCancel)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(confirmButtonTitle) {
                        do {
                            try onSubmit(title, storageName, acknowledgedPublishedCollision)
                        } catch {
                            submitErrorMessage = error.localizedDescription
                        }
                    }
                    .disabled(
                        !validation.canSubmit(
                            acknowledgedPublishedCollision: acknowledgedPublishedCollision
                        )
                    )
                }
            }
        }
    }

    private var navigationTitle: String {
        switch mode {
        case .createNew:
            return "New Board"
        case .duplicate:
            return "Duplicate Board"
        }
    }

    private var confirmButtonTitle: String {
        switch mode {
        case .createNew:
            return "Create"
        case .duplicate:
            return "Duplicate"
        }
    }
}

/// Source-explicit confirmation sheet for deleting a published dashboard (`#247`), displaying the
/// seen/verified revision, warning on revision drift, and handling ambiguous delete reconciliation.
@MainActor
public struct DashboardPublishedDeleteSheet: View {
    public let phase: DashboardPublishedDeletePhase
    public let onConfirmDelete: (DashboardDeleteConfirmationState) -> Void
    public let onDismiss: () -> Void

    public init(
        phase: DashboardPublishedDeletePhase,
        onConfirmDelete: @escaping (DashboardDeleteConfirmationState) -> Void,
        onDismiss: @escaping () -> Void
    ) {
        self.phase = phase
        self.onConfirmDelete = onConfirmDelete
        self.onDismiss = onDismiss
    }

    public var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                contentBody
                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.lg)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Delete Published Board")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: onDismiss)
                }
            }
        }
    }

    @ViewBuilder
    private var contentBody: some View {
        switch phase {
        case .idle:
            EmptyView()

        case .checkingCurrentRevision:
            progressSection("Checking latest server revision…")

        case .deleting(let state):
            progressSection("Deleting published board '\(state.dashboardName)'…")

        case .reconciling(let state):
            progressSection("Checking server to confirm whether '\(state.dashboardName)' was deleted…")

        case .awaitingConfirmation(let state):
            confirmationCard(state: state)

        case .alreadyDeleted(let name):
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                Label("Already removed from server", systemImage: "checkmark.circle")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.severityHealthy)
                Text("Published dashboard '\(name)' no longer exists on the server and was removed from the catalog.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                Button("Done", action: onDismiss)
                    .buttonStyle(.borderedProminent)
            }

        case .stillExistsAfterAmbiguousDelete(let state, let message):
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                warningBanner(title: "Board Still on Server", message: message, isCritical: false)
                confirmationCard(state: state)
            }

        case .indeterminate(let state, let message):
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                warningBanner(title: "Delete Outcome Unverified", message: message, isCritical: false)
                Text(
                    "'\(state.dashboardName)' was kept in your catalog until server state can be confirmed."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                Button("Close", action: onDismiss)
                    .buttonStyle(.bordered)
            }

        case .failed(_, let message, _):
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                warningBanner(title: "Unable to Delete Published Board", message: message, isCritical: true)
                Button("Close", action: onDismiss)
                    .buttonStyle(.bordered)
            }
        }
    }

    private func confirmationCard(state: DashboardDeleteConfirmationState) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(spacing: ObserveSpacing.sm) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(state.title)
                        .font(ObserveTypography.detailTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                    Text(state.dashboardName)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                Spacer(minLength: 0)
                DashboardSourceBadge(source: .published)
            }

            if let rev = state.confirmedRevision ?? state.seenRevision {
                let bySuffix = state.updatedBy.map { " · updated by \($0)" } ?? ""
                Text("Current server revision: rev \(rev)\(bySuffix)")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            if state.revisionChangedSinceSeen {
                let previousText = state.seenRevision.map { "rev \($0)" } ?? "an earlier revision"
                let latestText = state.confirmedRevision.map { "rev \($0)" } ?? "a newer revision"
                warningBanner(
                    title: "Board Updated on Server",
                    message:
                        "This published dashboard changed from \(previousText) to \(latestText) "
                        + "since you last viewed it. Review the latest metadata and confirm again to delete.",
                    isCritical: false
                )
            }

            Text(
                state.hasSameNameOtherSource
                    ? "Deletes ONLY the published server board. Your local copy on this iPad will not be touched."
                    : "Deletes this published dashboard from the server for everyone using this server."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textPrimary)

            Button(role: .destructive) {
                onConfirmDelete(state)
            } label: {
                Text(
                    state.confirmedRevision.map { "Delete Published Board (rev \($0))" }
                        ?? "Delete Published Board"
                )
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .tint(ObserveColors.severityCritical)
        }
    }

    private func progressSection(_ label: String) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            ProgressView()
            Text(label)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(.vertical, ObserveSpacing.md)
    }

    private func warningBanner(title: String, message: String, isCritical: Bool) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(isCritical ? ObserveColors.severityCritical : ObserveColors.severityWarning)
            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(isCritical ? ObserveColors.severityCriticalSurface : ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(
                    isCritical ? ObserveColors.severityCriticalBorder : ObserveColors.severityWarningBorder,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
    }
}
