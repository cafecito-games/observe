// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Reusable error and re-enrolment banner rendered across enrolment (#95) and post-enrolment
/// triage screens (#96+) whenever a request encounters a certificate fingerprint mismatch,
/// revoked token, unreachable host, or expired claim code.
@MainActor
public struct ObserveReenrollmentBanner: View {
    private let guidance: ObserveErrorGuidance
    private let onPrimaryAction: (() -> Void)?

    public init(
        guidance: ObserveErrorGuidance,
        onPrimaryAction: (() -> Void)? = nil
    ) {
        self.guidance = guidance
        self.onPrimaryAction = onPrimaryAction
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: iconName)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(severity.color)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text(guidance.title)
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)

                    Text(guidance.message)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)

                    if let detail = guidance.detail, !detail.isEmpty {
                        Text(detail)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }

            if let onPrimaryAction {
                Button(action: onPrimaryAction) {
                    Text(guidance.primaryActionTitle)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(buttonForegroundColor)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, ObserveSpacing.sm)
                        .background(buttonBackgroundColor)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
                .padding(.top, ObserveSpacing.xs)
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(severity.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .contain)
    }

    private var severity: ObserveSeverity {
        switch guidance.kind {
        case .reenrollmentRequired:
            return .critical
        case .unreachableServer,
            .invalidEnrollmentCode,
            .retryableFailure,
            .validationFailure:
            return .warning
        }
    }

    private var iconName: String {
        switch guidance.kind {
        case .reenrollmentRequired(.fingerprintMismatch):
            return "exclamationmark.shield.fill"
        case .reenrollmentRequired(.tokenUnauthorized):
            return "key.slash.fill"
        case .invalidEnrollmentCode:
            return "qrcode"
        case .unreachableServer:
            return "wifi.exclamationmark"
        case .retryableFailure,
            .validationFailure:
            return "exclamationmark.triangle.fill"
        }
    }

    private var buttonBackgroundColor: Color {
        guidance.requiresReenrollment ? ObserveColors.accent : ObserveColors.surfaceControl
    }

    private var buttonForegroundColor: Color {
        guidance.requiresReenrollment ? ObserveColors.textOnAccent : ObserveColors.textPrimary
    }
}
