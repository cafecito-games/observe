// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Explicit confirmation sheet displaying the authoritative server structural diff from `#240`
/// `dry_run` before issuing a real `PUT /v1/dashboards/{name}` (`#246`).
@MainActor
public struct DashboardPublishConfirmationSheet: View {
    public let preview: DashboardPublishPreview
    public let isPublishing: Bool
    public let onConfirm: () -> Void
    public let onCancel: () -> Void

    public init(
        preview: DashboardPublishPreview,
        isPublishing: Bool = false,
        onConfirm: @escaping () -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.preview = preview
        self.isPublishing = isPublishing
        self.onConfirm = onConfirm
        self.onCancel = onCancel
    }

    public var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    destinationHeader
                    DashboardStructuralDiffCardView(diff: preview.dryRunOutcome.diff)

                    if preview.sourceWasLocal {
                        Text(
                            "Publishing creates a shared server board and keeps your local copy "
                                + "separately on this \(ObserveDeviceNoun.current) until you choose to delete it."
                        )
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                    }
                }
                .padding(ObserveSpacing.lg)
            }
            .background(ObserveColors.backgroundPrimary)
            .navigationTitle("Confirm Publish")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: onCancel)
                        .disabled(isPublishing)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(isPublishing ? "Publishing…" : "Publish", action: onConfirm)
                        .disabled(isPublishing)
                }
            }
        }
    }

    private var destinationHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.sm) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(preview.title)
                        .font(ObserveTypography.detailTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                    Text(preview.dashboardName)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                Spacer(minLength: 0)
                DashboardSourceBadge(source: .published)
            }

            let revisionNote: String =
                if let expectedRevision = preview.expectedRevision {
                    "Updates published revision \(expectedRevision) → \(preview.dryRunOutcome.revision)"
                } else {
                    "Creates new published dashboard (revision \(preview.dryRunOutcome.revision))"
                }
            Text(revisionNote)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
    }
}

/// Reusable server structural diff summary card shared across Publish and Conflict Overwrite sheets.
@MainActor
public struct DashboardStructuralDiffCardView: View {
    public let diff: DashboardDiff

    public init(diff: DashboardDiff) {
        self.diff = diff
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("SERVER STRUCTURAL DIFF")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityAddTraits(.isHeader)

            if diff.isEmpty {
                Text("No structural section or widget additions/removals (board metadata or settings changed).")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            } else {
                diffRows
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
    }

    @ViewBuilder
    private var diffRows: some View {
        if !diff.sectionsAdded.isEmpty {
            diffRow(
                prefix: "+",
                label: "Sections added: \(diff.sectionsAdded.joined(separator: ", "))",
                color: ObserveColors.severityHealthy
            )
        }
        if !diff.sectionsRemoved.isEmpty {
            diffRow(
                prefix: "−",
                label: "Sections removed: \(diff.sectionsRemoved.joined(separator: ", "))",
                color: ObserveColors.severityCritical
            )
        }
        if !diff.widgetsAdded.isEmpty {
            diffRow(
                prefix: "+",
                label: widgetChangeSummary(diff.widgetsAdded, verb: "added"),
                color: ObserveColors.severityHealthy
            )
        }
        if !diff.widgetsRemoved.isEmpty {
            diffRow(
                prefix: "−",
                label: widgetChangeSummary(diff.widgetsRemoved, verb: "removed"),
                color: ObserveColors.severityCritical
            )
        }
        if !diff.widgetsChanged.isEmpty {
            diffRow(
                prefix: "~",
                label: widgetChangeSummary(diff.widgetsChanged, verb: "changed"),
                color: ObserveColors.severityWarning
            )
        }
    }

    private func diffRow(prefix: String, label: String, color: Color) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Text(prefix)
                .font(ObserveTypography.code)
                .foregroundStyle(color)
            Text(label)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func widgetChangeSummary(_ changes: [DashboardWidgetChange], verb: String) -> String {
        let count = changes.count
        let noun = count == 1 ? "widget" : "widgets"
        let labels = changes.prefix(3).map { change in
            let name = change.title ?? change.type ?? "widget \(change.widget)"
            return "\(name) (\(change.section))"
        }
        let suffix = count > 3 ? ", +\(count - 3) more" : ""
        return "\(count) \(noun) \(verb): \(labels.joined(separator: ", "))\(suffix)"
    }
}
