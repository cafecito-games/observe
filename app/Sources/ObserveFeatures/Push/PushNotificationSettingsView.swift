// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Settings sheet surfacing current push notification authorization status, permission-denied
/// consequences and iOS Settings recovery action, and active server registration diagnostics.
@MainActor
public struct PushNotificationSettingsView: View {
    internal let coordinator: PushNotificationCoordinator
    internal let activeServerName: String?

    public init(
        coordinator: PushNotificationCoordinator,
        activeServerName: String? = nil
    ) {
        self.coordinator = coordinator
        self.activeServerName = activeServerName
    }

    public var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    statusBanner

                    registrationCard

                    if let errorMessage = coordinator.lastErrorMessage {
                        errorCard(message: errorMessage)
                    }
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
                .padding(.bottom, ObserveSpacing.xxl)
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Alert Notifications")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") {
                        coordinator.dismissNotificationSettings()
                    }
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accentText)
                }
            }
            .task {
                await coordinator.refreshAuthorizationAndSync()
            }
        }
    }

    private var registrationCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("DELIVERY STATUS")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(spacing: 0) {
                if let activeServerName {
                    metadataRow(label: "Server", value: activeServerName, valueColor: ObserveColors.textPrimary)
                    dividerLine
                }

                metadataRow(
                    label: "Permission",
                    value: permissionDisplayText,
                    valueColor: permissionValueColor
                )

                dividerLine

                metadataRow(
                    label: "Device token",
                    value: registrationDisplayText,
                    valueColor: registrationValueColor
                )

                dividerLine

                metadataRow(
                    label: "APNs environment",
                    value: (coordinator.activeRegistrationEnvironment ?? coordinator.apnsEnvironment).displayName,
                    valueColor: ObserveColors.textPrimary
                )
            }
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
    }

    private func errorCard(message: String) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("Last registration error")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.severityCritical)

            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)

            Button("Retry registration") {
                Task {
                    await coordinator.retryRegistration()
                }
            }
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.accentText)
            .buttonStyle(.plain)
        }
        .padding(ObserveSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityCriticalSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func metadataRow(
        label: String,
        value: String,
        valueColor: Color
    ) -> some View {
        HStack(spacing: ObserveSpacing.md) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)

            Spacer(minLength: ObserveSpacing.sm)

            Text(value)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(valueColor)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
    }

    private var dividerLine: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    private var permissionDisplayText: String {
        switch coordinator.authorizationStatus {
        case .authorized:
            return "Allowed"
        case .provisional:
            return "Provisional"
        case .ephemeral:
            return "Temporary"
        case .denied:
            return "Denied"
        case .notDetermined:
            return "Not requested"
        }
    }

    private var permissionValueColor: Color {
        switch coordinator.authorizationStatus {
        case .authorized,
            .provisional,
            .ephemeral:
            return ObserveColors.severityHealthy
        case .denied:
            return ObserveColors.severityWarning
        case .notDetermined:
            return ObserveColors.textSecondary
        }
    }

    private var registrationDisplayText: String {
        if !coordinator.activeServerSupportsPush {
            return "Not granted on device token"
        }
        if coordinator.isSyncingRegistration {
            return "Syncing…"
        }
        if coordinator.isPermissionDenied {
            return "Cleared"
        }
        if coordinator.isRegisteredOnActiveServer {
            return "Registered"
        }
        return coordinator.authorizationStatus.isAuthorizedForAlerts ? "Pending APNs token" : "Not registered"
    }

    private var registrationValueColor: Color {
        if !coordinator.activeServerSupportsPush || coordinator.isPermissionDenied {
            return ObserveColors.severityWarning
        }
        if coordinator.isRegisteredOnActiveServer {
            return ObserveColors.severityHealthy
        }
        return ObserveColors.textSecondary
    }
}
