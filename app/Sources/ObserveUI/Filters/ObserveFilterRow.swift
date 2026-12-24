// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI

/// Reusable form/sheet row presentation for telemetry filter editors.
///
/// Displays a title with optional current value, helper subtitle, contextual count, and trailing
/// accessory (selection checkmark, disclosure chevron, or add icon). Adapts automatically to
/// accessibility Dynamic Type sizes by stacking metadata vertically so long text never overlaps
/// or clips controls.
///
/// Pass an `action` to render an interactive row button with keyboard focus styling and
/// fail-closed disabled/loading guards, or omit `action` to embed directly as a `NavigationLink`
/// label inside a standard SwiftUI `Form`.
@MainActor
public struct ObserveFilterRow: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @ScaledMetric(relativeTo: .body) private var checkmarkSize: CGFloat = ObserveFilterMetrics.checkmarkBadgeSize
    @FocusState private var isFocused: Bool

    public let title: String
    public let value: String?
    public let subtitle: String?
    public let countText: String?
    public let isValueMonospaced: Bool
    public let accessory: ObserveFilterRowAccessory
    public let isDisabled: Bool
    public let isLoading: Bool
    public let accessibilityLabel: String?
    public let accessibilityHint: String?

    private let action: (() -> Void)?

    public init(
        title: String,
        value: String? = nil,
        subtitle: String? = nil,
        countText: String? = nil,
        isValueMonospaced: Bool = false,
        accessory: ObserveFilterRowAccessory = .none,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        accessibilityLabel: String? = nil,
        accessibilityHint: String? = nil,
        action: (() -> Void)? = nil
    ) {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedTitle.isEmpty {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterRow requires a non-empty title.")
        }
        self.title = trimmedTitle
        self.value = Self.nonEmptyTrimmed(value)
        self.subtitle = Self.nonEmptyTrimmed(subtitle)
        self.countText = Self.nonEmptyTrimmed(countText)
        self.isValueMonospaced = isValueMonospaced
        self.accessory = accessory
        self.isDisabled = isDisabled
        self.isLoading = isLoading
        self.accessibilityLabel = Self.nonEmptyTrimmed(accessibilityLabel)
        self.accessibilityHint = Self.nonEmptyTrimmed(accessibilityHint)
        self.action = action
    }

    /// Whether the row satisfies fail-closed validation and will render.
    public var isRenderable: Bool {
        !title.isEmpty
    }

    /// Whether the row wraps its content in an interactive button.
    public var isInteractive: Bool {
        action != nil
    }

    /// Whether user interaction is currently blocked by disabled or loading state.
    public var isInteractionBlocked: Bool {
        isDisabled || isLoading
    }

    /// Whether the row exposes the `.isSelected` accessibility trait.
    public var isSelectedForAccessibility: Bool {
        if case .checkmark(let isSelected) = accessory {
            return isSelected
        }
        return false
    }

    /// Deterministic VoiceOver label for the row.
    public var resolvedAccessibilityLabel: String {
        accessibilityLabel ?? title
    }

    /// Deterministic VoiceOver value combining optional value, subtitle, count, and loading state.
    public var resolvedAccessibilityValue: String? {
        var parts: [String] = []
        if let value {
            parts.append(value)
        }
        if let subtitle {
            parts.append(subtitle)
        }
        if let countText {
            parts.append(countText)
        }
        if isLoading {
            parts.append("Loading")
        }
        return parts.isEmpty ? nil : parts.joined(separator: ", ")
    }

    /// Resolves foreground colors for the current disabled state and accessibility contrast setting.
    public func resolveStyle(contrast: ColorSchemeContrast) -> ObserveFilterRowStyle {
        if isDisabled {
            return ObserveFilterRowStyle(
                titleColor: ObserveColors.textMuted,
                valueColor: ObserveColors.textMuted,
                subtitleColor: ObserveColors.textMuted,
                countColor: ObserveColors.textMuted,
                accessoryColor: ObserveColors.textMuted
            )
        }

        let secondaryText = contrast == .increased ? ObserveColors.textPrimary : ObserveColors.textSecondary
        let mutedText = contrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted
        let accessoryColor: Color
        switch accessory {
        case .none:
            accessoryColor = mutedText
        case .checkmark(let isSelected):
            accessoryColor = isSelected ? ObserveColors.accent : mutedText
        case .disclosure:
            accessoryColor = mutedText
        case .add:
            accessoryColor = contrast == .increased ? ObserveColors.accent : ObserveColors.accentText
        }

        return ObserveFilterRowStyle(
            titleColor: ObserveColors.textPrimary,
            valueColor: secondaryText,
            subtitleColor: mutedText,
            countColor: mutedText,
            accessoryColor: accessoryColor
        )
    }

    public var body: some View {
        if isRenderable {
            if action != nil {
                Button(action: performAction) {
                    rowContent
                }
                .buttonStyle(.plain)
                .disabled(isInteractionBlocked)
                .focused($isFocused)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(resolvedAccessibilityLabel)
                .accessibilityAddTraits(resolvedInteractiveTraits)
                .modifier(FilterAccessibilityValueModifier(value: resolvedAccessibilityValue))
                .modifier(FilterAccessibilityHintModifier(hint: accessibilityHint))
            } else {
                rowContent
                    .disabled(isInteractionBlocked)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(resolvedAccessibilityLabel)
                    .accessibilityAddTraits(isSelectedForAccessibility ? [.isSelected] : [])
                    .modifier(FilterAccessibilityValueModifier(value: resolvedAccessibilityValue))
                    .modifier(FilterAccessibilityHintModifier(hint: accessibilityHint))
            }
        }
    }

    internal func performAction() {
        guard isRenderable, !isInteractionBlocked else {
            return
        }
        action?()
    }
}

extension ObserveFilterRow {
    private var resolvedInteractiveTraits: AccessibilityTraits {
        isSelectedForAccessibility ? [.isButton, .isSelected] : [.isButton]
    }

    @ViewBuilder
    private var rowContent: some View {
        let style = resolveStyle(contrast: colorSchemeContrast)

        Group {
            if dynamicTypeSize.isAccessibilitySize {
                accessibilityStackedLayout(style: style)
            } else {
                standardHorizontalLayout(style: style)
            }
        }
        .padding(.vertical, ObserveSpacing.xs)
        .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget, alignment: .leading)
        .contentShape(Rectangle())
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(
                    isFocused ? ObserveColors.accentText : Color.clear,
                    lineWidth: ObserveFilterMetrics.focusStrokeWidth
                )
        )
        .opacity(isDisabled ? ObserveFilterMetrics.disabledOpacity : 1)
    }

    private func standardHorizontalLayout(style: ObserveFilterRowStyle) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            copyStack(style: style)
                .frame(maxWidth: .infinity, alignment: .leading)

            HStack(spacing: ObserveSpacing.sm) {
                if let countText {
                    Text(countText)
                        .font(ObserveTypography.caption.monospacedDigit())
                        .foregroundStyle(style.countColor)
                        .fixedSize()
                }

                trailingIndicator(style: style)
            }
        }
    }

    private func accessibilityStackedLayout(style: ObserveFilterRowStyle) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text(title)
                    .font(ObserveTypography.body)
                    .foregroundStyle(style.titleColor)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)

                trailingIndicator(style: style)
            }

            if let value {
                Text(value)
                    .font(isValueMonospaced ? ObserveTypography.codeCompact : ObserveTypography.bodySecondary)
                    .foregroundStyle(style.valueColor)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let subtitle {
                Text(subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(style.subtitleColor)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let countText {
                Text(countText)
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(style.countColor)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func copyStack(style: ObserveFilterRowStyle) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(title)
                .font(ObserveTypography.body)
                .foregroundStyle(style.titleColor)
                .fixedSize(horizontal: false, vertical: true)

            if let value {
                Text(value)
                    .font(isValueMonospaced ? ObserveTypography.codeCompact : ObserveTypography.bodySecondary)
                    .foregroundStyle(style.valueColor)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let subtitle {
                Text(subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(style.subtitleColor)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder
    private func trailingIndicator(style: ObserveFilterRowStyle) -> some View {
        if isLoading {
            ProgressView()
                .controlSize(.small)
                .accessibilityHidden(true)
        } else {
            switch accessory {
            case .none:
                EmptyView()
            case .checkmark(let isSelected):
                checkmarkBadge(isSelected: isSelected)
                    .accessibilityHidden(true)
            case .disclosure:
                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(style.accessoryColor)
                    .accessibilityHidden(true)
            case .add:
                Image(systemName: "plus")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(style.accessoryColor)
                    .accessibilityHidden(true)
            }
        }
    }

    private func checkmarkBadge(isSelected: Bool) -> some View {
        let strokeWidth = ObserveFilterMetrics.borderWidth(for: colorSchemeContrast)
        return ZStack {
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .fill(isSelected ? ObserveColors.accent : ObserveColors.surfaceControl)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .stroke(
                            isSelected ? ObserveColors.accent : ObserveColors.borderStrong,
                            lineWidth: strokeWidth
                        )
                )

            if isSelected {
                Image(systemName: "checkmark")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textOnAccent)
            }
        }
        .frame(width: checkmarkSize, height: checkmarkSize)
    }

    private static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let value else {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}
