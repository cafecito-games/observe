// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI

/// Reusable interactive filter chip supporting toggle, removable, add-filter, and clear variants.
///
/// Initializers are fail-closed by construction:
/// - Removable chips cannot be created without a required removal action and a complete semantic
///   VoiceOver label (empty or bare `"x"` / `"remove"` labels trigger a debug assertion and do not
///   render a blank button).
/// - Empty chip titles trigger a debug assertion and never render a blank button.
/// - Disabled or loading chips suppress action invocation and expose explicit accessibility state.
@MainActor
public struct ObserveFilterChip: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @FocusState private var isFocused: Bool

    internal enum Kind: Sendable, Hashable {
        case toggle(isSelected: Bool, selectedTone: ObserveFilterChipTone)
        case removable(tone: ObserveFilterChipTone)
        case addFilter
        case clear(style: ObserveFilterClearStyle)
    }

    public let title: String
    public let isMonospaced: Bool
    public let isDisabled: Bool
    public let isLoading: Bool
    public let maxWidth: CGFloat?
    public let accessibilityLabel: String
    public let accessibilityHint: String?

    internal let kind: Kind
    internal let isValidConfiguration: Bool
    private let action: () -> Void

    internal init(
        rawTitle: String,
        kind: Kind,
        isMonospaced: Bool,
        isDisabled: Bool,
        isLoading: Bool,
        maxWidth: CGFloat?,
        accessibilityLabel: String,
        accessibilityHint: String?,
        isValidConfiguration: Bool,
        action: @escaping () -> Void
    ) {
        self.title = rawTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        self.kind = kind
        self.isMonospaced = isMonospaced
        self.isDisabled = isDisabled
        self.isLoading = isLoading
        self.maxWidth = maxWidth
        self.accessibilityLabel = accessibilityLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        self.accessibilityHint = accessibilityHint?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.isValidConfiguration = isValidConfiguration
        self.action = action
    }

    /// Whether this chip satisfies fail-closed invariants and renders a control.
    public var isRenderable: Bool {
        isValidConfiguration
    }

    /// Whether user interaction is currently blocked by disabled or loading state.
    public var isInteractionBlocked: Bool {
        isDisabled || isLoading
    }

    /// Whether the chip exposes the `.isSelected` accessibility trait.
    public var isSelectedForAccessibility: Bool {
        if case .toggle(let isSelected, _) = kind {
            return isSelected
        }
        return false
    }

    /// Deterministic accessibility value announced when loading.
    public var resolvedAccessibilityValue: String? {
        isLoading ? "Loading" : nil
    }

    public var body: some View {
        if isRenderable {
            Button(action: performAction) {
                chipBody
            }
            .buttonStyle(.plain)
            .disabled(isInteractionBlocked)
            .focused($isFocused)
            .accessibilityLabel(accessibilityLabel)
            .accessibilityAddTraits(isSelectedForAccessibility ? [.isSelected] : [])
            .modifier(FilterAccessibilityHintModifier(hint: accessibilityHint))
            .modifier(FilterAccessibilityValueModifier(value: resolvedAccessibilityValue))
        }
    }

    internal func performAction() {
        guard isRenderable, !isInteractionBlocked else {
            return
        }
        action()
    }
}

extension ObserveFilterChip {
    /// Creates a toggleable filter chip (neutral when unselected, accented or severity-tinted when selected).
    public static func toggle(
        _ title: String,
        isSelected: Bool,
        selectedTone: ObserveFilterChipTone = .accent,
        isMonospaced: Bool = false,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        maxWidth: CGFloat? = nil,
        accessibilityLabel: String? = nil,
        accessibilityHint: String? = nil,
        action: @escaping () -> Void
    ) -> ObserveFilterChip {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let isValid = !trimmedTitle.isEmpty
        if !isValid {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterChip.toggle requires a non-empty title.")
        }
        let resolvedLabel = Self.resolveLabel(explicit: accessibilityLabel, fallback: trimmedTitle)
        return ObserveFilterChip(
            rawTitle: trimmedTitle,
            kind: .toggle(isSelected: isSelected, selectedTone: selectedTone),
            isMonospaced: isMonospaced,
            isDisabled: isDisabled,
            isLoading: isLoading,
            maxWidth: maxWidth,
            accessibilityLabel: resolvedLabel,
            accessibilityHint: accessibilityHint,
            isValidConfiguration: isValid,
            action: action
        )
    }

    /// Creates a removable active-filter chip requiring both a removal action and a complete semantic
    /// VoiceOver label (for example, `"Remove filter service equals checkout-api"`).
    public static func removable(
        _ title: String,
        tone: ObserveFilterChipTone = .neutral,
        isMonospaced: Bool = true,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        maxWidth: CGFloat? = nil,
        removeAccessibilityLabel: String,
        accessibilityHint: String? = nil,
        onRemove: @escaping () -> Void
    ) -> ObserveFilterChip {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedRemoveLabel = removeAccessibilityLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasValidTitle = !trimmedTitle.isEmpty
        let hasValidRemoveLabel = Self.isValidRemoveAccessibilityLabel(trimmedRemoveLabel)

        if !hasValidTitle {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterChip.removable requires a non-empty title.")
        } else if !hasValidRemoveLabel {
            ObserveFilterDiagnostics.reportFailure(
                "ObserveFilterChip.removable requires a complete semantic removeAccessibilityLabel."
            )
        }

        return ObserveFilterChip(
            rawTitle: trimmedTitle,
            kind: .removable(tone: tone),
            isMonospaced: isMonospaced,
            isDisabled: isDisabled,
            isLoading: isLoading,
            maxWidth: maxWidth,
            accessibilityLabel: trimmedRemoveLabel,
            accessibilityHint: accessibilityHint,
            isValidConfiguration: hasValidTitle && hasValidRemoveLabel,
            action: onRemove
        )
    }

    /// Creates an accented add-filter chip with a leading `+` icon.
    public static func addFilter(
        _ title: String = "Filter",
        isDisabled: Bool = false,
        isLoading: Bool = false,
        accessibilityLabel: String = "Add filter",
        accessibilityHint: String? = nil,
        action: @escaping () -> Void
    ) -> ObserveFilterChip {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let isValid = !trimmedTitle.isEmpty
        if !isValid {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterChip.addFilter requires a non-empty title.")
        }
        let resolvedLabel = Self.resolveLabel(explicit: accessibilityLabel, fallback: trimmedTitle)
        return ObserveFilterChip(
            rawTitle: trimmedTitle,
            kind: .addFilter,
            isMonospaced: false,
            isDisabled: isDisabled,
            isLoading: isLoading,
            maxWidth: nil,
            accessibilityLabel: resolvedLabel,
            accessibilityHint: accessibilityHint,
            isValidConfiguration: isValid,
            action: action
        )
    }

    /// Creates a Clear-filters chip or inline text button.
    public static func clear(
        _ title: String = "Clear",
        style: ObserveFilterClearStyle = .inlineText,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        accessibilityLabel: String = "Clear all filters",
        accessibilityHint: String? = nil,
        action: @escaping () -> Void
    ) -> ObserveFilterChip {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let isValid = !trimmedTitle.isEmpty
        if !isValid {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterChip.clear requires a non-empty title.")
        }
        let resolvedLabel = Self.resolveLabel(explicit: accessibilityLabel, fallback: trimmedTitle)
        return ObserveFilterChip(
            rawTitle: trimmedTitle,
            kind: .clear(style: style),
            isMonospaced: false,
            isDisabled: isDisabled,
            isLoading: isLoading,
            maxWidth: nil,
            accessibilityLabel: resolvedLabel,
            accessibilityHint: accessibilityHint,
            isValidConfiguration: isValid,
            action: action
        )
    }

    /// Validates that a removable chip's VoiceOver label is non-empty and not a bare dismiss symbol.
    public static func isValidRemoveAccessibilityLabel(_ label: String) -> Bool {
        let trimmed = label.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return false
        }
        let disallowedBareLabels: Set<String> = [
            "x",
            "×",
            "✕",
            "✖",
            "clear",
            "close",
            "delete",
            "remove",
        ]
        return !disallowedBareLabels.contains(trimmed.lowercased())
    }

    @ViewBuilder
    private var chipBody: some View {
        switch kind {
        case .toggle(let isSelected, let selectedTone):
            ObserveFilterChipLabel(
                title: title,
                tone: isSelected ? selectedTone : .neutral,
                isSelected: isSelected,
                isMonospaced: isMonospaced,
                leadingSystemImage: nil,
                trailingSystemImage: nil,
                isDisabled: isDisabled,
                isLoading: isLoading,
                maxWidth: maxWidth,
                isMutedWhenUnselected: true,
                isRemovableStyle: false,
                isCapsuleClearStyle: false,
                isFocused: isFocused
            )

        case .removable(let tone):
            ObserveFilterChipLabel(
                title: title,
                tone: tone,
                isSelected: false,
                isMonospaced: isMonospaced,
                leadingSystemImage: nil,
                trailingSystemImage: "xmark",
                isDisabled: isDisabled,
                isLoading: isLoading,
                maxWidth: maxWidth,
                isMutedWhenUnselected: false,
                isRemovableStyle: true,
                isCapsuleClearStyle: false,
                isFocused: isFocused
            )

        case .addFilter:
            ObserveFilterChipLabel(
                title: title,
                tone: .accent,
                isSelected: false,
                isMonospaced: false,
                leadingSystemImage: isLoading ? nil : "plus",
                trailingSystemImage: nil,
                isDisabled: isDisabled,
                isLoading: isLoading,
                maxWidth: maxWidth,
                isMutedWhenUnselected: false,
                isRemovableStyle: false,
                isCapsuleClearStyle: false,
                isFocused: isFocused
            )

        case .clear(let style):
            switch style {
            case .inlineText:
                inlineClearBody
            case .capsule:
                ObserveFilterChipLabel(
                    title: title,
                    tone: .neutral,
                    isSelected: false,
                    isMonospaced: false,
                    leadingSystemImage: isLoading ? nil : "xmark",
                    trailingSystemImage: nil,
                    isDisabled: isDisabled,
                    isLoading: isLoading,
                    maxWidth: maxWidth,
                    isMutedWhenUnselected: false,
                    isRemovableStyle: false,
                    isCapsuleClearStyle: true,
                    isFocused: isFocused
                )
            }
        }
    }

    private var inlineClearBody: some View {
        HStack(spacing: ObserveSpacing.xs) {
            if isLoading {
                ProgressView()
                    .controlSize(.mini)
                    .tint(ObserveColors.accentText)
                    .accessibilityHidden(true)
            }

            Text(title)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    colorSchemeContrast == .increased ? ObserveColors.accent : ObserveColors.accentText
                )
                .lineLimit(1)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveFilterMetrics.chipVerticalPadding)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(
                    isFocused ? ObserveColors.accentText : Color.clear,
                    lineWidth: ObserveFilterMetrics.focusStrokeWidth
                )
        )
        .opacity(isDisabled ? ObserveFilterMetrics.disabledOpacity : 1)
        .frame(
            minWidth: ObserveFilterMetrics.minimumTouchTarget,
            minHeight: ObserveFilterMetrics.minimumTouchTarget
        )
        .contentShape(Rectangle())
    }

    private static func resolveLabel(explicit: String?, fallback: String) -> String {
        if let explicit {
            let trimmed = explicit.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return trimmed
            }
        }
        return fallback
    }
}
