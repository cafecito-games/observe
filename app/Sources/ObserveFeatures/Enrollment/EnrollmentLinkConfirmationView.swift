// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Explicit confirmation screen presented when Observe is opened via an `observe://enroll?...`
/// deep link. Displays server details, TLS certificate pinning status (or an explicit unpinned
/// warning), and optional server label, requiring an explicit tap on **Enroll** before claiming
/// the single-use code.
@MainActor
public struct EnrollmentLinkConfirmationView: View {
    @Bindable internal var store: EnrollmentStore
    internal let bannerGuidance: ObserveErrorGuidance?
    internal let onCancel: (() -> Void)?

    public init(
        store: EnrollmentStore,
        bannerGuidance: ObserveErrorGuidance? = nil,
        onCancel: (() -> Void)? = nil
    ) {
        self.store = store
        self.bannerGuidance = bannerGuidance
        self.onCancel = onCancel
    }

    public var body: some View {
        #if os(macOS)
            macOSBody
        #else
            iOSBody
        #endif
    }

    private var iOSBody: some View {
        VStack(spacing: 0) {
            headerBar

            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
                    if let bannerGuidance, store.errorGuidance == nil {
                        ObserveReenrollmentBanner(guidance: bannerGuidance)
                    }

                    if let payload = store.scannedPayload {
                        validLinkHero
                        serverDetailsCard(for: payload)

                        if payload.pinnedFingerprint == nil {
                            warningCallout(
                                title: "Unpinned TLS certificate",
                                message:
                                    "This enrolment link does not include a pinned certificate fingerprint. "
                                    + "Observe will rely on system certificate authorities only."
                            )
                        }
                    } else if let parseError = store.qrParseError {
                        warningCallout(
                            title: "Invalid enrolment link",
                            message: parseError.localizedDescription,
                            footnote: "Generate a new link with 'observe enroll --link' or scan a QR code instead."
                        )
                    } else {
                        expiredOrMissingLinkCard
                    }

                    if let guidance = store.errorGuidance {
                        ObserveReenrollmentBanner(guidance: guidance) {
                            handleGuidanceAction(guidance)
                        }
                    }
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
                .padding(.bottom, ObserveSpacing.xl)
            }

            footerActions
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
    }

    private var headerBar: some View {
        HStack {
            Button("Cancel", action: handleCancelAction)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.accentText)
                .disabled(store.claimPhase.isLoading)

            Spacer()

            Text("Enrol server")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Spacer()

            Color.clear
                .frame(width: 52, height: 24)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.md)
        .padding(.bottom, ObserveSpacing.sm)
    }

    private var validLinkHero: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ZStack {
                Circle()
                    .fill(ObserveColors.accentSurface)
                    .frame(width: 56, height: 56)
                    .overlay(Circle().stroke(ObserveColors.accentBorder, lineWidth: 1))

                Image(systemName: "link.badge.plus")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.accentText)
            }
            .accessibilityHidden(true)

            Text("Confirm server enrolment")
                .font(ObserveTypography.screenTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.top, ObserveSpacing.xs)

            Text(
                "Review the server URL and TLS certificate below before claiming this single-use "
                    + "enrolment code. Nothing is sent until you tap Enroll."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textSecondary)
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    internal func serverDetailsCard(for payload: EnrollmentQRPayload) -> some View {
        VStack(spacing: 0) {
            detailRow(
                label: "Server URL",
                value: payload.serverURL.absoluteString,
                valueFont: ObserveTypography.code,
                valueColor: ObserveColors.textPrimary,
                lineLimit: 2
            )

            if let label = payload.label {
                dividerLine
                detailRow(
                    label: "Label",
                    value: label,
                    valueFont: ObserveTypography.bodySemibold,
                    valueColor: ObserveColors.textPrimary,
                    lineLimit: 1
                )
            }

            dividerLine

            if let fingerprint = payload.pinnedFingerprint {
                pinnedCertificateRow(fingerprint)
            } else {
                detailRow(
                    label: "TLS Certificate",
                    value: "Unpinned",
                    valueFont: ObserveTypography.code,
                    valueColor: ObserveColors.severityWarning,
                    lineLimit: 1
                )
            }

            dividerLine

            detailRow(
                label: "Device",
                value: store.deviceDisplayName,
                valueFont: ObserveTypography.caption,
                valueColor: ObserveColors.textSecondary,
                lineLimit: 1
            )
        }
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func detailRow(
        label: String,
        value: String,
        valueFont: Font,
        valueColor: Color,
        lineLimit: Int
    ) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.md) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
            Spacer(minLength: ObserveSpacing.sm)
            Text(value)
                .font(valueFont)
                .foregroundStyle(valueColor)
                .multilineTextAlignment(.trailing)
                .lineLimit(lineLimit)
                .truncationMode(.middle)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
    }

    private func pinnedCertificateRow(_ fingerprint: CertificateFingerprint) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.md) {
                Text("TLS Certificate")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                Spacer(minLength: ObserveSpacing.sm)
                Text("Pinned · \(fingerprint.shortDisplay)")
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.severityHealthy)
                    .lineLimit(1)
            }

            Text(fingerprint.canonicalString)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)
                .lineLimit(2)
                .truncationMode(.middle)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
    }

    internal func warningCallout(title: String, message: String, footnote: String? = nil) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.severityWarning)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text(title)
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                    Text(message)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            if let footnote {
                Text(footnote)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}

extension EnrollmentLinkConfirmationView {
    private var expiredOrMissingLinkCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("Enrolment link unavailable")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
            Text("Generate a fresh link with 'observe enroll --link' or scan a QR code instead.")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var dividerLine: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    private var footerActions: some View {
        VStack(spacing: ObserveSpacing.md) {
            if store.scannedPayload != nil {
                Button {
                    Task { await store.claimScannedPayload() }
                } label: {
                    HStack(spacing: ObserveSpacing.sm) {
                        if store.claimPhase.isLoading {
                            ProgressView().tint(ObserveColors.textOnAccent)
                        }
                        Text(store.claimPhase.isLoading ? "Enrolling…" : "Enroll")
                            .font(ObserveTypography.bodySemibold)
                    }
                    .foregroundStyle(
                        store.canClaimScannedPayload ? ObserveColors.textOnAccent : ObserveColors.textMuted
                    )
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                    .background(
                        store.canClaimScannedPayload ? ObserveColors.accent : ObserveColors.surfaceControl
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
                }
                .buttonStyle(.plain)
                .disabled(!store.canClaimScannedPayload)

                Button(onCancel == nil ? "Scan QR code instead" : "Cancel", action: handleCancelAction)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .disabled(store.claimPhase.isLoading)
            } else {
                Button(action: handleCancelAction) {
                    Text(onCancel == nil ? "Scan QR code" : "Dismiss")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textOnAccent)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                        .background(ObserveColors.accent)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
                }
                .buttonStyle(.plain)

                if onCancel != nil {
                    #if os(iOS)
                        Button("Scan QR code instead") { store.returnToScanner() }
                            .font(ObserveTypography.bodySemibold)
                            .foregroundStyle(ObserveColors.accentText)
                    #else
                        Button("Enter server details") { store.openManualEntry() }
                            .font(ObserveTypography.bodySemibold)
                            .foregroundStyle(ObserveColors.accentText)
                    #endif
                } else {
                    Button("Enter URL and token") { store.openManualEntry() }
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.accentText)
                }
            }
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.sm)
        .padding(.bottom, ObserveSpacing.xl)
        .background(ObserveColors.backgroundPrimary)
    }

    internal func handleCancelAction() {
        if let onCancel {
            onCancel()
        } else {
            #if os(iOS)
                store.returnToScanner()
            #else
                // macOS has no scanner step; cancelling returns to the enrollment setup view.
                store.openManualEntry()
            #endif
        }
    }

    internal func handleGuidanceAction(_ guidance: ObserveErrorGuidance) {
        if store.hasPendingPersistence {
            store.retryPendingPersistence()
            return
        }
        switch guidance.kind {
        case .invalidEnrollmentCode,
            .reenrollmentRequired,
            .validationFailure:
            handleCancelAction()
        case .unreachableServer,
            .retryableFailure:
            Task { await store.claimScannedPayload() }
        }
    }
}
