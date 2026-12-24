// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Modal sheet for atomic, server-dry-run-gated Paste YAML replacement.
///
/// Labels local YAML/schema/formula diagnostics separately from authoritative server validation
/// findings, retains the user's pasted text across retries, and enables Replace only after a
/// successful server `dry_run`.
@MainActor
public struct DashboardPasteYAMLSheetView: View {
    @Bindable private var controller: DashboardPasteYAMLController
    private let onDismiss: () -> Void
    private let onReplaced: () -> Void
    private let clipboardReader: @MainActor () -> String?

    @State private var replaceErrorMessage: String?

    public init(
        controller: DashboardPasteYAMLController,
        onDismiss: @escaping () -> Void,
        onReplaced: @escaping () -> Void,
        clipboardReader: (@MainActor () -> String?)? = nil
    ) {
        self.controller = controller
        self.onDismiss = onDismiss
        self.onReplaced = onReplaced
        self.clipboardReader = clipboardReader ?? { SystemObservePasteboard.shared.readString() }
    }

    public var body: some View {
        NavigationStack {
            VStack(spacing: ObserveSpacing.md) {
                guidanceBanner
                yamlInputSection
                statusSection
            }
            .padding(ObserveSpacing.lg)
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Paste YAML")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        controller.cancel()
                        onDismiss()
                    }
                }
                ToolbarItemGroup(placement: .confirmationAction) {
                    Button("Validate") {
                        replaceErrorMessage = nil
                        Task {
                            await controller.validateCandidate()
                        }
                    }
                    .disabled(!controller.canValidate)

                    Button("Replace Board") {
                        performAtomicReplace()
                    }
                    .disabled(!controller.canConfirmReplace)
                }
            }
        }
        .observeSheetSizing(.pasteYAML, showDragIndicatorOnIOS: false)
    }

    private var guidanceBanner: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "checkmark.shield")
                .foregroundStyle(ObserveColors.accentText)
            Text(
                "Paste a single YAML dashboard for '\(controller.expectedDashboardName)'. "
                    + "Server dry-run validation must succeed before Replace is enabled."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textSecondary)
            Spacer(minLength: 0)
            Button {
                if let clipboard = clipboardReader() {
                    replaceErrorMessage = nil
                    controller.replacePastedText(clipboard)
                }
            } label: {
                Label("Paste Clipboard", systemImage: "doc.on.clipboard")
                    .font(ObserveTypography.captionSemibold)
            }
            .buttonStyle(.bordered)
        }
        .padding(ObserveSpacing.md)
        .background(ObserveColors.surfaceCard)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
    }

    private var yamlInputSection: some View {
        Group {
            #if canImport(AppKit) && !canImport(UIKit)
                ObserveASCIITextEditor(
                    text: $controller.pastedText,
                    fontSize: 12,
                    accessibilityLabelText: "Pasted dashboard YAML input"
                )
            #else
                TextEditor(text: $controller.pastedText)
                    .font(ObserveTypography.code)
                    .observePlainTextEntry()
                    .scrollContentBackground(.hidden)
                    .accessibilityLabel("Pasted dashboard YAML input")
            #endif
        }
        .padding(ObserveSpacing.sm)
        .frame(minHeight: 220, maxHeight: .infinity)
        .background(ObserveColors.surfaceRecessed)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
    }

    @ViewBuilder
    private var statusSection: some View {
        if let replaceErrorMessage {
            alertCard(title: "Replace failed", message: replaceErrorMessage, severity: .critical)
        }

        switch controller.phase {
        case .idle:
            EmptyView()
        case .validating:
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                Text("Validating YAML locally and running server dry-run…")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.md)
            .background(ObserveColors.surfaceCard)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        case .localFailure(let source, let summary, let findings):
            findingsCard(title: source.displayTitle, summary: summary, findings: findings, severity: .warning)
        case .serverValidationFailure(let summary, let findings):
            findingsCard(
                title: DashboardPasteFindingSource.serverValidation.displayTitle,
                summary: summary,
                findings: findings,
                severity: .critical
            )
        case .serverConflict(let metadata):
            let bySuffix = metadata.updatedBy.map { " by \($0)" } ?? ""
            alertCard(
                title: "Server Revision Conflict (HTTP 409)",
                message:
                    "The published board is now at revision \(metadata.currentRevision)\(bySuffix). "
                    + "Reload the latest revision before applying pasted YAML.",
                severity: .critical
            )
        case .serverAuthFailure(let message, _):
            alertCard(title: "Authentication Required", message: message, severity: .critical)
        case .serverConnectivityFailure(let message):
            alertCard(title: "Server Connection Required", message: message, severity: .warning)
        case .serverFailure(let message):
            alertCard(title: "Server Dry-Run Failed", message: message, severity: .critical)
        case .validated(let candidate):
            validatedDiffCard(candidate: candidate)
        }
    }

    private func performAtomicReplace() {
        do {
            try controller.confirmReplace()
            replaceErrorMessage = nil
            onReplaced()
        } catch {
            replaceErrorMessage = error.localizedDescription
        }
    }
}

extension DashboardPasteYAMLSheetView {
    private func findingsCard(
        title: String,
        summary: String,
        findings: [DashboardPasteFinding],
        severity: ObserveSeverity
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xs) {
                Text(title.uppercased())
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(severity.color)
                Spacer(minLength: 0)
                Text("\(findings.count)")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(severity.color)
            }
            Text(summary)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(findings) { finding in
                        Text("• \(finding.formattedDescription)")
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            .frame(maxHeight: 160)
        }
        .padding(ObserveSpacing.md)
        .background(severity.surfaceColor)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(severity.borderColor, lineWidth: 1)
        )
    }

    private func alertCard(title: String, message: String, severity: ObserveSeverity) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(severity.color)
            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(ObserveSpacing.md)
        .background(severity.surfaceColor)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(severity.borderColor, lineWidth: 1)
        )
    }

    private func validatedDiffCard(candidate: DashboardPasteValidatedCandidate) -> some View {
        let diff = candidate.dryRunOutcome.diff
        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Label("Server dry-run passed", systemImage: "checkmark.circle.fill")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.severityHealthy)
            Text(diffSummaryText(for: diff))
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
            Text("Tap Replace Board to update your working edit session. Nothing has been published yet.")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(ObserveSpacing.md)
        .background(ObserveColors.severityHealthySurface)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.severityHealthyBorder, lineWidth: 1)
        )
    }

    private func diffSummaryText(for diff: DashboardDiff) -> String {
        if diff.isEmpty {
            return "No structural section or widget changes reported by server dry-run."
        }
        var parts: [String] = []
        if !diff.sectionsAdded.isEmpty {
            parts.append("+\(diff.sectionsAdded.count) sections")
        }
        if !diff.sectionsRemoved.isEmpty {
            parts.append("-\(diff.sectionsRemoved.count) sections")
        }
        if !diff.widgetsAdded.isEmpty {
            parts.append("+\(diff.widgetsAdded.count) widgets")
        }
        if !diff.widgetsRemoved.isEmpty {
            parts.append("-\(diff.widgetsRemoved.count) widgets")
        }
        if !diff.widgetsChanged.isEmpty {
            parts.append("~\(diff.widgetsChanged.count) widgets changed")
        }
        return "Server diff: \(parts.joined(separator: ", "))."
    }
}
