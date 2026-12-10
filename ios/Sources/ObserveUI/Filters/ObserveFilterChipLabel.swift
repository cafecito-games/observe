// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI

/// Resolved visual tokens for a filter chip pill, exposed for deterministic testing.
public struct ObserveFilterChipStyle: Sendable, Hashable {
    public let foreground: Color
    public let secondaryForeground: Color
    public let background: Color
    public let border: Color
    public let borderWidth: CGFloat
    public let usesSemiboldText: Bool

    public init(
        foreground: Color,
        secondaryForeground: Color,
        background: Color,
        border: Color,
        borderWidth: CGFloat,
        usesSemiboldText: Bool
    ) {
        self.foreground = foreground
        self.secondaryForeground = secondaryForeground
        self.background = background
        self.border = border
        self.borderWidth = borderWidth
        self.usesSemiboldText = usesSemiboldText
    }
}

/// Pure non-button filter chip label presentation for `Menu` labels and static filter pills.
///
/// Uses the same semantic tokens, increased contrast upgrades, Dynamic Type support, and minimum
/// 44 pt touch-target height as `ObserveFilterChip` without nesting an inner `Button`.
@MainActor
public struct ObserveFilterChipLabel: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast

    public let title: String
    public let tone: ObserveFilterChipTone
    public let isSelected: Bool
    public let isMonospaced: Bool
    public let leadingSystemImage: String?
    public let trailingSystemImage: String?
    public let isDisabled: Bool
    public let isLoading: Bool
    public let maxWidth: CGFloat?

    internal let isMutedWhenUnselected: Bool
    internal let isRemovableStyle: Bool
    internal let isCapsuleClearStyle: Bool
    internal let isFocused: Bool

    public init(
        title: String,
        tone: ObserveFilterChipTone = .neutral,
        isSelected: Bool = false,
        isMonospaced: Bool = false,
        leadingSystemImage: String? = nil,
        trailingSystemImage: String? = nil,
        isDisabled: Bool = false,
        isLoading: Bool = false,
        maxWidth: CGFloat? = nil
    ) {
        self.init(
            title: title,
            tone: tone,
            isSelected: isSelected,
            isMonospaced: isMonospaced,
            leadingSystemImage: leadingSystemImage,
            trailingSystemImage: trailingSystemImage,
            isDisabled: isDisabled,
            isLoading: isLoading,
            maxWidth: maxWidth,
            isMutedWhenUnselected: false,
            isRemovableStyle: false,
            isCapsuleClearStyle: false,
            isFocused: false
        )
    }

    internal init(
        title: String,
        tone: ObserveFilterChipTone,
        isSelected: Bool,
        isMonospaced: Bool,
        leadingSystemImage: String?,
        trailingSystemImage: String?,
        isDisabled: Bool,
        isLoading: Bool,
        maxWidth: CGFloat?,
        isMutedWhenUnselected: Bool,
        isRemovableStyle: Bool,
        isCapsuleClearStyle: Bool,
        isFocused: Bool
    ) {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            ObserveFilterDiagnostics.reportFailure("ObserveFilterChipLabel requires a non-empty title.")
        }
        self.title = trimmed
        self.tone = tone
        self.isSelected = isSelected
        self.isMonospaced = isMonospaced
        self.leadingSystemImage = leadingSystemImage
        self.trailingSystemImage = trailingSystemImage
        self.isDisabled = isDisabled
        self.isLoading = isLoading
        self.maxWidth = maxWidth
        self.isMutedWhenUnselected = isMutedWhenUnselected
        self.isRemovableStyle = isRemovableStyle
        self.isCapsuleClearStyle = isCapsuleClearStyle
        self.isFocused = isFocused
    }

    /// Whether the chip label satisfies fail-closed validation and will render.
    public var isRenderable: Bool {
        !title.isEmpty
    }

    /// Resolves visual tokens for the current configuration and contrast setting.
    public func resolveStyle(contrast: ColorSchemeContrast) -> ObserveFilterChipStyle {
        let borderWidth = ObserveFilterMetrics.borderWidth(for: contrast)
        if isCapsuleClearStyle {
            return resolveCapsuleClearStyle(contrast: contrast, borderWidth: borderWidth)
        }
        switch tone {
        case .neutral:
            return resolveNeutralStyle(contrast: contrast, borderWidth: borderWidth)
        case .accent:
            return ObserveFilterChipStyle(
                foreground: ObserveColors.accentText,
                secondaryForeground: ObserveColors.accentText,
                background: ObserveColors.accentSurface,
                border: contrast == .increased ? ObserveColors.accent : ObserveColors.accentBorder,
                borderWidth: borderWidth,
                usesSemiboldText: true
            )
        case .severity(let severity):
            return resolveSeverityStyle(severity: severity, contrast: contrast, borderWidth: borderWidth)
        }
    }

    public var body: some View {
        if isRenderable {
            let style = resolveStyle(contrast: colorSchemeContrast)
            pillContent(style: style)
        }
    }
}

extension ObserveFilterChipLabel {
    private func pillContent(style: ObserveFilterChipStyle) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let leadingSystemImage, !leadingSystemImage.isEmpty {
                Image(systemName: leadingSystemImage)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(style.secondaryForeground)
                    .accessibilityHidden(true)
            }

            Text(title)
                .font(resolvedFont(usesSemibold: style.usesSemiboldText))
                .foregroundStyle(style.foreground)
                .lineLimit(1)
                .truncationMode(.tail)
                .fixedSize(horizontal: false, vertical: true)

            if isLoading {
                ProgressView()
                    .controlSize(.mini)
                    .tint(style.foreground)
                    .accessibilityHidden(true)
            } else if let trailingSystemImage, !trailingSystemImage.isEmpty {
                Image(systemName: trailingSystemImage)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(style.secondaryForeground)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, isCapsuleClearStyle ? ObserveSpacing.md : ObserveFilterMetrics.chipHorizontalPadding)
        .padding(.vertical, isCapsuleClearStyle ? 6 : ObserveFilterMetrics.chipVerticalPadding)
        .frame(maxWidth: maxWidth)
        .background(style.background)
        .overlay(
            Capsule()
                .stroke(
                    isFocused ? ObserveColors.accentText : style.border,
                    lineWidth: isFocused ? ObserveFilterMetrics.focusStrokeWidth : style.borderWidth
                )
        )
        .clipShape(Capsule())
        .opacity(isDisabled ? ObserveFilterMetrics.disabledOpacity : 1)
        .frame(
            minWidth: ObserveFilterMetrics.minimumTouchTarget,
            minHeight: ObserveFilterMetrics.minimumTouchTarget
        )
        .contentShape(Rectangle())
    }

    private func resolveCapsuleClearStyle(
        contrast: ColorSchemeContrast,
        borderWidth: CGFloat
    ) -> ObserveFilterChipStyle {
        let foreground = contrast == .increased ? ObserveColors.textPrimary : ObserveColors.textSecondary
        return ObserveFilterChipStyle(
            foreground: foreground,
            secondaryForeground: foreground,
            background: ObserveColors.surfaceRecessed,
            border: contrast == .increased ? ObserveColors.borderStrong : ObserveColors.borderSubtle,
            borderWidth: borderWidth,
            usesSemiboldText: false
        )
    }

    private func resolveNeutralStyle(
        contrast: ColorSchemeContrast,
        borderWidth: CGFloat
    ) -> ObserveFilterChipStyle {
        if isSelected {
            return ObserveFilterChipStyle(
                foreground: ObserveColors.textPrimary,
                secondaryForeground: ObserveColors.textSecondary,
                background: ObserveColors.surfaceSelected,
                border: ObserveColors.borderStrong,
                borderWidth: borderWidth,
                usesSemiboldText: true
            )
        }
        if isRemovableStyle {
            return ObserveFilterChipStyle(
                foreground: contrast == .increased ? ObserveColors.textPrimary : ObserveColors.textSecondary,
                secondaryForeground: contrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted,
                background: ObserveColors.surfaceCard,
                border: ObserveColors.borderStrong,
                borderWidth: borderWidth,
                usesSemiboldText: false
            )
        }
        let neutralForeground: Color
        if contrast == .increased {
            neutralForeground = ObserveColors.textPrimary
        } else if isMutedWhenUnselected {
            neutralForeground = ObserveColors.textMuted
        } else {
            neutralForeground = ObserveColors.textSecondary
        }
        return ObserveFilterChipStyle(
            foreground: neutralForeground,
            secondaryForeground: contrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted,
            background: ObserveColors.surfaceCard,
            border: contrast == .increased ? ObserveColors.borderStrong : ObserveColors.borderDefault,
            borderWidth: borderWidth,
            usesSemiboldText: false
        )
    }

    private func resolveSeverityStyle(
        severity: ObserveSeverity,
        contrast: ColorSchemeContrast,
        borderWidth: CGFloat
    ) -> ObserveFilterChipStyle {
        let resolvedBorder: Color
        if contrast == .increased {
            resolvedBorder = severity == .neutral ? ObserveColors.borderStrong : severity.color
        } else {
            resolvedBorder = severity.borderColor
        }
        return ObserveFilterChipStyle(
            foreground: severity.color,
            secondaryForeground: severity.color,
            background: severity.surfaceColor,
            border: resolvedBorder,
            borderWidth: borderWidth,
            usesSemiboldText: severity != .neutral
        )
    }

    private func resolvedFont(usesSemibold: Bool) -> Font {
        if isMonospaced {
            return usesSemibold ? ObserveTypography.codeCompact.weight(.semibold) : ObserveTypography.codeCompact
        }
        return usesSemibold ? ObserveTypography.captionSemibold : ObserveTypography.caption
    }
}
