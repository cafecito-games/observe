// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Interactive iPad dashboard edit canvas rendering sections, 12-column rows, restrained-visual
/// 44pt-hit-target resize dividers, line-only drop targets, row-height controls, atomic section
/// creation/rename sheets, and hardware keyboard shortcuts.
@MainActor
public struct DashboardEditCanvasView<WidgetPreview: View>: View {
    @Environment(\.scenePhase) private var scenePhase

    public let controller: DashboardCanvasEditController
    private let widgetPreview: (DashboardWidgetDraft) -> WidgetPreview

    @State private var isCreateSectionPresented = false
    @State private var renamingSection: DashboardSectionDraft?
    @State private var canvasViewportHeight: CGFloat = 0
    @State private var autoScrollAnchorIndex: Int = 0

    public init(
        controller: DashboardCanvasEditController,
        @ViewBuilder widgetPreview: @escaping (DashboardWidgetDraft) -> WidgetPreview
    ) {
        self.controller = controller
        self.widgetPreview = widgetPreview
    }

    public var body: some View {
        ScrollViewReader { scrollProxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: DashboardLayoutTokens.sectionSpacing) {
                    if let notice = controller.lastActionNotice {
                        actionNoticeBanner(notice)
                    }

                    ForEach(Array(controller.session.draft.sections.enumerated()), id: \.element.id) { pair in
                        let sectionIndex = pair.offset
                        let section = pair.element
                        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                            sectionDropLine(at: sectionIndex)

                            DashboardEditSectionView(
                                controller: controller,
                                section: section,
                                sectionIndex: sectionIndex,
                                sectionCount: controller.session.draft.sections.count,
                                onRequestRename: { renamingSection = section },
                                widgetPreview: widgetPreview
                            )
                            .id(section.id)
                        }
                    }

                    sectionDropLine(at: controller.session.draft.sections.count)
                    addSectionButton
                }
                .padding(ObserveSpacing.lg)
            }
            .background(ObserveColors.backgroundPrimary)
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.height
            } action: { newHeight in
                canvasViewportHeight = newHeight
            }
            .onDrop(
                of: [.json],
                delegate: DashboardDragAutoScrollDropDelegate(
                    controller: controller,
                    viewportHeight: canvasViewportHeight
                )
            )
            .simultaneousGesture(
                TapGesture().onEnded {
                    if controller.activeDragPayload != nil {
                        controller.cancelActiveDrag()
                    }
                }
            )
            .onChange(of: scenePhase) { _, newPhase in
                controller.handleScenePhaseChange(newPhase)
            }
            .task(id: controller.activeAutoScroll) {
                await runSpringLoadedAutoScroll(
                    direction: controller.activeAutoScroll,
                    proxy: scrollProxy
                )
            }
            .dashboardCanvasKeyboardShortcuts(controller: controller)
            .sheet(isPresented: $isCreateSectionPresented) {
                DashboardCreateSectionSheet(session: controller.session)
            }
            .sheet(item: $renamingSection) { section in
                DashboardRenameSectionSheet(session: controller.session, section: section)
            }
        }
    }

    private func runSpringLoadedAutoScroll(
        direction: DashboardDragAutoScrollDirection,
        proxy: ScrollViewProxy
    ) async {
        let anchorIDs = controller.session.draft.sections.flatMap { section in
            [section.id] + section.rows.map(\.id)
        }
        guard !anchorIDs.isEmpty else { return }

        let step: Int
        let intensity: Double
        let anchor: UnitPoint
        switch direction {
        case .none:
            return
        case .up(let level):
            step = -1
            intensity = level
            anchor = .top
        case .down(let level):
            step = 1
            intensity = level
            anchor = .bottom
        }

        let clampedStart = min(max(0, autoScrollAnchorIndex), anchorIDs.count - 1)
        var currentIndex = clampedStart
        let delayMilliseconds = UInt64(max(80, 260 - Int(intensity * 160)))

        while !Task.isCancelled && controller.activeAutoScroll == direction {
            let nextIndex = min(max(0, currentIndex + step), anchorIDs.count - 1)
            autoScrollAnchorIndex = nextIndex
            withAnimation(.easeOut(duration: 0.16)) {
                proxy.scrollTo(anchorIDs[nextIndex], anchor: anchor)
            }
            if nextIndex == currentIndex { break }
            currentIndex = nextIndex
            try? await Task.sleep(for: .milliseconds(delayMilliseconds))
        }
    }

    @ViewBuilder
    private func sectionDropLine(at insertionIndex: Int) -> some View {
        let target = DashboardDropTarget.sectionReorder(sectionInsertionIndex: insertionIndex)
        if controller.isDropTargetVisible(target) {
            DashboardEditHorizontalDropLineView(
                controller: controller,
                target: target,
                badgeText: "MOVE SECTION"
            )
        }
    }

    private var addSectionButton: some View {
        Button {
            isCreateSectionPresented = true
        } label: {
            Label("Add Section", systemImage: "plus.rectangle.on.folder")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.sm)
                .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                .background(ObserveColors.surfaceCard)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("dashboard-edit-add-section")
    }

    private func actionNoticeBanner(_ message: String) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "info.circle")
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)
            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: ObserveSpacing.xs)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}

extension DashboardEditCanvasView where WidgetPreview == DashboardEditDefaultWidgetPreviewView {
    public init(controller: DashboardCanvasEditController) {
        self.init(controller: controller) { widget in
            DashboardEditDefaultWidgetPreviewView(widget: widget)
        }
    }
}

extension View {
    /// Attaches hardware keyboard commands providing drag-free parity for canvas resizing,
    /// reordering, moving to a new row, duplicating, deleting, and changing row heights.
    @MainActor
    public func dashboardCanvasKeyboardShortcuts(
        controller: DashboardCanvasEditController
    ) -> some View {
        background(
            Group {
                Button("") { _ = controller.handleKeyboardCommand(.shrinkLeadingOrSelectedWidget) }
                    .keyboardShortcut("[", modifiers: [.command])
                Button("") { _ = controller.handleKeyboardCommand(.widenLeadingOrSelectedWidget) }
                    .keyboardShortcut("]", modifiers: [.command])
                Button("") { _ = controller.handleKeyboardCommand(.moveSelectedWidgetBefore) }
                    .keyboardShortcut(.leftArrow, modifiers: [.option])
                Button("") { _ = controller.handleKeyboardCommand(.moveSelectedWidgetAfter) }
                    .keyboardShortcut(.rightArrow, modifiers: [.option])
                Button("") { _ = controller.handleKeyboardCommand(.moveSelectedWidgetToNewRow) }
                    .keyboardShortcut(.downArrow, modifiers: [.option, .shift])
                Button("") { _ = controller.handleKeyboardCommand(.duplicateSelectedWidget) }
                    .keyboardShortcut("d", modifiers: [.command])
                Button("") { _ = controller.handleKeyboardCommand(.deleteSelectedEntity) }
                    .keyboardShortcut(.delete, modifiers: [.command])
                Button("") { _ = controller.handleKeyboardCommand(.setSelectedRowHeight(.compact)) }
                    .keyboardShortcut("1", modifiers: [.command, .option])
                Button("") { _ = controller.handleKeyboardCommand(.setSelectedRowHeight(.medium)) }
                    .keyboardShortcut("2", modifiers: [.command, .option])
                Button("") { _ = controller.handleKeyboardCommand(.setSelectedRowHeight(.tall)) }
                    .keyboardShortcut("3", modifiers: [.command, .option])
                Button("") {
                    controller.cancelActiveDrag()
                    controller.cancelDividerResize()
                }
                .keyboardShortcut(.escape, modifiers: [])
            }
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
        )
    }
}
