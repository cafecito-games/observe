// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Bridges each ready edit-canvas widget tile into Stage 3's ``DashboardWidgetHostView`` backed by
/// the shared ``DashboardLivePreviewController/previewStore``, respecting the last-good policy and
/// tearing down cleanly with the edit session.
@MainActor
public struct DashboardEditCanvasWidgetPreviewView: View {
    public let widget: DashboardWidgetDraft
    public let session: DashboardEditSession
    public let previewController: DashboardLivePreviewController
    public let serverURL: URL?

    public init(
        widget: DashboardWidgetDraft,
        session: DashboardEditSession,
        previewController: DashboardLivePreviewController,
        serverURL: URL?
    ) {
        self.widget = widget
        self.session = session
        self.previewController = previewController
        self.serverURL = serverURL
    }

    public var body: some View {
        if let resolved = resolveCompiledWidget() {
            let slot = DashboardResolvedWidgetSlot(
                widget: resolved.widget,
                columnStart: 0,
                columnSpan: resolved.widget.span ?? DashboardDocument.rowColumns
            )
            DashboardWidgetHostView(
                slot: slot,
                rowHeight: resolved.rowHeight,
                widthMode: .regular,
                document: resolved.document,
                store: previewController.previewStore,
                serverURL: serverURL,
                rendererRegistry: previewController.rendererRegistry,
                navigation: DashboardNavigationActions(),
                onReenroll: nil
            )
            .allowsHitTesting(false)
        } else if let lastGood = previewController.lastGoodPreview(for: widget.id) {
            let slot = DashboardResolvedWidgetSlot(
                widget: lastGood.widget,
                columnStart: 0,
                columnSpan: lastGood.widget.span ?? DashboardDocument.rowColumns
            )
            DashboardWidgetHostView(
                slot: slot,
                rowHeight: .medium,
                widthMode: .regular,
                document: lastGood.document,
                store: previewController.previewStore,
                serverURL: serverURL,
                rendererRegistry: previewController.rendererRegistry,
                navigation: DashboardNavigationActions(),
                onReenroll: nil
            )
            .opacity(0.45)
            .allowsHitTesting(false)
        } else {
            DashboardEditDefaultWidgetPreviewView(widget: widget)
        }
    }

    private struct ResolvedWidget {
        let document: DashboardDocument
        let widget: DashboardWidget
        let rowHeight: DashboardRowHeight
    }

    private func resolveCompiledWidget() -> ResolvedWidget? {
        guard let document = previewController.previewStore.activeDocument,
            let position = session.lastCompiledSnapshot.widgetPositionsByID[widget.id],
            let section = document.sections.first(where: { $0.id == position.sectionID }),
            section.rows.indices.contains(position.rowIndex),
            section.rows[position.rowIndex].widgets.indices.contains(position.widgetIndex)
        else {
            return nil
        }
        let row = section.rows[position.rowIndex]
        return ResolvedWidget(
            document: document,
            widget: row.widgets[position.widgetIndex],
            rowHeight: row.height
        )
    }
}

/// Compact-width pause cover shown when an iPad user resizes an active edit session into a narrow
/// Split View or Slide Over width. Preserves the in-memory session without auto-saving or
/// discarding so widening restores the exact edit state.
@MainActor
public struct DashboardCompactWidthPauseView: View {
    public let title: String
    public let isDirty: Bool
    public let canSaveLocal: Bool
    public let onSaveLocal: () -> Void
    public let onDiscardAndView: () -> Void

    public init(
        title: String,
        isDirty: Bool,
        canSaveLocal: Bool,
        onSaveLocal: @escaping () -> Void,
        onDiscardAndView: @escaping () -> Void
    ) {
        self.title = title
        self.isDirty = isDirty
        self.canSaveLocal = canSaveLocal
        self.onSaveLocal = onSaveLocal
        self.onDiscardAndView = onDiscardAndView
    }

    public var body: some View {
        VStack(spacing: ObserveSpacing.md) {
            Image(systemName: "rectangle.split.3x1")
                .font(.largeTitle)
                .foregroundStyle(ObserveColors.accentText)
                .accessibilityHidden(true)

            Text("Editing Paused in Compact Width")
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.center)

            Text(
                isDirty
                    ? "Your unsaved edits to '\(title)' are preserved in memory. "
                        + "Expand the window to resume editing, or save/discard below."
                    : "Expand the window to resume editing '\(title)', or exit to view read-only."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textSecondary)
            .multilineTextAlignment(.center)
            .frame(maxWidth: 420)

            HStack(spacing: ObserveSpacing.sm) {
                if isDirty {
                    Button("Save on This \(ObserveDeviceNoun.current)", action: onSaveLocal)
                        .buttonStyle(.borderedProminent)
                        .tint(ObserveColors.accent)
                        .disabled(!canSaveLocal)
                }

                Button(
                    isDirty ? "Discard & View Read-Only" : "Exit Edit Mode",
                    role: isDirty ? .destructive : nil,
                    action: onDiscardAndView
                )
                .buttonStyle(.bordered)
            }
        }
        .padding(ObserveSpacing.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(ObserveColors.backgroundPrimary)
        .accessibilityIdentifier("dashboard-edit-compact-pause-cover")
    }
}
