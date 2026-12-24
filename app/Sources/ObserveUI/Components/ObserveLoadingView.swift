// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Shared full-area loading view rendered while a screen's ``Loadable`` state is `.loading`.
@MainActor
public struct ObserveLoadingView: View {
    public let title: String
    public let subtitle: String?

    public init(
        title: String = "Loading…",
        subtitle: String? = nil
    ) {
        self.title = title
        self.subtitle = subtitle
    }

    public var body: some View {
        VStack(spacing: ObserveSpacing.md) {
            ProgressView()
                .controlSize(.regular)
                .tint(ObserveColors.accent)

            VStack(spacing: ObserveSpacing.xs) {
                Text(title)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .multilineTextAlignment(.center)

                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(.horizontal, ObserveSpacing.xxl)
        .padding(.vertical, ObserveSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
    }

    private var accessibilitySummary: String {
        if let subtitle, !subtitle.isEmpty {
            return "\(title). \(subtitle)"
        }
        return title
    }
}
