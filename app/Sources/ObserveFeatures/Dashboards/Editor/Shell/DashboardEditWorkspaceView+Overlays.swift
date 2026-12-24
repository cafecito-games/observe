// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Attaches the non-destructive Paste YAML, Publish/422/409/Indeterminate commit sheets,
/// Dirty-Exit confirmation dialog, and `"Checking server…"` overlay to ``DashboardEditWorkspaceView``.
@MainActor
internal struct DashboardEditWorkspaceSheetsModifier: ViewModifier {
    let sceneController: DashboardEditSceneController
    let context: DashboardActiveEditContext
    let shellContext: ObserveShellContext

    private var session: DashboardEditSession { context.session }
    private var commitController: DashboardCommitController { context.commitController }

    func body(content: Content) -> some View {
        content
            .sheet(isPresented: pasteYAMLBinding) { pasteYAMLSheet }
            .sheet(isPresented: publishConfirmationBinding) { publishConfirmationSheet }
            .sheet(isPresented: conflictSheetBinding) {
                if case .conflict(let state) = commitController.phase {
                    conflictSheet(for: state)
                }
            }
            .sheet(isPresented: validationSheetBinding) { validationSheet }
            .sheet(isPresented: indeterminateSheetBinding) { indeterminateSheet }
            .confirmationDialog(
                exitDialogTitle,
                isPresented: exitDialogBinding,
                titleVisibility: .visible
            ) {
                exitDialogActions
            } message: {
                Text(exitDialogMessage)
            }
            .overlay {
                if commitController.phase == .reconcilingAmbiguousPublish {
                    reconcilingOverlay
                }
            }
    }

    @ViewBuilder
    private var pasteYAMLSheet: some View {
        if let pasteController = sceneController.activePasteYAMLController {
            DashboardPasteYAMLSheetView(
                controller: pasteController,
                onDismiss: { sceneController.dismissPasteYAMLSheet() },
                onReplaced: { sceneController.handlePasteYAMLReplaced() }
            )
        }
    }

    @ViewBuilder
    private var publishConfirmationSheet: some View {
        if case .awaitingPublishConfirmation(let preview) = commitController.phase {
            DashboardPublishConfirmationSheet(
                preview: preview,
                isPublishing: false,
                onConfirm: { Task { await commitController.confirmPublish() } },
                onCancel: { commitController.dismissModalOrBanner() }
            )
        }
    }

    @ViewBuilder
    private var validationSheet: some View {
        if case .validationFailed(let failure) = commitController.phase {
            DashboardValidationFindingsSheet(
                failure: failure,
                mappedFindings: context.findingNavigator.mappedFindings,
                canCopyYAML: context.yamlProjectionController.canCopy,
                onSelectFinding: { index in
                    _ = context.findingNavigator.selectFinding(at: index, in: session)
                    sceneController.selectTab(.board)
                    commitController.dismissModalOrBanner()
                },
                onCopyYAML: { context.yamlProjectionController.copyYAML() },
                onDismiss: { commitController.dismissModalOrBanner() }
            )
        }
    }

    @ViewBuilder
    private var indeterminateSheet: some View {
        if case .indeterminateOutcome(let message, let latestRecord) = commitController.phase {
            DashboardIndeterminateOutcomeSheet(
                message: message,
                latestServerRecord: latestRecord,
                onSaveLocal: {
                    commitController.dismissModalOrBanner()
                    _ = commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors)
                },
                onReloadTheirs: { commitController.adoptIndeterminateServerRecord() },
                onRetryPublish: {
                    commitController.dismissModalOrBanner()
                    Task {
                        await commitController.beginPublish(
                            uncommittedControlErrors: context.uncommittedControlErrors
                        )
                    }
                },
                onDismiss: { commitController.dismissModalOrBanner() }
            )
        }
    }

    private func conflictSheet(for state: DashboardConflictResolutionState) -> some View {
        DashboardConflictResolutionSheet(
            state: state,
            dashboardName: session.dashboardName,
            onRequestReloadTheirs: { commitController.requestReloadTheirs() },
            onCancelReloadConfirmation: { commitController.cancelReloadConfirmation() },
            onConfirmReloadTheirs: { Task { await commitController.confirmReloadTheirs() } },
            onBeginOverwriteWithMine: { Task { await commitController.beginOverwriteWithMine() } },
            onConfirmOverwriteRevision: { Task { await commitController.confirmOverwriteRevision() } },
            onSaveLocalInstead: {
                commitController.dismissModalOrBanner()
                _ = commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors)
            },
            onCancel: { commitController.dismissModalOrBanner() }
        )
    }

    private var reconcilingOverlay: some View {
        VStack(spacing: ObserveSpacing.sm) {
            ProgressView().controlSize(.large)
            Text("Checking server…")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
            Text("Verifying whether your publish completed before offering any action.")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.center)
        }
        .padding(ObserveSpacing.xl)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg)
                .stroke(ObserveColors.borderStrong, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg))
    }

    private var pasteYAMLBinding: Binding<Bool> {
        Binding(
            get: { sceneController.activePasteYAMLController != nil },
            set: { if !$0 { sceneController.dismissPasteYAMLSheet() } }
        )
    }

    private var publishConfirmationBinding: Binding<Bool> {
        Binding(
            get: {
                if case .awaitingPublishConfirmation = commitController.phase { return true }
                return false
            },
            set: { if !$0 { commitController.dismissModalOrBanner() } }
        )
    }

    private var conflictSheetBinding: Binding<Bool> {
        Binding(
            get: {
                if case .conflict = commitController.phase { return true }
                return false
            },
            set: { if !$0 { commitController.dismissModalOrBanner() } }
        )
    }

    private var validationSheetBinding: Binding<Bool> {
        Binding(
            get: {
                if case .validationFailed = commitController.phase { return true }
                return false
            },
            set: { if !$0 { commitController.dismissModalOrBanner() } }
        )
    }

    private var indeterminateSheetBinding: Binding<Bool> {
        Binding(
            get: {
                if case .indeterminateOutcome = commitController.phase { return true }
                return false
            },
            set: { if !$0 { commitController.dismissModalOrBanner() } }
        )
    }

    private var exitDialogBinding: Binding<Bool> {
        Binding(
            get: { sceneController.pendingExitDecision != nil },
            set: { if !$0 { sceneController.chooseKeepEditing() } }
        )
    }

    private var exitDialogTitle: String {
        switch sceneController.pendingExitDecision {
        case .discardConfirmation:
            return "Discard unsaved changes?"
        case .doneWithChanges, nil:
            return "You have unsaved changes"
        }
    }

    private var exitDialogMessage: String {
        switch sceneController.pendingExitDecision {
        case .discardConfirmation:
            return "Discarding restores this board to its last saved state."
        case .doneWithChanges, nil:
            return
                "Save on this \(ObserveDeviceNoun.current) keeps your edits locally without publishing to the server, "
                + "or discard to revert."
        }
    }

    @ViewBuilder
    private var exitDialogActions: some View {
        switch sceneController.pendingExitDecision {
        case .discardConfirmation:
            Button("Discard Changes", role: .destructive) { sceneController.confirmDiscard() }
            Button("Keep Editing", role: .cancel) { sceneController.chooseKeepEditing() }
        case .doneWithChanges:
            Button("Save on This \(ObserveDeviceNoun.current)") { sceneController.chooseSaveLocalAndExit() }
                .disabled(!context.canCommitLocally)
            Button("Discard Changes", role: .destructive) { sceneController.chooseDiscardAndExit() }
            Button("Keep Editing", role: .cancel) { sceneController.chooseKeepEditing() }
        case nil:
            EmptyView()
        }
    }
}
