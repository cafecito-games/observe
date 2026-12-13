// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Edit-mode wrapper around a dashboard widget tile providing selection affordance, drag-to-move,
/// `"Needs configuration"` and opaque unsupported-widget states, contextual menu actions, and
/// VoiceOver action parity.
@MainActor
public struct DashboardEditWidgetTileView<PreviewContent: View>: View {
    public let controller: DashboardCanvasEditController
    public let widget: DashboardWidgetDraft
    public let rowID: UUID
    public let rowHeight: DashboardRowHeight
    public let widgetIndex: Int
    public let rowWidgetCount: Int
    public let effectiveSpan: Int
    public let isGeometryEditable: Bool
    private let previewContent: (DashboardWidgetDraft) -> PreviewContent

    public init(
        controller: DashboardCanvasEditController,
        widget: DashboardWidgetDraft,
        rowID: UUID,
        rowHeight: DashboardRowHeight,
        widgetIndex: Int,
        rowWidgetCount: Int,
        effectiveSpan: Int,
        isGeometryEditable: Bool,
        @ViewBuilder previewContent: @escaping (DashboardWidgetDraft) -> PreviewContent
    ) {
        self.controller = controller
        self.widget = widget
        self.rowID = rowID
        self.rowHeight = rowHeight
        self.widgetIndex = widgetIndex
        self.rowWidgetCount = rowWidgetCount
        self.effectiveSpan = effectiveSpan
        self.isGeometryEditable = isGeometryEditable
        self.previewContent = previewContent
    }

    private var isSelected: Bool {
        controller.session.selection == .widget(widget.id)
    }

    private var displayTitle: String {
        DashboardWidgetPaletteCatalog.displayTitle(for: widget)
    }

    private var readiness: DashboardWidgetConfigurationReadiness {
        DashboardWidgetConfigurationReadiness.evaluate(widget, boardProject: controller.session.draft.project)
    }

    private var duplicateAvailability: DashboardStructuralActionAvailability {
        controller.session.duplicateWidgetAvailability(id: widget.id)
    }

    private var deleteAvailability: DashboardStructuralActionAvailability {
        controller.session.deleteWidgetAvailability(id: widget.id)
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            tileHeader
            tileBody
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(
                    isSelected ? ObserveColors.accent : ObserveColors.borderDefault,
                    lineWidth: isSelected ? 2 : 1
                )
        )
        .shadow(
            color: isSelected ? ObserveColors.accent.opacity(0.16) : .clear,
            radius: isSelected ? 6 : 0
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .contentShape(Rectangle())
        .onTapGesture {
            try? controller.session.select(.widget(widget.id))
        }
        .contextMenu {
            DashboardEditWidgetContextMenu(
                controller: controller,
                widget: widget,
                rowID: rowID,
                rowHeight: rowHeight,
                widgetIndex: widgetIndex,
                rowWidgetCount: rowWidgetCount,
                isGeometryEditable: isGeometryEditable,
                deleteAvailability: deleteAvailability
            )
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityLabelText)
        .accessibilityValue(accessibilityValueText)
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
        .accessibilityAction(named: "Select widget") {
            try? controller.session.select(.widget(widget.id))
        }
        .accessibilityAction(named: "Duplicate widget") {
            _ = controller.duplicateWidget(id: widget.id)
        }
        .accessibilityAction(named: "Move before previous widget") {
            _ = try? controller.session.stepWidgetPositionInRow(id: widget.id, delta: -1)
        }
        .accessibilityAction(named: "Move after next widget") {
            _ = try? controller.session.stepWidgetPositionInRow(id: widget.id, delta: 1)
        }
        .accessibilityAction(named: "Move to new row") {
            _ = try? controller.session.moveWidgetToNewRowBelow(id: widget.id)
        }
        .accessibilityAction(named: "Delete widget") {
            _ = controller.deleteWidget(id: widget.id)
        }
        .accessibilityIdentifier("dashboard-edit-widget-\(widget.id.uuidString)")
    }
}

extension DashboardEditWidgetTileView {
    private var tileHeader: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.xs) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(displayTitle)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)

                Text("\(effectiveSpan)/\(DashboardRowLayoutEngine.totalColumns) cols")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if readiness.needsConfiguration {
                statusBadge(
                    label: "Needs configuration",
                    systemImage: "wrench.and.screwdriver",
                    severity: .warning
                )
            } else if widget.isUnsupported {
                statusBadge(
                    label: "Unsupported",
                    systemImage: "square.dashed",
                    severity: .neutral
                )
            }

            dragGrip
            duplicateButton
            deleteButton
        }
    }

    private var dragGrip: some View {
        Image(systemName: "line.3.horizontal")
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.textSecondary)
            .frame(width: 30, height: 30)
            .background(ObserveColors.surfaceControl)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            .draggable(DashboardEditDragPayload.widget(widget.id)) {
                dragGhostView
                    .onAppear {
                        _ = controller.beginDrag(.widget(widget.id))
                    }
            }
            .accessibilityLabel("Drag \(displayTitle)")
    }

    private var duplicateButton: some View {
        Button {
            _ = controller.duplicateWidget(id: widget.id)
        } label: {
            Image(systemName: "plus.square.on.square")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    duplicateAvailability.isEnabled
                        ? ObserveColors.textSecondary : ObserveColors.textMuted
                )
                .frame(width: 30, height: 30)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!duplicateAvailability.isEnabled)
        .accessibilityLabel("Duplicate \(displayTitle)")
        .accessibilityHint(duplicateAvailability.disabledReason ?? "")
    }

    private var deleteButton: some View {
        Button {
            _ = controller.deleteWidget(id: widget.id)
        } label: {
            Image(systemName: "xmark")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    deleteAvailability.isEnabled
                        ? ObserveColors.severityCritical
                        : ObserveColors.textMuted
                )
                .frame(width: 30, height: 30)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!deleteAvailability.isEnabled)
        .accessibilityLabel("Delete \(displayTitle)")
        .accessibilityHint(deleteAvailability.disabledReason ?? "")
    }

    @ViewBuilder
    private var tileBody: some View {
        switch readiness {
        case .ready:
            previewContent(widget)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)

        case .needsConfiguration(let reasons):
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Label("Needs configuration", systemImage: "exclamationmark.triangle")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.severityWarning)

                if let reason = reasons.first {
                    Text(reason)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .padding(ObserveSpacing.sm)
            .background(ObserveColors.severityWarningSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

        case .unsupported(let rawType):
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Label("Unsupported widget", systemImage: "square.dashed")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textSecondary)

                Text(
                    "Widget type '\(rawType)' is preserved as raw data. You can move, duplicate, "
                        + "or delete it."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textMuted)
                .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func statusBadge(
        label: String,
        systemImage: String,
        severity: ObserveSeverity
    ) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: systemImage)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(severity == .neutral ? ObserveColors.textSecondary : severity.color)
            Text(label)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(severity == .neutral ? ObserveColors.textSecondary : severity.color)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(severity == .neutral ? ObserveColors.surfaceControl : severity.surfaceColor)
        .overlay(
            Capsule()
                .stroke(
                    severity == .neutral ? ObserveColors.borderDefault : severity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
    }

    private var dragGhostView: some View {
        HStack(spacing: ObserveSpacing.sm) {
            if let knownType = widget.kind.knownType {
                Image(systemName: DashboardWidgetPaletteCatalog.item(for: knownType).systemImage)
                    .foregroundStyle(ObserveColors.accentText)
            } else {
                Image(systemName: "square.dashed")
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            Text(displayTitle)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.accentBorder, lineWidth: 1.5)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private var accessibilityLabelText: String {
        let unit = effectiveSpan == 1 ? "column" : "columns"
        return "\(displayTitle), \(effectiveSpan) \(unit)"
    }

    private var accessibilityValueText: String {
        switch readiness {
        case .ready:
            return isSelected ? "Selected" : ""
        case .needsConfiguration(let reasons):
            return "Needs configuration. \(reasons.first ?? "")"
        case .unsupported(let rawType):
            return "Unsupported widget type \(rawType)"
        }
    }
}
