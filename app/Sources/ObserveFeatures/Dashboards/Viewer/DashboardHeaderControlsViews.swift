// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Wrapping bar of template variable pickers showing explicit/discovered candidates, selected/default
/// state, and disabled explanatory empty states when no values exist.
@MainActor
internal struct DashboardVariablePickersBar: View {
    let variables: [DashboardVariablePickerPresentation]
    let onSelect: @MainActor (String, String?) -> Void

    var body: some View {
        DashboardFlowLayout(horizontalSpacing: ObserveSpacing.sm, verticalSpacing: ObserveSpacing.sm) {
            ForEach(variables) { variable in
                if variable.isEnabled {
                    enabledPicker(variable)
                } else {
                    disabledPicker(variable)
                }
            }
        }
    }

    private func enabledPicker(_ variable: DashboardVariablePickerPresentation) -> some View {
        Menu {
            ForEach(variable.candidates, id: \.self) { candidate in
                Button {
                    onSelect(variable.name, candidate)
                } label: {
                    candidateRow(variable: variable, candidate: candidate)
                }
            }

            if variable.canResetToDefault, let defaultValue = variable.defaultValue {
                Divider()
                Button("Reset to default (\(defaultValue))") {
                    onSelect(variable.name, nil)
                }
            }
        } label: {
            enabledPickerLabel(variable)
        }
        .observeChipMenuStyle()
        .accessibilityLabel(variable.accessibilityLabel)
        .accessibilityValue(variable.accessibilityValue)
        .accessibilityHint(variable.accessibilityHint)
    }

    @ViewBuilder
    private func candidateRow(
        variable: DashboardVariablePickerPresentation,
        candidate: String
    ) -> some View {
        let label = variable.defaultValue == candidate ? "\(candidate) (default)" : candidate
        if variable.selectedValue == candidate {
            Label(label, systemImage: "checkmark")
        } else {
            Text(label)
        }
    }

    private func enabledPickerLabel(_ variable: DashboardVariablePickerPresentation) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(variable.name)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)

            Text(variable.displayValue)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)

            Image(systemName: "chevron.up.chevron.down")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
        .background(variable.isOverridden ? ObserveColors.accentSurface : ObserveColors.surfaceControl)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    variable.isOverridden ? ObserveColors.accentBorder : ObserveColors.borderDefault,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private func disabledPicker(_ variable: DashboardVariablePickerPresentation) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.circle")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(variable.name)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)

            Text(variable.displayValue)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textTertiary)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .opacity(0.85)
        .disabled(true)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(variable.accessibilityLabel)
        .accessibilityValue(variable.accessibilityValue)
        .accessibilityHint(variable.accessibilityHint)
        .accessibilityAddTraits(.isButton)
    }
}

/// Non-destructive inline board-level refresh error banner keeping the loaded board visible.
@MainActor
internal struct DashboardInlineRefreshErrorBanner: View {
    let presentation: ObserveFailurePresentation
    let isDocumentRefreshError: Bool
    let onRetry: () -> Void
    let onReenroll: () -> Void

    init(
        error: ObserveError,
        serverURL: URL?,
        isDocumentRefreshError: Bool,
        onRetry: @escaping () -> Void,
        onReenroll: @escaping () -> Void
    ) {
        self.presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: .authenticatedRequest
        )
        self.isDocumentRefreshError = isDocumentRefreshError
        self.onRetry = onRetry
        self.onReenroll = onReenroll
    }

    var body: some View {
        let severity: ObserveSeverity = presentation.requiresReenrollment ? .critical : .warning
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            Image(
                systemName: presentation.requiresReenrollment
                    ? "exclamationmark.shield.fill"
                    : "exclamationmark.triangle.fill"
            )
            .font(ObserveTypography.bodySemibold)
            .foregroundStyle(severity.color)
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(presentation.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)

                Text(subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Spacer(minLength: ObserveSpacing.xs)

            actionButton
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(severity.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder
    private var actionButton: some View {
        if presentation.requiresReenrollment {
            Button("Re-enrol", action: onReenroll)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textOnAccent)
                .padding(.horizontal, ObserveSpacing.md)
                .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                .background(ObserveColors.accent)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                .buttonStyle(.plain)
        } else if presentation.offersRetry {
            Button("Retry", action: onRetry)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.md)
                .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                .contentShape(Rectangle())
                .buttonStyle(.plain)
        }
    }

    private var subtitle: String {
        if isDocumentRefreshError {
            return "Showing last loaded dashboard definition."
        }
        return "Showing last loaded board data. Some widgets failed to refresh."
    }
}
