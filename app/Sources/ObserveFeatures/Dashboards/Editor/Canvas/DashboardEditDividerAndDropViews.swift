// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Interactive divider between two adjacent widgets with a restrained 3pt visible handle inside a
/// >= 44pt touch hit target, whole-column drag preview, VoiceOver adjustable actions, and context menu.
@MainActor
public struct DashboardEditDividerView: View {
    public let controller: DashboardCanvasEditController
    public let rowID: UUID
    public let dividerIndex: Int
    public let leftWidget: DashboardWidgetDraft
    public let rightWidget: DashboardWidgetDraft
    public let leftWidth: Int
    public let rightWidth: Int
    public let columnWidth: CGFloat
    public let columnSpacing: CGFloat
    public let layoutDirection: LayoutDirection

    @GestureState private var isGestureActive = false
    @State private var isDragging = false

    private var leftTitle: String {
        DashboardWidgetPaletteCatalog.displayTitle(for: leftWidget)
    }

    private var rightTitle: String {
        DashboardWidgetPaletteCatalog.displayTitle(for: rightWidget)
    }

    private var widthAnnouncement: String {
        DashboardRowLayoutEngine.dividerAnnouncement(
            leftTitle: leftTitle,
            leftColumns: leftWidth,
            rightTitle: rightTitle,
            rightColumns: rightWidth
        )
    }

    public var body: some View {
        ZStack {
            Color.clear
            Capsule()
                .fill(isDragging ? ObserveColors.accent : ObserveColors.accentBorder)
                .frame(width: isDragging ? 4 : 3, height: 32)
        }
        .frame(
            minWidth: DashboardLayoutTokens.minimumTouchTarget,
            maxWidth: .infinity,
            minHeight: DashboardLayoutTokens.minimumTouchTarget,
            maxHeight: .infinity
        )
        .contentShape(Rectangle())
        .gesture(dividerDragGesture)
        .onChange(of: isGestureActive) { _, active in
            if !active && isDragging {
                isDragging = false
                controller.cancelDividerResize()
            }
        }
        .onDisappear {
            if isDragging {
                isDragging = false
                controller.cancelDividerResize()
            }
        }
        .contextMenu {
            Button {
                _ = controller.stepDivider(rowID: rowID, dividerIndex: dividerIndex, deltaColumns: 1)
            } label: {
                Label("Widen \(leftTitle) (+1 column)", systemImage: "arrow.right")
            }
            .disabled(rightWidth <= DashboardRowLayoutEngine.minimumWidgetSpan)

            Button {
                _ = controller.stepDivider(rowID: rowID, dividerIndex: dividerIndex, deltaColumns: -1)
            } label: {
                Label("Widen \(rightTitle) (+1 column)", systemImage: "arrow.left")
            }
            .disabled(leftWidth <= DashboardRowLayoutEngine.minimumWidgetSpan)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Resize divider between \(leftTitle) and \(rightTitle)")
        .accessibilityValue(widthAnnouncement)
        .accessibilityHint("Swipe up or down to transfer one column between adjacent widgets.")
        .accessibilityAdjustableAction { direction in
            switch direction {
            case .increment:
                _ = controller.stepDivider(rowID: rowID, dividerIndex: dividerIndex, deltaColumns: 1)
            case .decrement:
                _ = controller.stepDivider(rowID: rowID, dividerIndex: dividerIndex, deltaColumns: -1)
            @unknown default:
                break
            }
        }
        .accessibilityIdentifier("dashboard-divider-\(rowID.uuidString)-\(dividerIndex)")
    }

    private var dividerDragGesture: some Gesture {
        DragGesture(minimumDistance: 2)
            .updating($isGestureActive) { _, state, _ in
                state = true
            }
            .onChanged { value in
                if !isDragging {
                    isDragging = controller.beginDividerResize(
                        rowID: rowID,
                        dividerIndex: dividerIndex,
                        leftWidgetID: leftWidget.id,
                        rightWidgetID: rightWidget.id
                    )
                }
                if isDragging {
                    _ = controller.updateDividerResize(
                        translationX: value.translation.width,
                        columnWidth: columnWidth,
                        columnSpacing: columnSpacing,
                        layoutDirection: layoutDirection
                    )
                }
            }
            .onEnded { _ in
                isDragging = false
                _ = controller.endDividerResize()
            }
    }
}

/// Vertical insertion caret line rendered before/between/after widgets only when valid.
@MainActor
internal struct DashboardEditInsertionCaretView: View {
    let controller: DashboardCanvasEditController
    let target: DashboardDropTarget

    private var isHovered: Bool {
        controller.hoveredDropTarget == target
    }

    var body: some View {
        ZStack {
            Color.clear
            Capsule()
                .fill(isHovered ? ObserveColors.accent : ObserveColors.accent.opacity(0.65))
                .frame(width: isHovered ? 4 : 2.5)
                .padding(.vertical, ObserveSpacing.xs)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
        .dropDestination(for: DashboardEditDragPayload.self) { items, _ in
            guard let payload = items.first else { return false }
            return controller.performDrop(payload: payload, onto: target)
        } isTargeted: { targeted in
            controller.setHoveredDropTarget(targeted ? target : nil)
        }
        .accessibilityLabel("Insert widget into row")
    }
}

/// Full-width horizontal line drop target (`NEW ROW` or `MOVE SECTION`) rendered only when valid.
@MainActor
internal struct DashboardEditHorizontalDropLineView: View {
    let controller: DashboardCanvasEditController
    let target: DashboardDropTarget
    let badgeText: String

    private var isHovered: Bool {
        controller.hoveredDropTarget == target
    }

    var body: some View {
        ZStack(alignment: .trailing) {
            Capsule()
                .fill(isHovered ? ObserveColors.accent : ObserveColors.accent.opacity(0.65))
                .frame(height: isHovered ? 4 : 3)

            Text(badgeText)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textOnAccent)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xxs)
                .background(ObserveColors.accent)
                .clipShape(Capsule())
        }
        .frame(maxWidth: .infinity, minHeight: 28)
        .contentShape(Rectangle())
        .dropDestination(for: DashboardEditDragPayload.self) { items, _ in
            guard let payload = items.first else { return false }
            return controller.performDrop(payload: payload, onto: target)
        } isTargeted: { targeted in
            controller.setHoveredDropTarget(targeted ? target : nil)
        }
        .accessibilityLabel(badgeText)
    }
}
