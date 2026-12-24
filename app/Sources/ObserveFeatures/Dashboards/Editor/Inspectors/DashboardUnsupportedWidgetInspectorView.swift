// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Opaque read-only summary data for an unrecognized forward-compatible widget type.
public struct DashboardUnsupportedWidgetSummary: Sendable, Hashable {
    public let widgetID: UUID
    public let rawType: String
    public let title: String?
    public let resolvedSpan: Int?
    public let rawFieldCount: Int
    public let preservedFieldKeys: [String]

    public init(widget: DashboardWidgetDraft, resolvedSpan: Int?) {
        self.widgetID = widget.id
        self.rawType = widget.rawType
        self.title = widget.title
        self.resolvedSpan = resolvedSpan
        self.rawFieldCount = widget.rawObject.count
        self.preservedFieldKeys = widget.unknownFields.keys.sorted()
    }
}

/// Non-configurable inspector for unsupported future widget types.
///
/// Displays type, title, resolved width, and raw-field count along with structural actions
/// (`move`, `duplicate`, `delete`). Exposes zero editable configuration controls and never coerces
/// the widget into a known version-1 type.
@MainActor
public struct DashboardUnsupportedWidgetInspectorView: View {
    public let summary: DashboardUnsupportedWidgetSummary
    public let canDelete: Bool
    public let onMove: (() -> Void)?
    public let onDuplicate: (() -> Void)?
    public let onDelete: (() -> Void)?

    public init(
        summary: DashboardUnsupportedWidgetSummary,
        canDelete: Bool = true,
        onMove: (() -> Void)? = nil,
        onDuplicate: (() -> Void)? = nil,
        onDelete: (() -> Void)? = nil
    ) {
        self.summary = summary
        self.canDelete = canDelete
        self.onMove = onMove
        self.onDuplicate = onDuplicate
        self.onDelete = onDelete
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            DashboardInspectorSectionCard(
                title: "Unsupported Widget",
                subtitle: "Authored by a newer client or schema version. Raw configuration is preserved verbatim."
            ) {
                summaryRow(label: "Type", value: summary.rawType, isCode: true)
                summaryRow(
                    label: "Title",
                    value: summary.title?.isEmpty == false ? (summary.title ?? "") : "Untitled",
                    isCode: false
                )
                summaryRow(
                    label: "Width",
                    value: summary.resolvedSpan.map { "\($0) of \(DashboardDocument.rowColumns) columns" } ?? "Auto",
                    isCode: true
                )
                summaryRow(
                    label: "Raw Fields",
                    value: "\(summary.rawFieldCount) preserved key(s)",
                    isCode: true
                )

                Text(
                    "This version of Observe cannot edit '\(summary.rawType)' settings. "
                        + "You can move, duplicate, or delete it without losing its configuration."
                )
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, ObserveSpacing.xs)
            }

            DashboardInspectorSectionCard(title: "Structural Actions") {
                VStack(spacing: ObserveSpacing.xs) {
                    if let onMove {
                        Button {
                            onMove()
                        } label: {
                            Label("Move Widget", systemImage: "arrow.up.and.down.and.arrow.left.and.right")
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .accessibilityLabel("Move unsupported widget \(summary.rawType)")
                    }

                    if let onDuplicate {
                        Button {
                            onDuplicate()
                        } label: {
                            Label("Duplicate Widget", systemImage: "plus.square.on.square")
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .accessibilityLabel("Duplicate unsupported widget \(summary.rawType)")
                    }

                    if let onDelete {
                        Button(role: .destructive) {
                            onDelete()
                        } label: {
                            Label("Delete Widget", systemImage: "trash")
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .disabled(!canDelete)
                        .accessibilityLabel("Delete unsupported widget \(summary.rawType)")
                    }
                }
            }
        }
    }

    private func summaryRow(label: String, value: String, isCode: Bool) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer(minLength: ObserveSpacing.sm)
            Text(value)
                .font(isCode ? ObserveTypography.code : ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.trailing)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(label): \(value)")
    }
}
