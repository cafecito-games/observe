// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// Compact non-color status indicator rendered in the top-right corner of a widget card header.
public struct DashboardWidgetHeaderStatus: Sendable, Hashable {
    public let label: String
    public let systemImage: String?
    public let severity: ObserveSeverity
    public let showsSpinner: Bool

    public init(
        label: String,
        systemImage: String? = nil,
        severity: ObserveSeverity = .neutral,
        showsSpinner: Bool = false
    ) {
        self.label = label
        self.systemImage = systemImage
        self.severity = severity
        self.showsSpinner = showsSpinner
    }
}

/// Action exposed in a widget card's macOS hover ellipsis menu and right-click context menu.
public struct DashboardWidgetCardMenuAction: Identifiable, Sendable {
    public let id: String
    public let title: String
    public let systemImage: String
    public let action: @MainActor @Sendable () -> Void

    public init(
        id: String,
        title: String,
        systemImage: String,
        action: @escaping @MainActor @Sendable () -> Void
    ) {
        self.id = id
        self.title = title
        self.systemImage = systemImage
        self.action = action
    }
}

/// Reusable dashboard widget card container owning title, optional subtitle, status indicator,
/// non-destructive stale-refresh banner, severity border styling, tap affordance, macOS pointer
/// hover & context menu actions, and VoiceOver container semantics.
///
/// Concrete widget renderers supply only loaded content and domain-specific empty copy inside `content`.
@MainActor
public struct DashboardWidgetCardShell<Content: View>: View {
    @Environment(\.dashboardPresentationMode) private var presentationMode
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public let title: String
    public let subtitle: String?
    public let severity: ObserveSeverity
    public let headerStatus: DashboardWidgetHeaderStatus?
    public let staleRefreshError: ObserveError?
    public let serverURL: URL?
    public let accessibilityValueText: String?
    public let accessibilityHintText: String?
    public let menuActions: [DashboardWidgetCardMenuAction]

    private let onTap: (() -> Void)?
    private let onRetryRefresh: (() -> Void)?
    private let onReenroll: ((ObserveError) -> Void)?
    private let isHoveredOverride: Bool?
    private let content: Content

    @State private var isHovered: Bool = false

    public init(
        title: String,
        subtitle: String? = nil,
        severity: ObserveSeverity = .neutral,
        headerStatus: DashboardWidgetHeaderStatus? = nil,
        staleRefreshError: ObserveError? = nil,
        serverURL: URL? = nil,
        accessibilityValueText: String? = nil,
        accessibilityHintText: String? = nil,
        menuActions: [DashboardWidgetCardMenuAction] = [],
        isHoveredOverride: Bool? = nil,
        onTap: (() -> Void)? = nil,
        onRetryRefresh: (() -> Void)? = nil,
        onReenroll: ((ObserveError) -> Void)? = nil,
        @ViewBuilder content: () -> Content
    ) {
        self.title = title
        self.subtitle = subtitle
        self.severity = severity
        self.headerStatus = headerStatus
        self.staleRefreshError = staleRefreshError
        self.serverURL = serverURL
        self.accessibilityValueText = accessibilityValueText
        self.accessibilityHintText = accessibilityHintText
        self.menuActions = menuActions
        self.isHoveredOverride = isHoveredOverride
        self.onTap = onTap
        self.onRetryRefresh = onRetryRefresh
        self.onReenroll = onReenroll
        self.content = content()
    }

    private var effectiveHovered: Bool {
        #if os(macOS)
            guard presentationMode == .viewer else { return false }
            return isHoveredOverride ?? isHovered
        #else
            return false
        #endif
    }

    public var body: some View {
        cardContainer
            #if os(macOS)
                .onHover { hovering in
                    guard presentationMode == .viewer else { return }
                    if reduceMotion {
                        isHovered = hovering
                    } else {
                        withAnimation(.easeOut(duration: 0.12)) {
                            isHovered = hovering
                        }
                    }
                }
                .contextMenu {
                    if presentationMode == .viewer && !menuActions.isEmpty {
                        ForEach(menuActions) { item in
                            Button {
                                item.action()
                            } label: {
                                Label(item.title, systemImage: item.systemImage)
                            }
                        }
                    }
                }
            #endif
    }

    private var cardContainer: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            headerRow

            if let staleRefreshError {
                DashboardWidgetStaleRefreshBanner(
                    error: staleRefreshError,
                    serverURL: serverURL,
                    onRetry: onRetryRefresh,
                    onReenroll: {
                        onReenroll?(staleRefreshError)
                    }
                )
            }

            bodyContent
        }
        .padding(DashboardLayoutTokens.cardPadding(for: presentationMode))
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(cardBackground)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(cardBorderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
        .accessibilityValue(accessibilityValueText ?? "")
        .accessibilityHint(accessibilityHintText ?? "")
    }
}

extension DashboardWidgetCardShell {
    @ViewBuilder
    private var headerRow: some View {
        if let headerStatus {
            ViewThatFits(in: .horizontal) {
                horizontalHeaderWithBadge(headerStatus)
                stackedHeaderWithBadge(headerStatus)
            }
        } else {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                titleBlock
                    .frame(maxWidth: .infinity, alignment: .leading)
                trailingHeaderAccessory
            }
        }
    }

    private func horizontalHeaderWithBadge(_ headerStatus: DashboardWidgetHeaderStatus) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
            titleBlock
                .frame(
                    minWidth: DashboardLayoutTokens.cardHeaderTitleMinWidth,
                    idealWidth: DashboardLayoutTokens.cardHeaderTitleMinWidth,
                    maxWidth: .infinity,
                    alignment: .leading
                )

            statusBadge(headerStatus)
                .fixedSize()
                .layoutPriority(1)

            trailingHeaderAccessory
        }
    }

    private func stackedHeaderWithBadge(_ headerStatus: DashboardWidgetHeaderStatus) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .center, spacing: ObserveSpacing.xs) {
                statusBadge(headerStatus)
                    .fixedSize()

                Spacer(minLength: 0)

                trailingHeaderAccessory
            }

            titleBlock
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private var titleBlock: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(title)
                .font(presentationMode == .glance ? DashboardGlanceTokens.cardTitle : ObserveTypography.cardTitle)
                .foregroundStyle(titleColor)
                .lineLimit(2)
                .multilineTextAlignment(.leading)
                .allowsTightening(false)
                .fixedSize(horizontal: false, vertical: true)
                #if os(macOS)
                    .help(title)
                #endif

            if presentationMode == .viewer, let subtitle, !subtitle.isEmpty {
                Text(subtitle)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                    .allowsTightening(false)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder
    private var trailingHeaderAccessory: some View {
        #if os(macOS)
            if presentationMode == .viewer && !menuActions.isEmpty {
                Menu {
                    ForEach(menuActions) { item in
                        Button {
                            item.action()
                        } label: {
                            Label(item.title, systemImage: item.systemImage)
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(.secondary)
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .opacity(effectiveHovered ? 1 : 0)
                .allowsHitTesting(effectiveHovered)
                .help("Widget Actions")
                .accessibilityLabel("Widget actions for \(title)")
            } else if presentationMode == .viewer && onTap != nil {
                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
            }
        #else
            if presentationMode == .viewer && onTap != nil {
                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
            }
        #endif
    }

    @ViewBuilder
    private var bodyContent: some View {
        if let onTap {
            Button(action: onTap) {
                content
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        } else {
            content
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func statusBadge(_ status: DashboardWidgetHeaderStatus) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if status.showsSpinner {
                ProgressView()
                    .controlSize(.mini)
                    .tint(ObserveColors.accent)
                    .accessibilityHidden(true)
            } else if let systemImage = status.systemImage {
                Image(systemName: systemImage)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(status.severity.color)
                    .accessibilityHidden(true)
            }

            Text(status.label)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(status.severity == .neutral ? ObserveColors.textSecondary : status.severity.color)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(status.severity == .neutral ? ObserveColors.surfaceControl : status.severity.surfaceColor)
        .overlay(
            Capsule()
                .stroke(
                    status.severity == .neutral ? ObserveColors.borderDefault : status.severity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
        .accessibilityLabel(status.label)
    }

    private var titleColor: Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy,
            .neutral:
            return ObserveColors.textPrimary
        }
    }

    private var cardBackground: Color {
        ObserveColors.surfaceCard
    }

    private var cardBorderColor: Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCriticalBorder
        case .warning:
            return ObserveColors.severityWarningBorder
        case .healthy:
            return ObserveColors.severityHealthyBorder
        case .neutral:
            return effectiveHovered ? ObserveColors.borderStrong : ObserveColors.borderDefault
        }
    }
}
