// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension PushNotificationSettingsView {
    @ViewBuilder
    internal var statusBanner: some View {
        switch coordinator.authorizationStatus {
        case .denied:
            deniedStatusCard
        case .notDetermined:
            notDeterminedStatusCard
        case .authorized,
            .provisional,
            .ephemeral:
            authorizedStatusCard
        }
    }

    private var platformSettingsAppName: String {
        #if os(macOS)
            return "System Settings"
        #else
            return "iOS Settings"
        #endif
    }

    private var deniedStatusCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                Image(systemName: "bell.slash.fill")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.severityWarning)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text("Notifications are turned off")
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)

                    Text(
                        "Observe cannot wake this \(ObserveDeviceNoun.current) when an alert rule fires, "
                            + "and this \(ObserveDeviceNoun.current)'s APNs token is cleared from the server "
                            + "so push delivery stops cleanly. In-app polling still works while Observe is open."
                    )
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            Text(
                "To re-enable alert wake-ups, open \(platformSettingsAppName), go to Notifications → Observe, "
                    + "turn on Allow Notifications, and return to Observe."
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textTertiary)

            Button {
                Task {
                    await coordinator.openSystemNotificationSettings()
                }
            } label: {
                Text("Open \(platformSettingsAppName)")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var notDeterminedStatusCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                Image(systemName: "bell.badge.fill")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.accent)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text("Alert push notifications not enabled")
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)

                    Text(
                        "Enable notifications so firing alerts wake this device and open directly "
                            + "to Alert Detail over the firing window."
                    )
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            Button {
                Task {
                    await coordinator.requestNotificationPermission()
                }
            } label: {
                Text("Enable alert notifications")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(coordinator.isRequestingPermission)
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.accentSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.accentBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var authorizedStatusCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                Image(systemName: "bell.fill")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.severityHealthy)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text("Alert notifications enabled")
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)

                    Text(
                        "Firing alerts delivered to this device will open directly to Alert Detail "
                            + "and refresh current rule status from your server."
                    )
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            Button {
                Task {
                    await coordinator.openSystemNotificationSettings()
                }
            } label: {
                Text("Manage in \(platformSettingsAppName)")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
                    .background(ObserveColors.surfaceElevated)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.borderDefault, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.severityHealthySurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityHealthyBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}
