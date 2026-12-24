// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Validation state rendered by `ObserveTelemetrySearchField`.
public enum ObserveTelemetrySearchValidation: Sendable, Hashable {
    /// Input is valid and uses standard or focus border styling.
    case valid
    /// Input is invalid and displays critical border styling with an explanatory message.
    case invalid(message: String)

    /// Returns the trimmed validation error message when invalid, or `nil` when valid.
    public var errorMessage: String? {
        switch self {
        case .valid:
            return nil
        case .invalid(let message):
            let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : trimmed
        }
    }

    /// Whether this state represents an invalid input.
    public var isInvalid: Bool {
        if case .invalid = self {
            return true
        }
        return false
    }
}

/// Resolved visual tokens for `ObserveTelemetrySearchField`, exposed for deterministic testing.
public struct ObserveTelemetrySearchFieldStyle: Sendable, Hashable {
    public let foreground: Color
    public let iconForeground: Color
    public let background: Color
    public let border: Color
    public let borderWidth: CGFloat

    public init(
        foreground: Color,
        iconForeground: Color,
        background: Color,
        border: Color,
        borderWidth: CGFloat
    ) {
        self.foreground = foreground
        self.iconForeground = iconForeground
        self.background = background
        self.border = border
        self.borderWidth = borderWidth
    }
}

/// Reusable stateless search-field shell for telemetry filtering (Logs, Traces, Issues).
///
/// Supports leading icon, prompt, optional monospaced query text, clear button with full touch
/// target, submit label/action, focus and validation styling, disabled/loading fail-closed guards,
/// increased contrast, Dynamic Type scaling, and explicit VoiceOver metadata.
@MainActor
public struct ObserveTelemetrySearchField: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @FocusState private var internalFocus: Bool

    @Binding private var text: String
    public let prompt: String
    public let systemImage: String
    public let isMonospaced: Bool
    public let submitLabel: SubmitLabel
    public let validation: ObserveTelemetrySearchValidation
    public let isDisabled: Bool
    public let isLoading: Bool
    public let accessibilityLabel: String
    public let clearAccessibilityLabel: String
    public let accessibilityHint: String?

    private let externalFocus: FocusState<Bool>.Binding?
    private let onSubmit: () -> Void
    private let onClear: (() -> Void)?

    public init(
        text: Binding<String>,
        prompt: String,
        systemImage: String = "magnifyingglass",
        isMonospaced: Bool = true,
        submitLabel: SubmitLabel = .search,
        validation: ObserveTelemetrySearchValidation = .valid,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        accessibilityLabel: String,
        clearAccessibilityLabel: String = "Clear search",
        accessibilityHint: String? = nil,
        focus: FocusState<Bool>.Binding? = nil,
        onSubmit: @escaping () -> Void = {},
        onClear: (() -> Void)? = nil
    ) {
        self._text = text
        self.prompt = prompt
        self.systemImage = systemImage
        self.isMonospaced = isMonospaced
        self.submitLabel = submitLabel
        self.validation = validation
        self.isDisabled = isDisabled
        self.isLoading = isLoading
        self.accessibilityLabel = accessibilityLabel
        self.clearAccessibilityLabel = clearAccessibilityLabel
        self.accessibilityHint = accessibilityHint
        self.externalFocus = focus
        self.onSubmit = onSubmit
        self.onClear = onClear
    }

    /// Whether user interaction (editing, submitting, clearing) is currently blocked.
    public var isInteractionBlocked: Bool {
        isDisabled || isLoading
    }

    /// Whether the clear button is visible and interactive.
    public var showsClearButton: Bool {
        !text.isEmpty && !isInteractionBlocked
    }

    /// Deterministic non-empty accessibility label for the text input.
    public var resolvedAccessibilityLabel: String {
        let trimmed = accessibilityLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            return trimmed
        }
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmedPrompt.isEmpty ? "Search" : trimmedPrompt
    }

    /// Deterministic non-empty accessibility label for the clear action.
    public var resolvedClearAccessibilityLabel: String {
        let trimmed = clearAccessibilityLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Clear search" : trimmed
    }

    /// Deterministic accessibility status summary covering loading and validation states.
    public var resolvedAccessibilityStatus: String? {
        var parts: [String] = []
        if isLoading {
            parts.append("Loading")
        }
        if let errorMessage = validation.errorMessage {
            parts.append("Invalid: \(errorMessage)")
        } else if validation.isInvalid {
            parts.append("Invalid input")
        }
        return parts.isEmpty ? nil : parts.joined(separator: ", ")
    }

    /// Resolves the visual style tokens for the given focus and contrast state.
    public func resolveVisualStyle(
        isFocused: Bool,
        contrast: ColorSchemeContrast
    ) -> ObserveTelemetrySearchFieldStyle {
        let hasValue = !text.isEmpty
        let background = isDisabled ? ObserveColors.surfaceRecessed : ObserveColors.surfaceCard
        let foreground = isDisabled ? ObserveColors.textMuted : ObserveColors.textPrimary
        let iconForeground: Color
        if validation.isInvalid {
            iconForeground = ObserveColors.severityCritical
        } else if isFocused {
            iconForeground = ObserveColors.accentText
        } else if contrast == .increased {
            iconForeground = ObserveColors.textSecondary
        } else {
            iconForeground = ObserveColors.textMuted
        }

        let border: Color
        let borderWidth: CGFloat
        if validation.isInvalid {
            border = ObserveColors.severityCritical
            borderWidth =
                isFocused || contrast == .increased
                ? ObserveFilterMetrics.focusStrokeWidth
                : ObserveFilterMetrics.increasedContrastBorderWidth
        } else if isFocused && !isInteractionBlocked {
            border = ObserveColors.accent
            borderWidth = ObserveFilterMetrics.focusStrokeWidth
        } else if hasValue {
            border = contrast == .increased ? ObserveColors.accent : ObserveColors.accentBorder
            borderWidth = ObserveFilterMetrics.borderWidth(for: contrast)
        } else {
            border = contrast == .increased ? ObserveColors.borderStrong : ObserveColors.borderDefault
            borderWidth = ObserveFilterMetrics.borderWidth(for: contrast)
        }

        return ObserveTelemetrySearchFieldStyle(
            foreground: foreground,
            iconForeground: iconForeground,
            background: background,
            border: border,
            borderWidth: borderWidth
        )
    }

    public var body: some View {
        let style = resolveVisualStyle(isFocused: isEffectivelyFocused, contrast: colorSchemeContrast)

        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.sm) {
                if !systemImage.isEmpty {
                    Image(systemName: systemImage)
                        .font(ObserveTypography.bodySecondary.weight(.semibold))
                        .foregroundStyle(style.iconForeground)
                        .accessibilityHidden(true)
                }

                TextField(
                    "",
                    text: $text,
                    prompt: Text(prompt)
                        .foregroundStyle(
                            colorSchemeContrast == .increased
                                ? ObserveColors.textSecondary
                                : ObserveColors.textMuted
                        )
                )
                .font(isMonospaced ? ObserveTypography.code : ObserveTypography.body)
                .foregroundStyle(style.foreground)
                .modifier(SearchFieldAutocapitalizationModifier())
                .autocorrectionDisabled()
                .submitLabel(submitLabel)
                .disabled(isInteractionBlocked)
                .modifier(SearchFieldFocusModifier(externalFocus: externalFocus, internalFocus: $internalFocus))
                .onSubmit {
                    performSubmit()
                }
                .accessibilityLabel(resolvedAccessibilityLabel)
                .modifier(FilterAccessibilityHintModifier(hint: accessibilityHint))
                .modifier(FilterAccessibilityValueModifier(value: resolvedAccessibilityStatus))

                if isLoading {
                    ProgressView()
                        .controlSize(.small)
                        .frame(
                            width: ObserveFilterMetrics.minimumTouchTarget,
                            height: ObserveFilterMetrics.minimumTouchTarget
                        )
                        .accessibilityHidden(true)
                } else if showsClearButton {
                    Button(action: performClear) {
                        Image(systemName: "xmark.circle.fill")
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(
                                colorSchemeContrast == .increased
                                    ? ObserveColors.textSecondary
                                    : ObserveColors.textMuted
                            )
                            .frame(
                                width: ObserveFilterMetrics.minimumTouchTarget,
                                height: ObserveFilterMetrics.minimumTouchTarget
                            )
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(isInteractionBlocked)
                    .accessibilityLabel(resolvedClearAccessibilityLabel)
                }
            }
            .padding(.leading, ObserveSpacing.md)
            .padding(.trailing, (isLoading || showsClearButton) ? 0 : ObserveSpacing.md)
            .padding(.vertical, (isLoading || showsClearButton) ? 0 : ObserveFilterMetrics.searchFieldVerticalPadding)
            .frame(minHeight: ObserveFilterMetrics.minimumTouchTarget)
            .background(style.background)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(style.border, lineWidth: style.borderWidth)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            .opacity(isDisabled ? ObserveFilterMetrics.disabledOpacity : 1)

            if let errorMessage = validation.errorMessage {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Image(systemName: "exclamationmark.circle.fill")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.severityCritical)
                        .accessibilityHidden(true)

                    Text(errorMessage)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.severityCritical)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }

    internal func performSubmit() {
        guard !isInteractionBlocked else {
            return
        }
        onSubmit()
    }

    internal func performClear() {
        guard !isInteractionBlocked else {
            return
        }
        text = ""
        onClear?()
    }

    private var isEffectivelyFocused: Bool {
        externalFocus?.wrappedValue ?? internalFocus
    }
}

@MainActor
private struct SearchFieldAutocapitalizationModifier: ViewModifier {
    func body(content: Content) -> some View {
        #if os(iOS)
            content.textInputAutocapitalization(.never)
        #else
            // macOS does not provide soft-keyboard autocapitalization; autocorrectionDisabled handles substitutions.
            content
        #endif
    }
}

@MainActor
private struct SearchFieldFocusModifier: ViewModifier {
    let externalFocus: FocusState<Bool>.Binding?
    let internalFocus: FocusState<Bool>.Binding

    func body(content: Content) -> some View {
        if let externalFocus {
            content.focused(externalFocus)
        } else {
            content.focused(internalFocus)
        }
    }
}
