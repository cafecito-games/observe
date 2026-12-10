// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Editable and removable canonical predicate chip for the Logs filter rail.
///
/// Tapping the predicate text opens the prefilled Composer for editing, while tapping the visible
/// trailing remove button removes the predicate immediately without truncating the remove control.
/// VoiceOver exposes distinct semantic Edit and Remove controls.
@MainActor
internal struct LogPredicateChipView: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast

    let predicate: LogPredicate
    let onEdit: () -> Void
    let onRemove: () -> Void

    private var borderWidth: CGFloat {
        ObserveFilterMetrics.borderWidth(for: colorSchemeContrast)
    }

    private var textColor: Color {
        if predicate.operator == .isNot {
            return ObserveSeverity.warning.color
        }
        return colorSchemeContrast == .increased ? ObserveColors.textPrimary : ObserveColors.textSecondary
    }

    private var secondaryColor: Color {
        if predicate.operator == .isNot {
            return ObserveSeverity.warning.color
        }
        return colorSchemeContrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted
    }

    private var backgroundColor: Color {
        if predicate.operator == .isNot {
            return ObserveSeverity.warning.surfaceColor
        }
        return ObserveColors.surfaceCard
    }

    private var borderColor: Color {
        if predicate.operator == .isNot {
            return colorSchemeContrast == .increased
                ? ObserveSeverity.warning.color
                : ObserveSeverity.warning.borderColor
        }
        return ObserveColors.borderStrong
    }

    var body: some View {
        HStack(spacing: 0) {
            Button(action: onEdit) {
                Text(predicate.displayText)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(textColor)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: true)
                    .padding(.leading, ObserveFilterMetrics.chipHorizontalPadding)
                    .padding(.trailing, ObserveSpacing.xs)
                    .padding(.vertical, ObserveFilterMetrics.chipVerticalPadding)
                    .frame(minHeight: ObserveFilterMetrics.minimumTouchTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Edit filter \(predicate.accessibilityDescription)")
            .accessibilityHint("Opens filter editor for \(predicate.field.accessibleName)")
            .accessibilityAction(named: "Remove filter") {
                onRemove()
            }

            Rectangle()
                .fill(borderColor.opacity(0.6))
                .frame(width: 1, height: 14)
                .accessibilityHidden(true)

            Button(action: onRemove) {
                Image(systemName: "xmark")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(secondaryColor)
                    .padding(.leading, ObserveSpacing.xs)
                    .padding(.trailing, ObserveFilterMetrics.chipHorizontalPadding)
                    .frame(
                        minWidth: 34,
                        minHeight: ObserveFilterMetrics.minimumTouchTarget
                    )
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .fixedSize()
            .accessibilityLabel("Remove filter \(predicate.accessibilityDescription)")
        }
        .background(backgroundColor)
        .overlay(
            Capsule()
                .stroke(borderColor, lineWidth: borderWidth)
        )
        .clipShape(Capsule())
        .frame(minHeight: ObserveFilterMetrics.minimumTouchTarget)
    }
}
