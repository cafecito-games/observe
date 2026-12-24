// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// Compact non-destructive warning banner shown inside a loaded widget card when a background or
/// manual refresh fails while last-good data remains visible.
@MainActor
public struct DashboardWidgetStaleRefreshBanner: View {
    public let presentation: ObserveFailurePresentation
    private let onRetry: (() -> Void)?
    private let onReenroll: (() -> Void)?

    public init(
        error: ObserveError,
        serverURL: URL? = nil,
        onRetry: (() -> Void)? = nil,
        onReenroll: (() -> Void)? = nil
    ) {
        self.presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: .authenticatedRequest
        )
        self.onRetry = onRetry
        self.onReenroll = onReenroll
    }

    public var body: some View {
        let severity: ObserveSeverity = presentation.requiresReenrollment ? .critical : .warning
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(severity.color)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text("Showing last loaded data")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)

                Text(presentation.title)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if let actionTitle = resolvedActionTitle, let action = resolvedAction {
                Button(action: action) {
                    Text(actionTitle)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(actionTitle)
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(severity.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .accessibilityElement(children: .contain)
    }

    private var resolvedActionTitle: String? {
        switch presentation.actionKind {
        case .retry:
            return "Retry"
        case .reenroll:
            return presentation.primaryActionTitle
        case .none:
            return nil
        }
    }

    private var resolvedAction: (() -> Void)? {
        switch presentation.actionKind {
        case .retry:
            return onRetry
        case .reenroll:
            return onReenroll
        case .none:
            return nil
        }
    }
}
