// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Post-enrolment contextual permission prompt explaining why Observe requests notification
/// access and what happens when an alert fires.
@MainActor
public struct PushPermissionPromptView: View {
    private let coordinator: PushNotificationCoordinator

    public init(coordinator: PushNotificationCoordinator) {
        self.coordinator = coordinator
    }

    public var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
                    heroHeader

                    highlightsCard
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.xxl)
                .padding(.bottom, ObserveSpacing.xl)
            }

            footerActions
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .interactiveDismissDisabled(coordinator.isRequestingPermission)
    }

    private var heroHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ZStack {
                Circle()
                    .fill(ObserveColors.accentSurface)
                    .frame(width: 64, height: 64)
                    .overlay(
                        Circle()
                            .stroke(ObserveColors.accentBorder, lineWidth: 1)
                    )

                Image(systemName: "bell.badge.fill")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.accent)
            }
            .accessibilityHidden(true)

            Text("Get woken up when alerts fire")
                .font(ObserveTypography.screenTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.top, ObserveSpacing.xs)

            Text(
                "Observe polls alerts while open, but push notifications let your server wake this device "
                    + "the moment an alert rule fires."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textSecondary)
        }
    }

    private var highlightsCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            highlightRow(
                systemImage: "bolt.fill",
                title: "Immediate firing wake-ups",
                detail: "Only alert transitions routed to APNs trigger notifications on this device."
            )

            dividerLine

            highlightRow(
                systemImage: "arrow.up.forward.app.fill",
                title: "Opens straight to Alert Detail",
                detail: "Tapping a notification lands directly on the rule and its firing window."
            )

            dividerLine

            highlightRow(
                systemImage: "arrow.clockwise",
                title: "Always refreshes live state",
                detail: "Observe loads current status from your server on open so resolved alerts never look stale."
            )
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func highlightRow(
        systemImage: String,
        title: String,
        detail: String
    ) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Image(systemName: systemImage)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.accentText)
                .frame(width: 24)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(title)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(detail)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var dividerLine: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    private var footerActions: some View {
        VStack(spacing: ObserveSpacing.md) {
            Button {
                Task {
                    await coordinator.requestNotificationPermission()
                }
            } label: {
                HStack(spacing: ObserveSpacing.sm) {
                    if coordinator.isRequestingPermission {
                        ProgressView()
                            .controlSize(.small)
                            .tint(ObserveColors.textOnAccent)
                    }
                    Text("Enable alert notifications")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textOnAccent)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                .background(ObserveColors.accent)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(coordinator.isRequestingPermission)

            Button("Not now") {
                coordinator.dismissPermissionPrompt()
            }
            .font(ObserveTypography.bodySemibold)
            .foregroundStyle(ObserveColors.textSecondary)
            .disabled(coordinator.isRequestingPermission)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.sm)
        .padding(.bottom, ObserveSpacing.xl)
        .background(ObserveColors.backgroundPrimary)
    }
}
