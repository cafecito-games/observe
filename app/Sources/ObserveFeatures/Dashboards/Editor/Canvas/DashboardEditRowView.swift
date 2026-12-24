// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Renders one editable 12-column row with widgets, interactive resize dividers, line-only in-row
/// insertion carets, unsafe-legacy-row fail-closed notice, and compact/medium/tall row height controls.
@MainActor
internal struct DashboardEditRowView<WidgetPreview: View>: View {
    @Environment(\.layoutDirection) private var layoutDirection

    let controller: DashboardCanvasEditController
    let section: DashboardSectionDraft
    let row: DashboardRowDraft
    let rowIndex: Int
    let rowCount: Int
    let widgetPreview: (DashboardWidgetDraft) -> WidgetPreview

    @State private var measuredRowWidth: CGFloat = 0

    private var rowHealth: DashboardRowGeometryHealth {
        controller.session.rowGeometryHealth(forRowID: row.id)
    }

    private var resolvedWidths: [Int] {
        if let widths = controller.displayWidths(forRowID: row.id) {
            return widths
        }
        let fallback = max(1, DashboardRowLayoutEngine.totalColumns / max(1, row.widgets.count))
        return row.widgets.map { $0.span ?? fallback }
    }

    private var columnStarts: [Int] {
        var starts: [Int] = []
        var cursor = 0
        for width in resolvedWidths {
            starts.append(cursor)
            cursor += width
        }
        return starts
    }

    var body: some View {
        let minimumHeight = DashboardLayoutTokens.minimumHeight(for: row.height, mode: .viewer)
        let widths = resolvedWidths
        let starts = columnStarts
        let geometry = DashboardEditRowFrameGeometry(
            containerWidth: measuredRowWidth,
            columnCount: DashboardLayoutTokens.columnCount,
            columnSpacing: DashboardLayoutTokens.columnSpacing,
            layoutDirection: layoutDirection
        )

        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if case .invalid(let reason) = rowHealth {
                invalidRowBanner(reason: reason)
            }

            DashboardEditRowGridLayout(
                columnCount: DashboardLayoutTokens.columnCount,
                columnSpacing: DashboardLayoutTokens.columnSpacing,
                minimumRowHeight: minimumHeight,
                layoutDirection: layoutDirection
            ) {
                ForEach(Array(row.widgets.enumerated()), id: \.element.id) { pair in
                    let index = pair.offset
                    let widget = pair.element
                    let span = index < widths.count ? widths[index] : 1
                    let start = index < starts.count ? starts[index] : 0

                    DashboardEditWidgetTileView(
                        controller: controller,
                        widget: widget,
                        rowID: row.id,
                        rowHeight: row.height,
                        widgetIndex: index,
                        rowWidgetCount: row.widgets.count,
                        effectiveSpan: span,
                        isGeometryEditable: rowHealth.isValid,
                        previewContent: widgetPreview
                    )
                    .dashboardEditRowRole(.widget(columnStart: start, columnSpan: span))
                }

                if rowHealth.isValid, row.widgets.count > 1 {
                    ForEach(0..<(row.widgets.count - 1), id: \.self) { dividerIndex in
                        let leftWidget = row.widgets[dividerIndex]
                        let rightWidget = row.widgets[dividerIndex + 1]
                        if leftWidget.isConfigurable && rightWidget.isConfigurable {
                            let boundaryColumn = starts[dividerIndex] + widths[dividerIndex]
                            DashboardEditDividerView(
                                controller: controller,
                                rowID: row.id,
                                dividerIndex: dividerIndex,
                                leftWidget: leftWidget,
                                rightWidget: rightWidget,
                                leftWidth: widths[dividerIndex],
                                rightWidth: widths[dividerIndex + 1],
                                columnWidth: geometry.singleColumnWidth,
                                columnSpacing: DashboardLayoutTokens.columnSpacing,
                                layoutDirection: layoutDirection
                            )
                            .dashboardEditRowRole(.divider(afterColumn: boundaryColumn))
                        }
                    }
                }

                ForEach(0...row.widgets.count, id: \.self) { slotIndex in
                    let target = DashboardDropTarget.inRowWidgetSlot(
                        sectionID: section.id,
                        rowID: row.id,
                        insertionIndex: slotIndex
                    )
                    if controller.isDropTargetVisible(target) {
                        let boundaryColumn =
                            slotIndex < starts.count
                            ? starts[slotIndex]
                            : DashboardRowLayoutEngine.totalColumns
                        DashboardEditInsertionCaretView(controller: controller, target: target)
                            .dashboardEditRowRole(.insertionCaret(atColumn: boundaryColumn))
                    }
                }
            }
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.width
            } action: { newWidth in
                measuredRowWidth = newWidth
            }

            DashboardEditRowHeightControl(
                controller: controller,
                row: row,
                rowIndex: rowIndex,
                rowCount: rowCount
            )
        }
    }

    private func invalidRowBanner(reason: String) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.octagon")
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)
            Text(
                "Row \(rowIndex + 1) in '\(section.title)' cannot be resized safely (\(reason)). "
                    + "Correct spans via Paste YAML or server validation."
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textPrimary)
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .accessibilityIdentifier("dashboard-invalid-row-\(section.sectionID)-\(rowIndex)")
    }
}

/// Compact/medium/tall segmented control and matching contextual menu for one dashboard row.
@MainActor
public struct DashboardEditRowHeightControl: View {
    public let controller: DashboardCanvasEditController
    public let row: DashboardRowDraft
    public let rowIndex: Int
    public let rowCount: Int

    public init(
        controller: DashboardCanvasEditController,
        row: DashboardRowDraft,
        rowIndex: Int,
        rowCount: Int
    ) {
        self.controller = controller
        self.row = row
        self.rowIndex = rowIndex
        self.rowCount = rowCount
    }

    private var deleteAvailability: DashboardStructuralActionAvailability {
        controller.session.deleteRowAvailability(id: row.id)
    }

    public var body: some View {
        HStack(spacing: ObserveSpacing.sm) {
            rowDragGrip

            Text("ROW HEIGHT")
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textMuted)

            heightSegmentedControl

            Spacer(minLength: ObserveSpacing.xs)

            rowActionsMenu
        }
        .contentShape(Rectangle())
        .onTapGesture {
            try? controller.session.select(.row(row.id))
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dashboard-row-height-\(row.id.uuidString)")
    }

    private var rowDragGrip: some View {
        Image(systemName: "line.3.horizontal")
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textMuted)
            .frame(width: 24, height: 24)
            .draggable(DashboardEditDragPayload.row(row.id)) {
                Text("Row \(rowIndex + 1)")
                    .font(ObserveTypography.captionSemibold)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(ObserveColors.surfaceElevated)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                    .onAppear {
                        _ = controller.beginDrag(.row(row.id))
                    }
            }
            .accessibilityLabel("Drag row \(rowIndex + 1)")
    }

    private var heightSegmentedControl: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            ForEach(DashboardRowHeight.allCases, id: \.self) { height in
                let isActive = row.height == height
                Button {
                    controller.setRowHeight(rowID: row.id, height: height)
                } label: {
                    Text(height.rawValue)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(isActive ? ObserveColors.textPrimary : ObserveColors.textTertiary)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .padding(.vertical, ObserveSpacing.xs)
                        .background(isActive ? ObserveColors.surfaceSelected : Color.clear)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Row height \(height.rawValue)")
                .accessibilityAddTraits(isActive ? [.isSelected] : [])
            }
        }
        .padding(ObserveSpacing.xxs)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private var rowActionsMenu: some View {
        Menu {
            ForEach(DashboardRowHeight.allCases, id: \.self) { height in
                Button {
                    controller.setRowHeight(rowID: row.id, height: height)
                } label: {
                    if row.height == height {
                        Label(height.rawValue.capitalized, systemImage: "checkmark")
                    } else {
                        Text(height.rawValue.capitalized)
                    }
                }
            }
            Divider()
            if rowIndex > 0 {
                Button {
                    _ = try? controller.session.stepRowPositionInSection(rowID: row.id, delta: -1)
                } label: {
                    Label("Move Row Up", systemImage: "arrow.up")
                }
            }
            if rowIndex + 1 < rowCount {
                Button {
                    _ = try? controller.session.stepRowPositionInSection(rowID: row.id, delta: 1)
                } label: {
                    Label("Move Row Down", systemImage: "arrow.down")
                }
            }
            Divider()
            Button(role: .destructive) {
                _ = controller.deleteRow(id: row.id)
            } label: {
                Label("Delete Row", systemImage: "trash")
            }
            .disabled(!deleteAvailability.isEnabled)
        } label: {
            Image(systemName: "ellipsis.circle")
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(
                    width: DashboardLayoutTokens.minimumTouchTarget,
                    height: DashboardLayoutTokens.minimumTouchTarget
                )
        }
        .accessibilityLabel("Row \(rowIndex + 1) actions")
    }
}
