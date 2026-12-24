// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Contextual menu for an editable widget tile providing drag-free parity for duplicating,
/// reordering, moving to a new row, stepping column width, changing row height, and deleting.
@MainActor
internal struct DashboardEditWidgetContextMenu: View {
    let controller: DashboardCanvasEditController
    let widget: DashboardWidgetDraft
    let rowID: UUID
    let rowHeight: DashboardRowHeight
    let widgetIndex: Int
    let rowWidgetCount: Int
    let isGeometryEditable: Bool
    let deleteAvailability: DashboardStructuralActionAvailability

    private var duplicateAvailability: DashboardStructuralActionAvailability {
        controller.session.duplicateWidgetAvailability(id: widget.id)
    }

    private var moveToNewRowAvailability: DashboardStructuralActionAvailability {
        controller.session.moveWidgetToNewRowAvailability(id: widget.id)
    }

    var body: some View {
        Button {
            _ = controller.duplicateWidget(id: widget.id)
        } label: {
            Label("Duplicate", systemImage: "plus.square.on.square")
        }
        .disabled(!duplicateAvailability.isEnabled)

        if widgetIndex > 0 {
            Button {
                _ = try? controller.session.stepWidgetPositionInRow(id: widget.id, delta: -1)
            } label: {
                Label("Move Before", systemImage: "arrow.left")
            }
        }

        if widgetIndex + 1 < rowWidgetCount {
            Button {
                _ = try? controller.session.stepWidgetPositionInRow(id: widget.id, delta: 1)
            } label: {
                Label("Move After", systemImage: "arrow.right")
            }
        }

        if rowWidgetCount > 1 {
            Button {
                _ = try? controller.session.moveWidgetToNewRowBelow(id: widget.id)
            } label: {
                Label("Move to New Row", systemImage: "arrow.down.to.line")
            }
            .disabled(!moveToNewRowAvailability.isEnabled)
        }

        if isGeometryEditable && widget.isConfigurable && rowWidgetCount > 1 {
            Divider()
            resizeButtons
        }

        Divider()
        Menu("Row Height") {
            ForEach(DashboardRowHeight.allCases, id: \.self) { height in
                Button {
                    controller.setRowHeight(rowID: rowID, height: height)
                } label: {
                    if rowHeight == height {
                        Label(height.rawValue.capitalized, systemImage: "checkmark")
                    } else {
                        Text(height.rawValue.capitalized)
                    }
                }
            }
        }

        Divider()
        Button(role: .destructive) {
            _ = controller.deleteWidget(id: widget.id)
        } label: {
            Label("Delete Widget", systemImage: "trash")
        }
        .disabled(!deleteAvailability.isEnabled)
    }

    @ViewBuilder
    private var resizeButtons: some View {
        if widgetIndex + 1 < rowWidgetCount {
            Button {
                _ = controller.stepDivider(rowID: rowID, dividerIndex: widgetIndex, deltaColumns: 1)
            } label: {
                Label("Widen (+1 column)", systemImage: "arrow.left.and.right")
            }
            Button {
                _ = controller.stepDivider(rowID: rowID, dividerIndex: widgetIndex, deltaColumns: -1)
            } label: {
                Label("Narrow (-1 column)", systemImage: "arrow.right.and.left")
            }
        } else if widgetIndex > 0 {
            Button {
                _ = controller.stepDivider(
                    rowID: rowID,
                    dividerIndex: widgetIndex - 1,
                    deltaColumns: -1
                )
            } label: {
                Label("Widen (+1 column)", systemImage: "arrow.left.and.right")
            }
            Button {
                _ = controller.stepDivider(
                    rowID: rowID,
                    dividerIndex: widgetIndex - 1,
                    deltaColumns: 1
                )
            } label: {
                Label("Narrow (-1 column)", systemImage: "arrow.right.and.left")
            }
        }
    }
}

/// Default lightweight edit-mode widget preview summary used when no live Stage 3 preview
/// closure is injected.
@MainActor
public struct DashboardEditDefaultWidgetPreviewView: View {
    public let widget: DashboardWidgetDraft

    public init(widget: DashboardWidgetDraft) {
        self.widget = widget
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if let knownType = widget.kind.knownType {
                let item = DashboardWidgetPaletteCatalog.item(for: knownType)
                Label(item.title, systemImage: item.systemImage)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            if widget.kind == .known(.note) {
                let document = DashboardNoteMarkdownParser.parse(widget.markdown)
                if document.isEmpty {
                    Text("Empty note")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(2)
                } else {
                    Text(document.accessibilitySummary)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(4)
                }
            } else if let query = widget.query {
                Text("query: \(query)")
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.severityHealthy)
            } else if let formula = widget.formula {
                Text("= \(formula)")
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.severityHealthy)
            } else if let metric = widget.metric {
                Text(metric)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Spacer(minLength: 0)
        }
    }
}
