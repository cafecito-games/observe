// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// Honest loading placeholder rendered inside a widget card while initial telemetry loads.
///
/// Respects Reduce Motion and explicitly announces a loading state without exposing stale values.
@MainActor
public struct DashboardWidgetLoadingView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public let widgetTitle: String
    public let statusText: String

    @State private var isAnimating = false

    public init(
        widgetTitle: String,
        statusText: String = "Loading…"
    ) {
        self.widgetTitle = widgetTitle
        self.statusText = statusText
    }

    public var accessibilitySummary: String {
        "\(widgetTitle), loading"
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                    .controlSize(.small)
                    .tint(ObserveColors.accent)
                    .accessibilityHidden(true)

                Text(statusText)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                placeholderBar(widthFraction: 0.72, height: 14)
                placeholderBar(widthFraction: 0.48, height: 10)
                placeholderBar(widthFraction: 0.88, height: 10)
            }
            .accessibilityHidden(true)

            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onAppear {
            guard !reduceMotion else {
                isAnimating = false
                return
            }
            withAnimation(.easeInOut(duration: 1.1).repeatForever(autoreverses: true)) {
                isAnimating = true
            }
        }
        .onChange(of: reduceMotion) { _, reduced in
            if reduced {
                isAnimating = false
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary)
    }

    private func placeholderBar(widthFraction: CGFloat, height: CGFloat) -> some View {
        RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
            .fill(ObserveColors.surfaceTrack)
            .frame(maxWidth: .infinity, minHeight: height, maxHeight: height, alignment: .leading)
            .scaleEffect(x: widthFraction, y: 1, anchor: .leading)
            .opacity(reduceMotion ? 0.7 : (isAnimating ? 0.45 : 0.85))
    }
}

/// Card-scaled empty state shared by the viewer shell and concrete widget renderers when a query
/// succeeds with no matching data in the active window.
@MainActor
public struct DashboardWidgetEmptyView: View {
    public let systemImage: String
    public let title: String
    public let subtitle: String

    public init(
        systemImage: String = "tray",
        title: String = "No data",
        subtitle: String = "No matching telemetry in this time range."
    ) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
    }

    public var accessibilitySummary: String {
        "\(title). \(subtitle)"
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Spacer(minLength: 0)

            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: systemImage)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(title)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .fixedSize(horizontal: false, vertical: true)

                    Text(subtitle)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
    }
}

/// Card-scaled failure state isolating a single widget's network, decoding, or planning failure
/// without hiding sibling widgets.
@MainActor
public struct DashboardWidgetFailureView: View {
    public let title: String
    public let message: String
    public let detail: String?
    public let severity: ObserveSeverity
    public let actionTitle: String?
    private let onAction: (() -> Void)?

    public init(
        error: ObserveError,
        serverURL: URL? = nil,
        context: ObserveErrorContext = .authenticatedRequest,
        onRetry: (() -> Void)? = nil,
        onReenroll: (() -> Void)? = nil
    ) {
        let presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: context
        )
        self.title = presentation.title
        self.message = presentation.message
        self.detail = presentation.detail
        self.severity = presentation.requiresReenrollment ? .critical : .warning
        self.actionTitle = presentation.primaryActionTitle
        switch presentation.actionKind {
        case .retry:
            self.onAction = onRetry
        case .reenroll:
            self.onAction = onReenroll
        case .none:
            self.onAction = nil
        }
    }

    public init(
        title: String,
        message: String,
        detail: String? = nil,
        severity: ObserveSeverity = .warning,
        actionTitle: String? = nil,
        onAction: (() -> Void)? = nil
    ) {
        self.title = title
        self.message = message
        self.detail = detail
        self.severity = severity
        self.actionTitle = actionTitle
        self.onAction = onAction
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: iconName)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(severity.color)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text(title)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .fixedSize(horizontal: false, vertical: true)

                    Text(message)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)

                    if let detail, !detail.isEmpty {
                        Text(detail)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }

            if let actionTitle, !actionTitle.isEmpty, let onAction {
                Button(action: onAction) {
                    Text(actionTitle)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(
                            severity == .critical ? ObserveColors.textOnAccent : ObserveColors.textPrimary
                        )
                        .padding(.horizontal, ObserveSpacing.md)
                        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                        .background(
                            severity == .critical ? ObserveColors.accent : ObserveColors.surfaceControl
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                                .stroke(
                                    severity == .critical ? ObserveColors.accent : ObserveColors.borderStrong,
                                    lineWidth: 1
                                )
                        )
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(actionTitle)
            }

            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
    }

    private var iconName: String {
        severity == .critical ? "exclamationmark.shield.fill" : "exclamationmark.triangle.fill"
    }
}

/// Explicit non-error placeholder rendered for widgets that require additional server support
/// (`histogram` or formula-backed widgets) or unrecognized future widget types.
///
/// Intentionally neutral in tone and never exposes a Retry control so unsupported states are
/// never confused with transient errors.
@MainActor
public struct DashboardWidgetPlaceholderView: View {
    public let systemImage: String
    public let badgeText: String
    public let title: String
    public let message: String

    public init(
        systemImage: String,
        badgeText: String,
        title: String,
        message: String
    ) {
        self.systemImage = systemImage
        self.badgeText = badgeText
        self.title = title
        self.message = message
    }

    public var accessibilitySummary: String {
        "\(title). \(message)"
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: systemImage)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .accessibilityHidden(true)

                Text(badgeText)
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.surfaceRecessed)
            .overlay(
                Capsule()
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(Capsule())

            Text(title)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)

            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)

            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
    }
}
