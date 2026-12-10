// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Read-only, selectable, copyable YAML projection surface for the iPad edit-mode YAML tab.
///
/// Always reflects unpublished in-memory changes from ``DashboardYAMLProjectionController`` and
/// never exposes direct text editing. Projection failures show a localized error without partial
/// text and keep the Board tab usable via ``onReturnToBoard``.
@MainActor
public struct DashboardYAMLTabView: View {
    @Bindable private var controller: DashboardYAMLProjectionController
    private let onRequestPasteYAML: (() -> Void)?
    private let onReturnToBoard: (() -> Void)?

    public init(
        controller: DashboardYAMLProjectionController,
        onRequestPasteYAML: (() -> Void)? = nil,
        onReturnToBoard: (() -> Void)? = nil
    ) {
        self.controller = controller
        self.onRequestPasteYAML = onRequestPasteYAML
        self.onReturnToBoard = onReturnToBoard
    }

    public var body: some View {
        VStack(spacing: 0) {
            headerBar
            Divider()
                .overlay(ObserveColors.borderSubtle)
            contentBody
        }
        .background(ObserveColors.backgroundPrimary)
    }

    private var headerBar: some View {
        HStack(spacing: ObserveSpacing.md) {
            Label("Read-only YAML", systemImage: "doc.plaintext")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            unsavedBadge

            Spacer(minLength: ObserveSpacing.sm)

            Button {
                controller.copyYAML()
            } label: {
                Label(
                    controller.didRecentlyCopy ? "Copied" : "Copy YAML",
                    systemImage: controller.didRecentlyCopy ? "checkmark" : "doc.on.doc"
                )
                .font(ObserveTypography.bodySemibold)
            }
            .buttonStyle(.bordered)
            .disabled(!controller.canCopy)
            .accessibilityLabel("Copy dashboard YAML")

            if let onRequestPasteYAML {
                Button {
                    onRequestPasteYAML()
                } label: {
                    Label("Paste YAML", systemImage: "doc.on.clipboard")
                        .font(ObserveTypography.bodySemibold)
                }
                .buttonStyle(.borderedProminent)
                .tint(ObserveColors.accent)
                .accessibilityLabel("Paste YAML to replace board")
            }
        }
        .padding(.horizontal, ObserveSpacing.lg)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.surfaceCard)
    }

    private var unsavedBadge: some View {
        Text(controller.unsavedBadgeText)
            .font(ObserveTypography.microLabel)
            .tracking(ObserveTypography.sectionHeaderTracking)
            .foregroundStyle(controller.isDirty ? ObserveColors.severityWarning : ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(
                controller.isDirty ? ObserveColors.severityWarningSurface : ObserveColors.surfaceControl
            )
            .overlay(
                Capsule()
                    .stroke(
                        controller.isDirty ? ObserveColors.severityWarningBorder : ObserveColors.borderDefault,
                        lineWidth: 1
                    )
            )
            .clipShape(Capsule())
            .accessibilityLabel(
                controller.isDirty
                    ? "\(max(1, controller.changedItemCount)) unsaved dashboard changes"
                    : "No unsaved dashboard changes"
            )
    }

    @ViewBuilder
    private var contentBody: some View {
        switch controller.projectionState {
        case .projected(let yaml, _):
            ScrollView([.vertical, .horizontal]) {
                Text(yaml)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .textSelection(.enabled)
                    .padding(ObserveSpacing.lg)
                    .accessibilityLabel("Projected dashboard YAML, read-only")
            }
            .background(ObserveColors.surfaceRecessed)
        case .failed(let message):
            VStack(spacing: ObserveSpacing.md) {
                Image(systemName: "exclamationmark.triangle")
                    .font(.largeTitle)
                    .foregroundStyle(ObserveColors.severityWarning)
                Text("YAML Projection Unavailable")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(message)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 480)
                if let onReturnToBoard {
                    Button("Return to Board", action: onReturnToBoard)
                        .buttonStyle(.borderedProminent)
                        .tint(ObserveColors.accent)
                }
            }
            .padding(ObserveSpacing.xxl)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.surfaceRecessed)
        }
    }
}
