// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Renders the live preview strip for a selected widget driven by ``DashboardLivePreviewController``,
/// showing the Stage 3 ``DashboardWidgetHostView``, dimmed last-good preview with explanatory
/// overlay when input is incomplete/invalid, or normal placeholder when no prior preview exists.
@MainActor
public struct DashboardWidgetLivePreviewView: View {
    public let controller: DashboardLivePreviewController
    public let rowHeight: DashboardRowHeight
    public let serverURL: URL?

    public init(
        controller: DashboardLivePreviewController,
        rowHeight: DashboardRowHeight = .medium,
        serverURL: URL? = nil
    ) {
        self.controller = controller
        self.rowHeight = rowHeight
        self.serverURL = serverURL
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack {
                Text("LIVE PREVIEW")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityAddTraits(.isHeader)

                Spacer(minLength: 0)

                if controller.isPreviewRunning {
                    ProgressView()
                        .controlSize(.mini)
                        .accessibilityLabel("Refreshing preview")
                }
            }

            previewContent
                .frame(minHeight: 150, maxHeight: 220)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))

            if let error = controller.lastPreviewError {
                Text("Preview only: \(error.localizedDescription) (does not affect saved draft)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder
    private var previewContent: some View {
        switch controller.phase {
        case .idle:
            DashboardWidgetEmptyView(
                systemImage: "eye",
                title: "Preview ready",
                subtitle: "Select a widget to preview its live data."
            )

        case .incompletePlaceholder(let message):
            DashboardWidgetPlaceholderView(
                systemImage: "slider.horizontal.3",
                badgeText: "EDITING",
                title: "Preview paused",
                message: message
            )

        case .dimmedLastGood(let lastGood, let overlayMessage):
            dimmedOverlay(lastGood: lastGood, overlayMessage: overlayMessage)

        case .debouncing, .live:
            if let resolved = resolvedActiveWidget() {
                renderHost(widget: resolved.widget, position: resolved.position, document: resolved.document)
            } else {
                DashboardWidgetLoadingView(widgetTitle: "Widget Preview")
            }
        }
    }

    private struct ResolvedActivePreviewWidget {
        let widget: DashboardWidget
        let position: DashboardWidgetPosition
        let document: DashboardDocument
    }

    private func resolvedActiveWidget() -> ResolvedActivePreviewWidget? {
        guard let document = controller.previewStore.activeDocument,
            let position = controller.activeWidgetPosition,
            let widget = findWidget(at: position, in: document)
        else {
            return nil
        }
        return ResolvedActivePreviewWidget(widget: widget, position: position, document: document)
    }

    private func dimmedOverlay(
        lastGood: DashboardLastGoodPreviewSnapshot,
        overlayMessage: String
    ) -> some View {
        ZStack {
            renderHost(
                widget: lastGood.widget,
                position: lastGood.position,
                document: lastGood.document
            )
            .opacity(0.35)
            .allowsHitTesting(false)

            VStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "pause.circle.fill")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.severityWarning)
                    .accessibilityHidden(true)
                Text(overlayMessage)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .multilineTextAlignment(.center)
            }
            .padding(ObserveSpacing.sm)
            .background(
                ObserveColors.surfaceElevated.opacity(0.92),
                in: RoundedRectangle(cornerRadius: ObserveRadius.md)
            )
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md)
                    .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
            )
            .padding(ObserveSpacing.sm)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Last preview dimmed: \(overlayMessage)")
    }

    private func renderHost(
        widget: DashboardWidget,
        position: DashboardWidgetPosition,
        document: DashboardDocument
    ) -> some View {
        let slot = DashboardResolvedWidgetSlot(
            widget: widget,
            columnStart: 0,
            columnSpan: widget.span ?? DashboardDocument.rowColumns
        )
        return DashboardWidgetHostView(
            slot: slot,
            rowHeight: rowHeight,
            widthMode: .regular,
            document: document,
            store: controller.previewStore,
            serverURL: serverURL,
            rendererRegistry: controller.rendererRegistry,
            navigation: DashboardNavigationActions(),
            onReenroll: nil
        )
    }

    private func findWidget(
        at position: DashboardWidgetPosition,
        in document: DashboardDocument
    ) -> DashboardWidget? {
        guard let section = document.sections.first(where: { $0.id == position.sectionID }),
            section.rows.indices.contains(position.rowIndex),
            section.rows[position.rowIndex].widgets.indices.contains(position.widgetIndex)
        else {
            return nil
        }
        return section.rows[position.rowIndex].widgets[position.widgetIndex]
    }
}
