// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Shared empty state view presenting a deliberate icon, message, and optional primary action
/// when a query succeeds with zero matching telemetry records.
@MainActor
public struct ObserveEmptyStateView: View {
    public let systemImage: String
    public let title: String
    public let subtitle: String
    public let actionTitle: String?
    private let onAction: (() -> Void)?

    public init(
        systemImage: String,
        title: String,
        subtitle: String,
        actionTitle: String? = nil,
        onAction: (() -> Void)? = nil
    ) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
        self.actionTitle = actionTitle
        self.onAction = onAction
    }

    public var body: some View {
        #if os(macOS)
            macOSBody
        #else
            iOSBody
        #endif
    }

    #if os(macOS)
        private var macOSBody: some View {
            VStack(spacing: ObserveSpacing.md) {
                Image(systemName: systemImage)
                    .font(.system(size: 32, weight: .regular))
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)

                VStack(spacing: ObserveSpacing.xs) {
                    Text(title)
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(ObserveColors.textPrimary)
                        .multilineTextAlignment(.center)

                    formattedSubtitleText
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if let actionTitle, !actionTitle.isEmpty, let onAction {
                    Button(actionTitle, action: onAction)
                        .buttonStyle(.bordered)
                        .controlSize(.regular)
                        .padding(.top, ObserveSpacing.xs)
                }
            }
            .frame(maxWidth: 360)
            .padding(.horizontal, ObserveSpacing.xxl)
            .padding(.vertical, ObserveSpacing.xl)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityElement(children: .contain)
        }
    #endif

    private var iOSBody: some View {
        VStack(spacing: ObserveSpacing.lg) {
            Image(systemName: systemImage)
                .font(.title2.weight(.semibold))
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(width: 48, height: 48)
                .background(ObserveColors.surfaceCard)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
                .accessibilityHidden(true)

            VStack(spacing: ObserveSpacing.xs) {
                Text(title)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .multilineTextAlignment(.center)

                formattedSubtitleText
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let actionTitle, !actionTitle.isEmpty, let onAction {
                Button(action: onAction) {
                    Text(actionTitle)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .padding(.horizontal, ObserveSpacing.lg)
                        .padding(.vertical, ObserveSpacing.sm)
                        .background(ObserveColors.surfaceControl)
                        .overlay(
                            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                                .stroke(ObserveColors.borderStrong, lineWidth: 1)
                        )
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, ObserveSpacing.xxl)
        .padding(.vertical, ObserveSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
    }

    private var formattedSubtitleText: Text {
        Text(Self.attributedSubtitle(from: subtitle))
    }

    private static func attributedSubtitle(from raw: String) -> AttributedString {
        guard raw.contains("`") else {
            return AttributedString(raw)
        }
        var result = AttributedString()
        let segments = raw.split(separator: "`", omittingEmptySubsequences: false)
        for (index, segment) in segments.enumerated() where !segment.isEmpty {
            var span = AttributedString(String(segment))
            if index.isMultiple(of: 2) == false {
                span.font = .system(.callout, design: .monospaced)
            }
            result.append(span)
        }
        return result
    }
}
