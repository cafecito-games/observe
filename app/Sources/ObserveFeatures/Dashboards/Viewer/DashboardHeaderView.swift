// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Controls where the dashboard title and action controls are rendered:
/// - `.inline`: iOS/iPadOS full in-canvas header with title + controls cluster.
/// - `.toolbar`: macOS unified window toolbar owns the title/subtitle and controls; the in-canvas
///   header shows only provenance, metadata, paused pill, variable pickers, and inline error banner (§4.2.2).
public enum DashboardHeaderChromeMode: Sendable, Hashable {
    case inline
    case toolbar

    public static var platformDefault: DashboardHeaderChromeMode {
        #if os(macOS)
            return .toolbar
        #else
            return .inline
        #endif
    }
}

/// Read-only dashboard header displaying title, provenance badge, revision and refresh status,
/// time range menu, template variable pickers, manual refresh, and regular-width Glance trigger.
@MainActor
internal struct DashboardHeaderView: View {
    let store: DashboardStore
    let document: DashboardDocument
    let widthMode: DashboardLayoutWidthMode
    let serverURL: URL?
    let chromeMode: DashboardHeaderChromeMode
    let onEnterGlance: (() -> Void)?
    let onEnterEdit: (() -> Void)?
    let onReenroll: ((ObserveError) -> Void)?

    init(
        store: DashboardStore,
        document: DashboardDocument,
        widthMode: DashboardLayoutWidthMode,
        serverURL: URL?,
        chromeMode: DashboardHeaderChromeMode = .platformDefault,
        onEnterGlance: (() -> Void)?,
        onEnterEdit: (() -> Void)?,
        onReenroll: ((ObserveError) -> Void)?
    ) {
        self.store = store
        self.document = document
        self.widthMode = widthMode
        self.serverURL = serverURL
        self.chromeMode = chromeMode
        self.onEnterGlance = onEnterGlance
        self.onEnterEdit = onEnterEdit
        self.onReenroll = onReenroll
    }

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
                if chromeMode == .toolbar {
                    toolbarMetadataStrip(presentation: presentation)
                } else {
                    titleAndActionsBlock(presentation: presentation)
                }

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

    private func toolbarMetadataStrip(presentation: DashboardHeaderPresentation) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            DashboardSourceBadge(source: presentation.source)

            if presentation.isStale {
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: "exclamationmark.triangle")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.severityWarning)
                    Text(presentation.metadataSummary)
                        .font(.subheadline)
                        .foregroundStyle(ObserveColors.severityWarning)
                }
                .help(presentation.staleHelpText ?? "Dashboard refresh is overdue.")
            } else {
                Text(presentation.metadataSummary)
                    .font(.subheadline)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            if presentation.isLiveUpdatesPaused {
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: "pause.circle")
                        .font(.subheadline.weight(.semibold))
                    Text("Paused")
                        .font(.subheadline.weight(.semibold))
                }
                .foregroundStyle(ObserveColors.textSecondary)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, 2)
                .background(ObserveColors.surfaceControl)
                .overlay(
                    Capsule().stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(Capsule())
                .accessibilityLabel("Live updates paused")
            }

            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
    }
}

extension DashboardHeaderView {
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
        #if !os(macOS)
            .keyboardShortcut("r", modifiers: .command)
        #endif
        .accessibilityLabel("Refresh dashboard")
        .accessibilityValue(presentation.refreshAccessibilityValue)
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
        #if !os(macOS)
            .keyboardShortcut("e", modifiers: .command)
        #endif
        .accessibilityLabel("Edit dashboard")
        .accessibilityHint("Opens dashboard edit mode")
        .accessibilityIdentifier("dashboard-viewer-edit-button")
    }
}
