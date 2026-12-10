// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Read-only dashboard header displaying title, provenance badge, revision and refresh status,
/// time range menu, template variable pickers, manual refresh, and regular-width Glance trigger.
///
/// Intentionally exposes no Edit or mutation controls in Stage 3.
@MainActor
internal struct DashboardHeaderView: View {
    let store: DashboardStore
    let document: DashboardDocument
    let widthMode: DashboardLayoutWidthMode
    let serverURL: URL?
    let onEnterGlance: (() -> Void)?
    let onEnterEdit: (() -> Void)?
    let onReenroll: ((ObserveError) -> Void)?

    var body: some View {
        TimelineView(.periodic(from: .now, by: 15)) { timelineContext in
            let presentation = DashboardHeaderPresentation.make(
                store: store,
                document: document,
                widthMode: widthMode,
                hasGlanceAction: onEnterGlance != nil,
                hasEditAction: onEnterEdit != nil,
                referenceDate: timelineContext.date
            )

            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                titleAndActionsBlock(presentation: presentation)

                if !presentation.variables.isEmpty {
                    DashboardVariablePickersBar(
                        variables: presentation.variables,
                        onSelect: { variableName, value in
                            store.setSelectedVariable(value, for: variableName)
                        }
                    )
                }

                if let error = presentation.nonDestructiveError {
                    DashboardInlineRefreshErrorBanner(
                        error: error,
                        serverURL: serverURL,
                        isDocumentRefreshError: presentation.isDocumentRefreshError,
                        onRetry: {
                            Task {
                                if presentation.isDocumentRefreshError {
                                    await store.refreshCatalogAndSync()
                                } else {
                                    await store.retry()
                                }
                            }
                        },
                        onReenroll: {
                            onReenroll?(error)
                        }
                    )
                }
            }
        }
    }

    @ViewBuilder
    private func titleAndActionsBlock(presentation: DashboardHeaderPresentation) -> some View {
        if widthMode == .regular {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                titleBlock(presentation: presentation)
                    .frame(maxWidth: .infinity, alignment: .leading)
                controlsCluster(presentation: presentation)
            }
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                titleBlock(presentation: presentation)
                controlsCluster(presentation: presentation)
            }
        }
    }

    private func titleBlock(presentation: DashboardHeaderPresentation) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                Text(presentation.title)
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)

                DashboardSourceBadge(source: presentation.source)
            }

            HStack(spacing: ObserveSpacing.xs) {
                if presentation.isRefreshing {
                    ProgressView()
                        .controlSize(.mini)
                        .tint(ObserveColors.accent)
                        .accessibilityHidden(true)
                }

                Text(presentation.metadataSummary)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
        }
    }

    private func controlsCluster(presentation: DashboardHeaderPresentation) -> some View {
        DashboardFlowLayout(horizontalSpacing: ObserveSpacing.sm, verticalSpacing: ObserveSpacing.sm) {
            rangeMenu(presentation: presentation)
            manualRefreshButton(presentation: presentation)

            if presentation.showsGlanceAction, let onEnterGlance {
                glanceButton(action: onEnterGlance)
            }

            if presentation.showsEditAction, let onEnterEdit {
                editButton(action: onEnterEdit)
            }
        }
    }

    private func rangeMenu(presentation: DashboardHeaderPresentation) -> some View {
        Menu {
            Button {
                store.setRangeOverride(nil)
            } label: {
                rangeMenuRow(
                    title: "Board default (\(presentation.defaultRangeLabel))",
                    selected: !presentation.isRangeOverridden
                )
            }

            Divider()

            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    store.setRangeOverride(preset)
                } label: {
                    rangeMenuRow(
                        title: preset.shortLabel,
                        selected: presentation.activeRangeOverride == preset
                    )
                }
            }
        } label: {
            rangeMenuLabel(presentation: presentation)
        }
        .accessibilityLabel("Time range")
        .accessibilityValue(presentation.rangeAccessibilityValue)
        .accessibilityHint("Choose a time window for all dashboard widgets")
    }

    @ViewBuilder
    private func rangeMenuRow(title: String, selected: Bool) -> some View {
        if selected {
            Label(title, systemImage: "checkmark")
        } else {
            Text(title)
        }
    }

    private func rangeMenuLabel(presentation: DashboardHeaderPresentation) -> some View {
        let overridden = presentation.isRangeOverridden
        return HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "clock")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(overridden ? ObserveColors.accentText : ObserveColors.textSecondary)
                .accessibilityHidden(true)

            Text(presentation.activeRangeLabel)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)

            Image(systemName: "chevron.up.chevron.down")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
        .background(overridden ? ObserveColors.accentSurface : ObserveColors.surfaceControl)
        .overlay(
            Capsule()
                .stroke(
                    overridden ? ObserveColors.accentBorder : ObserveColors.borderDefault,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
    }

    private func manualRefreshButton(presentation: DashboardHeaderPresentation) -> some View {
        Button {
            Task {
                if presentation.isDocumentRefreshError {
                    await store.refreshCatalogAndSync()
                }
                await store.manualRefresh()
            }
        } label: {
            Group {
                if presentation.isRefreshing {
                    ProgressView()
                        .controlSize(.small)
                        .tint(ObserveColors.accent)
                } else {
                    Image(systemName: "arrow.clockwise")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                }
            }
            .frame(
                minWidth: DashboardLayoutTokens.minimumTouchTarget,
                minHeight: DashboardLayoutTokens.minimumTouchTarget
            )
            .background(ObserveColors.surfaceControl)
            .overlay(Capsule().stroke(ObserveColors.borderDefault, lineWidth: 1))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .keyboardShortcut("r", modifiers: .command)
        .accessibilityLabel("Refresh dashboard")
        .accessibilityValue(presentation.isRefreshing ? "Refreshing" : "")
        .accessibilityHint("Reloads all visible dashboard widgets")
    }

    private func glanceButton(action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "display")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)

                Text("Glance")
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.textPrimary)
            .padding(.horizontal, ObserveSpacing.md)
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
            .background(ObserveColors.surfaceControl)
            .overlay(Capsule().stroke(ObserveColors.borderStrong, lineWidth: 1))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Enter Glance mode")
        .accessibilityHint("Opens full-screen wall display for this dashboard")
    }

    private func editButton(action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "pencil")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)

                Text("Edit")
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.textPrimary)
            .padding(.horizontal, ObserveSpacing.md)
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
            .background(ObserveColors.accentSurface)
            .overlay(Capsule().stroke(ObserveColors.accentBorder, lineWidth: 1))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .keyboardShortcut("e", modifiers: .command)
        .accessibilityLabel("Edit dashboard")
        .accessibilityHint("Opens iPad dashboard edit mode")
        .accessibilityIdentifier("dashboard-viewer-edit-button")
    }
}
