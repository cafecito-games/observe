// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Non-destructive HTTP 409 conflict resolution sheet presenting ONLY the two approved choices:
/// **Reload theirs** (with discard-mine confirmation) or **Overwrite with mine** (refetch ->
/// dry-run against that exact revision -> second explicit `"Overwrite revision N"` confirmation).
@MainActor
public struct DashboardConflictResolutionSheet: View {
    public let state: DashboardConflictResolutionState
    public let dashboardName: String
    public let onRequestReloadTheirs: () -> Void
    public let onCancelReloadConfirmation: () -> Void
    public let onConfirmReloadTheirs: () -> Void
    public let onBeginOverwriteWithMine: () -> Void
    public let onConfirmOverwriteRevision: () -> Void
    public let onSaveLocalInstead: () -> Void
    public let onCancel: () -> Void

    public init(
        state: DashboardConflictResolutionState,
        dashboardName: String,
        onRequestReloadTheirs: @escaping () -> Void,
        onCancelReloadConfirmation: @escaping () -> Void,
        onConfirmReloadTheirs: @escaping () -> Void,
        onBeginOverwriteWithMine: @escaping () -> Void,
        onConfirmOverwriteRevision: @escaping () -> Void,
        onSaveLocalInstead: @escaping () -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.state = state
        self.dashboardName = dashboardName
        self.onRequestReloadTheirs = onRequestReloadTheirs
        self.onCancelReloadConfirmation = onCancelReloadConfirmation
        self.onConfirmReloadTheirs = onConfirmReloadTheirs
        self.onBeginOverwriteWithMine = onBeginOverwriteWithMine
        self.onConfirmOverwriteRevision = onConfirmOverwriteRevision
        self.onSaveLocalInstead = onSaveLocalInstead
        self.onCancel = onCancel
    }

    public var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    conflictSummaryCard

                    if let inlineError = state.inlineErrorMessage {
                        Text(inlineError)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.severityCritical)
                            .padding(ObserveSpacing.sm)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(ObserveColors.severityCriticalSurface)
                            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
                    }

                    stageContent
                }
                .padding(ObserveSpacing.lg)
            }
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Publish Conflict (409)")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: onCancel)
                }
            }
        }
    }

    private var conflictSummaryCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Label(
                "Revision \(state.metadata.currentRevision) is on the server",
                systemImage: "exclamationmark.triangle.fill"
            )
            .font(ObserveTypography.cardTitle)
            .foregroundStyle(ObserveColors.severityWarning)

            Text(
                "Another update changed '\(dashboardName)' before your publish completed. "
                    + "Your working edits are preserved."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textPrimary)

            if let updatedBy = state.metadata.updatedBy, !updatedBy.isEmpty {
                Text("Updated by: \(updatedBy)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            if let updatedAt = state.metadata.updatedAt {
                Text("Updated at: \(updatedAt.formatted(date: .abbreviated, time: .shortened))")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
    }

    @ViewBuilder
    private var stageContent: some View {
        switch state.stage {
        case .choosing:
            choosingActions
        case .confirmingReload:
            confirmingReloadActions
        case .reloadingTheirs:
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                Text("Reloading revision \(state.metadata.currentRevision) from server…")
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        case .fetchingForOverwrite:
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                Text("Fetching latest revision and running dry-run diff…")
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        case .awaitingOverwriteConfirmation(let overwritePreview):
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                Text(
                    "Dry-run against revision \(overwritePreview.targetRevision) succeeded. "
                        + "Review the updated diff before overwriting."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)

                DashboardStructuralDiffCardView(diff: overwritePreview.dryRunOutcome.diff)

                Button(role: .destructive, action: onConfirmOverwriteRevision) {
                    Text("Overwrite revision \(overwritePreview.targetRevision)")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .tint(ObserveColors.severityCritical)
            }
        }
    }

    private var choosingActions: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Button(action: onRequestReloadTheirs) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text("Reload theirs")
                        .font(ObserveTypography.bodySemibold)
                    Text(
                        "Discard my changes and load revision \(state.metadata.currentRevision) from the server."
                    )
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(ObserveSpacing.sm)
            }
            .buttonStyle(.bordered)

            Button(action: onBeginOverwriteWithMine) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text("Overwrite with mine")
                        .font(ObserveTypography.bodySemibold)
                    Text(
                        "Refetch revision \(state.metadata.currentRevision), re-run dry-run diff, "
                            + "then confirm overwrite."
                    )
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(ObserveSpacing.sm)
            }
            .buttonStyle(.borderedProminent)
            .tint(ObserveColors.accent)

            Divider()

            Button("Save on This \(ObserveDeviceNoun.current) Instead", action: onSaveLocalInstead)
                .font(ObserveTypography.bodySecondary)
        }
    }

    private var confirmingReloadActions: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("Discard your edits and reload revision \(state.metadata.currentRevision)?")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
            Text("Your unpublished edits in this session will be discarded and replaced with the server version.")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
            HStack(spacing: ObserveSpacing.sm) {
                Button("Back", action: onCancelReloadConfirmation)
                    .buttonStyle(.bordered)
                Button("Discard Mine & Reload Theirs", role: .destructive, action: onConfirmReloadTheirs)
                    .buttonStyle(.borderedProminent)
                    .tint(ObserveColors.severityCritical)
            }
        }
    }
}

/// Non-destructive HTTP 422 validation findings sheet preserving EVERY finding (including raw
/// paths not directly represented by an inspector control) with Jump-to-Field and Copy YAML.
@MainActor
public struct DashboardValidationFindingsSheet: View {
    public let failure: DashboardValidationFailure
    public let mappedFindings: [DashboardMappedValidationFinding]
    public let canCopyYAML: Bool
    public let onSelectFinding: (Int) -> Void
    public let onCopyYAML: () -> Void
    public let onDismiss: () -> Void

    public init(
        failure: DashboardValidationFailure,
        mappedFindings: [DashboardMappedValidationFinding],
        canCopyYAML: Bool,
        onSelectFinding: @escaping (Int) -> Void,
        onCopyYAML: @escaping () -> Void,
        onDismiss: @escaping () -> Void
    ) {
        self.failure = failure
        self.mappedFindings = mappedFindings
        self.canCopyYAML = canCopyYAML
        self.onSelectFinding = onSelectFinding
        self.onCopyYAML = onCopyYAML
        self.onDismiss = onDismiss
    }

    public var body: some View {
        NavigationStack {
            List {
                Section {
                    Text(
                        "Nothing was published. Fix the server validation findings below and try Publish again."
                    )
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                }

                Section("Server Findings (\(mappedFindings.count))") {
                    ForEach(mappedFindings) { mapped in
                        Button {
                            onSelectFinding(mapped.index)
                        } label: {
                            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                                Text(mapped.finding.formattedDescription)
                                    .font(ObserveTypography.bodySemibold)
                                    .foregroundStyle(ObserveColors.textPrimary)
                                if !mapped.isRepresentedByControl {
                                    Text("Unrepresented field path: \(mapped.target.rawFieldKey)")
                                        .font(ObserveTypography.codeCompact)
                                        .foregroundStyle(ObserveColors.severityWarning)
                                }
                            }
                            .padding(.vertical, ObserveSpacing.xxs)
                        }
                    }
                }
            }
            .navigationTitle("Validation Errors (422)")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close", action: onDismiss)
                }
                if canCopyYAML {
                    ToolbarItem(placement: .primaryAction) {
                        Button("Copy YAML", action: onCopyYAML)
                    }
                }
            }
        }
    }
}

/// Non-destructive sheet shown when a publish PUT timed out and server refetch did not confirm
/// adoption of the candidate. Requires an explicit user decision and never auto-replays.
@MainActor
public struct DashboardIndeterminateOutcomeSheet: View {
    public let message: String
    public let latestServerRecord: DashboardRecord?
    public let onSaveLocal: () -> Void
    public let onReloadTheirs: () -> Void
    public let onRetryPublish: () -> Void
    public let onDismiss: () -> Void

    public init(
        message: String,
        latestServerRecord: DashboardRecord?,
        onSaveLocal: @escaping () -> Void,
        onReloadTheirs: @escaping () -> Void,
        onRetryPublish: @escaping () -> Void,
        onDismiss: @escaping () -> Void
    ) {
        self.message = message
        self.latestServerRecord = latestServerRecord
        self.onSaveLocal = onSaveLocal
        self.onReloadTheirs = onReloadTheirs
        self.onRetryPublish = onRetryPublish
        self.onDismiss = onDismiss
    }

    public var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                Label("Publish Outcome Unconfirmed", systemImage: "questionmark.circle.fill")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.severityWarning)

                Text(message)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textPrimary)

                VStack(spacing: ObserveSpacing.sm) {
                    Button("Save on This \(ObserveDeviceNoun.current)", action: onSaveLocal)
                        .buttonStyle(.borderedProminent)
                        .frame(maxWidth: .infinity)

                    if latestServerRecord != nil {
                        Button("Reload Server Version", action: onReloadTheirs)
                            .buttonStyle(.bordered)
                            .frame(maxWidth: .infinity)
                    }

                    Button("Re-run Publish Check", action: onRetryPublish)
                        .buttonStyle(.bordered)
                        .frame(maxWidth: .infinity)
                }

                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.lg)
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Check Server Result")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Keep Editing", action: onDismiss)
                }
            }
        }
    }
}
