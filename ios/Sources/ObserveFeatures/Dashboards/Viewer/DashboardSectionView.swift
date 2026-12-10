// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Pure presentation model for an accessible collapsible dashboard section header.
public struct DashboardSectionHeaderPresentation: Sendable, Hashable {
    public let sectionID: String
    public let title: String
    public let isExpanded: Bool
    public let widgetCount: Int
    public let widgetCountLabel: String
    public let accessibilityLabel: String
    public let accessibilityValue: String
    public let accessibilityHint: String

    public static func make(from resolved: DashboardResolvedSection) -> DashboardSectionHeaderPresentation {
        let trimmed = resolved.section.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let title = trimmed.isEmpty ? resolved.section.id : trimmed
        let noun = resolved.widgetCount == 1 ? "widget" : "widgets"
        let countLabel = "\(resolved.widgetCount) \(noun)"
        let stateWord = resolved.isExpanded ? "Expanded" : "Collapsed"
        let hint =
            resolved.isExpanded
            ? "Double tap to collapse section and pause its queries"
            : "Double tap to expand section and load its widgets"

        return DashboardSectionHeaderPresentation(
            sectionID: resolved.section.id,
            title: title,
            isExpanded: resolved.isExpanded,
            widgetCount: resolved.widgetCount,
            widgetCountLabel: countLabel,
            accessibilityLabel: title,
            accessibilityValue: "\(stateWord), \(countLabel)",
            accessibilityHint: hint
        )
    }
}

/// Renders one ordered dashboard section with an accessible collapse/expand control wired directly
/// to ``DashboardStore`` so collapsed sections suppress queries and render zero widget cards.
@MainActor
internal struct DashboardSectionView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dashboardPresentationMode) private var presentationMode

    let section: DashboardResolvedSection
    let widthMode: DashboardLayoutWidthMode
    let document: DashboardDocument
    let store: DashboardStore
    let serverURL: URL?
    let rendererRegistry: DashboardWidgetRendererRegistry
    let navigation: DashboardNavigationActions
    let allowsCollapse: Bool
    let onReenroll: ((ObserveError) -> Void)?

    var body: some View {
        let headerPresentation = DashboardSectionHeaderPresentation.make(from: section)

        VStack(alignment: .leading, spacing: DashboardLayoutTokens.rowSpacing(for: presentationMode)) {
            sectionHeader(presentation: headerPresentation)

            if section.isExpanded {
                if section.rows.isEmpty {
                    DashboardWidgetEmptyView(
                        systemImage: "square.grid.2x2",
                        title: "No widgets",
                        subtitle: "This section does not contain any widgets."
                    )
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceCard)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                            .stroke(ObserveColors.borderDefault, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
                } else {
                    ForEach(section.rows) { row in
                        rowView(row)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func sectionHeader(presentation: DashboardSectionHeaderPresentation) -> some View {
        if allowsCollapse && presentationMode == .viewer {
            Button {
                if reduceMotion {
                    store.toggleSection(section.id)
                } else {
                    withAnimation(.easeInOut(duration: 0.18)) {
                        store.toggleSection(section.id)
                    }
                }
            } label: {
                sectionHeaderContent(presentation: presentation, interactive: true)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(presentation.accessibilityLabel)
            .accessibilityValue(presentation.accessibilityValue)
            .accessibilityHint(presentation.accessibilityHint)
            .accessibilityAddTraits(.isHeader)
        } else {
            sectionHeaderContent(presentation: presentation, interactive: false)
                .accessibilityElement(children: .combine)
                .accessibilityLabel(presentation.accessibilityLabel)
                .accessibilityAddTraits(.isHeader)
        }
    }

    private func sectionHeaderContent(
        presentation: DashboardSectionHeaderPresentation,
        interactive: Bool
    ) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            if interactive {
                Image(systemName: presentation.isExpanded ? "chevron.down" : "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .frame(width: 14)
                    .accessibilityHidden(true)
            }

            Text(presentation.title.uppercased())
                .font(
                    presentationMode == .glance
                        ? DashboardGlanceTokens.sectionHeader
                        : ObserveTypography.sectionHeader
                )
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(
                    presentationMode == .glance ? ObserveColors.textSecondary : ObserveColors.textTertiary
                )
                .fixedSize(horizontal: false, vertical: true)

            Spacer(minLength: ObserveSpacing.sm)

            if presentationMode == .viewer {
                Text(
                    presentation.isExpanded
                        ? presentation.widgetCountLabel
                        : "\(presentation.widgetCountLabel) · collapsed"
                )
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
            }
        }
        .frame(maxWidth: .infinity, minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private func rowView(_ row: DashboardResolvedRow) -> some View {
        let minimumHeight = DashboardLayoutTokens.minimumHeight(
            for: row.height,
            mode: presentationMode
        )

        switch widthMode {
        case .regular:
            DashboardRowGridLayout(
                columnCount: DashboardLayoutTokens.columnCount,
                columnSpacing: DashboardLayoutTokens.columnSpacing(for: presentationMode),
                minimumRowHeight: minimumHeight
            ) {
                ForEach(row.slots) { slot in
                    widgetHost(for: slot, rowHeight: row.height)
                        .dashboardSlotPlacement(
                            columnStart: slot.columnStart,
                            columnSpan: slot.columnSpan
                        )
                }
            }

        case .compact:
            ForEach(row.slots) { slot in
                widgetHost(for: slot, rowHeight: row.height)
                    .frame(minHeight: minimumHeight, alignment: .topLeading)
            }
        }
    }

    private func widgetHost(
        for slot: DashboardResolvedWidgetSlot,
        rowHeight: DashboardRowHeight
    ) -> some View {
        DashboardWidgetHostView(
            slot: slot,
            rowHeight: rowHeight,
            widthMode: widthMode,
            document: document,
            store: store,
            serverURL: serverURL,
            rendererRegistry: rendererRegistry,
            navigation: navigation,
            onReenroll: onReenroll
        )
    }
}
