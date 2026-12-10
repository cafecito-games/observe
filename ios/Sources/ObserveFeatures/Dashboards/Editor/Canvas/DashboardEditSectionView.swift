// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Renders one editable dashboard section with drag grip, authoring-only collapse chevron,
/// explicit stored `collapsed` toggle, rename/reorder/delete controls, and editable rows.
@MainActor
internal struct DashboardEditSectionView<WidgetPreview: View>: View {
    let controller: DashboardCanvasEditController
    let section: DashboardSectionDraft
    let sectionIndex: Int
    let sectionCount: Int
    let onRequestRename: () -> Void
    let widgetPreview: (DashboardWidgetDraft) -> WidgetPreview

    private var isAuthoringCollapsed: Bool {
        controller.isAuthoringCollapsed(section.id)
    }

    private var isSelected: Bool {
        controller.session.selection == .section(section.id)
    }

    private var widgetCount: Int {
        section.rows.reduce(0) { $0 + $1.widgets.count }
    }

    private var deleteAvailability: DashboardStructuralActionAvailability {
        controller.session.deleteSectionAvailability(id: section.id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            sectionHeader

            if !isAuthoringCollapsed {
                ForEach(Array(section.rows.enumerated()), id: \.element.id) { pair in
                    let rowIndex = pair.offset
                    let row = pair.element
                    newRowDropLine(at: rowIndex)

                    DashboardEditRowView(
                        controller: controller,
                        section: section,
                        row: row,
                        rowIndex: rowIndex,
                        rowCount: section.rows.count,
                        widgetPreview: widgetPreview
                    )
                    .id(row.id)
                }
                newRowDropLine(at: section.rows.count)
            }
        }
    }

    private var sectionHeader: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            sectionDragGrip
            authoringCollapseButton
            sectionTitleButton
            Spacer(minLength: ObserveSpacing.xs)
            storedCollapsedButton
            renameButton
            deleteButton
        }
        .contextMenu {
            sectionContextMenu
        }
    }

    private var sectionDragGrip: some View {
        Image(systemName: "line.3.horizontal")
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.textSecondary)
            .frame(width: 28, height: 28)
            .draggable(DashboardEditDragPayload.section(section.id)) {
                Text(section.title)
                    .font(ObserveTypography.bodySemibold)
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(ObserveColors.surfaceElevated)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                    .onAppear {
                        _ = controller.beginDrag(.section(section.id))
                    }
            }
            .accessibilityLabel("Drag section \(section.title)")
    }

    private var authoringCollapseButton: some View {
        Button {
            controller.toggleAuthoringCollapse(sectionID: section.id)
        } label: {
            Image(systemName: isAuthoringCollapsed ? "chevron.right" : "chevron.down")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(
                    width: DashboardLayoutTokens.minimumTouchTarget,
                    height: DashboardLayoutTokens.minimumTouchTarget
                )
        }
        .buttonStyle(.plain)
        .accessibilityLabel(
            isAuthoringCollapsed ? "Expand \(section.title) in editor" : "Collapse \(section.title) in editor"
        )
    }

    private var sectionTitleButton: some View {
        Button {
            try? controller.session.select(.section(section.id))
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Text(section.title.uppercased())
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                Text("· \(widgetCount) \(widgetCount == 1 ? "widget" : "widgets")")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(.isHeader)
    }

    private var storedCollapsedButton: some View {
        Button {
            controller.setSectionStoredCollapsed(sectionID: section.id, collapsed: !section.collapsed)
        } label: {
            Label(
                section.collapsed ? "Starts Collapsed" : "Starts Expanded",
                systemImage: section.collapsed ? "eye.slash" : "eye"
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(
                section.collapsed ? ObserveColors.severityWarning : ObserveColors.textSecondary
            )
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Default collapsed state for \(section.title)")
        .accessibilityValue(section.collapsed ? "Collapsed by default" : "Expanded by default")
    }

    private var renameButton: some View {
        Button("Rename", action: onRequestRename)
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            .buttonStyle(.plain)
    }

    private var deleteButton: some View {
        Button {
            _ = controller.deleteSection(id: section.id)
        } label: {
            Text("Delete")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    deleteAvailability.isEnabled
                        ? ObserveColors.severityCritical
                        : ObserveColors.textMuted
                )
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.surfaceCard)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!deleteAvailability.isEnabled)
        .accessibilityHint(deleteAvailability.disabledReason ?? "")
    }

    @ViewBuilder
    private var sectionContextMenu: some View {
        Button("Rename Section", action: onRequestRename)
        Button {
            controller.setSectionStoredCollapsed(sectionID: section.id, collapsed: !section.collapsed)
        } label: {
            Label(
                section.collapsed ? "Start Expanded" : "Start Collapsed",
                systemImage: section.collapsed ? "eye" : "eye.slash"
            )
        }
        if sectionIndex > 0 {
            Button {
                _ = try? controller.session.stepSectionPosition(sectionID: section.id, delta: -1)
            } label: {
                Label("Move Section Up", systemImage: "arrow.up")
            }
        }
        if sectionIndex + 1 < sectionCount {
            Button {
                _ = try? controller.session.stepSectionPosition(sectionID: section.id, delta: 1)
            } label: {
                Label("Move Section Down", systemImage: "arrow.down")
            }
        }
        Divider()
        Button(role: .destructive) {
            _ = controller.deleteSection(id: section.id)
        } label: {
            Label("Delete Section", systemImage: "trash")
        }
        .disabled(!deleteAvailability.isEnabled)
    }

    @ViewBuilder
    private func newRowDropLine(at rowInsertionIndex: Int) -> some View {
        let target = DashboardDropTarget.newRow(
            sectionID: section.id,
            rowInsertionIndex: rowInsertionIndex
        )
        if controller.isDropTargetVisible(target) {
            DashboardEditHorizontalDropLineView(
                controller: controller,
                target: target,
                badgeText: "NEW ROW"
            )
        }
    }
}

/// Atomic section creation sheet validating unique section ID + non-empty title + initial widget
/// type before committing one transaction.
@MainActor
internal struct DashboardCreateSectionSheet: View {
    @Environment(\.dismiss) private var dismiss

    let session: DashboardEditSession

    @State private var title: String = ""
    @State private var sectionID: String = ""
    @State private var hasEditedIDManually: Bool = false
    @State private var initialWidgetType: DashboardWidgetType = .stat
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            Form {
                Section("Section") {
                    TextField("Title", text: $title)
                        .onChange(of: title) { _, newTitle in
                            if !hasEditedIDManually {
                                sectionID = session.suggestedSectionID(from: newTitle)
                            }
                        }

                    TextField("Section ID (e.g. checkout-health)", text: $sectionID)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onChange(of: sectionID) { _, newValue in
                            let suggested = session.suggestedSectionID(from: title)
                            if !newValue.isEmpty, newValue != suggested {
                                hasEditedIDManually = true
                            }
                        }
                }

                Section("Initial Widget") {
                    Picker("Widget type", selection: $initialWidgetType) {
                        ForEach(
                            DashboardWidgetPaletteCatalog.allItems.filter {
                                session.addPaletteWidgetAvailability($0.widgetType).isEnabled
                            }
                        ) { item in
                            Label(item.title, systemImage: item.systemImage)
                                .tag(item.widgetType)
                        }
                    }
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .foregroundStyle(ObserveColors.severityCritical)
                            .font(ObserveTypography.bodySecondary)
                    }
                }
            }
            .navigationTitle("New Section")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") {
                        do {
                            let resolvedID =
                                sectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                ? session.suggestedSectionID(from: title)
                                : sectionID
                            _ = try session.createSectionWithInitialWidget(
                                sectionID: resolvedID,
                                title: title,
                                initialWidgetType: initialWidgetType
                            )
                            dismiss()
                        } catch {
                            errorMessage = error.localizedDescription
                        }
                    }
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }
}

/// Sheet for renaming a section's display title and validated unique wire `id`.
@MainActor
internal struct DashboardRenameSectionSheet: View {
    @Environment(\.dismiss) private var dismiss

    let session: DashboardEditSession
    let section: DashboardSectionDraft

    @State private var title: String
    @State private var sectionID: String
    @State private var errorMessage: String?

    init(session: DashboardEditSession, section: DashboardSectionDraft) {
        self.session = session
        self.section = section
        self._title = State(initialValue: section.title)
        self._sectionID = State(initialValue: section.sectionID)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Section") {
                    TextField("Title", text: $title)
                    TextField("Section ID", text: $sectionID)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .foregroundStyle(ObserveColors.severityCritical)
                            .font(ObserveTypography.bodySecondary)
                    }
                }
            }
            .navigationTitle("Rename Section")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        do {
                            try session.renameSectionValidated(
                                id: section.id,
                                title: title,
                                sectionID: sectionID
                            )
                            dismiss()
                        } catch {
                            errorMessage = error.localizedDescription
                        }
                    }
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }
}
